package app

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
)

// AI access can be disabled per saved host. The flag lives in the host record,
// so it survives restarts and follows the server rather than one terminal.
// While it is on, every MCP path refuses to create sessions for that host or
// to read and write anything that belongs to it; manual use from the Orbit SSH
// UI is unaffected.
//
// aiAccessSnapshot is a point-in-time view of blocked hosts. It is read before
// a.mu so callers never nest store.mu inside a.mu (the documented lock order
// is store -> app -> mcpSession).

type aiAccessSnapshot struct {
	hosts     map[string]bool
	addresses map[string]bool
	subtitles map[string]bool
}

func (a *App) aiAccessSnapshot() aiAccessSnapshot {
	snapshot := aiAccessSnapshot{hosts: map[string]bool{}, addresses: map[string]bool{}, subtitles: map[string]bool{}}
	if a.store == nil {
		return snapshot
	}
	a.store.mu.Lock()
	defer a.store.mu.Unlock()
	for _, host := range a.store.state.Hosts {
		if !host.AIDisabled {
			continue
		}
		snapshot.hosts[host.ID] = true
		snapshot.addresses[aiHostAddress(host.Address, host.Port)] = true
		// Terminal history written before hostID existed is matched by the
		// subtitle it stored: user@address:port.
		snapshot.subtitles[strings.ToLower(host.Username+"@"+host.Address+":"+strconv.Itoa(host.Port))] = true
	}
	return snapshot
}

// recordBlocked matches a terminal history record against a blocked host. The
// host ID is authoritative; the subtitle covers records written by older
// builds and by terminals that were opened before the switch was flipped.
func (b aiAccessSnapshot) recordBlocked(record TerminalHistoryRecord) bool {
	if record.HostID != "" {
		return b.hosts[record.HostID]
	}
	return b.subtitles[strings.ToLower(strings.TrimSpace(record.Subtitle))]
}

// aiHostAddress normalizes the target of a saved host so a new host record
// cannot be pointed at a blocked server by spelling the address differently.
func aiHostAddress(address string, port int) string {
	return strings.ToLower(net.JoinHostPort(strings.TrimSpace(address), strconv.Itoa(port)))
}

// hostAIDisabledLocked requires a.store.mu.
func hostAIDisabledLocked(hosts []Host, hostID string) bool {
	for _, host := range hosts {
		if host.ID == hostID {
			return host.AIDisabled
		}
	}
	return false
}

// aiDisabledError explains why an AI operation was refused and points at the
// switch that re-enables it.
func aiDisabledError(host Host) error {
	name := strings.TrimSpace(host.Name)
	if name == "" {
		name = host.Address
	}
	return fmt.Errorf("已对主机“%s”禁用 AI 访问：AI 不能连接或读写这台服务器，请在主机设置的“AI 访问”中重新启用", name)
}

// mcpSessionAccess refuses AI access to a terminal whose host is disabled.
// Local shells and WSL terminals have no saved host, so they always pass. The
// flag is read live, so disabling a host also stops sessions that were already
// open when the switch was flipped, and re-enabling restores them.
func (a *App) mcpSessionAccess(sessionID string) error {
	if sessionID == "" {
		return nil
	}
	blocked := a.aiAccessSnapshot()
	a.mu.Lock()
	remote := a.sessions[sessionID]
	a.mu.Unlock()
	if remote == nil {
		// A missing session is reported by the tool itself with a better hint.
		return nil
	}
	if blocked.hosts[remote.host.ID] {
		return aiDisabledError(remote.host)
	}
	return nil
}

// mcpHostChainBlocked walks the jump chain of a host, so connecting through a
// blocked bastion is refused as well: the bastion would still authenticate and
// carry the AI's traffic.
func (a *App) mcpHostChainBlocked(host Host) error {
	chain, err := a.hostChain(host)
	if err != nil {
		return err
	}
	for _, hop := range chain {
		if hop.AIDisabled {
			return aiDisabledError(hop)
		}
	}
	return nil
}

// SetHostAIDisabled turns AI access for one saved host on or off. Disabling
// also revokes full consent for that host's open terminals and cancels
// commands already waiting for approval, so a dialog opened before the switch
// cannot execute afterwards.
func (a *App) SetHostAIDisabled(hostID string, disabled bool) error {
	if err := a.ready(); err != nil {
		return err
	}
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return errors.New("主机不存在，请刷新后重试")
	}
	a.store.mu.Lock()
	index := -1
	for i := range a.store.state.Hosts {
		if a.store.state.Hosts[i].ID == hostID {
			index = i
			break
		}
	}
	if index < 0 {
		a.store.mu.Unlock()
		return errors.New("主机不存在，请刷新后重试")
	}
	previous := a.store.state.Hosts[index].AIDisabled
	if previous == disabled {
		a.store.mu.Unlock()
		return nil
	}
	a.store.state.Hosts[index].AIDisabled = disabled
	if err := a.store.persistLocked(); err != nil {
		a.store.state.Hosts[index].AIDisabled = previous
		a.store.mu.Unlock()
		return err
	}
	if disabled {
		// Lock order: store -> app -> mcpSession, then store -> mcpCommand.
		a.mu.Lock()
		affected := make([]string, 0, len(a.sessions))
		for id, session := range a.sessions {
			if session.host.ID == hostID {
				affected = append(affected, id)
			}
		}
		for _, id := range affected {
			a.setSessionMCPUnrestrictedLocked(id, false)
		}
		a.mu.Unlock()
		a.cancelMCPCommandsForSessionsLocked(affected, errors.New("主机的 AI 访问已禁用"))
	}
	a.store.mu.Unlock()
	return nil
}
