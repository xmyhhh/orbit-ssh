package platform

import (
	"errors"
	"net"
	"strings"
	"testing"
)

func TestSelectPhysicalAdapterSkipsTunnels(t *testing.T) {
	adapters := []adapter{
		{Index: 1, Name: "utun3", Up: true, HasMAC: false, IPv4: "198.18.0.1"},
		{Index: 2, Name: "Clash", Description: "Wintun Userspace Tunnel", Up: true, HasMAC: true, IPv4: "198.18.0.1"},
		{Index: 3, Name: "Wi-Fi", Description: "Intel(R) Wi-Fi 6", Up: true, HasMAC: true, HasGateway: true, IPv4: "192.168.1.20"},
	}
	selected, err := selectPhysicalAdapter(adapters)
	if err != nil {
		t.Fatal(err)
	}
	if selected.Name != "Wi-Fi" || selected.Address != "192.168.1.20" || selected.Index != 3 {
		t.Fatalf("selected a virtual or wrong adapter: %+v", selected)
	}
}

func TestSelectPhysicalAdapterPrefersTheDefaultRoute(t *testing.T) {
	// This is the reported layout: a Hyper-V switch is "up" and has a MAC, but
	// only WLAN carries a gateway, so only WLAN can reach a remote host.
	adapters := []adapter{
		{Index: 33, Name: "vEthernet (Default Switch)", Up: true, HasMAC: true, IPv4: "172.20.0.1"},
		{Index: 58, Name: "vEthernet (FSE HostVnic)", Up: true, HasMAC: true, IPv4: "172.21.0.1"},
		{Index: 19, Name: "WLAN", Up: true, HasMAC: true, HasGateway: true, IPv4: "10.10.21.118"},
	}
	selected, err := selectPhysicalAdapter(adapters)
	if err != nil {
		t.Fatal(err)
	}
	if selected.Name != "WLAN" || selected.Index != 19 {
		t.Fatalf("a switch without a gateway was preferred: %+v", selected)
	}
}

func TestSelectPhysicalAdapterFallsBackWithoutGatewayInformation(t *testing.T) {
	// Linux and macOS do not report a gateway per adapter, so the selector
	// must still pick a physical NIC instead of failing.
	adapters := []adapter{
		{Index: 2, Name: "eth0", Up: true, HasMAC: true, IPv4: "192.168.1.30"},
	}
	selected, err := selectPhysicalAdapter(adapters)
	if err != nil {
		t.Fatal(err)
	}
	if selected.Name != "eth0" {
		t.Fatalf("unexpected adapter: %+v", selected)
	}
}

func TestSelectPhysicalAdapterRejectsVirtualOnlyHosts(t *testing.T) {
	adapters := []adapter{
		{Index: 1, Name: "Mihomo", Up: true, HasMAC: true, IPv4: "198.18.0.1"},
		{Index: 2, Name: "vEthernet (Default Switch)", Description: "Hyper-V Virtual Ethernet Adapter", Up: true, HasMAC: true, IPv4: "172.20.0.1"},
		{Index: 3, Name: "以太网", Up: false, HasMAC: true, IPv4: "192.168.1.20"},
	}
	if _, err := selectPhysicalAdapter(adapters); err == nil {
		t.Fatal("a host with only virtual adapters reported a physical interface")
	}
}

func TestSelectPhysicalAdapterIgnoresPointToPoint(t *testing.T) {
	// Linux tun0 and macOS utun expose a hardware address but are p2p.
	adapters := []adapter{
		{Index: 5, Name: "tun0", Up: true, PointToPoint: true, HasMAC: true, IPv4: "10.0.0.1"},
		{Index: 6, Name: "eth0", Up: true, HasMAC: true, IPv4: "192.168.1.30"},
	}
	selected, err := selectPhysicalAdapter(adapters)
	if err != nil {
		t.Fatal(err)
	}
	if selected.Name != "eth0" {
		t.Fatalf("point-to-point tunnel was selected: %+v", selected)
	}
}

func TestBypassBindAddressSkipsLocalTargets(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1:7890":    false,
		"[::1]:7890":        false,
		"169.254.1.1:22":    false,
		"192.168.1.20:22":   true,
		"203.0.113.5:22":    true,
		"example.com:22":    true,
		"[fe80::1%eth0]:22": false,
	}
	for address, want := range cases {
		if got := bypassBindAddress(address); got != want {
			t.Fatalf("bypassBindAddress(%q) = %v, want %v", address, got, want)
		}
	}
}

func TestLooksLikeTunnelInterface(t *testing.T) {
	for _, name := range []string{"Clash", "utun4", "Mihomo", "Wintun", "vEthernet (Default Switch)", "WireGuard"} {
		if !looksLikeTunnelInterface(name) {
			t.Fatalf("%q was not recognised as a tunnel", name)
		}
	}
	for _, name := range []string{"Wi-Fi", "Ethernet", "eth0", "en0"} {
		if looksLikeTunnelInterface(name) {
			t.Fatalf("%q was wrongly treated as a tunnel", name)
		}
	}
}

func TestFakeIPDetection(t *testing.T) {
	for _, address := range []string{"198.18.0.2", "198.18.1.1", "198.19.255.254"} {
		if !IsFakeIP(net.ParseIP(address)) {
			t.Fatalf("%s was not recognised as fake-ip", address)
		}
	}
	for _, address := range []string{"198.20.0.1", "198.17.255.255", "192.168.1.20", "1.1.1.1"} {
		if IsFakeIP(net.ParseIP(address)) {
			t.Fatalf("%s was wrongly treated as fake-ip", address)
		}
	}
}

func TestIPv6DestinationFollowsTheAddress(t *testing.T) {
	// Go reports the dial network as "tcp" even for IPv6 targets, so the
	// socket option must be chosen from the address instead.
	for _, address := range []string{
		"[2400:3200::1]:53",
		"[::1]:22",
		"[fe80::1%19]:22",
	} {
		if !isIPv6Destination(address) {
			t.Fatalf("%s was not recognised as IPv6", address)
		}
	}
	for _, address := range []string{
		"192.0.2.1:22",
		"example.com:22",
		"not-an-address",
		// Go builds an AF_INET socket for an IPv4-mapped address, so the IPv4
		// socket option is the correct one there.
		"[::ffff:192.0.2.1]:22",
	} {
		if isIPv6Destination(address) {
			t.Fatalf("%s was wrongly treated as IPv6", address)
		}
	}
}

func TestPhysicalAdapterIsResolvableOrExplainsWhyNot(t *testing.T) {
	adapter, err := PhysicalAdapter()
	if err == nil {
		if adapter.Name == "" || adapter.Index <= 0 {
			t.Fatalf("resolved an unusable adapter: %+v", adapter)
		}
		if looksLikeTunnelInterface(adapter.Name) || looksLikeTunnelInterface(adapter.Description) {
			t.Fatalf("a tunnel was selected as the physical adapter: %+v", adapter)
		}
		return
	}
	// A test machine may only have virtual adapters; the failure must be one of
	// the two actionable sentinels, never an empty message.
	if !errors.Is(err, ErrNoPhysicalAdapter) && !errors.Is(err, ErrTUNBypassUnsupported) {
		t.Fatalf("unexpected resolution error: %v", err)
	}
	if strings.TrimSpace(err.Error()) == "" {
		t.Fatal("resolution failure carried no message")
	}
}
