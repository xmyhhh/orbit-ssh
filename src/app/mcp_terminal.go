package app

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// read_terminal defaults to a small tail so a routine poll does not spend
	// the whole context window on old output. Explicit max_chars still works
	// up to the hard cap, which keeps the response size bounded.
	mcpTerminalDefaultChars = 8192
	mcpTerminalMaxChars     = 32768
	// The digest travels with every read response, so only the first bytes of
	// the SHA-256 sum are encoded (22 base64url characters).
	mcpTerminalDigestBytes = 16
	// search_terminal_history returns at most a few recent records, each with
	// a short context snippet around the match.
	mcpHistoryDefaultLimit = 5
	mcpHistoryMaxLimit     = 20
	mcpHistorySnippetRunes = 240
	// The snippet keeps some of the text before the match; the rest of the
	// budget shows what follows it.
	mcpHistorySnippetLeadRunes = 80
)

type mcpSessionInfo struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	DefaultName string `json:"defaultName,omitempty"`
	Address     string `json:"address,omitempty"`
	Username    string `json:"username,omitempty"`
	Status      string `json:"status"`
	// Unrestricted is true when the user turned on full consent (完全放行)
	// for this window, so MCP terminal input runs without an approval dialog.
	Unrestricted bool `json:"unrestricted"`
}

type mcpHistoryMatch struct {
	ID             string `json:"id"`
	Title          string `json:"title"`
	Name           string `json:"name,omitempty"`
	Subtitle       string `json:"subtitle"`
	TerminalNumber int    `json:"terminalNumber"`
	UpdatedAt      int64  `json:"updatedAt"`
	Pinned         bool   `json:"pinned"`
	Truncated      bool   `json:"truncated"`
	Snippet        string `json:"snippet"`
}

var (
	ansiOSC  = regexp.MustCompile(`\x1b\][^\x07]*(?:\x07|\x1b\\)`)
	ansiCSI  = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)
	ansiChar = regexp.MustCompile(`\x1b[()][0-2A-Za-z]`)
	ansiEsc  = regexp.MustCompile(`\x1b.`)
)

func (a *App) mcpSessions() []mcpSessionInfo {
	blocked := a.aiAccessSnapshot()
	a.mu.Lock()
	defer a.mu.Unlock()
	sessions := make([]mcpSessionInfo, 0, len(a.sessions)+len(a.localSessions))
	unrestricted := func(id string) bool {
		a.mcpSessionMu.Lock()
		defer a.mcpSessionMu.Unlock()
		return a.mcpUnrestricted[id]
	}
	for id, session := range a.sessions {
		host := session.host
		// A disabled host is hidden from AI listings entirely: its name,
		// address and session ID must not leak to the client.
		if blocked.hosts[host.ID] {
			continue
		}
		sessions = append(sessions, mcpSessionInfo{
			ID: id, Kind: "ssh", Name: effectiveSessionName(session.customName, host.Name), DefaultName: host.Name,
			Address: net.JoinHostPort(host.Address, strconv.Itoa(host.Port)), Username: host.Username, Status: "connected",
			Unrestricted: unrestricted(id),
		})
	}
	for id, session := range a.localSessions {
		kind := "local_shell"
		if strings.HasPrefix(session.name, "WSL") {
			kind = "wsl"
		}
		sessions = append(sessions, mcpSessionInfo{
			ID: id, Kind: kind, Name: effectiveSessionName(session.customName, session.name), DefaultName: session.name,
			Status: "connected", Unrestricted: unrestricted(id),
		})
	}
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].ID < sessions[j].ID })
	return sessions
}

func (a *App) readMCPTerminal(id string, maxChars int) (string, bool, error) {
	output, truncated, _, _, err := a.readMCPTerminalSnapshot(id, maxChars, "")
	return output, truncated, err
}

// readMCPTerminalSnapshot reads the terminal tail and also returns a stable
// digest of the full cleaned output. When ifDigest matches the current digest
// the caller already has this output, so only truncated and digest are
// returned: output is empty and changed is false. Passing an empty ifDigest
// always returns the output (changed is true on the first read). The digest is
// computed from the full cleaned output, not the truncated window, so it stays
// stable while only old output scrolls out of the returned tail.
func (a *App) readMCPTerminalSnapshot(id string, maxChars int, ifDigest string) (string, bool, string, bool, error) {
	if id == "" {
		return "", false, "", false, errors.New("session_id 不能为空")
	}
	if maxChars < 1 {
		maxChars = mcpTerminalDefaultChars
	}
	if maxChars > mcpTerminalMaxChars {
		maxChars = mcpTerminalMaxChars
	}
	if err := a.mcpSessionAccess(id); err != nil {
		return "", false, "", false, err
	}
	a.mu.Lock()
	remote := a.sessions[id]
	local := a.localSessions[id]
	a.mu.Unlock()
	var output []byte
	if remote != nil && remote.output != nil {
		output = remote.output.read()
	} else if local != nil && local.output != nil {
		output = local.output.read()
	} else {
		return "", false, "", false, errors.New("活动终端会话不存在")
	}
	text := redactSecrets(cleanTerminalOutput(string(output)))
	digest := mcpTerminalDigest(text)
	runes := []rune(text)
	truncated := len(runes) > maxChars
	if truncated {
		text = string(runes[len(runes)-maxChars:])
	}
	if ifDigest != "" && ifDigest == digest {
		return "", truncated, digest, false, nil
	}
	return text, truncated, digest, true, nil
}

