package app

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"orbitssh/src/autostart"
	"orbitssh/src/mcp"
	"orbitssh/src/platform"
)

type App struct {
	ctx              context.Context
	store            *Store
	storeErr         error
	mu               sync.Mutex
	sessions         map[string]*remoteSession
	localSessions    map[string]*localSession
	pending          map[string]context.CancelFunc
	closing          bool
	shutdownOnce     sync.Once
	shutdownDone     chan struct{}
	forwardMu        sync.Mutex
	forwards         map[string]*hostForwarding
	emit             func(string, ...interface{})
	transferMu       sync.Mutex
	transfers        []*transferJob
	transferRuns     map[string]bool
	fileEditMu       sync.Mutex
	editorDraftHosts map[string]string
	dirtyEditors     map[string]bool
	tray             trayState
	updates          updateState
	desktop          bool
	lifecycleMu      sync.Mutex
	lifecycleStop    func()
	lifecycleDone    bool
	// notifyDecided resolves a decision taken on a system notification
	// banner; it stays nil on starts that never wired the notify package.
	notifyDecided   func(requestID string, approved bool) error
	mcpMu           sync.Mutex
	mcpServer       *http.Server
	mcpListener     net.Listener
	mcpPort         int
	mcpToken        string
	mcpError        string
	mcpConnections  map[string]*mcpConnectionRequest
	mcpSessionMu    sync.Mutex
	mcpUnrestricted map[string]bool
	// tunBypassMu guards the last bypass notice so a repeated failure does not
	// spam the UI.
	tunBypassMu       sync.Mutex
	tunBypassNotice   string
	historyMu         sync.RWMutex
	historyDir        string
	history           map[string]TerminalHistoryRecord
	historyChanges    map[string]terminalHistoryChange
	historyDeleted    map[string]bool
	historyRevision   uint64
	historyTimer      *time.Timer
	historyLoadError  string
	historyStoreError string
	historyPersistMu  sync.Mutex
	// credentialAuditMu guards the saved-credential use log. It is kept
	// separate from the terminal history so a failed audit write never blocks
	// a connection.
	credentialAuditMu    sync.Mutex
	credentialAuditPath  string
	credentialAudit      []CredentialAuditEntry
	credentialAuditError string
	// vaultMu guards the optional master-password vault. When configured, the
	// derived key and decrypted entries live only in memory while unlocked.
	vaultMu          sync.Mutex
	vaultPath        string
	vaultKey         []byte
	vaultSalt        []byte
	vaultKDFTime     uint32
	vaultKDFMemory   uint32
	vaultKDFThreads  uint8
	vaultData        map[string]string
	vaultConfigured  bool
	vaultLastUsed    time.Time
	vaultTimer       *time.Timer
	vaultIdleTimeout time.Duration
}

func NewApp() *App {
	return &App{
		sessions: map[string]*remoteSession{}, pending: map[string]context.CancelFunc{},
		shutdownDone:    make(chan struct{}),
		mcpConnections:  map[string]*mcpConnectionRequest{},
		mcpUnrestricted: map[string]bool{},
		history:         map[string]TerminalHistoryRecord{}, historyChanges: map[string]terminalHistoryChange{}, historyDeleted: map[string]bool{},
		vaultIdleTimeout: defaultVaultIdle,
	}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.emit = platform.Events(ctx)
	dir, err := platform.ConfigDirectory()
	if err != nil {
		a.storeErr = err
		return
	}
	a.store, a.storeErr = openStore(filepath.Join(dir, "OrbitSSH", "workspace.json"))
	if a.storeErr != nil {
		return
	}
	dataDir := filepath.Dir(a.store.path)
	a.historyDir = filepath.Join(dataDir, "terminal-history")
	if err := a.loadTerminalHistory(); err != nil {
		a.historyLoadError = err.Error()
	}
	a.credentialAuditPath = filepath.Join(dataDir, "credential-audit.json")
	if err := a.loadCredentialAudit(); err != nil {
		a.credentialAuditError = err.Error()
	}
	a.vaultPath = filepath.Join(dataDir, "credential-vault.json")
	if _, err := os.Stat(a.vaultPath); err == nil {
		a.vaultConfigured = true
	}
	var tokenErr error
	a.mcpToken, tokenErr = mcp.LoadOrCreateToken(filepath.Join(dataDir, "mcp-token"))
	if tokenErr != nil {
		a.mcpError = tokenErr.Error()
	}
}

