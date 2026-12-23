import { test } from "node:test";
import assert from "node:assert/strict";
import { mergeStudioEdits } from "../web/js/views/character-studio-edits.js";

const base = { id: "c", assetRevision: 4, looks: [{ id: "a", appearance: "旧设定", assetRevision: 3 }] };
const draft = { ...base, looks: [{ ...base.looks[0], appearance: "新设定" }] };

test("studio adoption preserves generated images, unrelated edits and current revisions", () => {
  const current = { ...base, assetRevision: 5, looks: [{ id: "b" }, {
    ...base.looks[0], label: "新名称", refSpecs: [{ path: "new.png" }], imageVersion: 4, assetRevision: 4,
  }] };
  const merged = mergeStudioEdits(base, draft, current);
  assert.deepEqual(merged.looks[1], { ...current.looks[1], appearance: "新设定" });
  assert.equal(merged.assetRevision, 5);
  assert.deepEqual(mergeStudioEdits(draft, base, merged), current);
  assert.equal(current.looks[1].appearance, "旧设定");
});

test("studio adoption refuses a conflicting field, deleted look or missing role", () => {
  assert.throws(() => mergeStudioEdits(base, draft, { ...base, looks: [{ id: "a", appearance: "并发修改" }] }), /同一字段/);
  assert.throws(() => mergeStudioEdits(base, draft, { ...base, looks: [] }), /移除/);
  assert.throws(() => mergeStudioEdits(base, draft, null), /角色/);
});

test("typing during an earlier save keeps new input on the returned revision", () => {
  const server = { ...base, looks: [{ ...base.looks[0], assetRevision: 5, appearance: "刚保存" }] };
  const merged = mergeStudioEdits(base, draft, server, { typing: true });
  assert.equal(merged.looks[0].appearance, "新设定");
  assert.equal(merged.looks[0].assetRevision, 5);
});
