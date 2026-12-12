package app

import (
	"context"
	"strings"
	"testing"
)

// nopWriteCloser stands in for a remote shell's stdin so write paths can run
// without a real SSH transport.
type nopWriteCloser struct{ written strings.Builder }

func (w *nopWriteCloser) Write(p []byte) (int, error) { return w.written.Write(p) }
func (w *nopWriteCloser) Close() error                { return nil }

// aiGuardTestApp saves one host, marks it AI-disabled, and opens a remote
// terminal for it so every MCP entry point has something it must refuse.
func aiGuardTestApp(t *testing.T) (*App, string, *nopWriteCloser) {
	t.Helper()
	a := testApp(t, "127.0.0.1:22")
	p := a.store.snapshot().Preferences
	p.MCPEnabled = true
	p.MCPAllowConnections = true
	p.MCPAllowTerminalInput = true
	p.MCPAllowFileAccess = true
	if err := a.SavePreferences(p); err != nil {
		t.Fatal(err)
	}
	if err := a.SetHostAIDisabled("test-host", true); err != nil {
		t.Fatal(err)
	}
	stdin := &nopWriteCloser{}
	session := &remoteSession{
		host:   Host{ID: "test-host", Name: "Test server", Address: "127.0.0.1", Port: 22, Username: "tester"},
		stdin:  stdin,
		output: &terminalOutputBuffer{},
	}
	a.mu.Lock()
	a.sessions["ai-session"] = session
	a.mu.Unlock()
	t.Cleanup(func() {
		a.mu.Lock()
		delete(a.sessions, "ai-session")
		a.mu.Unlock()
	})
	return a, "ai-session", stdin
}

func mcpErrorText(t *testing.T, result mcpToolResult) string {
	t.Helper()
	if !result.IsError || len(result.Content) == 0 {
		t.Fatalf("expected an MCP error, got %+v", result)
	}
	return result.Content[0].Text
}

func TestHostAIDisabledBlocksEveryTerminalTool(t *testing.T) {
	a, id, stdin := aiGuardTestApp(t)
	for _, call := range []struct {
		name string
		args map[string]any
	}{
		{"read_terminal", map[string]any{"session_id": id}},
		{"send_terminal_input", map[string]any{"session_id": id, "text": "id\n"}},
		{"run_command", map[string]any{"session_id": id, "command": "id"}},
		{"rename_session", map[string]any{"session_id": id, "name": "renamed"}},
		{"list_directory", map[string]any{"session_id": id}},
		{"read_file", map[string]any{"session_id": id, "path": "/etc/hostname"}},
		{"write_file", map[string]any{"session_id": id, "path": "/tmp/x", "content": "x"}},
		{"upload_file", map[string]any{"session_id": id, "local_path": "/tmp/a", "remote_path": "/tmp/a"}},
		{"download_file", map[string]any{"session_id": id, "remote_path": "/tmp/a", "local_path": "/tmp/a"}},
		{"get_metrics", map[string]any{"session_id": id}},
		{"kill_process", map[string]any{"session_id": id, "pid": 1}},
	} {
		t.Run(call.name, func(t *testing.T) {
			result := a.callMCPTool(call.name, mcpTestArguments(t, call.args))
			if text := mcpErrorText(t, result); !strings.Contains(text, "禁用 AI 访问") {
				t.Fatalf("unexpected refusal: %q", text)
			}
		})
	}
	if stdin.written.Len() != 0 {
		t.Fatalf("AI input reached the blocked terminal: %q", stdin.written.String())
	}
	if pending := a.ListMCPCommands(); len(pending) != 0 {
		t.Fatalf("blocked tools queued approvals: %+v", pending)
	}
}

func TestHostAIDisabledHidesSessionsAndHistory(t *testing.T) {
	a, id, _ := aiGuardTestApp(t)
	result := a.callMCPTool("list_sessions", nil)
	if result.IsError || strings.Contains(result.Content[0].Text, id) {
		t.Fatalf("blocked session was listed: %+v", result)
	}
	a.historyMu.Lock()
	a.history["ai-session"] = TerminalHistoryRecord{
		ID: "ai-session", Title: "Test server", Subtitle: "tester@127.0.0.1:22",
		HostID: "test-host", Output: "secret-token", UpdatedAt: 1,
	}
	a.history["local"] = TerminalHistoryRecord{ID: "local", Title: "本地 Shell", Output: "local-output", UpdatedAt: 2}
	a.historyMu.Unlock()
	defer func() {
		a.historyMu.Lock()
		delete(a.history, "ai-session")
		delete(a.history, "local")
		a.historyMu.Unlock()
	}()
	result = a.callMCPTool("search_terminal_history", mcpTestArguments(t, map[string]any{"query": "secret-token"}))
	if result.IsError || strings.Contains(result.Content[0].Text, "secret-token") {
		t.Fatalf("blocked history was searchable: %+v", result)
	}
	result = a.callMCPTool("search_terminal_history", mcpTestArguments(t, map[string]any{"query": "local-output"}))
	if result.IsError || !strings.Contains(result.Content[0].Text, "local-output") {
		t.Fatalf("unrelated history disappeared: %+v", result)
	}
}

