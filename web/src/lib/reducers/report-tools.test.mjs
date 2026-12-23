import { applyReportTemplate, diffReportLines, hasReportDiff, reportTemplateSkeleton } from "../report-tools.ts";
import assert from "node:assert/strict";
import test from "node:test";

test("report diff marks unchanged, removed and added lines", () => {
  const lines = diffReportLines("a\nb\nc", "a\nx\nc\nd");
  assert.deepEqual(
    lines.map((line) => `${line.kind}:${line.text}`),
    ["same:a", "del:b", "add:x", "same:c", "add:d"],
  );
  assert.equal(hasReportDiff(lines), true);
});

test("report diff of identical or empty bodies has no changes", () => {
  assert.equal(hasReportDiff(diffReportLines("same\nbody", "same\nbody")), false);
  assert.deepEqual(diffReportLines("", ""), []);
});

test("report templates fill an empty draft and append to existing content", () => {
  const skeleton = reportTemplateSkeleton("executive");
  assert.match(skeleton, /Executive Summary/);
  assert.equal(applyReportTemplate("   ", "executive"), skeleton);
  assert.equal(
    applyReportTemplate("Existing text\n", "remediation"),
    `Existing text\n\n${reportTemplateSkeleton("remediation")}`,
  );
});
