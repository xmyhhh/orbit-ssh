//go:build linux && !android && !androidtest

package autostart

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLinuxLaunchAtLoginDesktopEntry(t *testing.T) {
	entryPath := filepath.Join(t.TempDir(), "autostart", "orbit-ssh.desktop")
	previousPath, previousExecutable := desktopEntryPath, executablePath
	desktopEntryPath = func() string { return entryPath }
	executablePath = func() (string, error) { return "/opt/Orbit SSH/orbit-ssh", nil }
	defer func() { desktopEntryPath, executablePath = previousPath, previousExecutable }()

	if !Supported() {
		t.Fatal("Linux should support launch at login")
	}
	if enabled, err := Enabled(); err != nil || enabled {
		t.Fatalf("missing entry: enabled=%v err=%v", enabled, err)
	}
	if err := Set(true); err != nil {
		t.Fatalf("Set(true): %v", err)
	}
	data, err := os.ReadFile(entryPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, expected := range []string{
		"[Desktop Entry]",
		"Type=Application",
		`Exec="/opt/Orbit SSH/orbit-ssh"`,
		"X-GNOME-Autostart-enabled=true",
	} {
		if !strings.Contains(text, expected) {
			t.Fatalf("desktop entry is missing %q:\n%s", expected, text)
		}
	}
	info, err := os.Stat(entryPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("desktop entry permissions = %o", info.Mode().Perm())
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

func TestQuoteDesktopExecEscapesReservedCharacters(t *testing.T) {
	cases := map[string]string{
		"/opt/Orbit SSH/orbit-ssh": `"/opt/Orbit SSH/orbit-ssh"`,
		`/tmp/a"b`:                 `"/tmp/a\"b"`,
		"/tmp/a$b":                 `"/tmp/a\$b"`,
		"`/tmp/a`b":                "\"/tmp/a\\`b\"",
		`/tmp/a\b`:                 `"/tmp/a\\b"`,
		"/tmp/a%b":                 `"/tmp/a%%b"`,
	}
	for input, expected := range cases {
		if actual := quoteDesktopExec(input); actual != expected {
			t.Errorf("quoteDesktopExec(%q) = %q, want %q", input, actual, expected)
		}
	}
}