func TestHostAIDisabledBlocksConnectionsAndBypasses(t *testing.T) {
	a, _, _ := aiGuardTestApp(t)
	result := a.callMCPTool("connect_host", mcpTestArguments(t, map[string]any{"host_id": "test-host"}))
	if text := mcpErrorText(t, result); !strings.Contains(text, "禁用 AI 访问") {
		t.Fatalf("connect_host was not refused: %q", text)
	}
	if _, err := a.connectMCPHost(context.Background(), mcpConnectHostArgs{HostID: "test-host"}); err == nil {
		t.Fatal("queued AI connection was not refused")
	}
	// A second record for the same server must not become a loophole.
	result = a.callMCPTool("create_host", mcpTestArguments(t, map[string]any{
		"address": "127.0.0.1", "username": "root",
	}))
	if text := mcpErrorText(t, result); !strings.Contains(text, "禁用 AI 访问") {
		t.Fatalf("duplicate host was not refused: %q", text)
	}
	if hosts := a.store.snapshot().Hosts; len(hosts) != 1 {
		t.Fatalf("blocked create_host saved a host: %+v", hosts)
	}
	// Connecting through a blocked bastion is refused too.
	jump := Host{ID: "jump", Name: "bastion", Address: "192.0.2.1", Port: 22, Username: "jump", AuthType: "password"}
	if err := a.SaveHost(jump); err != nil {
		t.Fatal(err)
	}
	behind := Host{ID: "behind", Name: "app", Address: "192.0.2.2", Port: 22, Username: "root", AuthType: "password", JumpHostID: "jump"}
	if err := a.SaveHost(behind); err != nil {
		t.Fatal(err)
	}
	if err := a.SetHostAIDisabled("jump", true); err != nil {
		t.Fatal(err)
	}
	result = a.callMCPTool("connect_host", mcpTestArguments(t, map[string]any{"host_id": "behind"}))
	if text := mcpErrorText(t, result); !strings.Contains(text, "禁用 AI 访问") {
		t.Fatalf("blocked bastion was connectable: %q", text)
	}
	// Manual UI input is never blocked.
	if err := a.WriteTerminal("ai-session", "human\n"); err != nil {
		t.Fatalf("manual terminal write was blocked: %v", err)
	}
	if err := a.SetSessionMCPUnrestricted("ai-session", true); err == nil {
		t.Fatal("blocked host could be fully released to AI")
	}
}

func TestHostAIDisabledRevokesConsentAndPendingCommands(t *testing.T) {
	a := testApp(t, "127.0.0.1:22")
	p := a.store.snapshot().Preferences
	p.MCPEnabled = true
	p.MCPAllowTerminalInput = true
	p.MCPAllowDirectCommands = true
	if err := a.SavePreferences(p); err != nil {
		t.Fatal(err)
	}
	stdin := &nopWriteCloser{}
	consented := &nopWriteCloser{}
	session := &remoteSession{
		host:   Host{ID: "test-host", Name: "Test server"},
		stdin:  stdin,
		output: &terminalOutputBuffer{},
	}
	released := &remoteSession{
		host:   Host{ID: "test-host", Name: "Test server"},
		stdin:  consented,
		output: &terminalOutputBuffer{},
	}
	a.mu.Lock()
	a.sessions["ai-session"] = session
	a.sessions["released-session"] = released
	a.setSessionMCPUnrestrictedLocked("released-session", true)
	a.mu.Unlock()
	t.Cleanup(func() {
		a.mu.Lock()
		delete(a.sessions, "ai-session")
		delete(a.sessions, "released-session")
		a.mu.Unlock()
	})
	requests := make(chan string, 1)
	a.emit = func(name string, args ...interface{}) {
		if name == "mcp:command-request" {
			requests <- args[0].(map[string]any)["command"].(string)
		}
	}
	done := make(chan mcpToolResult, 1)
	go func() {
		done <- a.callMCPTool("run_command", mcpTestArguments(t, map[string]any{"session_id": "ai-session", "command": "id"}))
	}()
	if command := <-requests; command != "id\n" {
		t.Fatalf("approval payload mismatch: %q", command)
	}
	if err := a.SetHostAIDisabled("test-host", true); err != nil {
		t.Fatal(err)
	}
	result := <-done
	if text := mcpErrorText(t, result); !strings.Contains(text, "AI 访问已禁用") {
		t.Fatalf("pending command was not cancelled: %q", text)
	}
	if pending := a.ListMCPCommands(); len(pending) != 0 {
		t.Fatalf("disabled host kept pending approvals: %+v", pending)
	}
	if a.sessionMCPUnrestricted("released-session") {
		t.Fatal("full consent survived the AI block")
	}
	if stdin.written.Len() != 0 {
		t.Fatalf("cancelled command reached the terminal: %q", stdin.written.String())
	}
	// Re-enabling restores AI access for the still-open terminal.
	if err := a.SetHostAIDisabled("test-host", false); err != nil {
		t.Fatal(err)
	}
	if result = a.callMCPTool("read_terminal", mcpTestArguments(t, map[string]any{"session_id": "ai-session"})); result.IsError {
		t.Fatalf("re-enabled host stayed blocked: %+v", result)
	}
}

func TestHostAIDisabledSurvivesStaleHostUpdates(t *testing.T) {
	a := testAppWithStore(t)
	host := Host{ID: "server", Name: "Server", Address: "192.0.2.10", Port: 22, Username: "root", AuthType: "password"}
	if err := a.SaveHost(host); err != nil {
		t.Fatal(err)
	}
	if err := a.SetHostAIDisabled("server", true); err != nil {
		t.Fatal(err)
	}
	// An editor holding the pre-switch copy must not clear the block.
	host.Favorite = true
	if err := a.SaveHost(host); err != nil {
		t.Fatal(err)
	}
	saved, err := a.store.host("server")
	if err != nil {
		t.Fatal(err)
	}
	if !saved.AIDisabled {
		t.Fatal("stale host update cleared the AI block")
	}
	reopened, err := openStore(a.store.path)
	if err != nil {
		t.Fatal(err)
	}
	if !reopened.state.Hosts[0].AIDisabled {
		t.Fatal("AI block was not persisted")
	}
	if err := a.SetHostAIDisabled("missing", true); err == nil {
		t.Fatal("unknown host accepted an AI block")
	}
}
