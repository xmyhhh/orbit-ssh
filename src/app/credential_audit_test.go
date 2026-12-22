package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCredentialAuditRecordsManualAndAIUse(t *testing.T) {
	mockPasswordVault(t)
	address, fingerprint := testSSHServer(t)
	a := testApp(t, address)
	if err := a.SavePassword("test-host", "session-only-secret"); err != nil {
		t.Fatal(err)
	}
	if err := a.Connect("manual", "test-host", Credentials{}, fingerprint, TerminalSize{}); err != nil {
		t.Fatal(err)
	}
	audit := a.GetCredentialAudit()
	if len(audit.Entries) != 1 {
		t.Fatalf("manual saved-password use was not audited: %+v", audit)
	}
	if entry := audit.Entries[0]; entry.Kind != "password" || entry.Source != "manual" || entry.SessionID != "manual" || entry.HostID != "test-host" {
		t.Fatalf("unexpected manual audit entry: %+v", entry)
	}
	if err := a.Disconnect("manual"); err != nil {
		t.Fatal(err)
	}

	a.store.state.Preferences.MCPEnabled = true
	a.store.state.Preferences.MCPAllowConnections = true
	a.store.state.Preferences.MCPAllowSavedPasswords = true
	a.emit = func(name string, args ...interface{}) {
		if name != "mcp:connect" {
			return
		}
		event := args[0].(mcpConnectionEvent)
		go func() { _ = a.ConnectMCPHost(event.SessionID, TerminalSize{Cols: 80, Rows: 24}) }()
	}
	result := mcpTestHTTPCall(t, a, "connect_host", map[string]any{"host_id": "test-host", "accepted_fingerprint": fingerprint})
	if result.IsError {
		t.Fatal(result.Content)
	}
	audit = a.GetCredentialAudit()
	if len(audit.Entries) != 2 {
		t.Fatalf("AI saved-password use was not audited: %+v", audit)
	}
	if entry := audit.Entries[0]; entry.Kind != "password" || entry.Source != "ai" || !strings.HasPrefix(entry.SessionID, "mcp-") {
		t.Fatalf("unexpected AI audit entry: %+v", entry)
	}
	for _, session := range a.mcpSessions() {
		if err := a.Disconnect(session.ID); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCredentialAuditRecordsBlockedAIAttempt(t *testing.T) {
	mockPasswordVault(t)
	address, _ := testSSHServer(t)
	a := testApp(t, address)
	if err := a.SavePassword("test-host", "session-only-secret"); err != nil {
		t.Fatal(err)
	}
	a.store.state.Preferences.MCPEnabled = true
	a.store.state.Preferences.MCPAllowConnections = true
	result := mcpTestHTTPCall(t, a, "connect_host", map[string]any{"host_id": "test-host"})
	if !result.IsError || !strings.Contains(result.Content[0].Text, "SAVED_PASSWORD_BLOCKED") {
		t.Fatalf("AI saved-password attempt was not blocked: %+v", result)
	}
	audit := a.GetCredentialAudit()
	if len(audit.Entries) != 1 {
		t.Fatalf("blocked attempt was not audited: %+v", audit)
	}
	if entry := audit.Entries[0]; entry.Kind != "password_blocked" || entry.Source != "ai" {
		t.Fatalf("unexpected blocked audit entry: %+v", entry)
	}
}

func TestCredentialAuditPersistsAndClears(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credential-audit.json")
	a := NewApp()
	a.credentialAuditPath = path
	a.appendCredentialAudit(CredentialAuditEntry{Time: 1, HostID: "first", Kind: "password", Source: "manual"})
	a.appendCredentialAudit(CredentialAuditEntry{Time: 2, HostID: "second", Kind: "password_blocked", Source: "ai"})
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("audit file was not written: %v", err)
	}
	reloaded := NewApp()
	reloaded.credentialAuditPath = path
	if err := reloaded.loadCredentialAudit(); err != nil {
		t.Fatal(err)
	}
	audit := reloaded.GetCredentialAudit()
	if len(audit.Entries) != 2 || audit.Entries[0].HostID != "second" || audit.Entries[1].HostID != "first" {
		t.Fatalf("audit entries were not restored newest first: %+v", audit)
	}
	if err := reloaded.ClearCredentialAudit(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("audit file survived clear: %v", err)
	}
	if entries := reloaded.GetCredentialAudit().Entries; len(entries) != 0 {
		t.Fatalf("in-memory audit survived clear: %+v", entries)
	}
}

func TestCredentialAuditCapsEntries(t *testing.T) {
	a := NewApp()
	for index := 0; index < credentialAuditMaxEntries+5; index++ {
		a.appendCredentialAudit(CredentialAuditEntry{Time: int64(index), HostID: "host"})
	}
	entries := a.GetCredentialAudit().Entries
	if len(entries) != credentialAuditMaxEntries {
		t.Fatalf("audit cap mismatch: %d", len(entries))
	}
	if entries[0].Time != int64(credentialAuditMaxEntries+4) {
		t.Fatalf("newest entry was not kept: %+v", entries[0])
	}
}
