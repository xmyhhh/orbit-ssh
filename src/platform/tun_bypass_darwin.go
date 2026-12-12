//go:build darwin && !androidtest

package platform

import (
	"context"
	"errors"
	"fmt"
	"net"
	"syscall"

	"golang.org/x/sys/unix"
)

func platformSupportsTUNBypass() bool { return true }

// dialPhysical pins the socket to the interface index. macOS uses IP_BOUND_IF
// (IPv4) and IPV6_BOUND_IF (IPv6); utun interfaces are skipped by the shared
// selector because they are point-to-point and carry no hardware address.
func dialPhysical(ctx context.Context, iface PhysicalInterface, network, address string) (net.Conn, error) {
	if iface.Index <= 0 {
		return nil, errors.New("物理网卡不可用，请重新检测")
	}
	dialer := &net.Dialer{Timeout: dialTimeout}
	dialer.Control = func(network, address string, raw syscall.RawConn) error {
		ipv6 := isIPv6Destination(address)
		var bindErr error
		if err := raw.Control(func(fd uintptr) {
			if ipv6 {
				bindErr = unix.SetsockoptInt(int(fd), unix.IPPROTO_IPV6, unix.IPV6_BOUND_IF, iface.Index)
				return
			}
			bindErr = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF, iface.Index)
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
