//go:build darwin && !android && !androidtest

package autostart

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDarwinLaunchAtLoginLaunchAgent(t *testing.T) {
	agentPath := filepath.Join(t.TempDir(), "LaunchAgents", launchAgentLabel+".plist")
	previousPath, previousExecutable := launchAgentPath, executablePath
	launchAgentPath = func() string { return agentPath }
	executablePath = func() (string, error) {
		return "/Applications/Orbit SSH.app/Contents/MacOS/OrbitSSH", nil
	}
	defer func() { launchAgentPath, executablePath = previousPath, previousExecutable }()

	if !Supported() {
		t.Fatal("macOS should support launch at login")
	}
	if err := Set(true); err != nil {
		t.Fatalf("Set(true): %v", err)
	}
	data, err := os.ReadFile(agentPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, expected := range []string{
		"<string>" + launchAgentLabel + "</string>",
		"<string>/usr/bin/open</string>",
		"<string>/Applications/Orbit SSH.app</string>",
		"<key>RunAtLoad</key>",
		"<true/>",
	} {
		if !strings.Contains(text, expected) {
			t.Fatalf("launch agent is missing %q:\n%s", expected, text)
		}
	}
	if err := Set(false); err != nil {
		t.Fatalf("Set(false): %v", err)
	}
	if enabled, err := Enabled(); err != nil || enabled {
		t.Fatalf("after Set(false): enabled=%v err=%v", enabled, err)
	}
}

func TestAppBundleDetection(t *testing.T) {
	if bundle := appBundle("/Applications/Orbit SSH.app/Contents/MacOS/OrbitSSH"); bundle != "/Applications/Orbit SSH.app" {
		t.Fatalf("bundle = %q", bundle)
	}
	if bundle := appBundle("/usr/local/bin/orbit-ssh"); bundle != "" {
		t.Fatalf("unexpected bundle for standalone binary: %q", bundle)
	}
}
