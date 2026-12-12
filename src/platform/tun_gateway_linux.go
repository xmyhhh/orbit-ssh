//go:build linux && !android && !androidtest

package platform

import (
	"bufio"
	"os"
	"strings"
)

// hasDefaultGateway reads /proc/net/route, which is the cheapest way to learn
// which interfaces carry the default route without shelling out to `ip`.
func hasDefaultGateway(name string) bool {
	file, err := os.Open("/proc/net/route")
	if err != nil {
		return false
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		// Iface Destination Gateway Flags RefCnt Use Metric Mask ...
		if len(fields) < 8 || fields[0] != name {
			continue
		}
		if fields[1] == "00000000" && fields[2] != "00000000" {
			return true
		}
	}
	return false
}
