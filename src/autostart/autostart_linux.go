//go:build linux && !android && !androidtest

package autostart

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var desktopEntryPath = defaultDesktopEntryPath

func defaultDesktopEntryPath() string {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(configDir, "autostart", "orbit-ssh.desktop")
}

func supportedPlatform() bool { return true }

func enablePlatform(executable string) error {
	path := desktopEntryPath()
	if path == "" {
		return errors.New("无法确定当前用户的 autostart 目录")
	}
	entry := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=Orbit SSH
Comment=Start Orbit SSH when you sign in
Exec=%s
Terminal=false
Hidden=false
X-GNOME-Autostart-enabled=true
`, quoteDesktopExec(executable))
	return writeFileAtomic(path, []byte(entry), 0600)
}

func disablePlatform() error {
	path := desktopEntryPath()
	if path == "" {
		return errors.New("无法确定当前用户的 autostart 目录")
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func enabledPlatform() (bool, error) {
	path := desktopEntryPath()
	if path == "" {
		return false, errors.New("无法确定当前用户的 autostart 目录")
	}
	_, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// quoteDesktopExec makes an executable path safe for the Exec key. Desktop
// entry arguments are double quoted, and the four reserved characters inside
// quotes need a backslash. A literal percent sign is doubled because it starts
// a field-code otherwise.
func quoteDesktopExec(executable string) string {
	executable = strings.ReplaceAll(executable, "%", "%%")
	executable = strings.NewReplacer(
		`\`, `\\`,
		`"`, `\"`,
		"`", "\\`",
		`$`, `\$`,
	).Replace(executable)
	return `"` + executable + `"`
}
