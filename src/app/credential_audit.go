package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// credentialAuditMaxEntries bounds both the in-memory list and the on-disk
// file. Authentication events are rare, so a small ring is enough to spot an
// AI or script reusing saved credentials.
const credentialAuditMaxEntries = 200

type CredentialAuditEntry struct {
	Time      int64  `json:"time"`
	HostID    string `json:"hostId"`
	HostName  string `json:"hostName"`
	Username  string `json:"username"`
	Address   string `json:"address"`
	Kind      string `json:"kind"`
	Source    string `json:"source"`
	SessionID string `json:"sessionId,omitempty"`
}

type CredentialAudit struct {
	Entries []CredentialAuditEntry `json:"entries"`
	Error   string                 `json:"error"`
}

// credentialAuditTracker deduplicates entries for one connection attempt.
// Forwarding dials can build the SSH config again for the same session, and
// each saved credential should be reported once per attempt.
type credentialAuditTracker struct {
	mu   sync.Mutex
	seen map[string]bool
}

func newCredentialAuditTracker() *credentialAuditTracker {
	return &credentialAuditTracker{seen: map[string]bool{}}
}

func (t *credentialAuditTracker) claim(key string) bool {
	if t == nil {
		return true
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.seen[key] {
		return false
	}
	t.seen[key] = true
	return true
}

func (a *App) recordCredentialAudit(credentials Credentials, host Host, kind string) {
	if !credentials.audit.claim(host.ID + ":" + kind) {
		return
	}
	source := "manual"
	if credentials.ViaMCP {
		source = "ai"
	}
	a.appendCredentialAudit(CredentialAuditEntry{
		Time: time.Now().UnixMilli(), HostID: host.ID, HostName: host.Name,
		Username: host.Username, Address: hostAddress(host), Kind: kind,
		Source: source, SessionID: credentials.SessionID,
	})
}

func (a *App) appendCredentialAudit(entry CredentialAuditEntry) {
	a.credentialAuditMu.Lock()
	defer a.credentialAuditMu.Unlock()
	a.credentialAudit = append(a.credentialAudit, entry)
	if len(a.credentialAudit) > credentialAuditMaxEntries {
		a.credentialAudit = a.credentialAudit[len(a.credentialAudit)-credentialAuditMaxEntries:]
	}
	if a.credentialAuditPath == "" {
		return
	}
	if err := writeCredentialAudit(a.credentialAuditPath, a.credentialAudit); err != nil {
		a.credentialAuditError = err.Error()
	} else {
		a.credentialAuditError = ""
	}
}

func (a *App) loadCredentialAudit() error {
	path := a.credentialAuditPath
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var entries []CredentialAuditEntry
	if err = json.Unmarshal(data, &entries); err != nil {
		return fmt.Errorf("凭据使用记录无法读取：%w", err)
	}
	if len(entries) > credentialAuditMaxEntries {
		entries = entries[len(entries)-credentialAuditMaxEntries:]
	}
	a.credentialAuditMu.Lock()
	a.credentialAudit = entries
	a.credentialAuditMu.Unlock()
	return nil
}

// GetCredentialAudit returns the newest entry first for the settings list.
func (a *App) GetCredentialAudit() CredentialAudit {
	a.credentialAuditMu.Lock()
	defer a.credentialAuditMu.Unlock()
	entries := make([]CredentialAuditEntry, len(a.credentialAudit))
	for index, entry := range a.credentialAudit {
		entries[len(entries)-1-index] = entry
	}
	return CredentialAudit{Entries: entries, Error: a.credentialAuditError}
}

func (a *App) ClearCredentialAudit() error {
	a.credentialAuditMu.Lock()
	defer a.credentialAuditMu.Unlock()
	a.credentialAudit = nil
	a.credentialAuditError = ""
	if a.credentialAuditPath == "" {
		return nil
	}
	if err := os.Remove(a.credentialAuditPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("清除凭据使用记录失败：%w", err)
	}
	return nil
}

func writeCredentialAudit(path string, entries []CredentialAuditEntry) error {
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	directory := filepath.Dir(path)
	if err = os.MkdirAll(directory, 0700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(directory, ".credential-audit-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if err = temp.Chmod(0600); err == nil {
		_, err = temp.Write(data)
	}
	if err == nil {
		err = temp.Sync()
	}
	closeErr := temp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(temp.Name(), path)
}
