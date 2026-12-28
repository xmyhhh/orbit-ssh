package app

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

// tools/call used to return the same JSON twice: once as a text content block
// and once as structuredContent. The text block is the portable form, so it is
// now the only payload and must not grow a structured copy again.
func TestMCPToolResultKeepsOnlyContent(t *testing.T) {
	a := testApp(t, "127.0.0.1:22")
	result := a.callMCPTool("list_hosts", nil)
	if result.IsError || len(result.Content) != 1 || result.Content[0].Type != "text" {
		t.Fatalf("unexpected tool result: %+v", result)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]json.RawMessage
	if err = json.Unmarshal(encoded, &payload); err != nil {
		t.Fatal(err)
	}
	if _, ok := payload["content"]; !ok {
		t.Fatalf("content block missing: %s", encoded)
	}
	if _, ok := payload["structuredContent"]; ok {
		t.Fatalf("duplicated structuredContent returned: %s", encoded)
	}
	var value struct {
		Hosts []mcpHostSummary `json:"hosts"`
	}
	if err = json.Unmarshal([]byte(result.Content[0].Text), &value); err != nil || len(value.Hosts) == 0 {
		t.Fatalf("content is not the JSON payload: %s (%v)", result.Content[0].Text, err)
	}
	if value.Hosts[0].KeyPath == "" && value.Hosts[0].ID == "" {
		t.Fatalf("host summary is missing identifying fields: %+v", value.Hosts[0])
	}
}

func TestMCPReadTerminalSchemaMatchesReaderWindow(t *testing.T) {
	var readTerminal map[string]any
	for _, tool := range mcpToolDefinitions() {
		if tool["name"] == "read_terminal" {
			readTerminal = tool
			break
		}
	}
	if readTerminal == nil {
		t.Fatal("read_terminal is not registered")
	}
	defaultText := strconv.Itoa(mcpTerminalDefaultChars)
	maxText := strconv.Itoa(mcpTerminalMaxChars)
	description, _ := readTerminal["description"].(string)
	if !strings.Contains(description, defaultText) || !strings.Contains(description, maxText) {
		t.Fatalf("read_terminal description does not document the reader window: %q", description)
	}
	properties := readTerminal["inputSchema"].(map[string]any)["properties"].(map[string]any)
	maxChars := properties["max_chars"].(map[string]any)
	if maxChars["maximum"] != mcpTerminalMaxChars || maxChars["default"] != mcpTerminalDefaultChars {
		t.Fatalf("max_chars schema does not match the reader window: %+v", maxChars)
	}
	maxDescription, _ := maxChars["description"].(string)
	if !strings.Contains(maxDescription, defaultText) || !strings.Contains(maxDescription, maxText) {
		t.Fatalf("max_chars description does not document the reader window: %q", maxDescription)
	}
	if _, ok := properties["if_digest"]; !ok {
		t.Fatal("read_terminal has no if_digest parameter")
	}
}

func TestMCPRunCommandWaitSchema(t *testing.T) {
	var runCommand map[string]any
	for _, tool := range mcpToolDefinitions() {
		if tool["name"] == "run_command" {
			runCommand = tool
			break
		}
	}
	if runCommand == nil {
		t.Fatal("run_command is not registered")
	}
	properties := runCommand["inputSchema"].(map[string]any)["properties"].(map[string]any)
	waitMS := properties["wait_ms"].(map[string]any)
	if waitMS["maximum"] != mcpCommandWaitMaxMS || waitMS["minimum"] != 0 || waitMS["default"] != mcpCommandDefaultWaitMS {
		t.Fatalf("wait_ms schema does not match the wait budget: %+v", waitMS)
	}
	maxChars := properties["max_chars"].(map[string]any)
	if maxChars["maximum"] != mcpTerminalMaxChars || maxChars["default"] != mcpTerminalDefaultChars {
		t.Fatalf("max_chars schema does not match the reader window: %+v", maxChars)
	}
	description, _ := runCommand["description"].(string)
	if !strings.Contains(description, "wait_ms") {
		t.Fatalf("run_command description does not document wait_ms: %q", description)
	}
}

