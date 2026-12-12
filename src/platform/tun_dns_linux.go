//go:build linux && !android && !androidtest

package platform

import (
	"bufio"
	"net"
	"os"
	"strings"
)

// systemDNSServers reads /etc/resolv.conf. Clash in TUN mode usually redirects
// port 53 instead of rewriting this file, so the listed servers are the real
// upstream ones; queries still have to be bound to the physical adapter to
// avoid the redirect.
func systemDNSServers() []string {
	file, err := os.Open("/etc/resolv.conf")
	if err != nil {
		return nil
	}
	defer file.Close()
	servers := []string{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 || fields[0] != "nameserver" {
			continue
		}
		ip := net.ParseIP(fields[1])
		if ip == nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || IsFakeIP(ip) {
			continue
		}
		servers = append(servers, ip.String())
	}
	return servers
}
