//go:build !linux || android || androidtest

package platform

// hasDefaultGateway reports false where the OS does not expose the routing
// table cheaply. The selector then falls back to the first usable physical
// adapter, which is correct on a machine with a single network link.
func hasDefaultGateway(string) bool { return false }