func TestMCPToolDefinitionsFollowPreferences(t *testing.T) {
	preferences := Preferences{
		MCPAllowConnections:   true,
		MCPAllowTerminalInput: true,
		MCPAllowFileAccess:    true,
		MCPAllowFileTransfer:  true,
	}
	tools := mcpToolDefinitionsForPreferences(preferences)
	if len(tools) != len(mcpToolDefinitions()) {
		t.Fatalf("all enabled tools were not exposed: got %d", len(tools))
	}

	preferences.MCPAllowTerminalInput = false
	preferences.MCPAllowFileTransfer = false
	tools = mcpToolDefinitionsForPreferences(preferences)
	for _, tool := range tools {
		name := tool["name"].(string)
		switch name {
		case "send_terminal_input", "run_command", "kill_process", "write_file", "upload_file", "download_file":
			t.Fatalf("restricted tool %q was exposed", name)
		}
	}
	for _, name := range []string{"list_hosts", "list_sessions", "read_terminal", "search_terminal_history", "list_directory", "read_file", "get_metrics"} {
		if !containsMCPTool(tools, name) {
			t.Fatalf("read-only tool %q was hidden", name)
		}
	}

	preferences.MCPAllowFileAccess = false
	tools = mcpToolDefinitionsForPreferences(preferences)
	for _, name := range []string{"list_directory", "read_file"} {
		if containsMCPTool(tools, name) {
			t.Fatalf("file tool %q was exposed without file access", name)
		}
	}
}

func containsMCPTool(tools []map[string]any, name string) bool {
	for _, tool := range tools {
		if tool["name"] == name {
			return true
		}
	}
	return false
}

func TestMCPReadTerminalStaysWithinReaderWindow(t *testing.T) {
	a := testApp(t, "127.0.0.1:22")
	buffer := &terminalOutputBuffer{}
	buffer.append([]byte(strings.Repeat("x", mcpTerminalMaxChars+1000)))
	a.localSessions = map[string]*localSession{"local": {name: "PowerShell", output: buffer}}
	defer delete(a.localSessions, "local")

	read := func(arguments map[string]json.RawMessage) (int, bool) {
		t.Helper()
		arguments["session_id"] = json.RawMessage(`"local"`)
		result := a.callMCPTool("read_terminal", arguments)
		if result.IsError {
			t.Fatalf("read_terminal failed: %+v", result)
		}
		var value struct {
			Output    string `json:"output"`
			Truncated bool   `json:"truncated"`
		}
		if err := json.Unmarshal([]byte(result.Content[0].Text), &value); err != nil {
			t.Fatalf("invalid read_terminal payload: %v", err)
		}
		return len([]rune(value.Output)), value.Truncated
	}

	if length, truncated := read(map[string]json.RawMessage{}); length != mcpTerminalDefaultChars || !truncated {
		t.Fatalf("default read returned %d chars (truncated=%v), want %d", length, truncated, mcpTerminalDefaultChars)
	}
	if length, truncated := read(map[string]json.RawMessage{"max_chars": json.RawMessage(`100000`)}); length != mcpTerminalMaxChars || !truncated {
		t.Fatalf("oversized read returned %d chars (truncated=%v), want %d", length, truncated, mcpTerminalMaxChars)
	}
	if length, truncated := read(map[string]json.RawMessage{"max_chars": json.RawMessage(`5000`)}); length != 5000 || !truncated {
		t.Fatalf("in-window read returned %d chars (truncated=%v), want 5000", length, truncated)
	}
}

// Keep the numeric schema fields real JSON numbers rather than strings so MCP
// clients can validate them.
func TestMCPIntegerSchemaDefaultsAreNumbers(t *testing.T) {
	for _, tool := range mcpToolDefinitions() {
		properties, _ := tool["inputSchema"].(map[string]any)["properties"].(map[string]any)
		for name, raw := range properties {
			property, ok := raw.(map[string]any)
			if !ok || property["type"] != "integer" {
				continue
			}
			if value, ok := property["maximum"]; ok {
				if _, ok := value.(int); !ok {
					t.Fatalf("%s.%s maximum is not a number: %T", tool["name"], name, value)
				}
			}
			if value, ok := property["default"]; ok {
				if _, ok := value.(int); !ok {
					t.Fatalf("%s.%s default is not a number: %T", tool["name"], name, value)
				}
			}
		}
	}
}
