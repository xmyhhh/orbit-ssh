package app

import (
	"context"
	"errors"
	"net"
	"time"

	"orbitssh/src/platform"
)

// connectTimeout bounds a single host connection attempt when the caller does
// not supply a deadline. It mirrors the SSH dial budget.
const connectTimeout = 15 * time.Second

// BypassTUN keeps the SSH transport off a TUN device installed by Clash,
// mihomo or a similar proxy. When it is on, every outbound TCP connection is
// dialed through the physical adapter with an interface binding, so it does
// not enter the tunnel. Direct connections, jump hosts, proxy handshakes and
// remote-forward targets all use this path.
//
// The adapter is resolved per connection instead of cached: switching between
// Wi-Fi and ethernet, a DHCP renewal or plugging a cable all change which
// adapter is right, and a stale index would bind the socket to nothing.
// Resolution is best-effort: a failure keeps the normal dialer so the user can
// still connect, and a notice explains why the option did not apply.

// dialHost opens the outbound TCP connection for a host, a SOCKS5/HTTP proxy
// handshake or a remote-forward target.
func (a *App) dialHost(ctx context.Context, address string) (net.Conn, error) {
	if !a.bypassTUNEnabled() {
		return platform.DialSSH(ctx, address)
	}
	adapter, err := platform.PhysicalAdapter()
	if err != nil {
		a.notifyTUNBypass(err)
		return platform.DialSSH(ctx, address)
	}
	return a.dialBound(ctx, adapter, address)
}

// dialBound resolves hostnames through the adapter's own DNS servers before
// binding the socket. Clash's fake-ip mode answers with 198.18.x.x, which only
// routes into the tunnel, so the system resolver cannot be used on this path.
//
// A name can resolve to several addresses, and a black-holed one must not eat
// the whole connect budget: each candidate gets a slice of the remaining time
// (Go's own dialer would do this with Happy Eyeballs, but the fake-ip filter
// forces the resolution to happen here first).
func (a *App) dialBound(ctx context.Context, adapter platform.PhysicalInterface, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || net.ParseIP(host) != nil {
		return platform.DialSSHPhysical(ctx, adapter, address)
	}
	ips, err := platform.ResolveHost(ctx, adapter, host)
	if err != nil {
		a.notifyTUNBypass(err)
		return platform.DialSSH(ctx, address)
	}
	candidates := usableCandidates(ips)
	if len(candidates) == 0 {
		return nil, errors.New("域名解析只返回了 TUN 虚拟地址，请关闭 Clash 的 fake-ip 模式或改用真实 DNS")
	}
	var lastErr error
	for index, ip := range candidates {
		attemptCtx, cancel := candidateTimeout(ctx, len(candidates)-index)
		conn, dialErr := platform.DialSSHPhysical(attemptCtx, adapter, net.JoinHostPort(ip, port))
		cancel()
		if dialErr == nil {
			return conn, nil
		}
		lastErr = dialErr
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, lastErr
}

// usableCandidates drops addresses a bound socket can never reach: fake-ip
// answers only route back into the tunnel, and an unparsable entry is junk.
func usableCandidates(ips []string) []string {
	candidates := make([]string, 0, len(ips))
	for _, ip := range ips {
		parsed := net.ParseIP(ip)
		if parsed == nil || platform.IsFakeIP(parsed) {
			continue
		}
		candidates = append(candidates, ip)
	}
	return candidates
}

// candidateTimeout splits the remaining connect budget between the addresses
// still untried. A single address keeps the full budget, so a slow but working
// server is not cut off.
func candidateTimeout(ctx context.Context, remaining int) (context.Context, context.CancelFunc) {
	if remaining <= 1 {
		return context.WithCancel(ctx)
	}
	budget := connectTimeout
	if deadline, ok := ctx.Deadline(); ok {
		budget = time.Until(deadline)
	}
	share := budget / time.Duration(remaining)
	if share < 3*time.Second {
		share = 3 * time.Second
	}
	return context.WithTimeout(ctx, share)
}

func (a *App) bypassTUNEnabled() bool {
	if a.store == nil {
		return false
	}
	return a.store.snapshot().Preferences.BypassTUN
}

// notifyTUNBypass surfaces a resolution failure once per burst so a repeated
// connect attempt does not spam the UI with the same toast.
func (a *App) notifyTUNBypass(err error) {
	if err == nil || a.emit == nil {
		return
	}
	a.tunBypassMu.Lock()
	duplicate := a.tunBypassNotice == err.Error()
	a.tunBypassNotice = err.Error()
	a.tunBypassMu.Unlock()
	if duplicate {
		return
	}
	a.emit("ssh:notice", "绕过 TUN 未生效，已按系统路由连接："+err.Error())
}

// TUNBypassStatus reports what the option is currently doing, so the
// preferences dialog can show the adapter instead of silently failing.
type TUNBypassStatus struct {
	Supported bool   `json:"supported"`
	Enabled   bool   `json:"enabled"`
	Adapter   string `json:"adapter"`
	Address   string `json:"address"`
	Error     string `json:"error"`
}

// GetTUNBypassStatus resolves the adapter without changing preferences. It is
// safe to call while the option is off: the UI uses it to preview the target.
func (a *App) GetTUNBypassStatus() TUNBypassStatus {
	status := TUNBypassStatus{}
	if a.store != nil {
		status.Enabled = a.store.snapshot().Preferences.BypassTUN
	}
	adapter, err := platform.PhysicalAdapter()
	if err != nil {
		status.Error = err.Error()
		return status
	}
	status.Supported = true
	status.Adapter = adapter.Name
	status.Address = adapter.Address
	return status
}

// validateTUNBypass rejects enabling the option where it cannot work, so the
// user learns before the first connection instead of after a silent fallback.
func validateTUNBypass(enabled bool) error {
	if !enabled {
		return nil
	}
	if _, err := platform.PhysicalAdapter(); err != nil {
		// Both a platform without binding and a host with only virtual
		// adapters are configuration problems the user cannot switch away, so
		// they are reported as-is; anything else is wrapped for context.
		if errors.Is(err, platform.ErrTUNBypassUnsupported) || errors.Is(err, platform.ErrNoPhysicalAdapter) {
			return err
		}
		return errors.New("无法启用绕过 TUN：" + err.Error())
	}
	return nil
}
