import { groupLLMProfiles, profileGroupId } from "./profile-groups.ts";
import assert from "node:assert/strict";
import test from "node:test";

const profile = (id, patch = {}) => ({
  id: String(id),
  name: `key-${id}`,
  format: "openai",
  base_url: "https://opencode.ai/inference/go/openai/v1",
  model: "kimi-k3",
  is_default: false,
  ...patch,
});

test("same provider/model/endpoint is one key group, even without a stored id", () => {
  const a = profile(1);
  const b = profile(2, { key_group: profileGroupId(a) });
  assert.equal(profileGroupId(b), profileGroupId(a));
  assert.equal(groupLLMProfiles([a, b]).length, 1);
});

test("groups sort the active key first and keep priority order for backups", () => {
  const groups = groupLLMProfiles([
    profile(1, { priority: 10 }),
    profile(2, { is_default: true }),
    profile(3, { priority: 20 }),
  ]);
  assert.equal(groups.length, 1);
  assert.deepEqual(
    groups[0].profiles.map((item) => item.id),
    ["2", "3", "1"],
  );
});

test("different models and endpoints stay separate", () => {
  const groups = groupLLMProfiles([
    profile(1),
    profile(2, { model: "glm-5.3" }),
    profile(3, { base_url: "https://api.example.com/v1/" }),
  ]);
  assert.equal(groups.length, 3);
});

test("a trailing endpoint slash does not split a group", () => {
  const groups = groupLLMProfiles([profile(1), profile(2, { base_url: `${profile(1).base_url}/` })]);
  assert.equal(groups.length, 1);
});
