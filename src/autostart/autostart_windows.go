//go:build windows && !android && !androidtest

package autostart

import (
	"errors"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// Variables, not constants, so tests can use an isolated registry key.
var (
	runKeyPath   = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValueName = "OrbitSSH"
)

func supportedPlatform() bool { return true }

func enablePlatform(executable string) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	// The command is quoted so paths with spaces are parsed as one argument.
	return key.SetStringValue(runValueName, `"`+executable+`"`)
}

func disablePlatform() error {
	key, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer key.Close()
	if err = key.DeleteValue(runValueName); errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	return err
}

func enabledPlatform() (bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer key.Close()
	command, _, err := key.GetStringValue(runValueName)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(command) != "", nil
}
