//go:build darwin && !android && !androidtest

package autostart

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const launchAgentLabel = "io.orbitssh.macos"

var launchAgentPath = defaultLaunchAgentPath

func defaultLaunchAgentPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "Library", "LaunchAgents", launchAgentLabel+".plist")
}

func supportedPlatform() bool { return true }

func enablePlatform(executable string) error {
	path := launchAgentPath()
	if path == "" {
		return errors.New("无法确定当前用户的 LaunchAgents 目录")
	}
	// Launch the bundle through LaunchServices when possible. Running the
	// binary directly from inside an .app bundle skips the bundle's identity,
	// which also affects keychain access and activation.
	arguments := []string{executable}
	if bundle := appBundle(executable); bundle != "" {
		arguments = []string{"/usr/bin/open", bundle}
	}
	content := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
%s	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>LimitLoadToSessionType</key>
	<string>Aqua</string>
	<key>ProcessType</key>
	<string>Interactive</string>
</dict>
</plist>
`, launchAgentLabel, plistStrings(arguments))
	return writeFileAtomic(path, []byte(content), 0600)
}

func disablePlatform() error {
	path := launchAgentPath()
	if path == "" {
		return errors.New("无法确定当前用户的 LaunchAgents 目录")
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func enabledPlatform() (bool, error) {
	path := launchAgentPath()
	if path == "" {
		return false, errors.New("无法确定当前用户的 LaunchAgents 目录")
	}
	_, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func appBundle(executable string) string {
	for dir := filepath.Dir(executable); ; dir = filepath.Dir(dir) {
		if strings.HasSuffix(strings.ToLower(dir), ".app") {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
	}
}

func plistStrings(values []string) string {
	var builder strings.Builder
	for _, value := range values {
		builder.WriteString("\t\t<string>")
		var escaped bytes.Buffer
		_ = xml.EscapeText(&escaped, []byte(value))
		builder.WriteString(escaped.String())
		builder.WriteString("</string>\n")
	}
	return builder.String()
}
