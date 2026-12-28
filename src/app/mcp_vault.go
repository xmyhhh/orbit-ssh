package app

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"
	"time"
)

// The AI cannot read the master password and cannot unlock the vault itself.
// When a saved-credential operation returns VAULT_LOCKED, the AI may call the
// request_vault_unlock tool: Orbit SSH then asks the user for the master
// password in a dialog. An approved unlock uses the same shared auto-lock
// timer as a manual unlock, so the AI does not have to ask again on every idle
// timeout.

// mcpVaultUnlockTimeout bounds how long an AI call waits for the user. It is a
// variable only so tests can use a short expiry instead of waiting five
// minutes; production code never changes it.
var mcpVaultUnlockTimeout = 5 * time.Minute

type mcpVaultUnlockRequest struct {
	id      string
	reason  string
	created time.Time
	app     *App
	decided chan error
	ctx     context.Context
	cancel  context.CancelCauseFunc
}

var (
	mcpVaultMu             sync.Mutex
	mcpPendingVaultUnlocks = map[string]*mcpVaultUnlockRequest{}
)

func (a *App) vaultStatus() (configured, unlocked bool, lockedAfter int64) {
	a.vaultMu.Lock()
	defer a.vaultMu.Unlock()
	unlocked = a.vaultKey != nil
	configured = a.vaultConfigured
	if unlocked && a.vaultIdleTimeout > 0 && !a.vaultLastUsed.IsZero() {
		lockedAfter = a.vaultLastUsed.Add(a.vaultIdleTimeout).UnixMilli()
	}
	return configured, unlocked, lockedAfter
}

// requestMCPVaultUnlock blocks the AI call until the user approves, denies, or
// the request expires. The password is only ever entered in the WebView; this
// function never sees or transports it.
func (a *App) requestMCPVaultUnlock(ctx context.Context, reason string) (map[string]any, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	configured, unlocked, lockedAfter := a.vaultStatus()
	if !configured {
		return nil, errVaultNotConfigured
	}
	if unlocked {
		// Manual and AI-approved unlocks now share the same auto-lock timer, so
		// report the actual deadline instead of inventing a separate lease.
		status := a.GetVaultStatus()
		result := map[string]any{
			"unlocked": true, "alreadyUnlocked": true,
			"autoLockHours": status.AutoLockHours,
		}
		if lockedAfter > 0 {
			result["lockedAfter"] = lockedAfter
		}
		return result, nil
	}
	if a.emit == nil {
		return nil, errors.New("请先打开 Orbit SSH 应用界面")
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	request := &mcpVaultUnlockRequest{
		id: "vault-" + rand.Text(), reason: reason, created: time.Now(),
		app: a, decided: make(chan error, 1), ctx: ctx, cancel: cancel,
	}
	mcpVaultMu.Lock()
	if len(mcpPendingVaultUnlocks) >= 1 {
		mcpVaultMu.Unlock()
		return nil, errors.New("已有待处理的解锁请求，请等待用户在 Orbit SSH 中响应")
	}
	mcpPendingVaultUnlocks[request.id] = request
	mcpVaultMu.Unlock()
	defer func() {
		mcpVaultMu.Lock()
		delete(mcpPendingVaultUnlocks, request.id)
		mcpVaultMu.Unlock()
		// Close a dialog that is still visible after timeout or cancellation.
		if a.emit != nil {
			a.emit("vault:unlock-decided", map[string]any{"id": request.id})
		}
	}()
	a.emit("vault:unlock-request", map[string]any{
		"id": request.id, "reason": reason,
		"createdAt": request.created.UnixMilli(),
		"expiresAt": request.created.Add(mcpVaultUnlockTimeout).UnixMilli(),
	})
	// The unlock needs the master password, so a system notification cannot
	// approve it. Bring the window forward instead, where the dialog is visible.
	go a.showFromTray()
	select {
	case err := <-request.decided:
		if err != nil {
			return nil, err
		}
	case <-time.After(time.Until(request.created.Add(mcpVaultUnlockTimeout))):
		return nil, errors.New("等待用户解锁超时")
	case <-ctx.Done():
		if cause := context.Cause(ctx); cause != nil {
			return nil, errors.New("解锁请求已取消：" + cause.Error())
		}
		return nil, errors.New("解锁请求已取消")
	}
	_, unlocked, lockedAfter = a.vaultStatus()
	if !unlocked {
		return nil, errors.New("保管库已解锁但随即锁定，请重试")
	}
	status := a.GetVaultStatus()
	return map[string]any{
		"unlocked": true, "autoLockHours": status.AutoLockHours,
		"lockedAfter": lockedAfter,
	}, nil
}

// UnlockMCPVaultRequest is called by the WebView after the user typed the
// master password into the unlock-request dialog. A wrong password leaves the
// request pending so the user can retry without the AI asking again.
func (a *App) UnlockMCPVaultRequest(id, password string) error {
	if password == "" {
		return errors.New("请输入主密码")
	}
	mcpVaultMu.Lock()
	request := mcpPendingVaultUnlocks[id]
	if request == nil || request.app != a {
		mcpVaultMu.Unlock()
		return errors.New("解锁请求不存在或已处理")
	}
	if request.ctx != nil && request.ctx.Err() != nil {
		mcpVaultMu.Unlock()
		return errors.New("解锁请求已取消")
	}
	if !time.Now().Before(request.created.Add(mcpVaultUnlockTimeout)) {
		mcpVaultMu.Unlock()
		a.denyMCPVaultRequest(id, errors.New("解锁请求已超时"))
		return errors.New("解锁请求已超时")
	}
	mcpVaultMu.Unlock()
	// Argon2id runs outside the request lock so a concurrent deny or timeout
	// can still finish. On success the request is claimed exactly once below.
	// This uses the normal unlock path so the same 24 hour auto-lock timer
	// applies to AI-approved and manual unlocks.
	if err := a.UnlockVault(password); err != nil {
		return err
	}
	mcpVaultMu.Lock()
	current := mcpPendingVaultUnlocks[id]
	claimed := current == request
	if claimed {
		delete(mcpPendingVaultUnlocks, id)
		request.decided <- nil
	}
	mcpVaultMu.Unlock()
	if !claimed {
		return errors.New("解锁请求已超时或被取消，但保管库现已解锁")
	}
	return nil
}

// DenyMCPVaultRequest dismisses the dialog without unlocking.
func (a *App) DenyMCPVaultRequest(id string) error {
	return a.denyMCPVaultRequest(id, errors.New("用户拒绝了解锁请求"))
}

func (a *App) denyMCPVaultRequest(id string, reason error) error {
	mcpVaultMu.Lock()
	defer mcpVaultMu.Unlock()
	request := mcpPendingVaultUnlocks[id]
	if request == nil || request.app != a {
		return errors.New("解锁请求不存在或已处理")
	}
	delete(mcpPendingVaultUnlocks, id)
	request.decided <- reason
	return nil
}

// ListMCPVaultUnlocks lets the WebView reconcile a request that arrived while
// its events were suspended (hidden window, reload, focus change).
func (a *App) ListMCPVaultUnlocks() []map[string]any {
	mcpVaultMu.Lock()
	defer mcpVaultMu.Unlock()
	requests := make([]map[string]any, 0, len(mcpPendingVaultUnlocks))
	for _, request := range mcpPendingVaultUnlocks {
		if request.app != a {
			continue
		}
		requests = append(requests, map[string]any{
			"id": request.id, "reason": request.reason,
			"createdAt": request.created.UnixMilli(),
			"expiresAt": request.created.Add(mcpVaultUnlockTimeout).UnixMilli(),
		})
	}
	return requests
}
