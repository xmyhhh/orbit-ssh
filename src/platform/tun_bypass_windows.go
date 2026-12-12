//go:build windows && !androidtest

package platform

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// IP_UNICAST_IF and IPV6_UNICAST_IF are not exported by x/sys/windows. They
// force a socket out of the interface with the given index, which is exactly
// what bypasses a TUN adapter: the packet skips the default route the tunnel
// installed and leaves through the physical NIC.
//
// The two options disagree on byte order: Microsoft documents IP_UNICAST_IF as
// a DWORD in network byte order and IPV6_UNICAST_IF as one in host byte order.
const (
	ipUnicastIf   = 31
	ipv6UnicastIf = 31
)

func platformSupportsTUNBypass() bool { return true }

// platformAdapters uses the Windows adapter table instead of net.Interfaces:
// a Wintun adapter's friendly name is often a generic "Ethernet", while its
// driver description still names the tunnel.
func platformAdapters() []adapter {
	var buffer []byte
	var size uint32 = 15 * 1024
	var first *windows.IpAdapterAddresses
	for attempt := 0; attempt < 4; attempt++ {
		buffer = make([]byte, size)
		first = (*windows.IpAdapterAddresses)(unsafe.Pointer(&buffer[0]))
		err := windows.GetAdaptersAddresses(
			windows.AF_UNSPEC,
			windows.GAA_FLAG_INCLUDE_GATEWAYS|windows.GAA_FLAG_SKIP_ANYCAST|
				windows.GAA_FLAG_SKIP_MULTICAST,
			0, first, &size,
		)
		if err == nil {
			return adaptersFromTable(first)
		}
		if !errors.Is(err, windows.ERROR_BUFFER_OVERFLOW) {
			return nil
		}
	}
	return nil
}

func init() {
	// Replace the generic net.Interfaces listing with the adapter table, which
	// exposes the driver description Wintun hides its tunnel behind.
	adapterLister = platformAdapters
}

func adaptersFromTable(first *windows.IpAdapterAddresses) []adapter {
	adapters := []adapter{}
	for item := first; item != nil; item = item.Next {
		ipv6Index := int(item.Ipv6IfIndex)
		if ipv6Index <= 0 {
			ipv6Index = int(item.IfIndex)
		}
		adapters = append(adapters, adapter{
			Index:        int(item.IfIndex),
			IPv6Index:    ipv6Index,
			Name:         windows.UTF16PtrToString(item.FriendlyName),
			Description:  windows.UTF16PtrToString(item.Description),
			Up:           item.OperStatus == windows.IfOperStatusUp,
			Loopback:     item.IfType == windows.IF_TYPE_SOFTWARE_LOOPBACK,
			PointToPoint: item.IfType == windows.IF_TYPE_TUNNEL,
			HasMAC:       item.PhysicalAddressLength > 0,
			HasGateway:   item.FirstGatewayAddress != nil,
			IPv4:         firstAdapterIPv4(item.FirstUnicastAddress),
			DNSServers:   adapterDNS(item.FirstDnsServerAddress),
		})
	}
	return adapters
}

// adapterDNS keeps the DNS servers that belong to this adapter. Clash's TUN
// usually replaces the system resolver with 198.18.0.2; the physical adapter
// still lists the real upstream, which the bypass path uses instead.
func adapterDNS(first *windows.IpAdapterDnsServerAdapter) []string {
	servers := []string{}
	for item := first; item != nil; item = item.Next {
		ip := item.Address.IP()
		if ip == nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || IsFakeIP(ip) {
			continue
		}
		servers = append(servers, ip.String())
	}
	return servers
}

func firstAdapterIPv4(first *windows.IpAdapterUnicastAddress) string {
	for item := first; item != nil; item = item.Next {
		ip := item.Address.IP()
		if ip == nil || ip.To4() == nil || ip.IsLinkLocalUnicast() {
			continue
		}
		return ip.String()
	}
	return ""
}

// dialPhysical opens a connection bound to the physical adapter. network is
// passed through so the DNS resolver can use udp while SSH uses tcp.
func dialPhysical(ctx context.Context, iface PhysicalInterface, network, address string) (net.Conn, error) {
	if iface.Index <= 0 {
		return nil, errors.New("物理网卡不可用，请重新检测")
	}
	dialer := &net.Dialer{Timeout: dialTimeout}
	dialer.Control = func(network, address string, raw syscall.RawConn) error {
		ipv6 := isIPv6Destination(address)
		var bindErr error
		if err := raw.Control(func(fd uintptr) {
			handle := windows.Handle(fd)
			if ipv6 {
				index := iface.IPv6Index
				if index <= 0 {
					index = iface.Index
				}
				bindErr = setInterfaceOption(handle, windows.IPPROTO_IPV6, ipv6UnicastIf, index, false)
				return
			}
			bindErr = setInterfaceOption(handle, windows.IPPROTO_IP, ipUnicastIf, iface.Index, true)
		}); err != nil {
			return err
		}
		return bindErr
	}
	conn, err := dialer.DialContext(ctx, network, address)
	if err != nil {
		return nil, fmt.Errorf("经物理网卡 %s 连接失败：%w", iface.Name, err)
	}
	return conn, nil
}

// setInterfaceOption passes the interface index with the byte order the option
// expects. IP_UNICAST_IF takes network byte order; IPV6_UNICAST_IF takes host
// byte order. Passing the wrong one is not an error the OS reports: the socket
// is simply bound to a bogus index and every connection fails with WSAEINVAL.
func setInterfaceOption(handle windows.Handle, level, option, index int, networkByteOrder bool) error {
	var raw [4]byte
	if networkByteOrder {
		binary.BigEndian.PutUint32(raw[:], uint32(index))
	} else {
		binary.LittleEndian.PutUint32(raw[:], uint32(index))
	}
	return windows.Setsockopt(handle, int32(level), int32(option), (*byte)(unsafe.Pointer(&raw[0])), int32(len(raw)))
}
