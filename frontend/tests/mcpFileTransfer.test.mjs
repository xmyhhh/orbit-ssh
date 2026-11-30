import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";

const bridge = readFileSync(new URL("../src/bridge.ts", import.meta.url), "utf8");
const dialog = readFileSync(
  new URL("../src/dialogs/PreferencesDialog.tsx", import.meta.url),
  "utf8",
);

test("MCP file transfer defaults to disabled with no directory", () => {
  assert.match(bridge, /mcpAllowFileTransfer:\s*false/);
  assert.match(bridge, /mcpFileTransferDirectory:\s*""/);
});

test("MCP preferences expose the transfer permission and sandbox directory", () => {
  assert.match(dialog, /允许 AI 传输文件/);
  assert.match(dialog, /MCP 文件传输目录/);
  assert.match(dialog, /SelectLocalDirectory/);
});
