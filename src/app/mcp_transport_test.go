package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestMCPTerminalReadDefaultsAndClamps(t *testing.T) {
	a := testApp(t, "127.0.0.1:22")
	buffer := &terminalOutputBuffer{}
	buffer.append([]byte(strings.Repeat("a", mcpTerminalMaxChars+1000)))
	a.localSessions = map[string]*localSession{"long": {name: "PowerShell", output: buffer}}
	defer delete(a.localSessions, "long")

	check := func(maxChars, want int) {
		t.Helper()
		output, truncated, err := a.readMCPTerminal("long", maxChars)
		if err != nil {
			t.Fatal(err)
		}
		if runes := len([]rune(output)); runes != want {
			t.Fatalf("max_chars=%d returned %d chars, want %d", maxChars, runes, want)
		}
		if !truncated {
			t.Fatalf("max_chars=%d did not report truncation", maxChars)
		}
	}
	// Omitted max_chars uses the small default, and an oversized explicit
	// value is clamped to the hard cap. Smaller explicit values still work.
	check(0, mcpTerminalDefaultChars)
	check(mcpTerminalMaxChars*2, mcpTerminalMaxChars)
	check(1000, 1000)
}

func TestMCPTerminalSnapshotFirstReadAndDigest(t *testing.T) {
	a := testApp(t, "127.0.0.1:22")
	buffer := &terminalOutputBuffer{}
	buffer.append([]byte("\x1b[32mhello\x1b[0m world"))
	a.localSessions = map[string]*localSession{"local": {name: "PowerShell", output: buffer}}
	defer delete(a.localSessions, "local")

	output, truncated, digest, changed, err := a.readMCPTerminalSnapshot("local", 100, "")
	if err != nil {
		t.Fatal(err)
	}
	if !changed || truncated || output != "hello world" {
		t.Fatalf("first read: %q, truncated=%v, changed=%v", output, truncated, changed)
	}
	if digest == "" {
		t.Fatal("first read returned an empty digest")
	}

	// The same digest means the caller already has this output, so it is not
	// sent again but truncation is still reported correctly.
	output, truncated, sameDigest, changed, err := a.readMCPTerminalSnapshot("local", 4, digest)
	if err != nil {
		t.Fatal(err)
	}
	if changed || output != "" || !truncated || sameDigest != digest {
		t.Fatalf("same digest read: %q, truncated=%v, digest=%q, changed=%v", output, truncated, sameDigest, changed)
	}

	buffer.append([]byte("\nnext line"))
	output, truncated, nextDigest, changed, err := a.readMCPTerminalSnapshot("local", 100, digest)
	if err != nil {
		t.Fatal(err)
	}
	if !changed || truncated || output != "hello world\nnext line" {
		t.Fatalf("changed read: %q, truncated=%v, changed=%v", output, truncated, changed)
	}
	if nextDigest == digest {
		t.Fatal("digest did not change after terminal output changed")
	}
}

func TestMCPTerminalSnapshotDigestCoversFullOutput(t *testing.T) {
	a := testApp(t, "127.0.0.1:22")
	buffer := &terminalOutputBuffer{}
	buffer.append([]byte(strings.Repeat("a", mcpTerminalMaxChars+1000)))
	a.localSessions = map[string]*localSession{"long": {name: "PowerShell", output: buffer}}
	defer delete(a.localSessions, "long")

	output, truncated, digest, changed, err := a.readMCPTerminalSnapshot("long", 1000, "")
	if err != nil {
		t.Fatal(err)
	}
	if !changed || !truncated || len([]rune(output)) != 1000 {
		t.Fatalf("truncated read: %d chars, truncated=%v, changed=%v", len([]rune(output)), truncated, changed)
	}

	// The digest is derived from the full output, so asking for a different
	// window with the same digest must not send output again and must keep
	// reporting truncation for the requested window.
	output, truncated, sameDigest, changed, err := a.readMCPTerminalSnapshot("long", mcpTerminalMaxChars, digest)
	if err != nil {
		t.Fatal(err)
	}
	if changed || output != "" || !truncated || sameDigest != digest {
		t.Fatalf("full-window same digest read: %q, truncated=%v, digest=%q, changed=%v", output, truncated, sameDigest, changed)
	}

	// The legacy reader keeps returning the same tail and truncation flag.
	legacyOutput, legacyTruncated, err := a.readMCPTerminal("long", 1000)
	if err != nil {
		t.Fatal(err)
	}
	if !legacyTruncated || legacyOutput != strings.Repeat("a", 1000) {
		t.Fatalf("legacy read: %d chars, truncated=%v", len([]rune(legacyOutput)), legacyTruncated)
	}
	if _, _, _, _, err = a.readMCPTerminalSnapshot("missing", 100, ""); err == nil {
		t.Fatal("reading a missing session succeeded")
	}
}

