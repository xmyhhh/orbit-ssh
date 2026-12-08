import assert from "node:assert/strict";
import test from "node:test";
import { reorderHosts } from "../src/hostOrder.ts";

const item = (id) => ({ id, name: id });

test("reorderHosts inserts a source before or after a target without mutating input", () => {
  const input = [item("a"), item("b"), item("c"), item("d")];

  assert.deepEqual(
    reorderHosts(input, "d", "b", "before").map(({ id }) => id),
    ["a", "d", "b", "c"],
  );
  assert.deepEqual(
    reorderHosts(input, "a", "c", "after").map(({ id }) => id),
    ["b", "c", "a", "d"],
  );
  assert.deepEqual(
    input.map(({ id }) => id),
    ["a", "b", "c", "d"],
  );
});

test("reorderHosts preserves hidden entries and ignores invalid or unchanged moves", () => {
  const input = [item("a"), item("hidden"), item("b"), item("c")];

  assert.deepEqual(
    reorderHosts(input, "c", "b", "before").map(({ id }) => id),
    ["a", "hidden", "c", "b"],
  );
  assert.equal(reorderHosts(input, "a", "a"), input);
  assert.equal(reorderHosts(input, "missing", "a"), input);
  assert.equal(reorderHosts(input, "a", "missing"), input);
});
