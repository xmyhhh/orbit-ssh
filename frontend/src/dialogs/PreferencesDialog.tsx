import { useEffect, useState } from "react";
import {
  Check,
  Clipboard,
  FolderOpen,
  Monitor,
  Moon,
  PlugZap,
  RotateCcw,
  Sun,
} from "lucide-react";
import type {
  CredentialAudit,
  CredentialAuditEntry,
  MCPClient,
  MCPInstallResult,
  MCPStatus,
  Preferences,
  TUNBypassStatus,
  VaultStatus,
  WindowShortcuts,
} from "../types";
import {
  backend,
  errorText,
  isDesktop,
  listen,
  writeClipboard,
} from "../bridge";
import {
  captureShortcut,
  defaultShortcuts,
  formatShortcut,
  reservedShortcuts,
  sameShortcut,
} from "../shortcuts";
import { Modal } from "./Modal";
import { isAndroid } from "../android";
import { appVersion } from "../appInfo";
import { Select } from "../ui/Select";
import { VaultDialog, type VaultDialogMode } from "./VaultDialog";

const preferenceSections = [
  { id: "appearance", label: "外观" },
  { id: "terminal", label: "终端" },
  { id: "shortcuts", label: "快捷键" },
  { id: "integrations", label: "集成" },
  { id: "security", label: "安全" },
  { id: "behavior", label: "行为" },
] as const;
type PreferenceSection = (typeof preferenceSections)[number]["id"];
function credentialAuditKindLabel(kind: CredentialAuditEntry["kind"]) {
  switch (kind) {
    case "password":
      return "已保存密码";
    case "key_passphrase":
      return "已保存私钥口令";
    case "password_blocked":
      return "AI 尝试使用密码（已拒绝）";
    default:
      return kind;
  }
}
function credentialAuditTime(time: number) {
  const value = new Date(time);
  return Number.isNaN(value.getTime()) ? "" : value.toLocaleString();
}
const mcpClients: { target: MCPClient; name: string }[] = [
  { target: "codex", name: "Codex" },
  { target: "claude", name: "Claude Code" },
  { target: "cursor", name: "Cursor" },
  { target: "opencode", name: "OpenCode" },
  { target: "gemini", name: "Gemini CLI" },
  { target: "vscode", name: "VS Code Copilot" },
];

