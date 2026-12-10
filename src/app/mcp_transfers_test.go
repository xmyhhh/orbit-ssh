package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

func configureMCPFileTransfer(t *testing.T, a *App, root string) {
	t.Helper()
	preferences := a.store.snapshot().Preferences
	preferences.MCPEnabled = true
	preferences.MCPAllowFileAccess = true
	preferences.MCPAllowFileTransfer = true
	preferences.MCPFileTransferDir = root
	if err := a.SavePreferences(preferences); err != nil {
		t.Fatal(err)
	}
}

func TestMCPFileTransfersRequirePermissionsAndDirectory(t *testing.T) {
	a := testAppWithStore(t)
	_, err := a.mcpUploadFile(context.Background(), "missing", "/tmp/file", "/tmp/file", false)
	if err == nil || !strings.Contains(err.Error(), "允许 AI 访问文件") {
		t.Fatalf("file transfer was not gated by file access: %v", err)
	}

	preferences := a.store.snapshot().Preferences
	preferences.MCPEnabled = true
	preferences.MCPAllowFileAccess = true
	if err := a.SavePreferences(preferences); err != nil {
		t.Fatal(err)
	}
	_, err = a.mcpUploadFile(context.Background(), "missing", "/tmp/file", "/tmp/file", false)
	if err == nil || !strings.Contains(err.Error(), "允许 AI 传输文件") {
		t.Fatalf("file transfer was not gated by its own permission: %v", err)
	}

	preferences.MCPAllowFileTransfer = true
	preferences.MCPFileTransferDir = ""
	if err := a.SavePreferences(preferences); err == nil || !strings.Contains(err.Error(), "MCP 文件传输目录") {
		t.Fatalf("transfer without a directory was accepted: %v", err)
	}

	configureMCPFileTransfer(t, a, t.TempDir())
	_, err = a.mcpUploadFile(context.Background(), "missing", "/tmp/file", "/tmp/file", false)
	if err == nil || strings.Contains(err.Error(), "允许 AI 传输文件") {
		t.Fatalf("transfer stayed gated after enabling: %v", err)
	}
}

func TestMCPLocalTransferPathConfinesToRoot(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "exchange")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(root, "inside.txt")
	if err := os.WriteFile(inside, []byte("inside"), 0600); err != nil {
		t.Fatal(err)
	}
	resolved, err := mcpLocalTransferPath(root, inside, true)
	if err != nil {
		t.Fatalf("inside path rejected: %v", err)
	}
	if !filepath.IsAbs(resolved) {
		t.Fatalf("resolved path is not absolute: %q", resolved)
	}

	outside := filepath.Join(base, "outside.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = mcpLocalTransferPath(root, outside, true); err == nil || !strings.Contains(err.Error(), "MCP 文件传输目录") {
		t.Fatalf("outside path was accepted: %v", err)
	}
	if _, err = mcpLocalTransferPath(root, root, true); err == nil || !strings.Contains(err.Error(), "目录") {
		t.Fatalf("directory path was accepted: %v", err)
	}
}