func TestMCPTerminalHistoryLimitsAndSnippet(t *testing.T) {
	a := testApp(t, "127.0.0.1:22")
	for i := 0; i < mcpHistoryMaxLimit+5; i++ {
		a.history[fmt.Sprintf("record-%d", i)] = TerminalHistoryRecord{
			ID:        fmt.Sprintf("record-%d", i),
			Title:     fmt.Sprintf("record %d", i),
			UpdatedAt: int64(i),
			Output:    strings.Repeat("filler ", 100) + "needle" + strings.Repeat(" tail", 100),
		}
	}

	matches, err := a.searchMCPTerminalHistory("", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != mcpHistoryDefaultLimit {
		t.Fatalf("default limit returned %d records, want %d", len(matches), mcpHistoryDefaultLimit)
	}
	if matches[0].ID != fmt.Sprintf("record-%d", mcpHistoryMaxLimit+4) {
		t.Fatalf("newest record was not first: %s", matches[0].ID)
	}
	for _, match := range matches {
		if runes := len([]rune(match.Snippet)); runes > mcpHistorySnippetRunes {
			t.Fatalf("snippet has %d chars, want at most %d", runes, mcpHistorySnippetRunes)
		}
	}

	matches, err = a.searchMCPTerminalHistory("", "", mcpHistoryMaxLimit*2)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != mcpHistoryMaxLimit {
		t.Fatalf("limit above the maximum returned %d records, want %d", len(matches), mcpHistoryMaxLimit)
	}

	matches, err = a.searchMCPTerminalHistory("needle", "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 || !strings.Contains(matches[0].Snippet, "needle") {
		t.Fatalf("query snippet lost the match: %+v", matches)
	}
	if runes := len([]rune(matches[0].Snippet)); runes > mcpHistorySnippetRunes {
		t.Fatalf("query snippet has %d chars, want at most %d", runes, mcpHistorySnippetRunes)
	}
}

func TestMCPHTTPTransport(t *testing.T) {
	handler := NewApp().mcpHandler("test-token")
	for _, tc := range []struct {
		name, method, body, auth, origin, contentType, accept string
		status, rpcCode                                       int
	}{
		{name: "ping", status: http.StatusOK},
		{name: "missing token", auth: "none", status: http.StatusUnauthorized},
		{name: "wrong token", auth: "Bearer wrong", status: http.StatusUnauthorized},
		{name: "foreign origin", origin: "https://example.com", status: http.StatusForbidden},
		{name: "local origin", origin: "http://localhost:5180", status: http.StatusOK},
		{name: "wrong content type", contentType: "text/plain", status: http.StatusUnsupportedMediaType},
		{name: "wrong response type", accept: "text/html", status: http.StatusNotAcceptable},
		{name: "get", method: http.MethodGet, status: http.StatusMethodNotAllowed},
		{name: "preflight", method: http.MethodOptions, origin: "http://127.0.0.1:5180", auth: "none", status: http.StatusNoContent},
		{name: "too large", body: strings.Repeat("x", mcpRequestLimit+1), status: http.StatusRequestEntityTooLarge},
		{name: "malformed JSON", body: "{", status: http.StatusOK, rpcCode: -32700},
		{name: "invalid request", body: `{"jsonrpc":"2.0","id":null,"method":"ping"}`, status: http.StatusOK, rpcCode: -32600},
		{name: "unknown method", body: `{"jsonrpc":"2.0","id":1,"method":"unknown"}`, status: http.StatusOK, rpcCode: -32601},
		{name: "unknown tool", body: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"unknown"}}`, status: http.StatusOK, rpcCode: -32602},
		{name: "notification", body: `{"jsonrpc":"2.0","method":"notifications/initialized"}`, status: http.StatusAccepted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			method, body := tc.method, tc.body
			if method == "" {
				method = http.MethodPost
			}
			if body == "" {
				body = `{"jsonrpc":"2.0","id":1,"method":"ping"}`
			}
			req := httptest.NewRequest(method, "/mcp", strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer test-token")
			req.Header.Set("Content-Type", "application/json")
			if tc.auth == "none" {
				req.Header.Del("Authorization")
			} else if tc.auth != "" {
				req.Header.Set("Authorization", tc.auth)
			}
			if tc.contentType != "" {
				req.Header.Set("Content-Type", tc.contentType)
			}
			req.Header.Set("Origin", tc.origin)
			req.Header.Set("Accept", tc.accept)
			reply := httptest.NewRecorder()
			handler.ServeHTTP(reply, req)
			if reply.Code != tc.status {
				t.Fatalf("HTTP %d: %s", reply.Code, reply.Body.String())
			}
			if tc.status == http.StatusOK {
				var result struct {
					ID    json.RawMessage     `json:"id"`
					Error *struct{ Code int } `json:"error"`
				}
				if err := json.Unmarshal(reply.Body.Bytes(), &result); err != nil {
					t.Fatal(err)
				}
				if tc.rpcCode != 0 {
					if result.Error == nil || result.Error.Code != tc.rpcCode {
						t.Fatalf("wrong RPC error: %s", reply.Body.String())
					}
				} else if result.Error != nil || string(result.ID) != "1" {
					t.Fatalf("unexpected RPC reply: %s", reply.Body.String())
				}
			}
		})
	}
}

func callMCPTransport(t *testing.T, a *App, method, params string) any {
	t.Helper()
	result, rpcErr := a.handleMCPRequest(context.Background(), mcpRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage(`1`),
		Method:  method,
		Params:  json.RawMessage(params),
	})
	if rpcErr != nil {
		t.Fatalf("%s failed: %d %s", method, rpcErr.code, rpcErr.message)
	}
	return result
}

func mcpResultTools(t *testing.T, result any) []map[string]any {
	t.Helper()
	payload, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("unexpected %T result: %+v", result, result)
	}
	tools, ok := payload["tools"].([]map[string]any)
	if !ok {
		t.Fatalf("tools/list result has no tools: %+v", payload)
	}
	return tools
}

func TestMCPInitializeAdvertisesToolListChanges(t *testing.T) {
	a := testAppWithStore(t)
	encoded, err := json.Marshal(callMCPTransport(t, a, "initialize",
		`{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}`))
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Capabilities struct {
			Tools struct {
				ListChanged bool `json:"listChanged"`
			} `json:"tools"`
		} `json:"capabilities"`
	}
	if err = json.Unmarshal(encoded, &result); err != nil {
		t.Fatal(err)
	}
	if !result.Capabilities.Tools.ListChanged {
		t.Fatalf("initialize does not advertise tools.listChanged: %s", encoded)
	}
}

func TestMCPToolsListUsesPreferenceFilter(t *testing.T) {
	a := testAppWithStore(t)
	preferences := a.store.snapshot().Preferences
	preferences.MCPEnabled = true
	preferences.MCPAllowConnections = true
	preferences.MCPAllowTerminalInput = true
	preferences.MCPAllowDirectCommands = true
	preferences.MCPAllowFileAccess = true
	preferences.MCPAllowFileTransfer = true
	preferences.MCPFileTransferDir = t.TempDir()
	if err := a.SavePreferences(preferences); err != nil {
		t.Fatal(err)
	}

	result := callMCPTransport(t, a, "tools/list", `{}`)
	got := mcpResultTools(t, result)
	want := mcpToolDefinitionsForPreferences(a.store.snapshot().Preferences)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tools/list did not use the current preference filter:\n got: %+v\nwant: %+v", got, want)
	}
}

func TestMCPToolsListWithoutReadyStoreUsesZeroPreferences(t *testing.T) {
	a := NewApp()
	got := mcpResultTools(t, callMCPTransport(t, a, "tools/list", `{}`))
	want := mcpToolDefinitionsForPreferences(Preferences{})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tools/list without a ready store did not fall back to zero preferences:\n got: %+v\nwant: %+v", got, want)
	}
}

func TestMCPTerminalReadAndHistory(t *testing.T) {
	a := testApp(t, "127.0.0.1:22")
	buffer := &terminalOutputBuffer{}
	buffer.append([]byte("\x1b[32mhello\x1b[0m\r\n\x1b]0;title\a你好🙂x"))
	a.localSessions = map[string]*localSession{"local": {name: "PowerShell", output: buffer}}
	defer delete(a.localSessions, "local")
	output, truncated, err := a.readMCPTerminal("local", 4)
	if err != nil || !truncated || output != "你好🙂x" {
		t.Fatalf("terminal read: %q, truncated=%v, err=%v", output, truncated, err)
	}
	if _, _, err = a.readMCPTerminal("missing", 4); err == nil {
		t.Fatal("reading a missing session succeeded")
	}
	a.history["old"] = TerminalHistoryRecord{ID: "old", Title: "build", UpdatedAt: 1, Output: "old result"}
	a.history["local"] = TerminalHistoryRecord{ID: "local", Title: "本地 Shell", UpdatedAt: 2, Pinned: true, Output: "\x1b[31m错误：连接失败\x1b[0m"}
	matches, err := a.searchMCPTerminalHistory("错误", "", 10)
	if err != nil || len(matches) != 1 || matches[0].ID != "local" || !matches[0].Pinned || strings.Contains(matches[0].Snippet, "\x1b") {
		t.Fatalf("history search: %+v, err=%v", matches, err)
	}
	result := a.callMCPTool("send_terminal_input", map[string]json.RawMessage{"session_id": json.RawMessage(`"local"`), "text": json.RawMessage(`"echo test\n"`)})
	if !result.IsError || !strings.Contains(result.Content[0].Text, "允许 AI 输入终端") {
		t.Fatalf("terminal input bypassed its preference: %+v", result)
	}
}
