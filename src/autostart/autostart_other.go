//go:build (!windows && !linux && !darwin) || android || androidtest

package autostart

func supportedPlatform() bool { return false }

func enablePlatform(string) error { return ErrUnsupported }

// Disabling is a harmless no-op on platforms without a launch entry.
func disablePlatform() error { return nil }

func enabledPlatform() (bool, error) { return false, nil }
