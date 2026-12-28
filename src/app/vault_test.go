package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"orbitssh/src/platform"
)

const testMasterPassword = "correct horse battery staple"

func vaultTestApp(t *testing.T) (*App, map[string]string, string) {
	t.Helper()
	vault := mockPasswordVault(t)
	address, fingerprint := testSSHServer(t)
	a := testApp(t, address)
	a.vaultPath = filepath.Join(t.TempDir(), "credential-vault.json")
	t.Cleanup(a.lockVault)
	return a, vault, fingerprint
}

func TestVaultSetupMigratesAndUnlocks(t *testing.T) {
	a, keyring, fingerprint := vaultTestApp(t)
	if err := a.SavePassword("test-host", "session-only-secret"); err != nil {
		t.Fatal(err)
	}
	if len(keyring) != 1 {
		t.Fatalf("test setup did not use the keyring: %+v", keyring)
	}
	result, err := a.SetupVault(testMasterPassword)
	if err != nil {
		t.Fatal(err)
	}
	if result.Migrated != 1 || result.Warning != "" {
		t.Fatalf("unexpected setup result: %+v", result)
	}
	if len(keyring) != 0 {
		t.Fatalf("migrated credentials remained in the keyring: %+v", keyring)
	}
	status := a.GetVaultStatus()
	if !status.Configured || !status.Unlocked {
		t.Fatalf("vault status after setup: %+v", status)
	}
	if status.AutoLockHours != int(defaultVaultIdle/time.Hour) {
		t.Fatalf("unexpected auto-lock window: %+v", status)
	}
	if remaining := time.Until(time.UnixMilli(status.LockedAfter)); remaining < defaultVaultIdle-time.Minute {
		t.Fatalf("auto-lock deadline is too early: %v", remaining)
	}
	if saved, err := a.HasSavedPassword("test-host"); err != nil || !saved {
		t.Fatalf("vault password unavailable while unlocked: %v %v", saved, err)
	}
	if err := a.LockVault(); err != nil {
		t.Fatal(err)
	}
	if status = a.GetVaultStatus(); !status.Configured || status.Unlocked {
		t.Fatalf("vault status after lock: %+v", status)
	}
	if _, err := a.HasSavedPassword("test-host"); err == nil || !strings.Contains(err.Error(), "VAULT_LOCKED") {
		t.Fatalf("locked vault did not block credential access: %v", err)
	}
	if err := a.UnlockVault("wrong password"); err == nil || !strings.Contains(err.Error(), "VAULT_BAD_PASSWORD") {
		t.Fatalf("wrong master password was accepted: %v", err)
	}
	if err := a.UnlockVault(testMasterPassword); err != nil {
		t.Fatal(err)
	}
	if status = a.GetVaultStatus(); status.AutoLockHours != int(defaultVaultIdle/time.Hour) ||
		time.Until(time.UnixMilli(status.LockedAfter)) < defaultVaultIdle-time.Minute {
		t.Fatalf("manual unlock is not using the 24 hour auto-lock: %+v", status)
	}
	if err := a.Connect("vault-manual", "test-host", Credentials{}, fingerprint, TerminalSize{}); err != nil {
		t.Fatalf("connection did not use the vault: %v", err)
	}
	if err := a.Disconnect("vault-manual"); err != nil {
		t.Fatal(err)
	}
}

