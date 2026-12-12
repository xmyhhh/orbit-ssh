//go:build (!windows && !darwin && !linux) || android || androidtest

package platform

import (
	"context"
	"net"
)

// platformSupportsTUNBypass is false where per-adapter binding is unavailable:
// Android and every platform that is neither Windows, macOS nor Linux. The
// preference UI hides the option there.
func platformSupportsTUNBypass() bool { return false }

// dialPhysical is unreachable because PhysicalAdapter returns
// ErrTUNBypassUnsupported first; it exists so the shared dialer compiles.
func dialPhysical(context.Context, PhysicalInterface, string, string) (net.Conn, error) {
	return nil, ErrTUNBypassUnsupported
}
