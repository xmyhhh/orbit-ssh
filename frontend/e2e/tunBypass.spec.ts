import { expect, test, type Page } from "@playwright/test";
import { defaultShortcuts } from "../src/shortcuts";

// The preferences dialog only shows the bypass-TUN row on desktop builds, so
// the test injects the same bridge the Wails runtime exposes.
async function prepare(
  page: Page,
  status: { supported: boolean; adapter?: string; address?: string; error?: string },
) {
  await page.addInitScript(
    ({ shortcuts, status }) => {
      const mock = { saved: [] as unknown[] };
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
        GetTUNBypassStatus: async () => ({
          supported: status.supported,
          enabled: false,
          adapter: status.adapter ?? "",
          address: status.address ?? "",
          error: status.error ?? "",
        }),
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
        ListMCPCommands: async () => [],
        DataDirectory: async () => "C:/data",
        SavePreferences: async (preferences: unknown) => {
          mock.saved.push(preferences);
        },
      };
      Object.assign(window, {
        __tunMock: mock,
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
    { shortcuts: defaultShortcuts, status },
  );
  await page.goto("/");
  await page.getByRole("button", { name: "偏好设置", exact: true }).click();
  await page.getByRole("tab", { name: "行为", exact: true }).click();
}

test("bypass TUN is offered and persists the preference", async ({ page }) => {
  await prepare(page, { supported: true, adapter: "WLAN", address: "192.168.1.20" });
  const toggle = page.getByRole("switch", { name: "绕过 TUN", exact: true });
  await expect(toggle).toBeVisible();
  await expect(toggle).toHaveAttribute("aria-checked", "false");
  await toggle.click();
  await expect(toggle).toHaveAttribute("aria-checked", "true");
  await expect(page.getByRole("status")).toContainText("当前出口：WLAN");
  const saved = await page.evaluate(
    () => (window as any).__tunMock.saved.at(-1).bypassTUN,
  );
  expect(saved).toBe(true);
});

test("bypass TUN shows the platform limitation instead of pretending to work", async ({
  page,
}) => {
  await prepare(page, {
    supported: false,
    error: "没有找到可用的物理网卡（可能只存在 TUN 虚拟网卡）",
  });
  const toggle = page.getByRole("switch", { name: "绕过 TUN", exact: true });
  // Enabling a switch that cannot work must be refused, not saved and then
  // silently ignored at connect time.
  await expect(toggle).toBeDisabled();
  await expect(page.getByRole("status")).toContainText("没有找到可用的物理网卡");
});

test("bypass TUN explains the Windows forwarding limitation", async ({ page }) => {
  await prepare(page, { supported: true, adapter: "WLAN", address: "192.168.1.20" });
  const toggle = page.getByRole("switch", { name: "绕过 TUN", exact: true });
  await toggle.click();
  await expect(
    page.getByText("系统会忽略网卡绑定", { exact: false }),
  ).toBeVisible();
});
