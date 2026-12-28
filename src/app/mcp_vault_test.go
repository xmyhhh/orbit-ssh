package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestMCPVaultUnlockRequestNeedsUserApprovalAndUsesSharedAutoLock(t *testing.T) {
	a, _, _ := vaultTestApp(t)
	if err := a.SavePassword("test-host", "session-only-secret"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetupVault(testMasterPassword); err != nil {
		t.Fatal(err)
	}
	if err := a.LockVault(); err != nil {
		t.Fatal(err)
	}
	requests := make(chan map[string]any, 1)
	a.emit = func(name string, args ...interface{}) {
		if name == "vault:unlock-request" {
			requests <- args[0].(map[string]any)
		}
	}
	done := make(chan mcpToolResult, 1)
	go func() {
		done <- a.callMCPTool("request_vault_unlock", mcpTestArguments(t, map[string]any{
			"reason": "需要已保存的密码登录",
		}))
	}()
	var request map[string]any
	select {
	case request = <-requests:
	case <-time.After(2 * time.Second):
		t.Fatal("unlock request was not queued")
	}
	if request["reason"] != "需要已保存的密码登录" {
		t.Fatalf("unexpected request payload: %+v", request)
	}

	// A wrong password must not resolve the request or consume the approval.
	if err := a.UnlockMCPVaultRequest(request["id"].(string), "wrong password"); err == nil || !strings.Contains(err.Error(), "VAULT_BAD_PASSWORD") {
		t.Fatalf("wrong master password was accepted: %v", err)
	}
	if locked, unlocked, _ := a.vaultStatus(); !locked || unlocked {
		t.Fatalf("vault state after wrong password: configured=%v unlocked=%v", locked, unlocked)
	}
	if len(a.ListMCPVaultUnlocks()) != 1 {
		t.Fatal("wrong password discarded the pending request")
	}

	// The user retries with the right password. The AI call then succeeds and
	// the approve path uses the same 24 hour auto-lock as a manual unlock.
	if err := a.UnlockMCPVaultRequest(request["id"].(string), testMasterPassword); err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-done:
		if result.IsError {
			t.Fatalf("approved unlock request failed: %+v", result)
		}
		var value map[string]any
		if err := json.Unmarshal([]byte(result.Content[0].Text), &value); err != nil {
			t.Fatal(err)
		}
		if value["unlocked"] != true || value["autoLockHours"] != float64(defaultVaultIdle/time.Hour) {
			t.Fatalf("unexpected unlock result: %v", value)
		}
		if lockedAfter, _ := value["lockedAfter"].(float64); lockedAfter <= float64(time.Now().UnixMilli()) {
			t.Fatalf("approved unlock reported no auto-lock deadline: %v", value)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("approved unlock request did not finish")
	}
	status := a.GetVaultStatus()
	if !status.Unlocked || status.AutoLockHours != int(defaultVaultIdle/time.Hour) || status.LockedAfter <= time.Now().UnixMilli() {
		t.Fatalf("unlock status lost the 24 hour auto-lock: %+v", status)
	}
	if remaining := time.Until(time.UnixMilli(status.LockedAfter)); remaining < defaultVaultIdle-time.Minute {
		t.Fatalf("auto-lock deadline is too early: %v", remaining)
	}

	// Shorten the idle timeout to prove the shared timer really locks the
	// vault, without waiting 24 hours. A credential touch restarts the timer.
	a.vaultMu.Lock()
	a.vaultIdleTimeout = 30 * time.Millisecond
	a.touchVaultLocked()
	a.vaultMu.Unlock()
	deadline := time.Now().Add(2 * time.Second)
	for a.GetVaultStatus().Unlocked {
		if time.Now().After(deadline) {
			t.Fatal("vault did not re-lock after the auto-lock timeout")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestMCPVaultUnlockRequestDenied(t *testing.T) {
	a, _, _ := vaultTestApp(t)
	if _, err := a.SetupVault(testMasterPassword); err != nil {
		t.Fatal(err)
	}
	if err := a.LockVault(); err != nil {
		t.Fatal(err)
	}
	requests := make(chan map[string]any, 1)
	a.emit = func(name string, args ...interface{}) {
		if name == "vault:unlock-request" {
			requests <- args[0].(map[string]any)
		}
	}
	done := make(chan mcpToolResult, 1)
	go func() {
		done <- a.callMCPTool("request_vault_unlock", nil)
	}()
	var request map[string]any
	select {
	case request = <-requests:
	case <-time.After(2 * time.Second):
		t.Fatal("unlock request was not queued")
	}
	if err := a.DenyMCPVaultRequest(request["id"].(string)); err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-done:
		if !result.IsError || !strings.Contains(result.Content[0].Text, "拒绝") {
			t.Fatalf("denied request did not fail: %+v", result)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("denied unlock request did not finish")
	}
	if status := a.GetVaultStatus(); status.Unlocked {
		t.Fatal("denied request unlocked the vault")
	}
	if len(a.ListMCPVaultUnlocks()) != 0 {
		t.Fatal("denied request is still listed")
	}
}

func TestMCPVaultUnlockRequestRejectsUnconfiguredVault(t *testing.T) {
	a := testApp(t, "127.0.0.1:22")
	result := a.callMCPTool("request_vault_unlock", nil)
	if !result.IsError || !strings.Contains(result.Content[0].Text, "尚未启用") {
		t.Fatalf("unconfigured vault accepted an unlock request: %+v", result)
	}
}

func TestMCPVaultUnlockRequestReturnsAlreadyUnlockedState(t *testing.T) {
	a, _, _ := vaultTestApp(t)
	if _, err := a.SetupVault(testMasterPassword); err != nil {
		t.Fatal(err)
	}
	a.emit = nil
	result := a.callMCPTool("request_vault_unlock", nil)
	if result.IsError {
		t.Fatalf("already unlocked vault failed the request: %+v", result)
	}
	var value map[string]any
	if err := json.Unmarshal([]byte(result.Content[0].Text), &value); err != nil {
		t.Fatal(err)
	}
	if value["unlocked"] != true || value["alreadyUnlocked"] != true {
		t.Fatalf("unexpected already-unlocked result: %v", value)
	}
	if value["autoLockHours"] != float64(defaultVaultIdle/time.Hour) {
		t.Fatalf("manual unlock is not using the 24 hour auto-lock: %v", value)
	}
	if lockedAfter, _ := value["lockedAfter"].(float64); lockedAfter <= float64(time.Now().UnixMilli()) {
		t.Fatalf("manual unlock reported no auto-lock deadline: %v", value)
	}
	if _, ok := value["leaseHours"]; ok {
		t.Fatalf("manual unlock still reports a separate AI lease: %v", value)
	}
	if len(a.ListMCPVaultUnlocks()) != 0 {
		t.Fatal("already unlocked vault queued a dialog request")
	}
}

func TestMCPVaultUnlockRequestTimesOut(t *testing.T) {
	a, _, _ := vaultTestApp(t)
	if _, err := a.SetupVault(testMasterPassword); err != nil {
		t.Fatal(err)
	}
	if err := a.LockVault(); err != nil {
		t.Fatal(err)
	}
	// Use a short expiry so the real timeout path runs without waiting minutes.
	previous := mcpVaultUnlockTimeout
	mcpVaultUnlockTimeout = 50 * time.Millisecond
	t.Cleanup(func() { mcpVaultUnlockTimeout = previous })
	requests := make(chan map[string]any, 1)
	a.emit = func(name string, args ...interface{}) {
		if name == "vault:unlock-request" {
			requests <- args[0].(map[string]any)
		}
	}
	done := make(chan mcpToolResult, 1)
	go func() {
		done <- a.callMCPTool("request_vault_unlock", nil)
	}()
	var request map[string]any
	select {
	case request = <-requests:
	case <-time.After(2 * time.Second):
		t.Fatal("unlock request was not queued")
	}
	if id, _ := request["id"].(string); id == "" {
		t.Fatalf("unlock request has no id: %+v", request)
	}
	select {
	case result := <-done:
		if !result.IsError || !strings.Contains(result.Content[0].Text, "超时") {
			t.Fatalf("expired request did not fail with a timeout: %+v", result)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expired unlock request did not finish")
	}
	if len(a.ListMCPVaultUnlocks()) != 0 {
		t.Fatal("expired request is still listed")
	}
	if status := a.GetVaultStatus(); status.Unlocked {
		t.Fatal("expired request unlocked the vault")
	}
}

func TestMCPVaultUnlockRequestAllowsOnePendingAtATime(t *testing.T) {
	a, _, _ := vaultTestApp(t)
	if _, err := a.SetupVault(testMasterPassword); err != nil {
		t.Fatal(err)
	}
	if err := a.LockVault(); err != nil {
		t.Fatal(err)
	}
	requests := make(chan map[string]any, 1)
	a.emit = func(name string, args ...interface{}) {
		if name == "vault:unlock-request" {
			requests <- args[0].(map[string]any)
		}
	}
	done := make(chan mcpToolResult, 1)
	go func() {
		done <- a.callMCPTool("request_vault_unlock", nil)
	}()
	var request map[string]any
	select {
	case request = <-requests:
	case <-time.After(2 * time.Second):
		t.Fatal("unlock request was not queued")
	}
	second := a.callMCPTool("request_vault_unlock", nil)
	if !second.IsError || !strings.Contains(second.Content[0].Text, "已有待处理") {
		t.Fatalf("second unlock request was accepted: %+v", second)
	}
	if err := a.DenyMCPVaultRequest(request["id"].(string)); err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-done:
		if !result.IsError {
			t.Fatalf("denied request did not fail: %+v", result)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("denied unlock request did not finish")
	}
}
