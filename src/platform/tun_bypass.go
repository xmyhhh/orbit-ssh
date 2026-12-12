package platform

import (
	"errors"
	"net"
	"strings"
	"time"
)

// PhysicalInterface identifies the real network adapter that carries traffic
// when the bypass-TUN option is enabled. TUN devices created by Clash, mihomo
// and similar tools are skipped, so the SSH transport leaves through the
// physical link instead of the tunnel.
type PhysicalInterface struct {
	Name  string `json:"name"`
	Index int    `json:"index"`
	// IPv6Index is the interface index for the IPv6 stack. Windows assigns it
	// separately from IfIndex; the other platforms share one index.
	IPv6Index   int    `json:"ipv6Index,omitempty"`
	Address     string `json:"address"`
	Description string `json:"description,omitempty"`
	// DNSServers are the DNS servers assigned to this adapter. Bypass-TUN
	// resolves hostnames through them, because the system resolver may hand
	// back a fake-ip that only routes back into the tunnel.
	DNSServers []string `json:"dnsServers,omitempty"`
}

// ErrTUNBypassUnsupported reports a platform without interface binding.
var ErrTUNBypassUnsupported = errors.New("当前平台不支持绕过 TUN")

// ErrNoPhysicalAdapter reports a host whose adapters are all virtual. A CI
// runner or a machine behind a full-tunnel VPN can look like this, so the
// caller must be able to tell it apart from an unsupported platform.
var ErrNoPhysicalAdapter = errors.New("没有找到可用的物理网卡（可能只存在 TUN 虚拟网卡）")

const dialTimeout = 15 * time.Second

// tunnelInterfaceMarkers match the names proxy/VPN tools give their virtual
// adapters. Binding to one of those would defeat the option, so they are never
// selected. "vethernet" and "hyper-v" keep Windows virtual switches out; they
// do not reach the physical link a TUN bypass needs.
var tunnelInterfaceMarkers = []string{
	"tun", "tap", "wintun", "wireguard", "clash", "mihomo", "meta",
	"sing-box", "singbox", "tailscale", "zerotier", "openvpn", "vpn",
	"hyper-v", "vethernet",
}

func looksLikeTunnelInterface(name string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return false
	}
	for _, marker := range tunnelInterfaceMarkers {
		if strings.Contains(name, marker) {
			return true
		}
	}
	return false
}

// bypassBindAddress reports whether a destination needs the physical interface
// binding. Loopback (a local proxy on 127.0.0.1), link-local, multicast and
// unspecified addresses never leave the machine or have no route of their own,
// so binding them would break otherwise working connections.
func bypassBindAddress(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return true
	}
	// A zone index (fe80::1%eth0) is not part of the IP literal.
	if index := strings.LastIndexByte(host, '%'); index >= 0 {
		host = host[:index]
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return true
	}
	return ip.IsGlobalUnicast() && !ip.IsLinkLocalUnicast()
}

// fakeIPRange is the RFC 2544 benchmarking block. Clash, mihomo and sing-box
// answer with addresses from it in fake-ip mode; such an address only routes
// back into the tunnel, so it is useless once the socket is bound elsewhere.
var fakeIPRange = &net.IPNet{IP: net.IPv4(198, 18, 0, 0), Mask: net.CIDRMask(15, 32)}

// IsFakeIP reports whether an address came from a proxy's fake-ip pool.
func IsFakeIP(ip net.IP) bool { return fakeIPRange.Contains(ip) }

// isIPv6Destination reports whether a dial address targets IPv6. Go reports
// the dial network as "tcp" even when the resolved address is IPv6, so the
// socket option must follow the address, not the network string.
func isIPv6Destination(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	if index := strings.LastIndexByte(host, '%'); index >= 0 {
		host = host[:index]
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.To4() == nil
}

// adapter is one candidate from the OS adapter table. Description is only set
// on Windows, where a Wintun adapter often carries a generic friendly name.
type adapter struct {
	Index        int
	IPv6Index    int
	Name         string
	Description  string
	Up           bool
	Loopback     bool
	PointToPoint bool
	HasMAC       bool
	HasGateway   bool
	IPv4         string
	DNSServers   []string
}

// selectPhysicalAdapter picks the adapter that carries the default route.
// macOS and Linux expose TUN devices as point-to-point interfaces without a
// hardware address, which is the most reliable filter there; on Windows the
// adapter table already reports the driver type and the gateway.
//
// An adapter with a default gateway is preferred: a host can have several
// physical adapters (Hyper-V, Bluetooth PAN, a second NIC), and only the one
// with a gateway can reach a remote SSH server.
func selectPhysicalAdapter(adapters []adapter) (PhysicalInterface, error) {
	usable := func(requireGateway bool) (PhysicalInterface, bool) {
		for _, item := range adapters {
			if !item.Up || item.Loopback || item.PointToPoint || !item.HasMAC {
				continue
			}
			if looksLikeTunnelInterface(item.Name) || looksLikeTunnelInterface(item.Description) {
				continue
			}
			if item.IPv4 == "" || (requireGateway && !item.HasGateway) {
				continue
			}
			servers := item.DNSServers
			if len(servers) == 0 {
				// Linux and macOS expose DNS globally rather than per adapter.
				servers = systemDNSServers()
			}
			return PhysicalInterface{
				Name: item.Name, Index: item.Index, IPv6Index: item.IPv6Index, Address: item.IPv4,
				Description: item.Description, DNSServers: servers,
			}, true
		}
		return PhysicalInterface{}, false
	}
	if selected, ok := usable(true); ok {
		return selected, nil
	}
	if selected, ok := usable(false); ok {
		return selected, nil
	}
	return PhysicalInterface{}, ErrNoPhysicalAdapter
}

// firstIPv4 returns the first usable IPv4 address of an interface.
func firstIPv4(iface net.Interface) string {
	addresses, err := iface.Addrs()
	if err != nil {
		return ""
	}
	for _, address := range addresses {
		ip, _, err := net.ParseCIDR(address.String())
		if err != nil || ip.To4() == nil || ip.IsLinkLocalUnicast() {
			continue
		}
		return ip.String()
	}
	return ""
}

// adapterFromInterface converts a net.Interface into the shared candidate
// shape. Used on macOS and Linux, where there is no driver description.
func adapterFromInterface(iface net.Interface) adapter {
	return adapter{
		Index:        iface.Index,
		IPv6Index:    iface.Index,
		Name:         iface.Name,
		Up:           iface.Flags&net.FlagUp != 0,
		Loopback:     iface.Flags&net.FlagLoopback != 0,
		PointToPoint: iface.Flags&net.FlagPointToPoint != 0,
		HasMAC:       len(iface.HardwareAddr) > 0,
		HasGateway:   hasDefaultGateway(iface.Name),
		IPv4:         firstIPv4(iface),
	}
}

// adapterLister enumerates the host's adapters. Windows replaces it with the
// richer GetAdaptersAddresses table, where a Wintun adapter's friendly name is
// often a generic "Ethernet" while its driver description names the tunnel.
var adapterLister = listNetInterfaces

func listNetInterfaces() []adapter {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	adapters := make([]adapter, 0, len(interfaces))
	for _, iface := range interfaces {
		adapters = append(adapters, adapterFromInterface(iface))
	}
	return adapters
}

// PhysicalAdapter returns the adapter Orbit SSH uses when bypassing a TUN.
func PhysicalAdapter() (PhysicalInterface, error) {
	if !platformSupportsTUNBypass() {
		return PhysicalInterface{}, ErrTUNBypassUnsupported
	}
	return selectPhysicalAdapter(adapterLister())
}
