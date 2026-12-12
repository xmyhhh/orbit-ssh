package app

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"orbitssh/src/platform"
)

// startEchoListener accepts one connection and closes it, so a dial can be
// asserted without an SSH server.
func startEchoListener(t *testing.T) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr == nil {
			conn.Close()
		}
	}()
	return listener
}

func TestBypassTUNPreferencePersistsAndDefaultsOff(t *testing.T) {
	if defaultState().Preferences.BypassTUN {
		t.Fatal("bypass TUN must default to off")
	}
	a := testAppWithStore(t)
	p := a.store.snapshot().Preferences
	p.BypassTUN = true
	if err := a.SavePreferences(p); err != nil {
		// A CI runner has only virtual adapters, so enabling the option is
		// rejected there. Both rejections are actionable and neither may save
		// a switch that cannot work.
		if errors.Is(err, platform.ErrTUNBypassUnsupported) || errors.Is(err, platform.ErrNoPhysicalAdapter) {
			if a.store.snapshot().Preferences.BypassTUN {
				t.Fatal("a rejected preference was still saved")
			}
			return
		}
		t.Fatalf("unexpected rejection: %v", err)
	}
	reopened, err := openStore(a.store.path)
	if err != nil {
		t.Fatal(err)
	}
	if !reopened.snapshot().Preferences.BypassTUN {
		t.Fatal("bypass TUN preference was not persisted")
	}
	status := a.GetTUNBypassStatus()
	if !status.Supported || status.Adapter == "" {
		t.Fatalf("enabled bypass reported no adapter: %+v", status)
	}
}

func TestBypassTUNDisabledUsesTheNormalDialer(t *testing.T) {
	a := testAppWithStore(t)
	listener := startEchoListener(t)
	conn, err := a.dialHost(context.Background(), listener.Addr().String())
	if err != nil {
		t.Fatalf("disabled bypass broke a loopback dial: %v", err)
	}
	conn.Close()
}

func TestBypassTUNNeverBindsLoopback(t *testing.T) {
	a := testAppWithStore(t)
	a.store.mu.Lock()
	a.store.state.Preferences.BypassTUN = true
	a.store.mu.Unlock()
	listener := startEchoListener(t)
	// A local proxy on loopback must keep working with the option on: binding
	// it to the physical NIC would be meaningless and could fail.
	conn, err := a.dialHost(context.Background(), listener.Addr().String())
	if err != nil {
		t.Fatalf("loopback dial failed with bypass enabled: %v", err)
	}
	conn.Close()
}

func TestBypassTUNStatusMatchesTheSwitch(t *testing.T) {
	a := testAppWithStore(t)
	status := a.GetTUNBypassStatus()
	if status.Error == "" && !status.Supported {
		t.Fatalf("unsupported platform reported neither support nor an error: %+v", status)
	}
	if status.Enabled {
		t.Fatal("bypass reported enabled by default")
	}
}

func TestBypassTUNIsPartOfTheWorkspaceContract(t *testing.T) {
	// The desktop API reads the preference through LoadState; a missing JSON
	// key must not clear an existing setting.
	a := testAppWithStore(t)
	a.store.mu.Lock()
	a.store.state.Preferences.BypassTUN = true
	a.store.mu.Unlock()
	state, err := a.LoadState()
	if err != nil {
		t.Fatal(err)
	}
	if !state.Preferences.BypassTUN {
		t.Fatal("LoadState dropped the bypass preference")
	}
}

func TestBypassTUNValidationRejectsUnsupportedPlatforms(t *testing.T) {
	if err := validateTUNBypass(false); err != nil {
		t.Fatalf("a disabled switch must never be rejected: %v", err)
	}
	err := validateTUNBypass(true)
	if err == nil {
		return // This host has a usable physical adapter.
	}
	if !errors.Is(err, platform.ErrTUNBypassUnsupported) && !errors.Is(err, platform.ErrNoPhysicalAdapter) {
		t.Fatalf("unexpected error text: %v", err)
	}
}

func TestUsableCandidatesDropsFakeIPs(t *testing.T) {
	got := usableCandidates([]string{
		"198.18.0.2",
		"20.205.243.166",
		"198.19.1.1",
		"2606:4700::1111",
		"",
		"not-an-ip",
	})
	want := []string{"20.205.243.166", "2606:4700::1111"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestCandidateTimeoutLeavesTheLastAddressTheFullBudget(t *testing.T) {
	// A single remaining address keeps the whole deadline so a slow but working
	// server is not cut off; several addresses share it.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	last, lastCancel := candidateTimeout(ctx, 1)
	defer lastCancel()
	if deadline, ok := last.Deadline(); !ok || !deadline.Equal(mustDeadline(t, ctx)) {
		t.Fatal("the last candidate did not inherit the caller deadline")
	}
	shared, sharedCancel := candidateTimeout(ctx, 4)
	defer sharedCancel()
	if budget := time.Until(mustDeadline(t, shared)); budget > 6*time.Second {
		t.Fatalf("a shared attempt got %s, want roughly a quarter of the budget", budget)
	}
}

func mustDeadline(t *testing.T, ctx context.Context) time.Time {
	t.Helper()
	deadline, ok := ctx.Deadline()
	if !ok {
		t.Fatal("context has no deadline")
	}
	return deadline
}
