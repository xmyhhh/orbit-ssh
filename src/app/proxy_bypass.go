package app

import (
	"context"
	"net"
)

// dialSSHProxy routes the proxy handshake through the same bypass decision as
// a direct SSH connection, so a SOCKS5 or HTTP proxy on the LAN also stays off
// the TUN device when the option is on.
func (a *App) dialSSHProxy(ctx context.Context, host Host, target string) (net.Conn, error) {
	return dialSSHProxyWith(ctx, host, target, a.dialHost)
}
