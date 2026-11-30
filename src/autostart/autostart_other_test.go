//go:build (!windows && !linux && !darwin) || android || androidtest

package autostart

import (
	"errors"
	"testing"
)

func TestFallbackPlatformDoesNotPretendToSupportLaunchAtLogin(t *testing.T) {
	if Supported() {
		t.Fatal("unsupported platform reported launch-at-login support")
	}
	if err := Set(true); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Set(true) error = %v", err)
	}
	if err := Set(false); err != nil {
		t.Fatalf("Set(false) should be a no-op: %v", err)
	}
	if enabled, err := Enabled(); err != nil || enabled {
		t.Fatalf("Enabled() = %v, %v", enabled, err)
	}
}