func (a *App) ready() error {
	if a.storeErr != nil {
		return a.storeErr
	}
	if a.store == nil {
		return errors.New("工作空间尚未初始化")
	}
	return nil
}

func (a *App) LoadState() (State, error) {
	if err := a.ready(); err != nil {
		return State{}, err
	}
	return a.store.snapshot(), nil
}

func (a *App) SaveHost(h Host) error {
	if err := a.ready(); err != nil {
		return err
	}
	return a.store.saveHost(h)
}

func (a *App) DeleteHost(id string) error {
	if err := a.ready(); err != nil {
		return err
	}
	a.store.mu.Lock()
	defer a.store.mu.Unlock()
	old := a.store.state.Hosts
	filtered := []Host{}
	for _, h := range old {
		if h.ID == id {
			continue
		}
		// A deleted host must not leave dangling jump references behind.
		if h.JumpHostID == id {
			h.JumpHostID = ""
		}
		filtered = append(filtered, h)
	}
	a.store.state.Hosts = filtered
	if err := a.store.persistLocked(); err != nil {
		a.store.state.Hosts = old
		return err
	}
	return nil
}

func (a *App) ReorderHosts(ids []string) error {
	if err := a.ready(); err != nil {
		return err
	}
	return a.store.reorderHosts(ids)
}

func (a *App) SavePreferences(p Preferences) error {
	if err := a.ready(); err != nil {
		return err
	}
	if p.Theme != "light" && p.Theme != "dark" && p.Theme != "system" {
		return errors.New("无效的主题")
	}
	if p.HostLayout == "" {
		p.HostLayout = "grid"
	}
	if p.HostLayout != "grid" && p.HostLayout != "list" {
		return errors.New("无效的主机视图")
	}
	if p.FontSize < 11 || p.FontSize > 22 {
		return errors.New("终端字号范围为 11–22")
	}
	if p.LineHeight == 0 {
		p.LineHeight = 1.35
	}
	if p.LineHeight != 1.2 && p.LineHeight != 1.35 && p.LineHeight != 1.5 {
		return errors.New("请选择有效的终端行距")
	}
	if p.TerminalHistoryLimit == 0 {
		p.TerminalHistoryLimit = 20
	}
	if p.TerminalHistoryLimit < 1 || p.TerminalHistoryLimit > 100 {
		return errors.New("终端历史上限范围为 1–100")
	}
	if p.MCPPort < 1024 || p.MCPPort > 65535 {
		return errors.New("MCP 端口范围为 1024–65535")
	}
	if !p.MCPEnabled || !p.MCPAllowTerminalInput {
		p.MCPAllowDirectCommands = false
	}
	if !p.MCPEnabled || !p.MCPAllowConnections {
		p.MCPAllowSavedPasswords = false
	}
	p.MCPFileTransferDir = strings.TrimSpace(p.MCPFileTransferDir)
	if p.MCPFileTransferDir != "" && !filepath.IsAbs(p.MCPFileTransferDir) {
		return errors.New("MCP 文件传输目录必须是绝对路径")
	}
	if !p.MCPEnabled || !p.MCPAllowFileAccess {
		p.MCPAllowFileTransfer = false
	}
	if p.MCPAllowFileTransfer && p.MCPFileTransferDir == "" {
		return errors.New("请先选择 MCP 文件传输目录")
	}
	if p.KeepAliveSeconds < 0 || p.KeepAliveSeconds > 300 {
		return errors.New("保活间隔范围为 0–300 秒")
	}
	if err := validateTUNBypass(p.BypassTUN); err != nil {
		return err
	}
	normalizeWindowShortcuts(&p.Shortcuts)
	a.store.mu.Lock()
	old := a.store.state.Preferences
	a.store.state.Preferences = p
	if err := a.store.persistLocked(); err != nil {
		a.store.state.Preferences = old
		a.store.mu.Unlock()
		return err
	}
	if (old.MCPEnabled && !p.MCPEnabled) || (old.MCPAllowTerminalInput && !p.MCPAllowTerminalInput) {
		// Invalidate under the preference lock so a request cannot queue
		// between observing the old authorization and this revocation.
		a.store.mcpInputRevision++
		a.invalidateMCPCommandsLocked()
		// Revoking either base permission also forgets per-session consent, so
		// re-enabling input later cannot silently restore an old grant.
		a.mcpSessionMu.Lock()
		clear(a.mcpUnrestricted)
		a.mcpSessionMu.Unlock()
	}
	a.store.mu.Unlock()
	launchChanged := old.LaunchAtLogin != p.LaunchAtLogin
	if a.desktop && launchChanged {
		// The workspace write above makes the UI preference durable first. An
		// OS failure then rolls both sides back, so the next startup cannot
		// resurrect the requested state.
		if err := autostart.Set(p.LaunchAtLogin); err != nil {
			rollbackErr := autostart.Set(old.LaunchAtLogin)
			a.store.mu.Lock()
			a.store.state.Preferences = old
			persistErr := a.store.persistLocked()
			a.store.mu.Unlock()
			return errors.Join(err, persistErr, rollbackErr)
		}
	}
	if a.desktop {
		if err := a.configureMCP(p); err != nil {
			var rollbackErr error
			if launchChanged {
				rollbackErr = autostart.Set(old.LaunchAtLogin)
			}
			a.store.mu.Lock()
			a.store.state.Preferences = old
			persistErr := a.store.persistLocked()
			a.store.mu.Unlock()
			_ = a.configureMCP(old)
			if persistErr != nil {
				return errors.Join(err, persistErr, rollbackErr)
			}
			if rollbackErr != nil {
				return errors.Join(err, rollbackErr)
			}
			return err
		}
	}
	return nil
}

