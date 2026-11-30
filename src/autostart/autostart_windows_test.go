//go:build windows && !android && !androidtest

package autostart

import (
	"fmt"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

func TestWindowsLaunchAtLoginRegistryEntry(t *testing.T) {
	previousKey, previousValue, previousExecutable := runKeyPath, runValueName, executablePath
	keyPath := fmt.Sprintf(`Software\OrbitSSH-AutostartTest-%d-%d`, os.Getpid(), time.Now().UnixNano())
	runKeyPath = keyPath
	runValueName = "OrbitSSH-test"
	executablePath = func() (string, error) {
		return `C:\Program Files\Orbit SSH\OrbitSSH.exe`, nil
	}
	defer func() {
		_ = registry.DeleteKey(registry.CURRENT_USER, keyPath)
		runKeyPath, runValueName, executablePath = previousKey, previousValue, previousExecutable
	}()

	if !Supported() {
		t.Fatal("Windows should support launch at login")
	}
	if enabled, err := Enabled(); err != nil || enabled {
		t.Fatalf("empty test key: enabled=%v err=%v", enabled, err)
	}
	if err := Set(true); err != nil {
		t.Fatalf("Set(true): %v", err)
	}
	enabled, err := Enabled()
	if err != nil || !enabled {
		t.Fatalf("after Set(true): enabled=%v err=%v", enabled, err)
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, keyPath, registry.QUERY_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	command, _, err := key.GetStringValue(runValueName)
	_ = key.Close()
	if err != nil {
		t.Fatal(err)
	}
	if command != `"C:\Program Files\Orbit SSH\OrbitSSH.exe"` {
		t.Fatalf("unexpected command: %q", command)
	}
	if err := Set(false); err != nil {
		t.Fatalf("Set(false): %v", err)
	}
	if enabled, err := Enabled(); err != nil || enabled {
		t.Fatalf("after Set(false): enabled=%v err=%v", enabled, err)
	}
	if err := Set(false); err != nil {
		t.Fatalf("repeated Set(false) should be idempotent: %v", err)
	}
}
