import { expect, test, type Page } from "@playwright/test";
import { defaultShortcuts } from "../src/shortcuts";

// The vault UI only appears in desktop builds, so the test injects the same
// bridge the Wails runtime exposes and keeps the lock state in memory.
async function prepare(page: Page) {
  await page.addInitScript(
    ({ shortcuts }) => {
      const state = { configured: false, unlocked: false };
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
          autoLockMinutes: 15,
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
      };
      Object.assign(window, {
        __vaultMock: state,
        go: {
          app: {
            App: new Proxy(api, {
              get: (target, key) =>
                target[key as keyof typeof target] ?? (async () => {}),
            }),
          },
        },
        runtime: { EventsOnMultiple: () => () => {} },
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
