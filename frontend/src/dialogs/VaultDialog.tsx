import { useState } from "react";
import type { FormEvent } from "react";
import { KeyRound } from "lucide-react";
import { backend, errorText } from "../bridge";
import { Modal } from "./Modal";

export type VaultDialogMode = "setup" | "unlock" | "change";

export function VaultDialog({
  mode,
  onClose,
  onDone,
}: {
  mode: VaultDialogMode;
  onClose: () => void;
  onDone: (notice?: string) => void;
}) {
  const [password, setPassword] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const needsNewPassword = mode !== "unlock";
  const title =
    mode === "setup"
      ? "启用加密保管库"
      : mode === "change"
        ? "修改主密码"
        : "解锁凭据保管库";
  const action =
    mode === "setup" ? "启用并迁移" : mode === "change" ? "更新主密码" : "解锁";
  const hint =
    mode === "setup"
      ? "启用后，已保存的密码和私钥口令会迁移到加密文件，并从系统凭据库删除。主密码不会保存，忘记后无法恢复；建议使用 4 个以上随机单词组成的长口令。"
      : mode === "change"
        ? "修改后会立即使用新主密码，旧主密码不再有效。忘记新主密码将无法恢复保管库。"
        : "主密码只在本机用于解密，不会发送到网络。";

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      if (needsNewPassword) {
        if (newPassword.length < 10)
          throw new Error("主密码至少需要 10 个字符。");
        if (newPassword !== confirm) throw new Error("两次输入的主密码不一致。");
      }
      if (mode === "setup") {
        const result = await backend().SetupVault(newPassword);
        const summary = `已启用加密保管库，迁移 ${result.migrated} 条凭据。`;
        onDone(result.warning ? `${summary} ${result.warning}` : summary);
      } else if (mode === "change") {
        await backend().ChangeVaultPassword(password, newPassword);
        onDone("主密码已更新。");
      } else {
        await backend().UnlockVault(password);
        onDone("凭据保管库已解锁。");
      }
      onClose();
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal title={title} onClose={onClose}>
      <form onSubmit={(e) => void submit(e)}>
        <div className="vault-dialog-heading">
          <KeyRound size={22} aria-hidden="true" />
          <span>{hint}</span>
        </div>
        {mode === "change" && (
          <label className="field">
            当前主密码
            <input
              autoFocus
              type="password"
              autoComplete="current-password"
              disabled={busy}
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          </label>
        )}
        {mode === "unlock" && (
          <label className="field">
            主密码
            <input
              autoFocus
              type="password"
              autoComplete="current-password"
              disabled={busy}
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          </label>
        )}
        {needsNewPassword && (
          <>
            <label className="field">
              {mode === "change" ? "新主密码" : "主密码"}
              <input
                autoFocus={mode === "setup"}
                type="password"
                autoComplete="new-password"
                disabled={busy}
                value={newPassword}
                onChange={(e) => setNewPassword(e.target.value)}
              />
            </label>
            <label className="field">
              确认主密码
              <input
                type="password"
                autoComplete="new-password"
                disabled={busy}
                value={confirm}
                onChange={(e) => setConfirm(e.target.value)}
              />
            </label>
          </>
        )}
        {error && (
          <p className="form-error" role="alert">
            {error}
          </p>
        )}
        <div className="modal-footer">
          <button className="button secondary" type="button" onClick={onClose}>
            取消
          </button>
          <button className="button primary" type="submit" disabled={busy}>
            {busy ? "处理中…" : action}
          </button>
        </div>
      </form>
    </Modal>
  );
}
