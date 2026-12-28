export type Theme = "light" | "dark" | "system";
export interface PortForward {
  id: string;
  type: "local" | "remote" | "dynamic";
  enabled: boolean;
  bindAddress: string;
  bindPort: number;
  destinationHost: string;
  destinationPort: number;
  description: string;
}
export interface X11Config {
  enabled: boolean;
  display: string;
  authFile: string;
}
export interface Host {
  id: string;
  name: string;
  address: string;
  port: number;
  username: string;
  group: string;
  authType: "password" | "key" | "agent";
  keyPath: string;
  jumpHostId?: string;
  proxyType?: "socks5" | "http";
  proxyAddress?: string;
  proxyPort?: number;
  color: string;
  favorite: boolean;
  lastConnected: string;
  /** AI/MCP may not open sessions for this host or read/write its console. */
  aiDisabled?: boolean;
  portForwards?: PortForward[];
  x11?: X11Config;
}
export interface SSHConfigEntry {
  alias: string;
  name: string;
  address: string;
  port: number;
  username: string;
  authType: "password" | "key" | "agent";
  keyPath: string;
  jumpAlias: string;
  group: string;
  imported: boolean;
}
export interface SSHConfigImport {
  path: string;
  entries: SSHConfigEntry[];
}
export interface SSHConfigImportResult {
  added: number;
  updated: number;
  skipped: number;
  hostIds: string[];
}
export interface HostImportResult {
  added: number;
  updated: number;
  skipped: number;
  hostIds: string[];
}
export interface MCPCommandRequest {
  id: string;
  sessionId: string;
  command: string;
  reason?: string;
  createdAt?: number;
  expiresAt?: number;
  dangerous?: boolean;
  sessionName?: string;
}
export interface MCPVaultUnlockRequest {
  id: string;
  reason?: string;
  createdAt?: number;
  expiresAt?: number;
}
export interface ShortcutBinding {
  code: string;
  primary: boolean;
  ctrl: boolean;
  meta: boolean;
  alt: boolean;
  shift: boolean;
}
export interface WindowShortcuts {
  closeSession: ShortcutBinding;
  newTerminal: ShortcutBinding;
  nextSession: ShortcutBinding;
  previousSession: ShortcutBinding;
  switchSession: ShortcutBinding;
}
export interface Preferences {
  theme: Theme;
  hostLayout: "grid" | "list";
  fontSize: number;
  lineHeight: number;
  confirmClose: boolean;
  closeToTray: boolean;
  launchAtLogin: boolean;
  terminalHistoryEnabled: boolean;
  terminalHistoryLimit: number;
  keepAliveSeconds: number;
  mcpEnabled: boolean;
  mcpAllowConnections: boolean;
  mcpAllowSavedPasswords: boolean;
  mcpAllowTerminalInput: boolean;
  mcpAllowDirectCommands: boolean;
  mcpAllowFileAccess: boolean;
  mcpAllowFileTransfer: boolean;
  mcpFileTransferDirectory: string;
  mcpPort: number;
  /** Keep SSH off a local TUN adapter (Clash and similar tools). */
  bypassTUN: boolean;
  shortcuts: WindowShortcuts;
}
export interface VaultStatus {
  configured: boolean;
  unlocked: boolean;
  autoLockHours: number;
  lockedAfter?: number;
}
export interface VaultSetupResult {
  migrated: number;
  warning: string;
}
export interface VaultCleanupResult {
  removed: number;
  warning: string;
}
export interface CredentialAuditEntry {
  time: number;
  hostId: string;
  hostName: string;
  username: string;
  address: string;
  kind: "password" | "key_passphrase" | "password_blocked";
  source: "manual" | "ai";
  sessionId?: string;
}
export interface CredentialAudit {
  entries: CredentialAuditEntry[];
  error: string;
}
export interface MCPStatus {
  enabled: boolean;
  running: boolean;
  allowInput: boolean;
  allowConnections: boolean;
  allowFileAccess: boolean;
  endpoint: string;
  token: string;
  error: string;
  historyError: string;
}
export interface TUNBypassStatus {
  supported: boolean;
  enabled: boolean;
  adapter: string;
  address: string;
  error: string;
}
export type MCPClient =
  "codex" | "claude" | "cursor" | "opencode" | "gemini" | "vscode";
