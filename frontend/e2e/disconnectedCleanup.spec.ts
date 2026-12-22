import { expect, test, type Page } from "@playwright/test";
import { defaultShortcuts } from "../src/shortcuts";

async function prepare(page: Page) {
  await page.addInitScript(
    ({ shortcuts }) => {
      const listeners = new Map<string, Set<(...args: unknown[]) => void>>();
      const emit = (name: string, ...args: unknown[]) => {
        for (const callback of listeners.get(name) ?? []) callback(...args);
      };
      const host = {
        id: "closed-host",
        name: "Disconnected Test",
        username: "tester",
        address: "closed.test",
        port: 22,
        authType: "password",
        keyPath: "",
        group: "Test",
        color: "mint",
        favorite: false,
        lastConnected: "",
      };
      const api = {
        LoadState: async () => ({
          hosts: [host],
          knownHosts: {},
          preferences: {
            theme: "light",
            hostLayout: "grid",
            fontSize: 14,
            lineHeight: 1.35,
            confirmClose: true,
            closeToTray: true,
            terminalHistoryEnabled: true,
            terminalHistoryLimit: 20,
            keepAliveSeconds: 30,
            mcpEnabled: false,
            mcpAllowConnections: false,
            mcpAllowTerminalInput: false,
            mcpAllowFileAccess: false,
            mcpPort: 8765,
            shortcuts,
          },
        }),
        GetPlatform: async () => "windows",
        HasSavedPassword: async () => true,
        ListMCPCommands: async () => [],
        Connect: async (id: string) => {
          emit(`ssh:connected:${id}`);
        },
      };
      Object.assign(window, {
        __sshMock: { emit },
        go: {
          app: {
            App: new Proxy(api, {
              get: (target, key) =>
                target[key as keyof typeof target] ?? (async () => {}),
            }),
          },
        },
        runtime: {
          EventsOnMultiple: (
            name: string,
            callback: (...args: unknown[]) => void,
          ) => {
            if (!listeners.has(name)) listeners.set(name, new Set());
            listeners.get(name)!.add(callback);
            return () => listeners.get(name)?.delete(callback);
          },
          ClipboardSetText: async () => true,
        },
      });
    },
    { shortcuts: defaultShortcuts },
  );
  await page.goto("/");
  await page
    .getByRole("button", { name: "Disconnected Test", exact: true })
    .click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page.locator(".terminal-session")).toHaveCount(1);
  return page.locator(".terminal-session").getAttribute("data-session-id");
}

async function disconnect(page: Page, id: string) {
  await page.evaluate(
    (id) => (window as any).__sshMock.emit(`ssh:closed:${id}`, "模拟连接断开"),
    id,
  );
}

test("one click closes every disconnected session without confirmation", async ({
  page,
}) => {
  const id = (await prepare(page))!;
  await disconnect(page, id);
  await expect(page.locator(".tabbar-cleanup")).toContainText("关闭已断开");
  await expect(page.locator(".tabbar-cleanup")).toContainText("1");

  await page.getByRole("button", { name: "关闭全部 1 个已断开的会话" }).click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page.locator(".terminal-session")).toHaveCount(0);
  await expect(page.locator(".tabbar-cleanup")).toHaveCount(0);
  await expect(page.locator(".toast")).toContainText("已关闭 1 个已断开的会话");
});

test("closing a host tab whose sessions all dropped skips the prompt", async ({
  page,
}) => {
  await prepare(page);
  await page.getByRole("button", { name: "新建终端", exact: true }).click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page.locator(".terminal-session")).toHaveCount(2);
  const ids = await page
    .locator(".terminal-session")
    .evaluateAll((nodes) =>
      nodes.map((node) => node.getAttribute("data-session-id")!),
    );
  for (const id of ids) await disconnect(page, id);
  await expect(page.locator(".tabbar-cleanup")).toContainText("2");

  await page
    .getByRole("button", { name: "关闭 Disconnected Test 的全部会话" })
    .click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page.locator(".terminal-session")).toHaveCount(0);
});

test("a live host tab still asks before closing", async ({ page }) => {
  await prepare(page);
  await page
    .getByRole("button", { name: "关闭 Disconnected Test 的全部会话" })
    .click();
  await expect(page.getByRole("dialog")).toContainText("断开这次连接？");
  await page.getByRole("button", { name: "取消", exact: true }).click();
  await expect(page.locator(".terminal-session")).toHaveCount(1);
});
