import test from "node:test";
import assert from "node:assert/strict";
import { extractVoiceoverScript, draftLengthLabel, spokenLength } from "../web/js/views/novel-voiceover.js";

test("only narration and spoken dialogue count and copy", () => {
  const draft = `# 回执
## 场1 内 · 大厅 · 黄昏
人物：
林遥（我；白衬衣）
场景：玻璃台面。
[画面] 林遥把回执递给办事员。
[旁白] 我提前到了。
[SFX] 啪！（拍桌子）
办事员（压低声音）：明天再来！
我：为什么？
【对白】办事员：已经 5 点了。
音效：咚咚。
[画面文字] 17:00
---HANDOFF---
我：下一章`;
  const spoken = extractVoiceoverScript(draft);
  assert.equal(spoken, "我提前到了。\n明天再来！\n为什么？\n已经 5 点了。");
  assert.equal(spokenLength(spoken), 17);
  assert.equal(draftLengthLabel(draft), "口播 17 字");
  assert.equal(draftLengthLabel(draft.replace("玻璃台面", "台面".repeat(1000))), "口播 17 字");
});

test("streaming headers, manual edits and plain prose", () => {
  assert.equal(draftLengthLabel("# 开头\n人物：\n林遥（我）", true), "口播 0 字");
  assert.equal(draftLengthLabel("【画面】风起。\n【旁白】 再见。\n[对白] 回来！"), "口播 4 字");
  assert.equal(draftLengthLabel("[画面] 雨夜\n[旁白] " + "雨".repeat(500)), "口播 500 字");
  assert.equal(draftLengthLabel("故事。"), "3 字");
});
