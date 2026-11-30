package app

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

func TestMCPFileToolsRequirePermission(t *testing.T) {
	a := testAppWithStore(t)
	args := map[string]json.RawMessage{
		"session_id": json.RawMessage(`"missing"`),
		"path":       json.RawMessage(`"/tmp/file"`),
	}
	result := a.callMCPTool("list_directory", args)
	if !result.IsError || !strings.Contains(result.Content[0].Text, "允许 AI 访问文件") {
		t.Fatalf("file access was not gated: %+v", result)
	}
	preferences := a.store.snapshot().Preferences
	preferences.MCPAllowFileAccess = true
	if err := a.SavePreferences(preferences); err != nil {
		t.Fatal(err)
	}
	result = a.callMCPTool("list_directory", args)
	if !result.IsError || strings.Contains(result.Content[0].Text, "允许 AI 访问文件") {
		t.Fatalf("file access stayed gated after enabling: %+v", result)
	}
}

func TestMCPWriteFileAlsoRequiresTerminalInput(t *testing.T) {
	a := testAppWithStore(t)
	preferences := a.store.snapshot().Preferences
	preferences.MCPAllowFileAccess = true
	if err := a.SavePreferences(preferences); err != nil {
		t.Fatal(err)
	}
	_, err := a.mcpWriteFile("missing", "/tmp/file", "content")
	if err == nil || !strings.Contains(err.Error(), "允许 AI 输入终端") {
		t.Fatalf("write_file did not require terminal input: %v", err)
	}
}

func mcpFilesTestApp(t *testing.T) (*App, string, string) {
	t.Helper()
	address, fingerprint := testSSHServer(t)
	a := testApp(t, address)
	if err := a.Connect("files", "test-host", Credentials{Password: "session-only-secret"}, fingerprint, TerminalSize{}); err != nil {
		t.Fatal(err)
	}
	local := t.TempDir()
	listing, err := a.ListDirectory("files", filepath.ToSlash(local))
	if err != nil {
		t.Fatal(err)
	}
	return a, local, listing.Path
}

func TestMCPDirectoryEntryLimit(t *testing.T) {
	for _, tc := range []struct{ limit, want int }{
		{0, mcpDirectoryDefaultEntries},
		{-5, mcpDirectoryDefaultEntries},
		{3, 3},
		{mcpDirectoryMaxEntries, mcpDirectoryMaxEntries},
		{mcpDirectoryMaxEntries * 10, mcpDirectoryMaxEntries},
	} {
		if got := mcpDirectoryEntryLimit(tc.limit); got != tc.want {
			t.Fatalf("mcpDirectoryEntryLimit(%d) = %d, want %d", tc.limit, got, tc.want)
		}
	}
}