func (a *App) SelectKeyFile() (string, error) {
	return platform.SelectOpenFile(a.ctx, "选择 SSH 私钥文件")
}

func (a *App) SelectXAuthorityFile() (string, error) {
	return platform.SelectOpenFile(a.ctx, "选择 Xauthority 文件")
}

func (a *App) DataDirectory() (string, error) {
	if err := a.ready(); err != nil {
		return "", err
	}
	return filepath.Dir(a.store.path), nil
}

func (a *App) beforeClose(ctx context.Context) bool {
	return a.requestClose(ctx, false)
}

// terminateNative distinguishes explicit native Quit from OS end-session.
// Shutdown/logout is not cancellable by close-to-tray or a modal confirmation:
// drafts are persisted continuously, and remote files are never auto-uploaded.
func (a *App) terminateNative(system bool) bool {
	if system {
		a.tray.mu.Lock()
		a.tray.systemEnding = true
		a.tray.nativeTerminating = true
		a.tray.exiting = true
		a.tray.mu.Unlock()
	} else if a.requestClose(a.ctx, true) {
		return false
	}
	// AppKit/Windows may terminate without returning through Wails. Finish
	// bounded cleanup before sending the native acknowledgement.
	a.shutdown(a.ctx)
	return true
}

func (a *App) requestClose(ctx context.Context, terminating bool) bool {
	// Committed system exit must not wait for workspace persistence, whose
	// mutex may be held across a stalled fsync. Check before any snapshot.
	a.tray.mu.Lock()
	ending := a.tray.systemEnding
	a.tray.mu.Unlock()
	if ending {
		return false
	}
	closeToTray := a.store != nil && a.store.snapshot().Preferences.CloseToTray
	a.tray.mu.Lock()
	if a.tray.systemEnding {
		a.tray.mu.Unlock()
		return false
	}
	if a.tray.nativeTerminating {
		a.tray.mu.Unlock()
		return true
	}
	if a.tray.exiting {
		a.tray.nativeTerminating = terminating
		a.tray.mu.Unlock()
		return false
	}
	if a.tray.prompting {
		a.tray.mu.Unlock()
		return true
	}
	requested := terminating || a.tray.quitRequested
	a.tray.quitRequested = false
	if !requested && closeToTray && a.tray.ready && !a.tray.stopped && a.tray.hideWindow != nil {
		hide := a.tray.hideWindow
		a.tray.mu.Unlock()
		hide()
		return true
	}
	a.tray.prompting = true
	a.tray.nativeTerminating = terminating
	show := a.tray.showWindow
	a.tray.mu.Unlock()
	if terminating && show != nil {
		show()
	}
	blocked := a.confirmExit(ctx)
	a.tray.mu.Lock()
	a.tray.prompting = false
	if a.tray.systemEnding {
		blocked = false
	} else if blocked {
		a.tray.nativeTerminating = false
	}
	if requested && !blocked {
		a.tray.exiting = true
	}
	a.tray.mu.Unlock()
	return blocked
}

