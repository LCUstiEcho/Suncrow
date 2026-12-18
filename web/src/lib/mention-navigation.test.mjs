import { mentionTargetHref } from "./mention-navigation.ts";
import assert from "node:assert/strict";
import test from "node:test";

function preview(kind, facets, ownerScope) {
  return {
    source_ref: { entity_kind: kind, resource_ref_id: 1 },
    display: { kind_label_key: `mention.kind.${kind}`, label: "Test" },
    facets,
    ...(ownerScope ? { owner_scope: ownerScope } : {}),
    lifecycle: "active",
    freshness: "fresh",
    badges: [],
    preview_hash: "sha256:test",
  };
}

test("finding and company previews route to their detail pages", () => {
  assert.equal(mentionTargetHref(preview("finding", { finding_id: 12 })), "/function/findings/detail?id=12");
  assert.equal(mentionTargetHref(preview("company", { company_id: "7" })), "/function/companies/detail?id=7");
});

test("external assets route with plane, owner scope and their matching tab", () => {
  assert.equal(
    mentionTargetHref(
      preview(
        "asset",
        { asset_id: 4, asset_kind: "app", plane: "external" },
        { kind: "company", company_id: 3, label: "Acme" },
      ),
    ),
    "/function/assets?plane=external&owner_scope=company%3A3&company_id=3&tab=app",
  );
  assert.equal(
    mentionTargetHref(
      preview("asset", { asset_id: 8, asset_kind: "identity", plane: "external" }, { kind: "unassigned" }),
    ),
    "/function/assets?plane=external&owner_scope=unassigned&tab=overview",
  );
});

test("intranet and cloud assets route using their asset type filter", () => {
  assert.equal(
    mentionTargetHref(
      preview("asset", { asset_id: 9, asset_kind: "service", plane: "intranet" }, { kind: "company", company_id: 2 }),
    ),
    "/function/assets?plane=intranet&owner_scope=company%3A2&company_id=2&type=service",
  );
  assert.equal(
    mentionTargetHref(preview("asset", { asset_id: 10, asset_kind: "device", plane: "cloud" }, { kind: "unassigned" })),
    "/function/assets?plane=cloud&owner_scope=unassigned&type=device",
  );
});

test("previews without safe routing identity return null", () => {
  assert.equal(mentionTargetHref(null), null);
  assert.equal(mentionTargetHref(undefined), null);
  assert.equal(mentionTargetHref(preview("finding", {})), null);
  assert.equal(mentionTargetHref(preview("company", { company_id: 0 })), null);
  assert.equal(mentionTargetHref(preview("asset", { asset_kind: "app" })), null);
  assert.equal(mentionTargetHref(preview("asset", { asset_kind: "app", plane: "external" })), null);
  assert.equal(
    mentionTargetHref(preview("asset", { asset_kind: "app", plane: "external" }, { kind: "company" })),
    null,
  );
  assert.equal(mentionTargetHref(preview("task", {})), null);
});
