import { isToolSelectableForAll } from "./agent-tool-select.ts";
import assert from "node:assert/strict";
import test from "node:test";

test("select-all includes enabled, ungated tools", () => {
  assert.equal(isToolSelectableForAll({ key: "add_task_scope", enabled: true }, true), true);
  assert.equal(isToolSelectableForAll({ key: "add_task_scope", enabled: true }, false), true);
});

test("select-all excludes globally disabled tools even when capture is on", () => {
  assert.equal(isToolSelectableForAll({ key: "add_task_scope", enabled: false }, true), false);
  assert.equal(isToolSelectableForAll({ key: "traffic_get", enabled: false }, true), false);
});

test("select-all excludes capture-gated traffic tools when capture is off", () => {
  assert.equal(isToolSelectableForAll({ key: "traffic_search", enabled: true }, false), false);
  assert.equal(isToolSelectableForAll({ key: "traffic_get", enabled: true }, false), false);
  assert.equal(isToolSelectableForAll({ key: "traffic_search", enabled: true }, true), true);
  assert.equal(isToolSelectableForAll({ key: "traffic_get", enabled: true }, true), true);
});
