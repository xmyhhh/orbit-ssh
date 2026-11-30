import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";

const dialog = readFileSync(
  new URL("../src/dialogs/PreferencesDialog.tsx", import.meta.url),
  "utf8",
);
const bridge = readFileSync(
  new URL("../src/bridge.ts", import.meta.url),
  "utf8",
);

test("launch at login defaults to disabled", () => {
  assert.match(bridge, /launchAtLogin:\s*false/);
});

test("preferences expose launch at login on desktop only", () => {
  assert.match(dialog, /开机自动启动/);
  assert.match(dialog, /preferences\.launchAtLogin/);
  assert.match(dialog, /isDesktop\(\) && !isAndroid\(\)/);
});