export interface MCPInstallResult {
  configPath: string;
  backupPath: string;
  changed: boolean;
}
export interface Workspace {
  hosts: Host[];
  preferences: Preferences;
  knownHosts: Record<string, string>;
}
export interface Credentials {
  password: string;
  passphrase: string;
  jumpPassword?: string;
  jumpPassphrase?: string;
  rememberKey?: boolean;
  rememberPassword?: boolean;
}
export interface DiskMetric {
  filesystem: string;
  mount: string;
  total: number;
  used: number;
  available: number;
  usedPercent: number;
}
export interface NetworkMetric {
  interface: string;
  rxBytes: number;
  txBytes: number;
  rxRate: number;
  txRate: number;
}
export interface DiskIOMetric {
  device: string;
  readBytes: number;
  writeBytes: number;
  readOps: number;
  writeOps: number;
  readRate: number;
  writeRate: number;
}
export interface ThermalMetric {
  zone: string;
  type: string;
  celsius: number;
}
export interface ProcessMetric {
  pid: number;
  user: string;
  state: string;
  cpu: number;
  memoryPercent: number;
  memory: number;
  elapsed: number;
  command: string;
}
export interface Metrics {
  sampledAt: number;
  hostname: string;
  system: string;
  uptime: number;
  load: number[];
  cores: number;
  cpuPercent: number | null;
  memoryTotal: number;
  memoryUsed: number;
  memoryAvailable: number;
  swapTotal: number;
  swapUsed: number;
  disks: DiskMetric[];
  networks?: NetworkMetric[];
  diskIo?: DiskIOMetric[];
  thermals?: ThermalMetric[];
  processes: ProcessMetric[];
  processTotal: number;
  issues?: Record<string, string>;
  warnings: string[];
}
export interface TerminalSize {
  cols: number;
  rows: number;
}
export interface RemoteFile {
  name: string;
  size: number;
  isDir: boolean;
  isSymlink: boolean;
  modified: string;
  mode: string;
}
export interface Directory {
  path: string;
  files: RemoteFile[];
}
export interface LocalDirectory extends Directory {
  parent: string;
}
export interface FilePreview {
  text: string;
  truncated: boolean;
}
export interface RemoteTextFile {
  path: string;
  text: string;
  revision: string;
  lineEnding: "LF" | "CRLF" | "mixed";
  bom: boolean;
}
export interface TransferRequest {
  sessionId: string;
  direction: "upload" | "download";
  sources: string[];
  destination: string;
  conflict: "skip" | "replace";
}
export interface Transfer {
  id: string;
  sessionId: string;
  direction: "upload" | "download";
  name: string;
  destination: string;
  status:
    | "queued"
    | "scanning"
    | "running"
    | "cancelling"
    | "completed"
    | "failed"
    | "cancelled";
  current: string;
  totalBytes: number;
  doneBytes: number;
  totalFiles: number;
  completedFiles: number;
  skipped: number;
  error: string;
  startedAt: number;
  finishedAt: number;
}
export interface Session {
  id: string;
  host: Host;
  terminalNumber: number;
  name?: string;
  demo: boolean;
  wslDistribution?: string;
  localShell?: LocalShell;
  status: "connecting" | "connected" | "closed";
  reconnecting?: boolean;
  error?: string;
}
export interface WSLInfo {
  supported: boolean;
  installed: boolean;
  distributions: { name: string; running: boolean }[];
  message: string;
}
export interface LocalShell {
  id: string;
  name: string;
  path: string;
}
export interface LocalShellInfo {
  supported: boolean;
  shells: LocalShell[];
  message: string;
}
export interface TerminalHandle {
  ready: () => boolean;
  send: (text: string) => void;
  paste: (text: string) => void;
  pasteFromClipboard: () => void;
  clear: () => void;
  focus: () => void;
  readBuffer: () => string;
  flushHistory: () => void;
  connectionMessage: (message: string, reset?: boolean) => Promise<void>;
  search: (text: string) => boolean;
  size: () => TerminalSize;
}
