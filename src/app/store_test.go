package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenStoreDisablesDirectCommandsWithoutBasePermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workspace.json")
	state := defaultState()
	state.Preferences.MCPAllowDirectCommands = true
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}

	store, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if store.state.Preferences.MCPAllowDirectCommands {
		t.Fatal("direct command access must be disabled when its base permissions are off")
	}
}

func TestOpenStoreDisablesSavedPasswordReuseWithoutConnections(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workspace.json")
	state := defaultState()
	state.Preferences.MCPEnabled = true
	state.Preferences.MCPAllowConnections = false
	state.Preferences.MCPAllowSavedPasswords = true
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}

	store, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if store.state.Preferences.MCPAllowSavedPasswords {
		t.Fatal("saved-password reuse must be disabled when AI connections are off")
	}
}

func TestSavePreferencesDisablesSavedPasswordReuseWithoutConnections(t *testing.T) {
	a := testApp(t, "127.0.0.1:22")
	preferences := a.store.snapshot().Preferences
	preferences.MCPEnabled = true
	preferences.MCPAllowConnections = false
	preferences.MCPAllowSavedPasswords = true
	if err := a.SavePreferences(preferences); err != nil {
		t.Fatal(err)
	}
	if a.store.snapshot().Preferences.MCPAllowSavedPasswords {
		t.Fatal("saved-password reuse must be disabled when AI connections are off")
	}
}

func TestDefaultPreferencesDisableLaunchAtLogin(t *testing.T) {
	if defaultState().Preferences.LaunchAtLogin {
		t.Fatal("launch at login must default to disabled")
	}
}

func TestDefaultPreferencesDisableMCPFileTransfer(t *testing.T) {
	preferences := defaultState().Preferences
	if preferences.MCPAllowFileTransfer || preferences.MCPFileTransferDir != "" {
		t.Fatalf("MCP file transfer must default to disabled without a directory: %+v", preferences)
	}
}

func TestOpenStoreDisablesFileTransferWithoutFileAccess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workspace.json")
	state := defaultState()
	state.Preferences.MCPEnabled = true
	state.Preferences.MCPAllowFileAccess = false
	state.Preferences.MCPAllowFileTransfer = true
	state.Preferences.MCPFileTransferDir = filepath.Join(t.TempDir(), "exchange")
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}

	store, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if store.state.Preferences.MCPAllowFileTransfer {
		t.Fatal("file transfer must be disabled when file access is off")
	}
}

func TestValidateHostRejectsPublicKeyFile(t *testing.T) {
	base := Host{
		ID: "host", Name: "Server", Address: "192.0.2.10", Port: 22,
		Username: "root", AuthType: "key", Group: "默认分组", Color: "mint",
	}
	if err := validateHost(base); err == nil {
		t.Fatal("a key host without a private key path should be rejected")
	}

	withPrivate := base
	withPrivate.KeyPath = filepath.Join("keys", "id_ed25519")
	if err := validateHost(withPrivate); err != nil {
		t.Fatalf("a private key path should be accepted: %v", err)
	}

	withPublic := base
	withPublic.KeyPath = filepath.Join("keys", "id_ed25519.pub")
	err := validateHost(withPublic)
	if err == nil {
		t.Fatal("a .pub path should be rejected")
	}
	if !strings.Contains(err.Error(), ".pub") {
		t.Fatalf("the error should mention the public key file: %v", err)
	}

	upper := base
	upper.KeyPath = filepath.Join("keys", "ID_ED25519.PUB")
	if err := validateHost(upper); err == nil {
		t.Fatal("the .pub check should ignore case")
	}
}

func TestValidateHostAllowsPublicKeyPathForOtherAuthTypes(t *testing.T) {
	host := Host{
		ID: "host", Name: "Server", Address: "192.0.2.10", Port: 22,
		Username: "root", AuthType: "password", Group: "默认分组", Color: "mint",
	}
	if err := validateHost(host); err != nil {
		t.Fatalf("a password host should be accepted: %v", err)
	}
}

func TestReorderHostsPersistsOrderAndRejectsInvalidOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "workspace.json")
	store, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b", "c"} {
		if err := store.saveHost(Host{
			ID: id, Name: id, Address: "192.0.2.1", Port: 22,
			Username: "root", AuthType: "password",
		}); err != nil {
			t.Fatal(err)
		}
	}
	orderedIDs := func() []string {
		ids := []string{}
		for _, host := range store.snapshot().Hosts {
			ids = append(ids, host.ID)
		}
		return ids
	}

	if err := store.reorderHosts([]string{"c", "a", "b"}); err != nil {
		t.Fatalf("reorder valid hosts: %v", err)
	}
	if got, want := orderedIDs(), []string{"c", "a", "b"}; !equalStrings(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	if err := store.reorderHosts([]string{"a", "a", "b"}); err == nil {
		t.Fatal("duplicate IDs must be rejected")
	}
	if got, want := orderedIDs(), []string{"c", "a", "b"}; !equalStrings(got, want) {
		t.Fatalf("invalid reorder changed order to %v, want %v", got, want)
	}

	reopened, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	persisted := []string{}
	for _, host := range reopened.snapshot().Hosts {
		persisted = append(persisted, host.ID)
	}
	if want := []string{"c", "a", "b"}; !equalStrings(persisted, want) {
		t.Fatalf("persisted order = %v, want %v", persisted, want)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