func (a *App) confirmExit(ctx context.Context) bool {
	a.mu.Lock()
	count := len(a.sessions) + len(a.localSessions) + len(a.pending)
	dirty := len(a.dirtyEditors) > 0
	a.mu.Unlock()
	if dirty {
		confirmed, err := confirmAction(ctx, "仍有未保存的文件", "仍有未保存到服务器的修改。退出会断开所有连接，不会自动上传文件；仅已成功写入本机的恢复草稿可在下次打开同一文件时恢复。", "保留本地草稿并退出")
		return err != nil || !confirmed
	}
	if a.store == nil || count == 0 || !a.store.snapshot().Preferences.ConfirmClose {
		return false
	}
	confirmed, err := confirmAction(ctx, "退出 Orbit SSH？", "仍有终端会话，退出应用将结束这些会话。", "结束并退出")
	return err != nil || !confirmed
}

func (a *App) SetEditorDirty(id string, dirty bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.dirtyEditors == nil {
		a.dirtyEditors = map[string]bool{}
	}
	if dirty {
		a.dirtyEditors[id] = true
	} else {
		delete(a.dirtyEditors, id)
	}
}

// shutdownBudget stays below Windows' normal end-session deadline and logind's
// usual delay-inhibitor budget. A stalled transport/disk must not block the OS.
const shutdownBudget = 3 * time.Second

func (a *App) shutdown(_ context.Context) {
	a.shutdownOnce.Do(func() {
		// Mark closing before doing I/O so new/late connections cannot escape
		// the resource snapshot taken by shutdownResources.
		a.mu.Lock()
		a.closing = true
		a.mu.Unlock()
		go func() {
			defer close(a.shutdownDone)
			if !waitForCleanup(shutdownBudget, a.shutdownResources) {
				log.Printf("Shutdown cleanup exceeded %s; allowing system exit", shutdownBudget)
			}
		}()
	})
	<-a.shutdownDone
}

func waitForCleanup(budget time.Duration, cleanup func()) bool {
	done := make(chan struct{})
	go func() { defer close(done); cleanup() }()
	timer := time.NewTimer(budget)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}

func (a *App) shutdownResources() {
	// Flush local history and stop services independently of slow remote closes.
	var workers sync.WaitGroup
	for _, cleanup := range []func(){a.flushTerminalHistory, a.stopMCP, a.stopTray, a.lockVault} {
		workers.Add(1)
		go func(fn func()) { defer workers.Done(); fn() }(cleanup)
	}
	if a.store != nil {
		a.store.mu.Lock()
		a.store.mcpInputRevision++
		a.invalidateMCPCommandsLocked()
		a.store.mu.Unlock()
	}
	a.transferMu.Lock()
	for _, job := range a.transfers {
		job.cancel()
	}
	a.transferMu.Unlock()
	a.mu.Lock()
	a.closing = true
	sessions := a.sessions
	locals := a.localSessions
	pending := a.pending
	mcpConnections := a.mcpConnections
	a.sessions = map[string]*remoteSession{}
	a.localSessions = map[string]*localSession{}
	a.pending = map[string]context.CancelFunc{}
	a.mcpConnections = map[string]*mcpConnectionRequest{}
	a.mcpSessionMu.Lock()
	a.mcpUnrestricted = map[string]bool{}
	a.mcpSessionMu.Unlock()
	a.mu.Unlock()
	for _, request := range mcpConnections {
		request.cancel()
	}
	for _, cancel := range pending {
		cancel()
	}
	for _, s := range sessions {
		workers.Add(1)
		go func(s *remoteSession) { defer workers.Done(); s.close() }(s)
	}
	for _, s := range locals {
		workers.Add(1)
		go func(s *localSession) { defer workers.Done(); s.close() }(s)
	}
	workers.Wait()
	a.syncBackgroundState()
}

// syncBackgroundState reports the number of live sessions to the host so a
// mobile build can keep the engine alive in the background.
func (a *App) syncBackgroundState() {
	a.mu.Lock()
	count := len(a.sessions) + len(a.localSessions)
	closing := a.closing
	a.mu.Unlock()
	if closing {
		// The engine is going away, the host stops the service on its own.
		return
	}
	platform.NotifyBackgroundState(count)
}
