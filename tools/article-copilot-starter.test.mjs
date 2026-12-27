import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { execFileSync } from "node:child_process";

const ROOT = path.resolve(import.meta.dirname, "..");
const ARTICLE_JS = path.join(ROOT, "web/js/views/article.js");

test("article.js passes syntax check and does not reference undefined runAiCopilot", () => {
  execFileSync(process.execPath, ["--check", ARTICLE_JS], { stdio: "pipe" });

  const src = fs.readFileSync(ARTICLE_JS, "utf8");
  assert.doesNotMatch(src, /\brunAiCopilot\b/, "undefined runAiCopilot must not be called in article.js");
  assert.match(src, /async function runAiArticleEdit\s*\(\s*\{\s*instructionOverride,\s*modeOverride/);
});

test("article write-mode autoRun starter (文章拆解) routes through runAiArticleEdit", () => {
  const src = fs.readFileSync(ARTICLE_JS, "utf8");
  const idx = src.indexOf("else if (p.autoRun)");
  assert.notEqual(idx, -1, "expected autoRun branch for write-mode starters");

  const branch = src.slice(idx, idx + 320);
  assert.match(branch, /runAiArticleEdit\s*\(/, "autoRun starter must call runAiArticleEdit");
  assert.match(branch, /instructionOverride\s*:\s*p\.template/, "autoRun starter must pass p.template as instructionOverride");
  assert.match(branch, /modeOverride\s*:/, "autoRun starter must pass modeOverride");
});
