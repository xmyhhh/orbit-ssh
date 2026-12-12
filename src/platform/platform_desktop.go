//go:build !android && !androidtest

package platform

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	"github.com/zalando/go-keyring"
)

// ConfigDirectory returns the directory that holds the workspace.
func ConfigDirectory() (string, error) { return os.UserConfigDir() }

// LocalDirectory returns the directory of the current user.
func LocalDirectory() (string, error) { return os.UserHomeDir() }

// ErrCredentialNotFound reports a missing entry in the credential vault.
var ErrCredentialNotFound = keyring.ErrNotFound

// The credential vault is a variable so the tests can replace it.
var (
	GetKeyPassphrase    = func(id string) (string, error) { return keyring.Get(Service, "key:"+id) }
	SetKeyPassphrase    = func(id, value string) error { return keyring.Set(Service, "key:"+id, value) }
	DeleteKeyPassphrase = func(id string) error { return keyring.Delete(Service, "key:"+id) }
	GetLoginPassword    = func(id string) (string, error) { return keyring.Get(Service, "password:"+id) }
	SetLoginPassword    = func(id, value string) error { return keyring.Set(Service, "password:"+id, value) }
	DeleteLoginPassword = func(id string) error { return keyring.Delete(Service, "password:"+id) }
)

// Events returns the function that sends an event to the user interface.
func Events(ctx context.Context) func(string, ...interface{}) {
	return func(name string, args ...interface{}) { runtime.EventsEmit(ctx, name, args...) }
}

// NotifyBackgroundState does nothing on the desktop, where the window keeps
// the process alive on its own.
func NotifyBackgroundState(int) {}

// SelectOpenFile asks the user for a file.
func SelectOpenFile(ctx context.Context, title string) (string, error) {
	return runtime.OpenFileDialog(ctx, runtime.OpenDialogOptions{Title: title, ShowHiddenFiles: true})
}

// SelectDirectory asks the user for a folder.
func SelectDirectory(ctx context.Context) (string, error) {
	return runtime.OpenDirectoryDialog(ctx, runtime.OpenDialogOptions{Title: "选择本地文件夹", ShowHiddenFiles: true})
}

// SelectSaveFile asks the user where a file should be written.
func SelectSaveFile(ctx context.Context, name string) (string, error) {
	return runtime.SaveFileDialog(ctx, runtime.SaveDialogOptions{Title: "保存下载文件", DefaultFilename: name})
}

// DialSSH opens a connection to the given address. A loopback proxy or a
// link-local target is dialed normally; everything else uses the OS route.
func DialSSH(ctx context.Context, address string) (net.Conn, error) {
	return dialUnbound(ctx, address)
}

func dialUnbound(ctx context.Context, address string) (net.Conn, error) {
	return (&net.Dialer{Timeout: 15 * time.Second}).DialContext(ctx, "tcp", address)
}

// DialSSHPhysical opens a connection pinned to a physical adapter, so traffic
// does not enter a TUN device installed by Clash or a similar proxy. Loopback
// and link-local destinations keep the normal dialer: binding those to the
// physical NIC would break a local proxy or a LAN-only address.
func DialSSHPhysical(ctx context.Context, iface PhysicalInterface, address string) (net.Conn, error) {
	if !bypassBindAddress(address) {
		return dialUnbound(ctx, address)
	}
	return dialPhysical(ctx, iface, "tcp", address)
}

// ResolveHost looks up a hostname through the physical adapter's own DNS
// servers. Clash and mihomo TUN install a fake-ip resolver that answers with
// 198.18.x.x; such an address only routes back into the tunnel, so binding it
// to the physical NIC cannot work. The adapter's upstream servers return the
// real address instead.
func ResolveHost(ctx context.Context, iface PhysicalInterface, host string) ([]string, error) {
	if net.ParseIP(host) != nil {
		return []string{host}, nil
	}
	servers := iface.DNSServers
	if len(servers) == 0 {
		return nil, errors.New("物理网卡没有可用的 DNS 服务器")
	}
	var lastErr error
	for _, server := range servers {
		server := net.JoinHostPort(server, "53")
		resolver := &net.Resolver{
			PreferGo: true,
			Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
				// The query must leave through the same adapter, otherwise it
				// re-enters the tunnel and returns fake-ip again. The resolver
				// asks for udp first and retries over tcp on truncation, so the
				// requested network decides the socket type.
				return dialPhysical(ctx, iface, network, server)
			},
		}
		ips, err := resolver.LookupHost(ctx, host)
		if err == nil && len(ips) > 0 {
			return ips, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("域名解析失败")
	}
	return nil, fmt.Errorf("经物理网卡解析 %s 失败：%w", host, lastErr)
}
