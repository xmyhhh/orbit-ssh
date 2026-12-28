import { expect, test, type Page } from "@playwright/test";
import { defaultShortcuts } from "../src/shortcuts";

// The vault UI only appears in desktop builds, so the test injects the same
// bridge the Wails runtime exposes and keeps the lock state in memory.
async function prepare(page: Page) {
  await page.addInitScript(
    ({ shortcuts }) => {
      const state = { configured: false, unlocked: false, request: null as unknown };
      const listeners = new Map<string, Set<(data: unknown) => void>>();
      const api = {
        LoadState: async () => ({
          hosts: [],
          knownHosts: {},
          preferences: {
            theme: "light",
            hostLayout: "grid",
            fontSize: 14,
            lineHeight: 1.35,
            confirmClose: false,
            closeToTray: true,
            launchAtLogin: false,
            terminalHistoryEnabled: false,
            terminalHistoryLimit: 20,
            keepAliveSeconds: 30,
            mcpEnabled: false,
            mcpAllowConnections: false,
            mcpAllowSavedPasswords: false,
            mcpAllowTerminalInput: false,
            mcpAllowDirectCommands: false,
            mcpAllowFileAccess: false,
            mcpAllowFileTransfer: false,
            mcpFileTransferDirectory: "",
            mcpPort: 8765,
            bypassTUN: false,
            shortcuts,
          },
        }),
        GetPlatform: async () => "windows",
        GetMCPStatus: async () => ({
          enabled: false,
          running: false,
          allowInput: false,
          allowConnections: false,
          allowFileAccess: false,
          endpoint: "",
          token: "",
          error: "",
          historyError: "",
        }),
        GetTUNBypassStatus: async () => ({
          supported: true,
          enabled: false,
          adapter: "",
          address: "",
          error: "",
        }),
        GetCredentialAudit: async () => ({ entries: [], error: "" }),
        GetVaultStatus: async () => ({
          configured: state.configured,
          unlocked: state.unlocked,
          autoLockHours: 24,
        }),
        SetupVault: async () => {
          state.configured = true;
          state.unlocked = true;
          return { migrated: 1, warning: "" };
        },
        UnlockVault: async () => {
          state.unlocked = true;
        },
        LockVault: async () => {
          state.unlocked = false;
        },
        ChangeVaultPassword: async () => {},
        CleanupLegacyCredentials: async () => ({ removed: 0, warning: "" }),
        SavePreferences: async () => {},
        DataDirectory: async () => "C:/data",
        ListMCPCommands: async () => [],
        ListMCPVaultUnlocks: async () => (state.request ? [state.request] : []),
        UnlockMCPVaultRequest: async () => {
          state.unlocked = true;
          state.request = null;
        },
        DenyMCPVaultRequest: async () => {
          state.request = null;
        },
      };
      const runtime = {
        EventsOnMultiple: (
          name: string,
          callback: (data: unknown) => void,
        ) => {
          let set = listeners.get(name);
          if (!set) {
            set = new Set();
            listeners.set(name, set);
          }
          set.add(callback);
          return () => set.delete(callback);
        },
      };
      Object.assign(window, {
        __vaultMock: state,
        __emitVault: (name: string, data: unknown) => {
          listeners.get(name)?.forEach((callback) => callback(data));
        },
        go: {
          app: {
            App: new Proxy(api, {
              get: (target, key) =>
                target[key as keyof typeof target] ?? (async () => {}),
            }),
          },
        },
        runtime,
      });
    },
    { shortcuts: defaultShortcuts },
  );
  await page.goto("/");
  await page.getByRole("button", { name: "偏好设置", exact: true }).click();
  await page.getByRole("tab", { name: "安全", exact: true }).click();
}

test("vault can be enabled, locked and unlocked", async ({ page }) => {
  await prepare(page);
  await expect(page.getByText("未启用", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "启用", exact: true }).click();
  await page
    .getByLabel("主密码", { exact: true })
    .fill("correct horse battery staple");
  await page
    .getByLabel("确认主密码", { exact: true })
    .fill("correct horse battery staple");
  await page.getByRole("button", { name: "启用并迁移" }).click();
  await expect(
    page.getByText("已启用，当前已解锁", { exact: true }),
  ).toBeVisible();
  await expect(page.getByText(/迁移 1 条凭据/)).toBeVisible();

  await page.getByRole("button", { name: "立即锁定" }).click();
  await expect(
    page.getByText("已启用，当前已锁定", { exact: true }),
  ).toBeVisible();

  await page.getByRole("button", { name: "解锁", exact: true }).click();
  await page
    .getByLabel("主密码", { exact: true })
    .fill("correct horse battery staple");
  await page
    .getByRole("button", { name: "解锁", exact: true })
    .last()
    .click();
  await expect(
    page.getByText("已启用，当前已解锁", { exact: true }),
  ).toBeVisible();
});

test("AI unlock request asks the user for the master password", async ({
  page,
}) => {
  await prepare(page);
  const now = Date.now();
  await page.evaluate(
    ({ createdAt, expiresAt }) => {
      const mock = (
        window as unknown as {
          __vaultMock: { configured: boolean; unlocked: boolean; request: unknown };
          __emitVault: (name: string, data: unknown) => void;
        }
      );
      mock.__vaultMock.configured = true;
      mock.__vaultMock.unlocked = false;
      mock.__vaultMock.request = {
        id: "vault-test-request",
        reason: "需要使用已保存的密码登录",
        createdAt,
        expiresAt,
      };
      mock.__emitVault("vault:unlock-request", mock.__vaultMock.request);
    },
    { createdAt: now, expiresAt: now + 300_000 },
  );
  const dialog = page
    .getByRole("dialog")
    .filter({ hasText: "AI 请求解锁保管库" });
  await expect(dialog).toBeVisible();
  await expect(dialog).toContainText("需要使用已保存的密码登录");
  await expect(dialog).toContainText("闲置 24 小时后自动锁定");
  await dialog
    .getByLabel("主密码", { exact: true })
    .fill("correct horse battery staple");
  await dialog.getByRole("button", { name: "解锁", exact: true }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByText(/已按 AI 请求解锁保管库/)).toBeVisible();
});
