import { useEffect, useState } from "react";
import type { FormEvent } from "react";
import { KeyRound } from "lucide-react";
import { backend, errorText } from "../bridge";
import type { MCPVaultUnlockRequest } from "../types";
import { approvalDeadline, isApprovalExpired } from "../mcpApproval";
import { Modal } from "./Modal";

export function MCPVaultUnlockDialog({
  request,
  onClose,
  onDone,
}: {
  request: MCPVaultUnlockRequest;
  onClose: () => void;
  onDone: () => void;
}) {
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const dismiss = () => {
    if (busy) return;
    void backend().DenyMCPVaultRequest(request.id).catch(() => {});
    onClose();
  };

  useEffect(() => {
    const deadline = approvalDeadline(request);
    const timer =
      deadline === undefined
        ? undefined
        : window.setTimeout(
            () => onClose(),
            Math.max(0, deadline - Date.now()),
          );
    // Events can be missed while the window is hidden, so reconcile with the
    // backend instead of leaving a stale dialog on screen.
    let cancelled = false;
    const check = async () => {
      if (isApprovalExpired(request)) {
        onClose();
        return;
      }
      try {
        const pending = await backend().ListMCPVaultUnlocks();
        if (!cancelled && !pending.some((item) => item.id === request.id))
          onClose();
      } catch {
        // A transient bridge failure is not a decision.
      }
    };
    const interval = window.setInterval(() => void check(), 1000);
    window.addEventListener("focus", check);
    return () => {
      cancelled = true;
      clearTimeout(timer);
      clearInterval(interval);
      window.removeEventListener("focus", check);
    };
  }, [request.id, request.createdAt, request.expiresAt]);

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!password) {
      setError("请输入主密码。");
      return;
    }
    setBusy(true);
    setError("");
    try {
      await backend().UnlockMCPVaultRequest(request.id, password);
      onDone();
      onClose();
    } catch (e) {
      setError(errorText(e));
      setBusy(false);
    }
  }

  return (
    <Modal title="AI 请求解锁保管库" onClose={dismiss}>
      <form onSubmit={(e) => void submit(e)}>
        <div className="mcp-command-target">
          <span>来源</span>
          <strong>Orbit SSH 本机 AI 连接</strong>
          <span className="mcp-vault-badge">需要主密码</span>
        </div>
        {request.reason ? (
          <p className="mcp-command-reason">
            <span>AI 说明</span>
            {request.reason}
          </p>
        ) : (
          <p className="mcp-command-reason">
            <span>AI 说明</span>
            需要使用已保存的密码或私钥口令，但保管库当前已锁定。
          </p>
        )}
        <div className="vault-dialog-heading">
          <KeyRound size={22} aria-hidden="true" />
          <span>
            AI 不能读取或输入主密码，只有你的确认才能解锁。解锁后与其他解锁一样闲置 24
            小时后自动锁定，期间使用已保存凭据会重新计时；你也可以随时在偏好设置中立即锁定。
          </span>
        </div>
        <label className="field">
          主密码
          <input
            autoFocus
            type="password"
            autoComplete="current-password"
            disabled={busy}
            value={password}
            onChange={(e) => setPassword(e.currentTarget.value)}
          />
        </label>
        {error && (
          <p role="alert" className="form-error">
            {error}
          </p>
        )}
        <div className="modal-footer">
          <button
            className="button secondary"
            type="button"
            disabled={busy}
            onClick={dismiss}
          >
            拒绝
          </button>
          <button className="button primary" type="submit" disabled={busy}>
            {busy ? "解锁中…" : "解锁"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
