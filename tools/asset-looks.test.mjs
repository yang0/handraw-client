import { test } from "node:test";
import assert from "node:assert/strict";
import { chapterCast, chapterLook, generationTargets } from "../web/js/views/asset-looks.js";

const white = { id: "white", chapterKeys: ["one", "two"], refSpecs: [{ path: "white.png" }] };
const rain = { id: "rain", preferredChapters: ["one"], needsUpdate: true, refSpecs: [{ path: "old.png" }] };
const black = { id: "black", chapterKeys: ["three"] };
const person = { id: "a", name: "林雪", chapterKeys: ["one", "two"], looks: [white, rain, black] };

test("chapter casting checks the chosen look even when another has a valid image", () => {
  assert.equal(chapterLook(person, ["one"]), rain);
  assert.deepEqual(chapterCast([person], "one", "").missing, [person]);
  assert.deepEqual(chapterCast([person], "two", "").missing, []);
  assert.deepEqual(chapterCast([person], "three", "林雪").missing, [person]);
  for (const field of ["blockedChapters", "detachedChapters"]) {
    assert.deepEqual(chapterCast([{ ...person, [field]: ["one"] }], "one", "林雪").mentioned, []);
  }
});

test("chapter batch only expands linked looks and retries exact failures", () => {
  const selected = [{ kind: "character", item: person }, { kind: "prop", item: { id: "sword" } }];
  const targets = failures => generationTargets(selected, ["one"], () => rain, failures);
  assert.deepEqual(targets().map(t => t.draftKey), ["character:a:white", "character:a:rain", "prop:sword:sword"]);
  assert.deepEqual(targets().filter(t => !t.extra && !t.hasImg).map(t => t.item.id), ["a", "sword"]);
  const failed = targets({ "character:a:rain": "timeout", "character:a:black": "timeout" });
  assert.deepEqual(failed.map(t => t.lookId), ["rain"]);
  assert.equal(failed[0].hasImg, false);
});