func TestMCPListDirectoryReportsTruncation(t *testing.T) {
	a, root, remote := mcpFilesTestApp(t)
	for i := 0; i < 5; i++ {
		name := fmt.Sprintf("file-%d.txt", i)
		if err := os.WriteFile(filepath.Join(root, name), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	result, err := a.mcpListDirectoryLimit("files", remote, 3)
	if err != nil {
		t.Fatal(err)
	}
	entries, ok := result["entries"].([]map[string]any)
	if !ok || len(entries) != 3 {
		t.Fatalf("limited listing returned %d entries: %#v", len(entries), result)
	}
	if truncated, _ := result["truncated"].(bool); !truncated {
		t.Fatalf("limited listing did not report truncation: %#v", result)
	}

	// The default budget is larger than this directory, so every entry is
	// returned and no truncation is reported.
	result, err = a.mcpListDirectoryLimit("files", remote, 0)
	if err != nil {
		t.Fatal(err)
	}
	entries, ok = result["entries"].([]map[string]any)
	if !ok || len(entries) != 5 {
		t.Fatalf("default listing returned %d entries: %#v", len(entries), result)
	}
	if truncated, _ := result["truncated"].(bool); truncated {
		t.Fatalf("complete listing reported truncation: %#v", result)
	}
}

// mcpPageNames extracts the entry names from a list_directory result so
// pagination assertions stay readable.
func mcpPageNames(t *testing.T, result map[string]any) []string {
	t.Helper()
	entries, ok := result["entries"].([]map[string]any)
	if !ok {
		t.Fatalf("entries has unexpected type: %#v", result["entries"])
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		name, _ := entry["name"].(string)
		names = append(names, name)
	}
	return names
}

func mcpPageNextOffset(t *testing.T, result map[string]any) (int, bool) {
	t.Helper()
	raw, present := result["next_offset"]
	if !present || raw == nil {
		return 0, false
	}
	next, ok := raw.(int)
	if !ok {
		t.Fatalf("next_offset has unexpected type: %#v", raw)
	}
	return next, true
}

func mcpPageInt(t *testing.T, result map[string]any, key string) int {
	t.Helper()
	value, ok := result[key].(int)
	if !ok {
		t.Fatalf("%s has unexpected type: %#v", key, result[key])
	}
	return value
}

func TestMCPListDirectoryPagination(t *testing.T) {
	a, root, remote := mcpFilesTestApp(t)
	for i := 0; i < 7; i++ {
		name := fmt.Sprintf("file-%d.txt", i)
		if err := os.WriteFile(filepath.Join(root, name), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	expectPage := func(offset, limit int, wantNames []string, wantNext int, wantMore bool) map[string]any {
		t.Helper()
		result, err := a.mcpListDirectoryPage("files", remote, offset, limit)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := mcpPageInt(t, result, "offset"), max(offset, 0); got != want {
			t.Fatalf("offset = %d, want %d: %#v", got, want, result)
		}
		if got, want := mcpPageInt(t, result, "limit"), mcpDirectoryEntryLimit(limit); got != want {
			t.Fatalf("limit = %d, want %d: %#v", got, want, result)
		}
		if got := mcpPageInt(t, result, "total"); got != 7 {
			t.Fatalf("total = %d, want 7: %#v", got, result)
		}
		if got := result["path"]; got != remote {
			t.Fatalf("path = %#v, want %q", got, remote)
		}
		names := mcpPageNames(t, result)
		if len(names) != len(wantNames) {
			t.Fatalf("entries = %#v, want %#v", names, wantNames)
		}
		for i := range wantNames {
			if names[i] != wantNames[i] {
				t.Fatalf("entries = %#v, want %#v", names, wantNames)
			}
		}
		next, ok := mcpPageNextOffset(t, result)
		if wantMore {
			if !ok || next != wantNext {
				t.Fatalf("next_offset = %#v, want %d: %#v", result["next_offset"], wantNext, result)
			}
		} else if ok {
			t.Fatalf("next_offset = %d, want null: %#v", next, result)
		}
		if truncated, _ := result["truncated"].(bool); truncated != wantMore {
			t.Fatalf("truncated = %v, want %v: %#v", truncated, wantMore, result)
		}
		return result
	}

	// First page and the two follow-up pages tile the whole listing exactly
	// once, in the same order the UI shows.
	expectPage(0, 3, []string{"file-0.txt", "file-1.txt", "file-2.txt"}, 3, true)
	expectPage(3, 3, []string{"file-3.txt", "file-4.txt", "file-5.txt"}, 6, true)
	expectPage(6, 3, []string{"file-6.txt"}, 0, false)

	// Re-reading an earlier page produces the same slice, so paging is stable
	// even if the client retries.
	expectPage(0, 3, []string{"file-0.txt", "file-1.txt", "file-2.txt"}, 3, true)

	// An offset exactly at, or past, the end yields an empty final page and
	// signals that there is nothing left to read.
	expectPage(7, 3, nil, 0, false)
	expectPage(99, 3, nil, 0, false)

	// Negative offsets clamp to the first page.
	expectPage(-4, 3, []string{"file-0.txt", "file-1.txt", "file-2.txt"}, 3, true)

	// Non-positive limits use the default page size, oversized limits cap at
	// the hard maximum. Both cover the small directory completely.
	expectPage(0, 0, []string{"file-0.txt", "file-1.txt", "file-2.txt", "file-3.txt", "file-4.txt", "file-5.txt", "file-6.txt"}, 0, false)
	expectPage(0, -2, []string{"file-0.txt", "file-1.txt", "file-2.txt", "file-3.txt", "file-4.txt", "file-5.txt", "file-6.txt"}, 0, false)
	expectPage(0, mcpDirectoryMaxEntries*2, []string{"file-0.txt", "file-1.txt", "file-2.txt", "file-3.txt", "file-4.txt", "file-5.txt", "file-6.txt"}, 0, false)

	// The retained non-paginated wrapper still returns the first page with
	// the legacy fields present.
	result, err := a.mcpListDirectory("files", remote)
	if err != nil {
		t.Fatal(err)
	}
	if names := mcpPageNames(t, result); len(names) != 7 {
		t.Fatalf("default listing returned %d entries: %#v", len(names), result)
	}
	if got, want := mcpPageInt(t, result, "offset"), 0; got != want {
		t.Fatalf("wrapper offset = %d, want %d", got, want)
	}
	if got, want := mcpPageInt(t, result, "limit"), mcpDirectoryDefaultEntries; got != want {
		t.Fatalf("wrapper limit = %d, want %d", got, want)
	}
	if next, ok := mcpPageNextOffset(t, result); ok {
		t.Fatalf("wrapper next_offset = %d, want null", next)
	}
	if truncated, _ := result["truncated"].(bool); truncated {
		t.Fatalf("wrapper reported truncation: %#v", result)
	}
}

func TestMCPReadFileLimitAndEncoding(t *testing.T) {
	a, root, remote := mcpFilesTestApp(t)

	write := func(name string, payload []byte) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), payload, 0600); err != nil {
			t.Fatal(err)
		}
		return path.Join(remote, name)
	}

	text := bytes.Repeat([]byte("line\n"), 1000)
	textResult, err := a.mcpReadFile("files", write("text.txt", text))
	if err != nil {
		t.Fatal(err)
	}
	if textResult["content"] != string(text) || textResult["encoding"] != "utf-8" {
		t.Fatalf("text read = %#v", textResult)
	}
	if truncated, _ := textResult["truncated"].(bool); truncated {
		t.Fatalf("text read reported truncation: %#v", textResult)
	}

	binary := []byte{0x00, 0x01, 0xff, 0xfe, 0x7f}
	binaryResult, err := a.mcpReadFile("files", write("binary.bin", binary))
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := binaryResult["content"].(string)
	decoded, decodeErr := base64.StdEncoding.DecodeString(encoded)
	if binaryResult["encoding"] != "base64" || decodeErr != nil || !bytes.Equal(decoded, binary) {
		t.Fatalf("binary read = %#v", binaryResult)
	}

	// A file exactly at the limit is still returned whole.
	exact := bytes.Repeat([]byte("y"), mcpFileReadLimit)
	exactResult, err := a.mcpReadFile("files", write("exact.txt", exact))
	if err != nil {
		t.Fatal(err)
	}
	if exactResult["content"] != string(exact) {
		t.Fatalf("exact-limit read returned %d bytes", len(exactResult["content"].(string)))
	}
	if truncated, _ := exactResult["truncated"].(bool); truncated {
		t.Fatalf("exact-limit read reported truncation: %#v", exactResult)
	}

	// One byte over the tightened limit is rejected instead of read whole.
	_, err = a.mcpReadFile("files", write("large.txt", bytes.Repeat([]byte("x"), mcpFileReadLimit+1)))
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%d KB", mcpFileReadLimit/1024)) {
		t.Fatalf("oversized file error = %v", err)
	}
}

func TestValidateRemoteName(t *testing.T) {
	for _, name := range []string{"", ".", "..", "a/b", `a\b`, "with\x00nul", strings.Repeat("x", 256)} {
		if err := validateRemoteName(name); err == nil {
			t.Fatalf("invalid name accepted: %q", name)
		}
	}
	for _, name := range []string{"file.txt", "我的文档", ".hidden"} {
		if err := validateRemoteName(name); err != nil {
			t.Fatalf("valid name rejected: %q: %v", name, err)
		}
	}
}
