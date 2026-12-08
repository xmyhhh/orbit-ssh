import { expect, test } from "@playwright/test";

test("remote hosts can be reordered by dragging", async ({ page }) => {
  await page.addInitScript(() => {
    const hosts = ["Alpha", "Bravo", "Charlie"].map((name, index) => ({
      id: `host-${index}`,
      name,
      address: `${name.toLowerCase()}.example`,
      port: 22,
      username: "tester",
      group: "Test",
      authType: "password",
      keyPath: "",
      color: "mint",
      favorite: false,
      lastConnected: "",
    }));
    localStorage.setItem(
      "orbit-ssh-preview-v1",
      JSON.stringify({ hosts, knownHosts: {}, preferences: {} }),
    );
  });

  await page.goto("/");
  const cards = page.locator(".host-card");
  const names = page.locator(".host-card h3");
  await expect(cards).toHaveCount(3);
  await expect(names).toHaveText(["Alpha", "Bravo", "Charlie"]);

  const source = cards.filter({ hasText: "Charlie" });
  const target = cards.filter({ hasText: "Alpha" });
  await source
    .locator(".host-drag-handle")
    .dragTo(target, { targetPosition: { x: 8, y: 20 } });

  await expect(names).toHaveText(["Charlie", "Alpha", "Bravo"]);
});
