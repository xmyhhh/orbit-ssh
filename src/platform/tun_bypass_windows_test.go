//go:build windows && !androidtest

package platform

import (
	"encoding/binary"
	"testing"
)

// The two unicast-interface options disagree on byte order, and the OS does not
// report the mistake: the socket is just bound to a bogus index. Pin both.
func TestUnicastInterfaceByteOrder(t *testing.T) {
	const index = 19
	network := make([]byte, 4)
	binary.BigEndian.PutUint32(network, index)
	host := make([]byte, 4)
	binary.LittleEndian.PutUint32(host, index)
	if network[0] != 0 || network[3] != index {
		t.Fatalf("network order encoding is wrong: %v", network)
	}
	if host[0] != index || host[3] != 0 {
		t.Fatalf("host order encoding is wrong: %v", host)
	}
	if binary.BigEndian.Uint32(network) != index || binary.LittleEndian.Uint32(host) != index {
		t.Fatal("encodings do not round-trip")
	}
}

func TestWindowsAdapterTableKeepsIndexesAndDNS(t *testing.T) {
	// A Wintun adapter's friendly name is often "Ethernet"; the driver
	// description is what identifies it, so both must survive conversion.
	adapters := []adapter{
		{Index: 19, IPv6Index: 19, Name: "WLAN", Description: "Intel(R) Wi-Fi 6 AX200", Up: true, HasMAC: true, HasGateway: true, IPv4: "10.10.21.118", DNSServers: []string{"202.106.0.20"}},
		{Index: 21, IPv6Index: 21, Name: "Ethernet", Description: "Wintun Userspace Tunnel", Up: true, HasMAC: true, IPv4: "198.18.0.1"},
	}
	selected, err := selectPhysicalAdapter(adapters)
	if err != nil {
		t.Fatal(err)
	}
	if selected.Name != "WLAN" || selected.IPv6Index != 19 {
		t.Fatalf("unexpected adapter: %+v", selected)
	}
	if len(selected.DNSServers) != 1 || selected.DNSServers[0] != "202.106.0.20" {
		t.Fatalf("DNS servers were dropped: %+v", selected)
	}
}