// waitMCPTerminalOutput waits out the requested budget, then returns the
// terminal tail so run_command can include the output of a short command in
// the same tool call. A PTY has no command boundary or exit status, so this is
// a fixed delay rather than a "settled" heuristic: a command that stays silent
// while it runs would otherwise look finished too early. A caller that needs
// more output can keep polling with read_terminal and the returned digest.
func (a *App) waitMCPTerminalOutput(ctx context.Context, id string, waitMS, maxChars int) (map[string]any, bool) {
	if waitMS > mcpCommandWaitMaxMS {
		waitMS = mcpCommandWaitMaxMS
	}
	if waitMS < 0 {
		waitMS = 0
	}
	if waitMS > 0 {
		timer := time.NewTimer(time.Duration(waitMS) * time.Millisecond)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return map[string]any{"readError": "读取输出已取消", "waitedMs": waitMS}, false
		}
	}
	output, truncated, digest, _, err := a.readMCPTerminalSnapshot(id, maxChars, "")
	if err != nil {
		return map[string]any{"readError": err.Error(), "waitedMs": waitMS}, false
	}
	return map[string]any{"output": output, "truncated": truncated, "digest": digest, "waitedMs": waitMS}, true
}

// mcpTerminalDigest hashes the full cleaned output into a short, URL-safe
// token. Truncating the hash keeps a read_terminal response small while
// remaining a practical change detector.
func mcpTerminalDigest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return base64.RawURLEncoding.EncodeToString(sum[:mcpTerminalDigestBytes])
}

func cleanTerminalOutput(output string) string {
	output = strings.ToValidUTF8(output, "�")
	output = ansiOSC.ReplaceAllString(output, "")
	output = ansiCSI.ReplaceAllString(output, "")
	output = ansiChar.ReplaceAllString(output, "")
	output = ansiEsc.ReplaceAllString(output, "")
	output = strings.ReplaceAll(output, "\r\n", "\n")
	output = strings.ReplaceAll(output, "\r", "\n")
	return strings.Map(func(r rune) rune {
		if r == 0 || (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f {
			return -1
		}
		return r
	}, output)
}

func (a *App) searchMCPTerminalHistory(query, sessionID string, limit int) ([]mcpHistoryMatch, error) {
	if limit <= 0 {
		limit = mcpHistoryDefaultLimit
	}
	if limit > mcpHistoryMaxLimit {
		limit = mcpHistoryMaxLimit
	}
	if len(query) > 256 {
		return nil, errors.New("query 最长为 256 字节")
	}
	blocked := a.aiAccessSnapshot()
	needle := strings.ToLower(strings.TrimSpace(query))
	records := a.terminalHistorySnapshot()
	matches := make([]mcpHistoryMatch, 0, limit)
	for _, record := range records {
		if sessionID != "" && record.ID != sessionID {
			continue
		}
		// History output can be searched by session ID or keyword, so records
		// of a disabled host are omitted rather than merely refused.
		if blocked.recordBlocked(record) {
			continue
		}
		output := redactSecrets(cleanTerminalOutput(record.Output))
		searchable := strings.ToLower(record.Title + "\n" + record.Name + "\n" + record.Subtitle + "\n" + output)
		index := strings.Index(searchable, needle)
		if needle != "" && index < 0 {
			continue
		}
		matches = append(matches, mcpHistoryMatch{
			ID: record.ID, Title: record.Title, Name: record.Name, Subtitle: record.Subtitle,
			TerminalNumber: record.TerminalNumber, UpdatedAt: record.UpdatedAt,
			Pinned: record.Pinned, Truncated: record.Truncated,
			Snippet: mcpHistorySnippet(output, needle),
		})
		if len(matches) == limit {
			break
		}
	}
	return matches, nil
}

// mcpHistorySnippet bounds the text sent for one history record while keeping
// the matched text visible. A query is centered in the snippet; an empty query
// returns the most recent output, which matches the old tail behavior.
func mcpHistorySnippet(output, needle string) string {
	runes := []rune(output)
	if len(runes) <= mcpHistorySnippetRunes {
		return output
	}
	if needle == "" {
		return string(runes[len(runes)-mcpHistorySnippetRunes:])
	}
	index := strings.Index(strings.ToLower(output), needle)
	if index < 0 || index > len(output) {
		return string(runes[len(runes)-mcpHistorySnippetRunes:])
	}
	matchStart := utf8.RuneCountInString(output[:index])
	matchLength := utf8.RuneCountInString(needle)
	if matchLength >= mcpHistorySnippetRunes {
		// The query itself is longer than the budget: show its start rather
		// than dropping it from the snippet entirely.
		end := matchStart + mcpHistorySnippetRunes
		if end > len(runes) {
			end = len(runes)
		}
		return string(runes[matchStart:end])
	}
	matchEnd := matchStart + matchLength
	start := matchStart - mcpHistorySnippetLeadRunes
	if start < 0 {
		start = 0
	}
	end := start + mcpHistorySnippetRunes
	if end < matchEnd {
		// The match is longer than the room left after the lead context,
		// so trim the lead instead of cutting the matched text.
		start = matchEnd - mcpHistorySnippetRunes
		if start < 0 {
			start = 0
		}
		end = matchEnd
	}
	if end > len(runes) {
		end = len(runes)
		start = end - mcpHistorySnippetRunes
		if start < 0 {
			start = 0
		}
	}
	return string(runes[start:end])
}