export function PreferencesDialog({
  preferences,
  platform,
  onChange,
  onClose,
}: {
  preferences: Preferences;
  platform: string;
  onChange: (value: Preferences) => Promise<void>;
  onClose: () => void;
}) {
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [dir, setDir] = useState("");
  const [historyLimitDraft, setHistoryLimitDraft] = useState(
    String(preferences.terminalHistoryLimit),
  );
  const [activeSection, setActiveSection] =
    useState<PreferenceSection>("appearance");
  const [mcpPortDraft, setMcpPortDraft] = useState(String(preferences.mcpPort));
  const [mcpStatus, setMcpStatus] = useState<MCPStatus | null>(null);
  const [audit, setAudit] = useState<CredentialAudit>({
    entries: [],
    error: "",
  });
  const [auditBusy, setAuditBusy] = useState(false);
  const [vault, setVault] = useState<VaultStatus | null>(null);
  const [vaultDialog, setVaultDialog] = useState<VaultDialogMode | null>(null);
  const [vaultBusy, setVaultBusy] = useState(false);
  const [vaultNotice, setVaultNotice] = useState("");
  const [mcpClient, setMcpClient] = useState<MCPClient>("codex");
  const [mcpCopied, setMcpCopied] = useState<MCPClient | "">("");
  const [installingMCP, setInstallingMCP] = useState(false);
  const [mcpInstall, setMcpInstall] = useState<MCPInstallResult | null>(null);
  const [choosingTransferDir, setChoosingTransferDir] = useState(false);
  const [tunStatus, setTunStatus] = useState<TUNBypassStatus | null>(null);
  const mcpClientName = mcpClients.find(
    (client) => client.target === mcpClient,
  )!.name;
  const [recordingShortcut, setRecordingShortcut] = useState<
    keyof WindowShortcuts | null
  >(null);
  const [shortcutError, setShortcutError] = useState("");
  const supportsMCP = isDesktop() && !isAndroid();
  useEffect(() => {
    setHistoryLimitDraft(String(preferences.terminalHistoryLimit));
  }, [preferences.terminalHistoryLimit]);
  useEffect(() => {
    setMcpPortDraft(String(preferences.mcpPort));
    setMcpInstall(null);
    setMcpCopied("");
  }, [preferences.mcpPort]);
  useEffect(() => {
    if (isDesktop())
      void backend()
        .DataDirectory()
        .then(setDir)
        .catch(() => {});
  }, []);
  useEffect(() => {
    if (!isDesktop() || isAndroid()) return;
    let active = true;
    void backend()
      .GetTUNBypassStatus()
      .then((value) => {
        if (active) setTunStatus(value);
      })
      .catch((e) => {
        // Keep the row usable: an unreachable backend must not look like a
        // permanently pending detection.
        if (active)
          setTunStatus({
            supported: false,
            enabled: preferences.bypassTUN,
            adapter: "",
            address: "",
            error: errorText(e),
          });
      });
    return () => {
      active = false;
    };
  }, [preferences.bypassTUN]);
  useEffect(() => {
    if (!recordingShortcut) return;
    const shortcutName = recordingShortcut;
    function capture(event: KeyboardEvent) {
      event.stopPropagation();
      if (event.key === "Escape") {
        event.preventDefault();
        setRecordingShortcut(null);
        setShortcutError("");
        return;
      }
      if (["Alt", "Control", "Meta", "Shift"].includes(event.key)) return;
      event.preventDefault();
      event.stopImmediatePropagation();
      if (
        shortcutName === "switchSession" &&
        !/^Digit[1-9]$/.test(event.code)
      ) {
        setShortcutError("请按下 1-9 中的一个数字。");
        return;
      }
      const shortcut = captureShortcut(
        event,
        platform,
        shortcutName === "switchSession" ? "Digit" : undefined,
      );
      if (!shortcut) {
        setShortcutError("快捷键需要包含一个修饰键。");
        return;
      }
      const labels: Record<keyof WindowShortcuts, string> = {
        closeSession: "关闭当前终端",
        newTerminal: "新建终端",
        nextSession: "下一个会话",
        previousSession: "上一个会话",
        switchSession: "跳转会话",
      };
      const duplicate = Object.entries(preferences.shortcuts).find(
        ([name, other]) =>
          name !== shortcutName && sameShortcut(shortcut, other, platform),
      );
      const reserved = reservedShortcuts.some((other) =>
        sameShortcut(shortcut, other, platform),
      );
      if (reserved) {
        setShortcutError("此快捷键已用于其他操作。");
        return;
      }
      if (duplicate) {
        setShortcutError(
          `此快捷键已分配给${labels[duplicate[0] as keyof WindowShortcuts]}。`,
        );
        return;
      }
      setRecordingShortcut(null);
      setShortcutError("");
      void change({
        shortcuts: {
          ...preferences.shortcuts,
          [shortcutName]: shortcut,
        },
      });
    }
    window.addEventListener("keydown", capture, true);
    return () => window.removeEventListener("keydown", capture, true);
  }, [platform, preferences.shortcuts, recordingShortcut]);
  useEffect(() => {
    if (!supportsMCP) return;
    void backend()
      .GetMCPStatus()
      .then(setMcpStatus)
      .catch(() => {});
  }, [supportsMCP, preferences.mcpEnabled, preferences.mcpPort]);
  useEffect(() => {
    if (!supportsMCP || activeSection !== "security") return;
    void loadAudit();
    void loadVault();
  }, [activeSection, supportsMCP]);
  useEffect(() => {
    if (!supportsMCP) return;
    const offLocked = listen("vault:locked", () => {
      setVault((current) =>
        current ? { ...current, unlocked: false, lockedAfter: 0 } : current,
      );
      setVaultNotice("凭据保管库已自动锁定。");
    });
    const offUnlocked = listen("vault:unlocked", () => {
      void loadVault();
    });
    return () => {
      offLocked();
      offUnlocked();
    };
  }, [supportsMCP]);
  async function loadVault() {
    try {
      setVault(await backend().GetVaultStatus());
    } catch (e) {
      setError(errorText(e));
    }
  }
  async function lockVault() {
    setVaultBusy(true);
    try {
      await backend().LockVault();
      setVault(await backend().GetVaultStatus());
      setVaultNotice("凭据保管库已锁定。");
    } catch (e) {
      setError(errorText(e));
    } finally {
      setVaultBusy(false);
    }
  }
  async function cleanupLegacyCredentials() {
    setVaultBusy(true);
    try {
      const result = await backend().CleanupLegacyCredentials();
      setVaultNotice(
        result.warning || `已清理 ${result.removed} 条系统凭据库残留。`,
      );
    } catch (e) {
      setError(errorText(e));
    } finally {
      setVaultBusy(false);
    }
  }
  function vaultDone(notice?: string) {
    setVaultNotice(notice ?? "");
    void loadVault();
    void loadAudit();
  }
  async function loadAudit() {
    setAuditBusy(true);
    try {
      const value = await backend().GetCredentialAudit();
      setAudit({ entries: value.entries ?? [], error: value.error ?? "" });
    } catch (e) {
      setAudit({ entries: [], error: errorText(e) });
    } finally {
      setAuditBusy(false);
    }
  }
  async function clearAudit() {
    setAuditBusy(true);
    try {
      await backend().ClearCredentialAudit();
      const value = await backend().GetCredentialAudit();
      setAudit({ entries: value.entries ?? [], error: value.error ?? "" });
    } catch (e) {
      setAudit((current) => ({ ...current, error: errorText(e) }));
    } finally {
      setAuditBusy(false);
    }
  }
  async function change(p: Partial<Preferences>) {
    setBusy(true);
    setError("");
    try {
      await onChange({ ...preferences, ...p });
      if (supportsMCP && ("mcpEnabled" in p || "mcpPort" in p))
        setMcpStatus(await backend().GetMCPStatus());
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  }
  async function installMCP() {
    setBusy(true);
    setInstallingMCP(true);
    setError("");
    setMcpInstall(null);
    try {
      setMcpInstall(await backend().InstallMCP(mcpClient));
    } catch (e) {
      setError(errorText(e));
    } finally {
      setInstallingMCP(false);
      setBusy(false);
    }
  }
  async function chooseTransferDirectory() {
    setChoosingTransferDir(true);
    setError("");
    try {
      const selected = await backend().SelectLocalDirectory();
      if (selected) await change({ mcpFileTransferDirectory: selected });
    } catch (e) {
      setError(errorText(e));
    } finally {
      setChoosingTransferDir(false);
    }
  }
  const availableSections = preferenceSections.filter(
    (section) =>
      (section.id !== "integrations" && section.id !== "security") ||
      supportsMCP,
  );
  return (
    <>
    <Modal
      title="偏好设置"
      wide
      onClose={vaultDialog ? () => {} : onClose}
      className="preferences-dialog"
    >
      <div className="preferences-tabs" role="tablist" aria-label="设置分类">
        {availableSections.map((section, index) => (
          <button
            key={section.id}
            id={`preferences-tab-${section.id}`}
            type="button"
            role="tab"
            aria-selected={activeSection === section.id}
            aria-controls="preferences-panel"
            tabIndex={activeSection === section.id ? 0 : -1}
            className={activeSection === section.id ? "active" : ""}
            onClick={() => setActiveSection(section.id)}
            onKeyDown={(event) => {
              let nextIndex = index;
              if (event.key === "ArrowRight")
                nextIndex = (index + 1) % availableSections.length;
              else if (event.key === "ArrowLeft")
                nextIndex =
                  (index - 1 + availableSections.length) %
                  availableSections.length;
              else if (event.key === "Home") nextIndex = 0;
              else if (event.key === "End")
                nextIndex = availableSections.length - 1;
              else return;
              event.preventDefault();
              setActiveSection(availableSections[nextIndex].id);
              event.currentTarget.parentElement
                ?.querySelectorAll<HTMLButtonElement>('[role="tab"]')
                [nextIndex]?.focus();
            }}
          >
            {section.label}
          </button>
        ))}
      </div>
      <div
        id="preferences-panel"
        className="preferences-panel"
        role="tabpanel"
        aria-labelledby={`preferences-tab-${activeSection}`}
        tabIndex={0}
      >
        {activeSection === "appearance" && (
          <section className="preferences-section">
            <div className="settings-label">界面主题</div>
            <div className="theme-options">
              {(
                [
                  { value: "light", label: "浅色", icon: Sun },
                  { value: "dark", label: "深色", icon: Moon },
                  { value: "system", label: "跟随系统", icon: Monitor },
                ] as const
              ).map((t) => (
                <button
                  disabled={busy}
                  key={t.value}
                  aria-pressed={preferences.theme === t.value}
                  onClick={() => void change({ theme: t.value })}
                  className={preferences.theme === t.value ? "selected" : ""}
                >
                  <t.icon size={21} />
                  <span>{t.label}</span>
                  {preferences.theme === t.value && <Check size={14} />}
                </button>
              ))}
            </div>
          </section>
        )}
        {activeSection === "terminal" && (
          <section className="preferences-section">
            <div className="settings-label">终端显示与历史</div>
            <div className="setting-row">
              <div>
                <strong>终端字号</strong>
              </div>
              <label className="font-control">
                <button
                  aria-label="减小字号"
                  disabled={busy || preferences.fontSize <= 11}
                  onClick={() =>
                    void change({ fontSize: preferences.fontSize - 1 })
                  }
                >
                  −
                </button>
                <span>{preferences.fontSize} px</span>
                <button
                  aria-label="增大字号"
                  disabled={busy || preferences.fontSize >= 22}
                  onClick={() =>
                    void change({ fontSize: preferences.fontSize + 1 })
                  }
                >
                  +
                </button>
              </label>
            </div>
            <div className="setting-row">
              <div>
                <strong>终端行距</strong>
              </div>
              <Select
                ariaLabel="终端行距"
                className="terminal-density-select"
                size="md"
                disabled={busy}
                value={String(preferences.lineHeight)}
                onChange={(value) =>
                  void change({ lineHeight: Number(value) })
                }
                options={[
                  { value: "1.2", label: "紧凑" },
                  { value: "1.35", label: "标准" },
                  { value: "1.5", label: "宽松" },
                ]}
              />
            </div>
            <div className="setting-row">
              <div>
                <strong>连接保活间隔</strong>
                <p className="field-hint">
                  定期发送 keepalive 探测；0 表示关闭。网络中断时更快发现掉线。
                </p>
              </div>
              <Select
                ariaLabel="连接保活间隔"
                className="terminal-density-select"
                size="md"
                disabled={busy}
                value={String(preferences.keepAliveSeconds)}
                onChange={(value) =>
                  void change({ keepAliveSeconds: Number(value) })
                }
                options={[
                  { value: "0", label: "关闭" },
                  { value: "15", label: "15 秒" },
                  { value: "30", label: "30 秒" },
                  { value: "60", label: "60 秒" },
                  { value: "120", label: "120 秒" },
                ]}
              />
            </div>
            <div className="setting-row">
              <div>
                <strong>记录终端历史</strong>
                <p className="field-hint">
                  在此设备保存终端输出；精选记录不会自动清理。
                </p>
              </div>
              <button
                className={`switch ${preferences.terminalHistoryEnabled ? "on" : ""}`}
                role="switch"
                aria-label="记录终端历史"
                aria-checked={preferences.terminalHistoryEnabled}
                disabled={busy}
                onClick={() =>
                  void change({
                    terminalHistoryEnabled: !preferences.terminalHistoryEnabled,
                  })
                }
              >
                <span />
              </button>
            </div>
            <div className="setting-row">
              <div>
                <strong>最近历史上限</strong>
                <p className="field-hint">
                  默认 20 条，最多 100 条；精选记录不计入上限。
                </p>
              </div>
              <label className="terminal-history-limit-control">
                <input
                  type="number"
                  min={1}
                  max={100}
                  step={1}
                  value={historyLimitDraft}
                  aria-label="最近历史上限"
                  disabled={busy}
                  onChange={(event) =>
                    setHistoryLimitDraft(event.currentTarget.value)
                  }
                  onKeyDown={(event) => {
                    if (event.key === "Enter") event.currentTarget.blur();
                  }}
                  onBlur={() => {
                    const value = Number(historyLimitDraft);
                    if (
                      Number.isInteger(value) &&
                      value >= 1 &&
                      value <= 100 &&
                      value !== preferences.terminalHistoryLimit
                    )
                      void change({ terminalHistoryLimit: value });
                    else if (
                      !Number.isInteger(value) ||
                      value < 1 ||
                      value > 100
                    )
                      setHistoryLimitDraft(
                        String(preferences.terminalHistoryLimit),
                      );
                  }}
                />
                <span>条</span>
              </label>
            </div>
          </section>
        )}
        {activeSection === "integrations" && supportsMCP && (
          <section className="preferences-section">
            <div className="settings-label">AI 连接（MCP）</div>
            <div className="setting-row">
              <div>
                <strong>启用本机 MCP 服务</strong>
                <p className="field-hint">监听本机地址，并使用访问令牌鉴权。</p>
              </div>
              <button
                className={`switch ${preferences.mcpEnabled ? "on" : ""}`}
                role="switch"
                aria-label="启用本机 MCP 服务"
                aria-checked={preferences.mcpEnabled}
                disabled={busy}
                onClick={() =>
                  void change(
                    preferences.mcpEnabled
                      ? {
                          mcpEnabled: false,
                          mcpAllowConnections: false,
                          mcpAllowSavedPasswords: false,
                          mcpAllowTerminalInput: false,
                          mcpAllowDirectCommands: false,
                          mcpAllowFileAccess: false,
                          mcpAllowFileTransfer: false,
                        }
                      : { mcpEnabled: true },
                  )
                }
              >
                <span />
              </button>
            </div>
            <div className="setting-row">
              <div>
                <strong>MCP 端口</strong>
              </div>
              <label className="terminal-history-limit-control">
                <input
                  type="number"
                  min={1024}
                  max={65535}
                  step={1}
                  value={mcpPortDraft}
                  aria-label="MCP 端口"
                  disabled={busy}
                  onChange={(event) =>
                    setMcpPortDraft(event.currentTarget.value)
                  }
                  onKeyDown={(event) => {
                    if (event.key === "Enter") event.currentTarget.blur();
                  }}
                  onBlur={() => {
                    const value = Number(mcpPortDraft);
                    if (
                      Number.isInteger(value) &&
                      value >= 1024 &&
                      value <= 65535 &&
                      value !== preferences.mcpPort
                    )
                      void change({ mcpPort: value });
                    else if (
                      !Number.isInteger(value) ||
                      value < 1024 ||
                      value > 65535
                    )
                      setMcpPortDraft(String(preferences.mcpPort));
                  }}
                />
              </label>
            </div>
            {preferences.mcpEnabled && (
              <>
                <div className="setting-row">
                  <div>
                    <strong>允许 AI 创建连接</strong>
                    <p className="field-hint">
                      AI 可添加主机配置、连接已有主机；新终端会显示在当前窗口。
                    </p>
                  </div>
                  <button
                    className={`switch ${preferences.mcpAllowConnections ? "on" : ""}`}
                    role="switch"
                    aria-label="允许 AI 创建连接"
                    aria-checked={preferences.mcpAllowConnections}
                    disabled={busy}
                    onClick={() =>
                      void change({
                        mcpAllowConnections: !preferences.mcpAllowConnections,
                        ...(preferences.mcpAllowConnections
                          ? { mcpAllowSavedPasswords: false }
                          : {}),
                      })
                    }
                  >
                    <span />
                  </button>
                </div>
                <div className="setting-row">
                  <div>
                    <strong>允许 AI 使用已保存密码</strong>
                    <p className="field-hint">
                      默认关闭：AI
                      连接密码主机时必须传入仅本次使用的密码，不能静默复用你保存的密码。已保存密码仍可能被同一系统用户下的程序读取，建议改用密钥或
                      Agent。
                    </p>
                  </div>
                  <button
                    className={`switch ${preferences.mcpAllowSavedPasswords ? "on" : ""}`}
                    role="switch"
                    aria-label="允许 AI 使用已保存密码"
                    aria-checked={preferences.mcpAllowSavedPasswords}
                    disabled={busy || !preferences.mcpAllowConnections}
                    onClick={() =>
                      void change({
                        mcpAllowSavedPasswords:
                          !preferences.mcpAllowSavedPasswords,
                      })
                    }
                  >
                    <span />
                  </button>
                </div>
                <div className="setting-row">
                  <div>
                    <strong>允许 AI 输入终端</strong>
                    <p className="field-hint">
                      开启后，AI 可向活动终端发送文本；包含换行时会执行命令。
                    </p>
                  </div>
                  <button
                    className={`switch ${preferences.mcpAllowTerminalInput ? "on" : ""}`}
                    role="switch"
                    aria-label="允许 AI 输入终端"
                    aria-checked={preferences.mcpAllowTerminalInput}
                    disabled={busy}
                    onClick={() =>
                      void change({
                        mcpAllowTerminalInput:
                          !preferences.mcpAllowTerminalInput,
                        ...(!preferences.mcpAllowTerminalInput
                          ? {}
                          : { mcpAllowDirectCommands: false }),
                      })
                    }
                  >
                    <span />
                  </button>
                </div>
                <div className="setting-row">
                  <div>
                    <strong>允许 AI 直接执行命令</strong>
                    <p className="field-hint">
                      新建终端默认完全放行，命令无需逐条确认。只影响之后打开的终端；关闭此项不会撤销已有终端的放行。需同时启用“允许 AI 输入终端”。
                    </p>
                  </div>
                  <button
                    className={`switch ${preferences.mcpAllowDirectCommands ? "on" : ""}`}
                    role="switch"
                    aria-label="允许 AI 直接执行命令"
                    aria-checked={preferences.mcpAllowDirectCommands}
                    disabled={busy || !preferences.mcpAllowTerminalInput}
                    onClick={() =>
                      void change({
                        mcpAllowDirectCommands:
                          !preferences.mcpAllowDirectCommands,
                      })
                    }
                  >
                    <span />
                  </button>
                </div>
                <div className="setting-row">
                  <div>
                    <strong>允许 AI 访问文件</strong>
                    <p className="field-hint">
                      允许列出和读取远程文件；写入文件还需同时开启“允许 AI
                      输入终端”。
                    </p>
                  </div>
                  <button
                    className={`switch ${preferences.mcpAllowFileAccess ? "on" : ""}`}
                    role="switch"
                    aria-label="允许 AI 访问文件"
                    aria-checked={preferences.mcpAllowFileAccess}
                    disabled={busy}
                    onClick={() =>
                      void change({
                        mcpAllowFileAccess: !preferences.mcpAllowFileAccess,
                        ...(preferences.mcpAllowFileAccess
                          ? { mcpAllowFileTransfer: false }
                          : {}),
                      })
                    }
                  >
                    <span />
                  </button>
                </div>
                {preferences.mcpAllowFileAccess && (
                  <>
                    <div className="setting-row">
                      <div>
                        <strong>允许 AI 传输文件</strong>
                        <p className="field-hint">
                          允许 AI 上传和下载单个文件；仅限下方传输目录内的本机路径，默认关闭。
                        </p>
                      </div>
                      <button
                        className={`switch ${preferences.mcpAllowFileTransfer ? "on" : ""}`}
                        role="switch"
                        aria-label="允许 AI 传输文件"
                        aria-checked={preferences.mcpAllowFileTransfer}
                        disabled={
                          busy || !preferences.mcpFileTransferDirectory
                        }
                        onClick={() =>
                          void change({
                            mcpAllowFileTransfer:
                              !preferences.mcpAllowFileTransfer,
                          })
                        }
                      >
                        <span />
                      </button>
                    </div>
                    <div className="setting-row">
                      <div>
                        <strong>MCP 文件传输目录</strong>
                        <p className="field-hint">
                          AI
                          只能读取或写入此目录内的本机文件；目录外路径、符号链接和非普通文件会被拒绝。
                        </p>
                        <div className="mcp-transfer-directory">
                          <code>
                            {preferences.mcpFileTransferDirectory ||
                              "尚未选择目录"}
                          </code>
                          <button
                            className="text-button"
                            type="button"
                            disabled={busy || choosingTransferDir}
                            onClick={() => void chooseTransferDirectory()}
                          >
                            <FolderOpen size={14} aria-hidden="true" />
                            {choosingTransferDir ? "正在选择…" : "选择目录"}
                          </button>
                        </div>
                      </div>
                    </div>
                  </>
                )}
                <div className="setting-row">
                  <div>
                    <strong>
                      {mcpStatus?.running ? "服务运行中" : "服务未运行"}
                    </strong>
                    <p className="field-hint">
                      {mcpStatus?.error ||
                        mcpStatus?.endpoint ||
                        "正在读取 MCP 服务状态"}
                    </p>
                    {mcpStatus?.historyError && (
                      <p className="field-hint">
                        历史镜像：{mcpStatus.historyError}
                      </p>
                    )}
                  </div>
                </div>
                <div className="setting-row">
                  <div>
                    <strong>接入 AI 客户端</strong>
                    <p className="field-hint">
                      自动配置当前用户，接入后重启客户端。HTTP 客户端修改端口后请再次接入。
                    </p>
                  </div>
                  <div className="mcp-install-actions">
                    <Select
                      ariaLabel="MCP 客户端"
                      size="sm"
                      disabled={busy}
                      value={mcpClient}
                      onChange={(value) => {
                        setMcpClient(value as MCPClient);
                        setMcpInstall(null);
                        setMcpCopied("");
                        setError("");
                      }}
                      options={mcpClients.map((client) => ({
                        value: client.target,
                        label: client.name,
                      }))}
                    />
                    <button
                      className="text-button mcp-install-button"
                      type="button"
                      disabled={busy || !mcpStatus?.running}
                      onClick={() => void installMCP()}
                    >
                      <PlugZap size={14} aria-hidden="true" />
                      {installingMCP
                        ? "正在接入…"
                        : `一键接入 ${mcpClientName}`}
                    </button>
                  </div>
                </div>
                {mcpInstall && (
                  <div className="mcp-install-result" role="status">
                    <p>
                      <Check size={14} aria-hidden="true" />
                      {mcpInstall.changed
                        ? `已接入 ${mcpClientName}`
                        : `${mcpClientName} 配置已是最新`}
                      ，请重启客户端。
                    </p>
                    <code>{mcpInstall.configPath}</code>
                    {mcpInstall.backupPath && (
                      <details>
                        <summary>查看原配置备份</summary>
                        <code>{mcpInstall.backupPath}</code>
                      </details>
                    )}
                  </div>
                )}
                {mcpStatus?.endpoint && mcpStatus.token && (
                  <details className="data-directory mcp-connection-details">
                    <summary>连接信息与令牌</summary>
                    <code>{mcpStatus.endpoint}</code>
                    <code>Bearer {mcpStatus.token}</code>
                    <p className="field-hint">
                      也可复制 {mcpClientName}{" "}
                      配置并手动合并，保存后重启客户端。
                    </p>
                    <button
                      className="text-button"
                      type="button"
                      disabled={!mcpStatus.running}
                      onClick={() => {
                        void backend()
                          .MCPConfigSnippet(mcpClient)
                          .then(writeClipboard)
                          .then(() => {
                            setMcpCopied(mcpClient);
                            window.setTimeout(() => setMcpCopied(""), 1500);
                          })
                          .catch((copyError) => setError(errorText(copyError)));
                      }}
                    >
                      <Clipboard size={14} aria-hidden="true" />
                      {mcpCopied === mcpClient
                        ? "已复制"
                        : `复制 ${mcpClientName} ${mcpClient === "codex" ? "TOML" : "JSON"}`}
                    </button>
                  </details>
                )}
              </>
            )}
          </section>
        )}
        {activeSection === "shortcuts" && (
          <section className="preferences-section">
            <div className="settings-label shortcut-settings-label">
              窗口快捷键
            </div>
            <div className="shortcut-settings">
              {(
                [
                  ["closeSession", "关闭当前终端"],
                  ["newTerminal", "新建终端"],
                  ["nextSession", "切换到下一个会话"],
                  ["previousSession", "切换到上一个会话"],
                  ["switchSession", "跳转到第 1-9 个会话"],
                ] as const
              ).map(([name, label]) => (
                <div className="shortcut-setting-row" key={name}>
                  <strong>{label}</strong>
                  <button
                    className="shortcut-capture"
                    type="button"
                    aria-label={`${label}快捷键`}
                    aria-pressed={recordingShortcut === name}
                    disabled={busy}
                    onClick={() => {
                      setShortcutError("");
                      setRecordingShortcut(name);
                    }}
                  >
                    {recordingShortcut === name
                      ? "按下快捷键"
                      : formatShortcut(preferences.shortcuts[name], platform)}
                  </button>
                </div>
              ))}
              <div className="shortcut-settings-footer">
                {shortcutError && (
                  <span role="alert" className="form-error">
                    {shortcutError}
                  </span>
                )}
                <button
                  className="text-button shortcut-reset"
                  type="button"
                  disabled={busy}
                  onClick={() => {
                    setShortcutError("");
                    setRecordingShortcut(null);
                    void change({ shortcuts: defaultShortcuts });
                  }}
                >
                  <RotateCcw size={14} aria-hidden="true" />
                  恢复默认
                </button>
              </div>
            </div>
          </section>
        )}
        {activeSection === "security" && supportsMCP && (
          <section className="preferences-section">
            <div className="settings-label">加密保管库</div>
            <div className="setting-row security-vault-row">
              <div>
                <strong>
                  {!vault
                    ? "正在读取保管库状态…"
                    : !vault.configured
                      ? "未启用"
                      : vault.unlocked
                        ? "已启用，当前已解锁"
                        : "已启用，当前已锁定"}
                </strong>
                <p className="field-hint">
                  启用后，密码和私钥口令使用 Argon2id 派生的密钥加密保存在本机，主密码不落盘；闲置{" "}
                  {vault?.autoLockHours || 24}
                  小时后自动锁定。AI 需要使用已保存凭据时可以请求你解锁：只有你在弹窗中输入主密码才会解锁，批准后同样使用这个自动锁定计时器，期间使用已保存凭据会重新计时。保管库只保护静态文件，不阻止同一系统用户读取已解锁的内存。
                </p>
                {vault?.unlocked && vault.lockedAfter && (
                  <p className="field-hint" role="status">
                    已解锁：将在{" "}
                    {credentialAuditTime(vault.lockedAfter)}{" "}
                    自动锁定；期间使用已保存凭据会重新计时。
                  </p>
                )}
                {vaultNotice && <p className="field-hint">{vaultNotice}</p>}
              </div>
              <div className="credential-audit-actions">
                {!vault?.configured ? (
                  <button
                    className="button secondary"
                    type="button"
                    disabled={!vault}
                    onClick={() => setVaultDialog("setup")}
                  >
                    启用
                  </button>
                ) : vault.unlocked ? (
                  <>
                    <button
                      className="button secondary"
                      type="button"
                      disabled={vaultBusy}
                      onClick={() => void lockVault()}
                    >
                      立即锁定
                    </button>
                    <button
                      className="button secondary"
                      type="button"
                      disabled={vaultBusy}
                      onClick={() => void cleanupLegacyCredentials()}
                    >
                      清理系统凭据库
                    </button>
                    <button
                      className="button secondary"
                      type="button"
                      disabled={vaultBusy}
                      onClick={() => setVaultDialog("change")}
                    >
                      修改主密码
                    </button>
                  </>
                ) : (
                  <button
                    className="button secondary"
                    type="button"
                    disabled={vaultBusy}
                    onClick={() => setVaultDialog("unlock")}
                  >
                    解锁
                  </button>
                )}
              </div>
            </div>
            <div className="settings-label">已保存凭据使用记录</div>
            <div className="setting-row security-vault-row">
              <div>
                <strong>最多保留 200 条</strong>
                <p className="field-hint">
                  每次使用已保存密码或私钥口令登录时，记录主机、来源和时间；AI
                  被拒绝使用已保存密码时也会记录。记录仅保存在本机，用于发现 AI
                  或脚本复用你的凭据，它不是隔离边界。
                </p>
                {audit.error && <p className="form-error">{audit.error}</p>}
              </div>
              <div className="credential-audit-actions">
                <button
                  className="button secondary"
                  type="button"
                  disabled={auditBusy}
                  onClick={() => void loadAudit()}
                >
                  {auditBusy ? "读取中…" : "刷新"}
                </button>
                <button
                  className="button secondary"
                  type="button"
                  disabled={auditBusy || audit.entries.length === 0}
                  onClick={() => void clearAudit()}
                >
                  清除记录
                </button>
              </div>
            </div>
            {audit.entries.length === 0 ? (
              <p className="field-hint">暂无记录。</p>
            ) : (
              <ul className="credential-audit-list">
                {audit.entries.map((entry, index) => (
                  <li key={`${entry.time}-${entry.hostId}-${index}`}>
                    <span className={`credential-audit-kind ${entry.kind}`}>
                      {credentialAuditKindLabel(entry.kind)}
                    </span>
                    <div>
                      <strong>{entry.hostName || entry.hostId}</strong>
                      <code>
                        {entry.username}@{entry.address}
                      </code>
                    </div>
                    <span className={`credential-audit-source ${entry.source}`}>
                      {entry.source === "ai" ? "AI" : "手动"}
                    </span>
                    <span className="credential-audit-time">
                      {credentialAuditTime(entry.time)}
                    </span>
                  </li>
                ))}
              </ul>
            )}
          </section>
        )}
        {activeSection === "behavior" && (
          <section className="preferences-section">
            <div className="settings-label">网络连接</div>
            {isDesktop() && !isAndroid() && (
              <div className="setting-row">
                <div>
                  <strong>绕过 TUN</strong>
                  <p className="field-hint">
                    本地开启 Clash、mihomo 等 TUN
                    模式时，把 SSH 连接绑定到物理网卡，不进入虚拟网卡；跳板机、代理和端口转发同样生效。关闭时按系统路由连接。
                  </p>
                  <p className="field-hint" role="status">
                    {tunStatus === null
                      ? "正在检测物理网卡…"
                      : !tunStatus.supported
                        ? tunStatus.error ||
                          "当前平台不支持绕过 TUN。"
                        : `当前出口：${tunStatus.adapter}${tunStatus.address ? `（${tunStatus.address}）` : ""}${tunStatus.enabled ? "" : "（开启后生效）"}`}
                  </p>
                  {platform === "windows" && preferences.bypassTUN && (
                    <p className="field-hint">
                      Windows
                      开启网络共享、移动热点或接口转发时，系统会忽略网卡绑定，连接仍可能进入
                      TUN；可先关闭这些功能再试。
                    </p>
                  )}
                </div>
                <button
                  className={`switch ${preferences.bypassTUN ? "on" : ""}`}
                  role="switch"
                  aria-label="绕过 TUN"
                  aria-checked={preferences.bypassTUN}
                  disabled={
                    busy ||
                    // A switch that cannot work must not be turned on, but an
                    // already-enabled one must always stay switchable off
                    // (for example after the adapter disappeared).
                    (tunStatus !== null &&
                      !tunStatus.supported &&
                      !preferences.bypassTUN)
                  }
                  onClick={() =>
                    void change({ bypassTUN: !preferences.bypassTUN })
                  }
                >
                  <span />
                </button>
              </div>
            )}
            <div className="settings-label">窗口与应用行为</div>
            {isDesktop() && !isAndroid() && (
              <div className="setting-row">
                <div>
                  <strong>开机自动启动</strong>
                  <p className="field-hint">
                    登录系统后自动打开 Orbit SSH；默认关闭。
                  </p>
                </div>
                <button
                  className={`switch ${preferences.launchAtLogin ? "on" : ""}`}
                  role="switch"
                  aria-label="开机自动启动"
                  aria-checked={preferences.launchAtLogin}
                  disabled={busy}
                  onClick={() =>
                    void change({
                      launchAtLogin: !preferences.launchAtLogin,
                    })
                  }
                >
                  <span />
                </button>
              </div>
            )}
            {(platform === "windows" || platform === "darwin") && (
              <div className="setting-row">
                <div>
                  <strong>关闭窗口后常驻后台</strong>
                  <p className="field-hint">
                    {platform === "darwin"
                      ? "隐藏到菜单栏，保持终端和文件传输运行。"
                      : "隐藏到系统托盘，保持终端和文件传输运行。"}
                  </p>
                </div>
                <button
                  className={`switch ${preferences.closeToTray ? "on" : ""}`}
                  role="switch"
                  aria-label="关闭窗口后常驻后台"
                  aria-checked={preferences.closeToTray}
                  disabled={busy}
                  onClick={() =>
                    void change({ closeToTray: !preferences.closeToTray })
                  }
                >
                  <span />
                </button>
              </div>
            )}
            <div className="setting-row">
              <div>
                <strong>退出前确认</strong>
              </div>
              <button
                className={`switch ${preferences.confirmClose ? "on" : ""}`}
                role="switch"
                aria-label="退出前确认"
                aria-checked={preferences.confirmClose}
                disabled={busy}
                onClick={() =>
                  void change({ confirmClose: !preferences.confirmClose })
                }
              >
                <span />
              </button>
            </div>
            {dir && (
              <details className="data-directory">
                <summary>配置目录</summary>
                <code>{dir}</code>
              </details>
            )}
          </section>
        )}
      </div>
      {error && (
        <p role="alert" className="form-error">
          {error}
        </p>
      )}
      <div className="modal-footer">
        <span className="version-label">Orbit SSH · v{appVersion}</span>
        <button className="button primary" onClick={onClose}>
          完成
        </button>
      </div>
    </Modal>
    {vaultDialog && (
      <VaultDialog
        mode={vaultDialog}
        onClose={() => setVaultDialog(null)}
        onDone={vaultDone}
      />
    )}
    </>
  );
}
