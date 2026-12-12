//go:build (!linux && !darwin) || android || androidtest

package platform

// systemDNSServers returns nil where the adapter table already carries the
// per-adapter DNS servers (Windows), or where bypassing is unsupported.
func systemDNSServers() []string { return nil }