func TestMCPLocalTransferPathRejectsSymlinks(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "exchange")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(base, "outside.txt")
	if err := os.WriteFile(outsideFile, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link.txt")
	if err := os.Symlink(outsideFile, link); err != nil {
		t.Skipf("symbolic links are unavailable: %v", err)
	}
	if _, err := mcpLocalTransferPath(root, link, true); err == nil || !strings.Contains(err.Error(), "符号链接") {
		t.Fatalf("symlinked file was accepted: %v", err)
	}

	outsideDir := filepath.Join(base, "outside")
	if err := os.Mkdir(outsideDir, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(outsideDir, "file.txt")
	if err := os.WriteFile(target, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	dirLink := filepath.Join(root, "escape")
	if err := os.Symlink(outsideDir, dirLink); err != nil {
		t.Skipf("symbolic links are unavailable: %v", err)
	}
	if _, err := mcpLocalTransferPath(root, filepath.Join(dirLink, "file.txt"), true); err == nil || !strings.Contains(err.Error(), "MCP 文件传输目录") {
		t.Fatalf("symlinked parent escaped the directory: %v", err)
	}
	if _, err := mcpLocalTransferPath(root, filepath.Join(dirLink, "new.txt"), false); err == nil || !strings.Contains(err.Error(), "MCP 文件传输目录") {
		t.Fatalf("new file through a symlinked parent escaped the directory: %v", err)
	}
}

func TestMCPFileUploadAndDownload(t *testing.T) {
	a, remote := transferTestApp(t)
	exchange := t.TempDir()
	configureMCPFileTransfer(t, a, exchange)

	payload := []byte("hello from Orbit SSH\n")
	sha := sha256.Sum256(payload)
	shaText := hex.EncodeToString(sha[:])
	source := filepath.Join(exchange, "upload.txt")
	if err := os.WriteFile(source, payload, 0600); err != nil {
		t.Fatal(err)
	}
	remotePath := path.Join(remote, "upload.txt")
	result, err := a.mcpUploadFile(context.Background(), "files", source, remotePath, false)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if result["bytes"] != int64(len(payload)) || result["sha256"] != shaText {
		t.Fatalf("upload result = %#v", result)
	}
	remoteFile, err := a.mcpReadFile("files", remotePath)
	if err != nil || remoteFile["content"] != string(payload) {
		t.Fatalf("remote content = %#v, err=%v", remoteFile, err)
	}

	localPath := filepath.Join(exchange, "download.txt")
	result, err = a.mcpDownloadFile(context.Background(), "files", remotePath, localPath, false)
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	if result["bytes"] != int64(len(payload)) || result["sha256"] != shaText {
		t.Fatalf("download result = %#v", result)
	}
	downloaded, err := os.ReadFile(localPath)
	if err != nil || string(downloaded) != string(payload) {
		t.Fatalf("download content = %q, err=%v", downloaded, err)
	}

	if _, err = a.mcpUploadFile(context.Background(), "files", source, remotePath, false); err == nil || !strings.Contains(err.Error(), "overwrite=true") {
		t.Fatalf("existing remote file was overwritten without opt-in: %v", err)
	}
	if _, err = a.mcpDownloadFile(context.Background(), "files", remotePath, localPath, false); err == nil || !strings.Contains(err.Error(), "overwrite=true") {
		t.Fatalf("existing local file was overwritten without opt-in: %v", err)
	}

	// overwrite=true is explicit consent and replaces directly. The test
	// app has no usable dialog frontend, so reaching a confirmation dialog
	// here would fail instead of completing the transfer.
	replacement := []byte("replacement\n")
	if err = os.WriteFile(source, replacement, 0600); err != nil {
		t.Fatal(err)
	}
	result, err = a.mcpUploadFile(context.Background(), "files", source, remotePath, true)
	if err != nil {
		t.Fatalf("overwrite upload: %v", err)
	}
	if result["overwritten"] != true {
		t.Fatalf("overwrite upload result = %#v", result)
	}
	remoteFile, err = a.mcpReadFile("files", remotePath)
	if err != nil || remoteFile["content"] != string(replacement) {
		t.Fatalf("overwritten remote content = %#v, err=%v", remoteFile, err)
	}
	result, err = a.mcpDownloadFile(context.Background(), "files", remotePath, localPath, true)
	if err != nil {
		t.Fatalf("overwrite download: %v", err)
	}
	if result["overwritten"] != true {
		t.Fatalf("overwrite download result = %#v", result)
	}
	downloaded, err = os.ReadFile(localPath)
	if err != nil || string(downloaded) != string(replacement) {
		t.Fatalf("overwritten local content = %q, err=%v", downloaded, err)
	}

	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = a.mcpUploadFile(context.Background(), "files", outside, path.Join(remote, "outside.txt"), false); err == nil || !strings.Contains(err.Error(), "MCP 文件传输目录") {
		t.Fatalf("upload outside the directory was accepted: %v", err)
	}
	if _, err = a.mcpDownloadFile(context.Background(), "files", remotePath, outside, false); err == nil || !strings.Contains(err.Error(), "MCP 文件传输目录") {
		t.Fatalf("download outside the directory was accepted: %v", err)
	}
}

func TestMCPTransferToolsAreRegistered(t *testing.T) {
	names := map[string]bool{}
	for _, tool := range mcpToolDefinitions() {
		names[tool["name"].(string)] = true
	}
	for _, name := range []string{"upload_file", "download_file"} {
		if !names[name] || !knownMCPTool(name) {
			t.Fatalf("%s is not registered", name)
		}
	}
	// Overwrite consent is the overwrite parameter itself; the advertised
	// contract must not promise a confirmation dialog.
	data, err := json.Marshal(mcpToolDefinitions())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "需用户确认") || strings.Contains(string(data), "覆盖时需确认") {
		t.Fatalf("transfer tools still advertise a confirmation dialog: %s", data)
	}
}

// TestMCPFileTransferLargePayload exercises the pipelined SFTP paths
// (concurrent writes on upload, concurrent reads on download) with a
// payload that is neither tiny nor a multiple of the 32 KiB packet size.
func TestMCPFileTransferLargePayload(t *testing.T) {
	a, remote := transferTestApp(t)
	exchange := t.TempDir()
	configureMCPFileTransfer(t, a, exchange)

	payload := make([]byte, 4*1024*1024+12345)
	for i := range payload {
		payload[i] = byte(i*31 + i>>8)
	}
	sha := sha256.Sum256(payload)
	shaText := hex.EncodeToString(sha[:])
	source := filepath.Join(exchange, "large.bin")
	if err := os.WriteFile(source, payload, 0600); err != nil {
		t.Fatal(err)
	}
	remotePath := path.Join(remote, "large.bin")
	result, err := a.mcpUploadFile(context.Background(), "files", source, remotePath, false)
	if err != nil {
		t.Fatalf("large upload: %v", err)
	}
	if result["bytes"] != int64(len(payload)) || result["sha256"] != shaText {
		t.Fatalf("large upload result = %#v", result)
	}
	localPath := filepath.Join(exchange, "large-download.bin")
	result, err = a.mcpDownloadFile(context.Background(), "files", remotePath, localPath, false)
	if err != nil {
		t.Fatalf("large download: %v", err)
	}
	if result["bytes"] != int64(len(payload)) || result["sha256"] != shaText {
		t.Fatalf("large download result = %#v", result)
	}
	downloaded, err := os.ReadFile(localPath)
	if err != nil || !bytes.Equal(downloaded, payload) {
		t.Fatalf("large roundtrip mismatch: len=%d err=%v", len(downloaded), err)
	}
}