func TestVaultPersistsAcrossRestartAndDetectsTamper(t *testing.T) {
	a, _, _ := vaultTestApp(t)
	if err := a.SavePassword("test-host", "session-only-secret"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetupVault(testMasterPassword); err != nil {
		t.Fatal(err)
	}
	if err := a.LockVault(); err != nil {
		t.Fatal(err)
	}

	reloaded := NewApp()
	reloaded.vaultPath = a.vaultPath
	reloaded.vaultConfigured = true
	if err := reloaded.UnlockVault(testMasterPassword); err != nil {
		t.Fatal(err)
	}
	value, err := reloaded.getLoginPassword("test-host")
	if err != nil || !strings.Contains(value, "session-only-secret") {
		t.Fatalf("vault value was not restored: %q %v", value, err)
	}
	reloaded.lockVault()

	file, err := readVaultFile(a.vaultPath)
	if err != nil {
		t.Fatal(err)
	}
	file.Ciphertext = "AAAA"
	data, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(a.vaultPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err = reloaded.UnlockVault(testMasterPassword); err == nil {
		t.Fatal("tampered vault was accepted")
	}
}

func TestVaultChangePassword(t *testing.T) {
	a, _, _ := vaultTestApp(t)
	if err := a.SavePassword("test-host", "session-only-secret"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetupVault(testMasterPassword); err != nil {
		t.Fatal(err)
	}
	if err := a.LockVault(); err != nil {
		t.Fatal(err)
	}
	nextPassword := "another long master password"
	if err := a.ChangeVaultPassword(testMasterPassword, nextPassword); err != nil {
		t.Fatal(err)
	}
	if err := a.LockVault(); err != nil {
		t.Fatal(err)
	}
	if err := a.UnlockVault(testMasterPassword); err == nil {
		t.Fatal("old master password still unlocked the vault")
	}
	if err := a.UnlockVault(nextPassword); err != nil {
		t.Fatal(err)
	}
	if saved, err := a.HasSavedPassword("test-host"); err != nil || !saved {
		t.Fatalf("credentials were lost after password change: %v %v", saved, err)
	}
}

func TestVaultAutoLocksAfterIdle(t *testing.T) {
	a, _, _ := vaultTestApp(t)
	a.vaultIdleTimeout = 30 * time.Millisecond
	if err := a.SavePassword("test-host", "session-only-secret"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetupVault(testMasterPassword); err != nil {
		t.Fatal(err)
	}
	if !a.GetVaultStatus().Unlocked {
		t.Fatal("vault was not unlocked after setup")
	}
	deadline := time.Now().Add(2 * time.Second)
	for a.GetVaultStatus().Unlocked {
		if time.Now().After(deadline) {
			t.Fatal("vault did not auto-lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := a.HasSavedPassword("test-host"); err == nil || !strings.Contains(err.Error(), "VAULT_LOCKED") {
		t.Fatalf("auto-locked vault did not block access: %v", err)
	}
}

func TestVaultCleanupRemovesLegacyKeyringEntries(t *testing.T) {
	a, keyring, _ := vaultTestApp(t)
	if _, err := a.SetupVault(testMasterPassword); err != nil {
		t.Fatal(err)
	}
	if err := platform.SetLoginPassword("test-host", "legacy-value"); err != nil {
		t.Fatal(err)
	}
	if err := platform.SetKeyPassphrase("test-host", "legacy-passphrase"); err != nil {
		t.Fatal(err)
	}
	result, err := a.CleanupLegacyCredentials()
	if err != nil {
		t.Fatal(err)
	}
	if result.Removed != 2 || result.Warning != "" || len(keyring) != 0 {
		t.Fatalf("legacy cleanup failed: %+v %+v", result, keyring)
	}
}

func TestVaultRejectsShortPasswordAndLockedWrites(t *testing.T) {
	a, _, _ := vaultTestApp(t)
	if _, err := a.SetupVault("short"); err == nil {
		t.Fatal("short master password was accepted")
	}
	if err := a.SavePassword("test-host", "session-only-secret"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetupVault(testMasterPassword); err != nil {
		t.Fatal(err)
	}
	if err := a.LockVault(); err != nil {
		t.Fatal(err)
	}
	if err := a.SavePassword("test-host", "replacement"); err == nil || !strings.Contains(err.Error(), "VAULT_LOCKED") {
		t.Fatalf("locked vault accepted a write: %v", err)
	}
	if err := a.ForgetPassword("test-host"); err == nil || !strings.Contains(err.Error(), "VAULT_LOCKED") {
		t.Fatalf("locked vault accepted a delete: %v", err)
	}
}
