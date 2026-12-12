//go:build linux && !android && !androidtest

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

// dialPhysical pins the socket to the interface name with SO_BINDTODEVICE,
// which Linux applies before the routing table is consulted. A tun0 device is
// skipped by the shared selector because it is point-to-point and has no
// hardware address.
func dialPhysical(ctx context.Context, iface PhysicalInterface, network, address string) (net.Conn, error) {
	if iface.Name == "" {
		return nil, errors.New("物理网卡不可用，请重新检测")
	}
	dialer := &net.Dialer{Timeout: dialTimeout}
	dialer.Control = func(network, address string, raw syscall.RawConn) error {
		var bindErr error
		if err := raw.Control(func(fd uintptr) {
			bindErr = unix.SetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE, iface.Name)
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
