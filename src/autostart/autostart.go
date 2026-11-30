// Package autostart manages the per-user operating-system entry that starts
// Orbit SSH when the user signs in. The feature is opt-in and disabled by
// default; the workspace preference is the source of truth for the UI.
package autostart

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrUnsupported reports that this build has no launch-at-login mechanism.
var ErrUnsupported = errors.New("当前平台不支持开机自动启动")

// executablePath is a variable so platform tests can avoid registering the
// test binary itself.
var executablePath = os.Executable

// Supported reports whether Set can manage a launch-at-login entry here.
func Supported() bool { return supportedPlatform() }

// Set enables or disables starting the current executable at user login.
// Disabling is idempotent and removes stale entries even after the executable
// has moved.
func Set(enabled bool) error {
	if !enabled {
		if err := disablePlatform(); err != nil {
			return fmt.Errorf("关闭开机自动启动：%w", err)
		}
		return nil
	}
	executable, err := executablePath()
	if err != nil {
		return fmt.Errorf("无法定位 Orbit SSH 可执行文件：%w", err)
	}
	if err := enablePlatform(executable); err != nil {
		return fmt.Errorf("开启开机自动启动：%w", err)
	}
	return nil
}

// Enabled reports whether a launch-at-login entry for Orbit SSH exists.
func Enabled() (bool, error) { return enabledPlatform() }

// writeFileAtomic replaces path without exposing a partially written entry.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".orbit-autostart-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err = file.Chmod(perm); err == nil {
		_, err = file.Write(data)
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}
