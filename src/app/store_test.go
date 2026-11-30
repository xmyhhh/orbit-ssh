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
