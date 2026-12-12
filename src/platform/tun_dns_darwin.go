//go:build darwin && !androidtest

package platform

import (
	"bufio"
	"net"
	"os/exec"
	"strings"
)

// systemDNSServers asks the system configuration for the resolvers it uses.
// `scutil --dns` reports the DHCP-provided servers even when a TUN device owns
// the default route, which is what the bypass path needs.
func systemDNSServers() []string {
	output, err := exec.Command("scutil", "--dns").Output()
	if err != nil {
		return nil
	}
	servers := []string{}
	seen := map[string]bool{}
	scanner := bufio.NewScanner(strings.NewReader(string(output)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "nameserver[") {
			continue
		}
		_, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		ip := net.ParseIP(strings.TrimSpace(value))
		if ip == nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || IsFakeIP(ip) {
			continue
		}
		text := ip.String()
		if seen[text] {
			continue
		}
		seen[text] = true
		servers = append(servers, text)
	}
	return servers
}
