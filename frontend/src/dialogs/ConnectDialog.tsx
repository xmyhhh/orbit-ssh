import { useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import {
  ChevronRight,
  Eye,
  EyeOff,
  Fingerprint,
  ShieldAlert,
  ShieldCheck,
  ShieldOff,
  TerminalSquare,
} from "lucide-react";
import type { Credentials, Host } from "../types";
import { backend, errorText, isDesktop } from "../bridge";
import { Modal } from "./Modal";

export function ConnectDialog({
  host,
  jumpHost,
  reconnecting = false,
  onConnect,
  onClose,
}: {
  host: Host;
  jumpHost?: Host;
  reconnecting?: boolean;
  onConnect: (
    host: Host,
    credentials: Credentials,
    fingerprint: string,
  ) => Promise<void>;
  onClose: () => void;
}) {
  const [credentials, setCredentials] = useState<Credentials>({
    password: "",
    passphrase: "",
    jumpPassword: "",
    jumpPassphrase: "",
    rememberKey: true,
    // Undefined means "neither save nor clear": a new password is only stored
    // after the user opts in, and an existing saved password is left untouched.
  });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [fingerprint, setFingerprint] = useState("");
  const [changedKeys, setChangedKeys] = useState<{
    previous: string;
    current: string;
  } | null>(null);
  const [hasSavedPassword, setHasSavedPassword] = useState(false);
  const [jumpHasSavedPassword, setJumpHasSavedPassword] = useState(false);
  const [checkingPassword, setCheckingPassword] = useState(
    (host.authType === "password" ||
      jumpHost?.authType === "password") &&
      isDesktop(),
  );
  const [showPassword, setShowPassword] = useState(false);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    let current = true;
    let timer: number | undefined;
    async function prepare() {
      let targetSaved = false;
      let jumpSaved = false;
      try {
        if (host.authType === "password" && isDesktop())
          targetSaved = await backend().HasSavedPassword(host.id);
        if (jumpHost?.authType === "password" && isDesktop())
          jumpSaved = await backend().HasSavedPassword(jumpHost.id);
      } catch (e) {
        if (current) {
          setCheckingPassword(false);
          setError(errorText(e));
        }
        return;
      }
      if (!current) return;
      setHasSavedPassword(targetSaved);
      setJumpHasSavedPassword(jumpSaved);
      setCheckingPassword(false);
      const needsPassword = host.authType === "password" && !targetSaved;
      const needsJumpPassword =
        jumpHost?.authType === "password" && !jumpSaved;
      if (needsPassword || needsJumpPassword) return;
      timer = requestAnimationFrame(() => {
        if (current) void connect();
      });
    }
    void prepare();
    return () => {
      mounted.current = false;
      current = false;
      if (timer !== undefined) cancelAnimationFrame(timer);
    };
  }, []);
  async function connect(e?: FormEvent, accepted = "") {
    e?.preventDefault();
    setBusy(true);
    setError("");
    setChangedKeys(null);
    try {
      await onConnect(host, credentials, accepted);
      if (!mounted.current) return;
      setCredentials({ password: "", passphrase: "" });
      onClose();
    } catch (e) {
      if (!mounted.current) return;
      const message = errorText(e);
      const unknown = message.match(
        /HOST_KEY_UNKNOWN\|(SHA256:[A-Za-z0-9+/=]+)/,
      );
      const changed = message.match(
        /HOST_KEY_CHANGED\|(SHA256:[A-Za-z0-9+/=]+)\|(SHA256:[A-Za-z0-9+/=]+)(\|跳板机 (.+))?/,
      );
      if (unknown) {
        setChangedKeys(null);
        setFingerprint(unknown[1]);
      } else {
        setFingerprint("");
        if (changed && !changed[3]) {
          setChangedKeys({ previous: changed[1], current: changed[2] });
        } else {
          setChangedKeys(null);
          setError(
            changed
              ? `跳板机 ${changed[4]} 的服务器指纹与之前保存的记录不同，连接已拒绝。请先单独连接该跳板机，在主机设置中清除它的指纹。\n${message}`
              : message.includes("JUMP_HOST_UNTRUSTED")
                ? `跳板机的服务器指纹尚未信任。请先单独连接一次跳板机并确认指纹。\n${message}`
                : message
                    .replace("KEY_PASSPHRASE_REQUIRED|", "")
                    .replace("PASSWORD_REQUIRED|", ""),
          );
        }
      }
    } finally {
      if (mounted.current) setBusy(false);
    }
  }
  async function clearChangedFingerprint() {
    setBusy(true);
    setError("");
    try {
      await backend().ForgetHostKey(host.id);
      if (!mounted.current) return;
      setChangedKeys(null);
      // Reconnect so the new fingerprint still has to be verified explicitly.
      await connect();
    } catch (e) {
      if (mounted.current) setError(errorText(e));
    } finally {
      if (mounted.current) setBusy(false);
    }
  }
  return (
    <Modal
      title={
        fingerprint
          ? "确认服务器身份"
          : `${reconnecting ? "重新连接" : "连接"} ${host.name}`
      }
      onClose={onClose}
    >
      <div className="connection-destination">
        <span className={`host-icon ${host.color}`}>
          <TerminalSquare size={23} />
        </span>
        <div>
          <strong>{host.name}</strong>
          <code>
            {host.username}@{host.address}:{host.port}
          </code>
        </div>
        <ShieldCheck size={20} />
      </div>
      {fingerprint ? (
        <>
          <div className="trust-copy">
            <Fingerprint size={28} />
            <p>请通过云控制台或管理员核对服务器指纹。</p>
          </div>
          <code className="fingerprint">{fingerprint}</code>
          <div className="modal-footer">
            <button className="button secondary" onClick={onClose}>
              取消
            </button>
            <button
              className="button primary"
              disabled={busy}
              onClick={() => void connect(undefined, fingerprint)}
            >
              {busy ? "正在连接…" : "信任并连接"}
              <ShieldCheck size={16} />
            </button>
          </div>
        </>
      ) : (
        <form onSubmit={(e) => void connect(e)}>
          {host.authType === "agent" ? (
            <p className="field-hint">
              将使用本机 SSH Agent 中已加载的密钥。Windows 需启动 OpenSSH
              Authentication Agent 服务。
            </p>
          ) : (
            <label className="field">
              {host.authType === "key"
                ? "私钥口令（未加密可留空）"
                : "登录密码"}
              <div className="input-action">
                <input
                  autoFocus
                  type={showPassword ? "text" : "password"}
                  name="password"
                  required={host.authType === "password" && !hasSavedPassword}
                  disabled={busy || checkingPassword}
                  placeholder={hasSavedPassword ? "留空使用已保存密码" : ""}
                  autoComplete="current-password"
                  value={
                    host.authType === "password"
                      ? credentials.password
                      : credentials.passphrase
                  }
                  onChange={(e) =>
                    setCredentials((c) =>
                      host.authType === "password"
                        ? { ...c, password: e.target.value }
                        : { ...c, passphrase: e.target.value },
                    )
                  }
                />
                <button
                  type="button"
                  className="icon-button"
                  aria-label={showPassword ? "隐藏密码" : "显示密码"}
                  aria-pressed={showPassword}
                  disabled={busy || checkingPassword}
                  onClick={() => setShowPassword(!showPassword)}
                >
                  {showPassword ? <EyeOff size={17} /> : <Eye size={17} />}
                </button>
              </div>
            </label>
          )}
          <input
            type="hidden"
            name="username"
            autoComplete="username"
            value={host.username}
          />
          {jumpHost && jumpHost.authType === "password" && (
            <label className="field">
              跳板机 {jumpHost.name} 的密码
              <input
                type="password"
                autoComplete="off"
                disabled={busy || checkingPassword}
                placeholder={
                  jumpHasSavedPassword ? "留空使用已保存密码" : "请输入跳板机密码"
                }
                value={credentials.jumpPassword ?? ""}
                onChange={(e) =>
                  setCredentials((c) => ({
                    ...c,
                    jumpPassword: e.target.value,
                  }))
                }
              />
            </label>
          )}
          {jumpHost && jumpHost.authType === "key" && (
            <label className="field">
              跳板机 {jumpHost.name} 的私钥口令
              <input
                type="password"
                autoComplete="off"
                disabled={busy || checkingPassword}
                placeholder="留空使用已保存口令"
                value={credentials.jumpPassphrase ?? ""}
                onChange={(e) =>
                  setCredentials((c) => ({
                    ...c,
                    jumpPassphrase: e.target.value,
                  }))
                }
              />
            </label>
          )}
          {host.authType === "password" && (
            <div className="password-options">
              <label className="key-remember">
                <input
                  type="checkbox"
                  checked={credentials.rememberPassword ?? false}
                  disabled={busy || checkingPassword}
                  onChange={(e) =>
                    setCredentials((c) => ({
                      ...c,
                      rememberPassword: e.target.checked,
                    }))
                  }
                />
                记住密码（默认关闭）
              </label>
              <p className="field-hint">
                保存后，任何以当前系统用户运行的程序（包括 AI
                代理）都可能读取此密码。优先使用密钥或 Agent 登录。
              </p>
              {hasSavedPassword && (
                <button
                  type="button"
                  className="text-button"
                  disabled={busy || checkingPassword}
                  onClick={() => {
                    void backend()
                      .ForgetPassword(host.id)
                      .then(() => {
                        if (mounted.current) {
                          setHasSavedPassword(false);
                          setError("");
                        }
                      })
                      .catch((e) => {
                        if (mounted.current) setError(errorText(e));
                      });
                  }}
                >
                  清除已保存密码
                </button>
              )}
            </div>
          )}
          {host.authType === "key" && (
            <label className="key-remember">
              <input
                type="checkbox"
                checked={credentials.rememberKey ?? true}
                onChange={(e) =>
                  setCredentials((c) => ({
                    ...c,
                    rememberKey: e.target.checked,
                  }))
                }
              />
              记住私钥口令（本机加密）
            </label>
          )}
          {host.authType === "password" &&
            hasSavedPassword &&
            credentials.rememberPassword === false && (
              <p className="field-hint">连接成功后清除已保存密码。</p>
            )}
          {changedKeys && (
            <div className="trust-changed" role="alert">
              <div className="trust-changed-heading">
                <ShieldAlert size={17} />
                服务器指纹已变化，连接被拒绝
              </div>
              <p>
                请先通过云控制台或管理员核实服务器当前指纹。清除旧记录后会重新连接，仍需在下一步核对并确认新指纹。
              </p>
              <dl>
                <div>
                  <dt>已保存的指纹</dt>
                  <dd>
                    <code>{changedKeys.previous}</code>
                  </dd>
                </div>
                <div>
                  <dt>服务器当前指纹</dt>
                  <dd>
                    <code>{changedKeys.current}</code>
                  </dd>
                </div>
              </dl>
              <button
                type="button"
                className="text-button"
                disabled={busy}
                onClick={() => void clearChangedFingerprint()}
              >
                <ShieldOff size={15} />
                清除旧指纹并重新连接
              </button>
            </div>
          )}
          {error && (
            <p className="form-error" role="alert">
              {error}
            </p>
          )}
          <div className="modal-footer">
            <button
              type="button"
              className="button secondary"
              onClick={onClose}
            >
              取消
            </button>
            <button
              className="button primary"
              disabled={busy || checkingPassword}
            >
              {checkingPassword
                ? "检查已保存密码…"
                : busy
                  ? "正在连接…"
                  : reconnecting
                    ? "重新连接"
                    : "建立连接"}
              <ChevronRight size={16} />
            </button>
          </div>
        </form>
      )}
    </Modal>
  );
}
