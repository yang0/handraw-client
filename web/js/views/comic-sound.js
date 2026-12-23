import { api, el, localImg, onEvent, showStackedModal, toast } from "../api.js";
import { characterAudition } from "./character-audition.js";
import { revealWorkPath } from "../lightbox.js";
import { NOVEL_VIDEO_VOICES as voices } from "./canvas-novel-video.js";

const base = "/api/canvas/novel/video/";
const button = (text, onClick, style = "") => el("button", { type: "button", class: "btn btn-sm " + style, onClick }, text);
const option = (value, text) => el("option", { value }, text);
const voiceName = id => voices.find(v => v.id === id)?.name || id || "自动选声";
const note = text => el("small", { class: "cs-note" }, text);
const request = (path, data) => api("POST", base + path, data);
const busyChapters = new Map();
const VOLC_AUDIO_DOCS_URL = "https://docs.volcengine.com/docs/ark/seed-audio-1-5?lang=zh";

function volcAudioDocsLink(label = "查看开通文档") {
  return el("a", {
    href: VOLC_AUDIO_DOCS_URL,
    target: "_blank",
    rel: "noopener noreferrer",
    class: "cs-doc-link",
    style: { color: "var(--accent)", fontWeight: "600", textDecoration: "underline" },
    onClick: (ev) => {
      ev.preventDefault();
      api("POST", "/api/open", { url: VOLC_AUDIO_DOCS_URL }).catch(() => {
        window.open(VOLC_AUDIO_DOCS_URL, "_blank", "noopener");
      });
    },
  }, label);
}

// A pencil stroke with a moving nib. Its size stays fixed while the label changes.
function ink(label) {
  const pen = el("span", { class: "cs-pen", "aria-hidden": "true" });
  pen.innerHTML = '<svg viewBox="0 0 76 34" fill="none" stroke="#623d2e" stroke-linecap="round" stroke-linejoin="round" stroke-width="1.65"><path d="M4 27q10-6 19-1t14-1q7-4 14 0" stroke="#c75235" class="cs-trace"/><g><path d="m4 27 5-9L24 3q3-2 6 1t0 5L14 24Z" fill="#ffe1a8"/><path d="M9 18q5 2 5 6M21 6l6 6M6 24l2 2M12 20l11-11"/><path d="m24 3 6 6q3-3 0-5t-6-1" fill="#c75235"/></g></svg>';
  return el("span", { class: "cs-working", role: "status" }, pen, el("span", null, label));
}

function makePanel(title) {
  const content = el("div", { class: "cs-content" });
  const status = el("div", { class: "cs-feedback", "aria-live": "polite" });
  const result = el("div", { class: "cs-result" });
  const footer = el("div", { class: "cs-actions" });
  function keyField(ark) {
    const name = ark ? "火山方舟" : "豆包语音";
    const key = el("input", { type: "password", class: "input", autocomplete: "off",
      placeholder: name + " API Key", "aria-label": name + " API Key" });
    const row = el("div", { class: "cs-row" }, key, button("保存密钥", () => run("正在保存", async () => {
      if (!key.value.trim()) throw new Error("请输入" + name + " API Key");
      const env = await request("secret", { [ark ? "arkApiKey" : "apiKey"]: key.value.trim() });
      if (!env[ark ? "arkConfigured" : "ttsConfigured"]) throw new Error("未能保存密钥，请重试");
      key.value = "";
      settings.open = false;
      toast(name + "已配置");
    })));
    return row;
  }
  const arkKey = keyField(true), ttsKey = keyField(false);
  const settings = el("details", { class: "cs-settings" },
    el("summary", null, "语音服务设置"), arkKey, ttsKey);
  function showKeys(ark, tts) {
    arkKey.hidden = !ark;
    ttsKey.hidden = !tts;
    settings.firstChild.textContent = ark && tts ? "语音服务设置" : ark ? "火山方舟 · Seed-Audio 1.5" : "豆包语音 · Seed-TTS 2.0";
  }
  const panel = el("section", { class: "cs-panel" }, content, status, result, settings);
  const dlg = title ? showStackedModal(title, panel, [footer], { className: "comic-sound" }) : panel;

  const stop = () => dlg.querySelectorAll("audio,video").forEach(player => player.pause());
  dlg.addEventListener("close", stop);
  dlg.addEventListener("play", e => {
    dlg.querySelectorAll("audio,video").forEach(p => { if (p !== e.target) p.pause(); });
  }, true);
  async function run(label, work, feedback = status) {
    if (dlg.hasAttribute("aria-busy")) return;
    stop();
    const controls = [...dlg.querySelectorAll("button:not(.modal-close):enabled, input:enabled, select:enabled, textarea:enabled")];
    dlg.setAttribute("aria-busy", "true");
    controls.forEach(b => { b.disabled = true; });
    const progress = ink(label);
    status.replaceChildren();
    feedback.replaceChildren(progress);
    try {
      await work(progress.lastChild);
      feedback.replaceChildren();
    } catch (err) {
      feedback.replaceChildren(el("span", { role: "alert" }, err.message || "操作失败，请重试"));
    } finally {
      controls.forEach(b => { b.disabled = false; });
      dlg.removeAttribute("aria-busy");
    }
  }
  async function requireVoice(ark = false, tts = true) {
    const env = await api("GET", base + "config", null, { noCache: true });
    if ((ark && !env.arkConfigured) || (tts && !env.ttsConfigured)) {
      settings.open = true;
      throw new Error("请先配置" + (ark && !env.arkConfigured ? "火山方舟" : "豆包语音") + "密钥");
    }
  }
  function audition(voiceId, text, speed = 1.05, voicePrompt = "", characterName = "", saveClip) {
    async function generate(scope) {
      await requireVoice(!!voicePrompt, !voicePrompt);
      const res = await request("audition", {
        ...scope, voiceId, voicePrompt, text, speed, characterName, role: characterName ? "character" : "narrator",
        audioEngine: voicePrompt ? "seed_audio_1_5" : "seed_tts_2_0",
      });
      if (!res.audioPath) throw new Error("试听未返回音频");
      return res;
    }
    if (saveClip) return saveClip(generate);
    return run("正在生成试听", async () => {
      const res = await generate();
      if (!result.closest("dialog")?.open) return;
      result.querySelector(".cs-audition")?.remove();
      const audio = el("audio", { class: "cs-audition", controls: true, src: localImg(res.audioPath), "aria-label": "试听" });
      result.prepend(audio);
      await audio.play().catch(() => {});
    });
  }
  return { dlg, content, status, footer, result, run, requireVoice, audition, stop, showKeys };
}

// Voice settings live in the workbench. Changes use the same save queue as the role profile.
export function characterVoiceEditor(item, onChange, designVoice, kitId) {
  const p = makePanel();
  p.dlg.classList.add("cs-editor");
  const prompt = el("textarea", {
    class: "textarea", rows: 3, maxlength: 500, "aria-label": "声音描述",
    placeholder: "描述年龄感、音高、语气和说话习惯，例如声音偏低，语气平静，句尾收得很轻。",
  });
  const id = el("input", { class: "input", autocomplete: "off", "aria-label": "自定义音色 ID",
    placeholder: "输入火山引擎 Speaker ID" });
  const sample = el("textarea", { class: "textarea", rows: 2, maxlength: 120, "aria-label": "试听台词",
    placeholder: "写一句这个角色会说的话" });
  const defaultLine = "我一直记得，那天的风很轻，天也很蓝。";
  prompt.value = item.voicePrompt || "";
  id.value = item.voiceId || "";
  sample.value = item.auditionLine || defaultLine;
  let useID = !!id.value;
  let savedAsID = useID;
  const field = el("div", { class: "cs-field" });
  const mode = button("", () => {
    useID = !useID;
    paintMode();
    // Switching to an empty field is exploratory. Only persist an actual edit.
    if (current().value.trim()) updateVoice();
  }, "cs-mode");
  const listen = button("试听", () => {
    const text = sample.value.trim() || defaultLine;
    p.audition(useID ? id.value.trim() : "", text, 1.05,
      useID ? "" : prompt.value.trim(), item.name, saveClip);
  }, "btn-primary");
  const label = el("strong");
  const hint = el("input", { class: "input", maxlength: 160, autocomplete: "off",
    "aria-label": "音色要求", placeholder: "留空由 AI 设计，或写下偏好，如语速慢一点" });
  const feedback = el("div", { class: "cs-feedback", "aria-live": "polite" });
  const receipt = el("div", { class: "cs-receipt", role: "status" });
  const wand = button("", () => expand(designer.hidden), "cs-wand");
  wand.title = "AI 设计音色";
  wand.setAttribute("aria-label", wand.title);
  wand.innerHTML = '<svg viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="m3 18 10-10 3 3L6 21q-1 1-3-1t0-2Zm7-7 3 3"/><path d="m18 2 1 3 3 1-3 1-1 3-1-3-3-1 3-1Z" fill="currentColor" stroke-width=".7"/><path d="M6 3v5M3.5 5.5h5M18 15v5m-2.5-2.5h5"/></svg>';
  const design = button("设计音色", generate, "btn-primary");
  const designer = el("div", { class: "cs-designer" }, hint, design);
  function expand(open) {
    designer.hidden = !open;
    wand.setAttribute("aria-expanded", String(open));
    feedback.replaceChildren();
    if (open) hint.focus({ preventScroll: true });
  }
  hint.addEventListener("keydown", e => {
    if (e.isComposing || e.keyCode === 229 || !["Enter", "Escape"].includes(e.key)) return;
    e.preventDefault();
    e.stopPropagation();
    if (e.key === "Enter") generate();
    else { expand(false); wand.focus({ preventScroll: true }); }
  });
  async function generate() {
    if (p.dlg.hasAttribute("aria-busy") || useID) return;
    const previous = prompt.value;
    const restoreID = savedAsID;
    const dialog = p.dlg.closest("dialog");
    receipt.replaceChildren();
    await p.run("正在为" + (item.name || "角色") + "设计音色", async () => {
      const res = await designVoice(hint.value.trim());
      if (!p.dlg.isConnected || (dialog && !dialog.open)) return;
      const next = res?.voicePrompt?.trim();
      if (!next) throw new Error("没有生成声音描述，请重试");
      prompt.value = next;
      updateVoice();
      expand(false);
      hint.value = "";
      receipt.append(note(res.referencedNovel ? "已参考小说和角色设定" : "已参考角色设定"));
      if (restoreID || previous !== next) receipt.append(button("撤销", () => {
        prompt.value = previous;
        if (restoreID) { useID = true; paintMode(); }
        updateVoice();
      }, "cs-mode"));
    }, feedback);
  }
  function current() { return useID ? id : prompt; }
  function invalidate() {
    p.status.replaceChildren();
    listen.disabled = !current().value.trim();
  }
  function updateVoice() {
    savedAsID = useID && !!id.value.trim();
    receipt.replaceChildren();
    feedback.replaceChildren();
    invalidate();
    onChange({ voiceId: useID ? id.value.trim() : "", voicePrompt: useID ? "" : prompt.value.trim() });
  }
  function paintMode() {
    wand.hidden = useID || !designVoice;
    expand(false);
    receipt.replaceChildren();
    label.textContent = useID ? "自定义音色 ID" : "声音描述";
    mode.textContent = useID ? "改用声音描述" : "使用音色 ID";
    field.replaceChildren(current());
    p.showKeys(!useID, useID);
    invalidate();
  }
  for (const input of [prompt, id]) input.addEventListener("input", updateVoice);
  sample.addEventListener("input", () => {
    invalidate();
    onChange({ auditionLine: sample.value.trim() });
  });
  const hasLookVoice = item.looks?.some(look => look.voiceId || look.voicePrompt);
  const sharedHint = hasLookVoice ? "已有专属音色的造型会保留原设置。" : "不同造型共用这份设置。";
  const wave = el("span", { class: "cs-wave", "aria-hidden": "true" },
    ...[6,13,21,11,30,18,9,23,37,17,11,25,15,9,5].map(h => el("i", { style: { height: h + "px" } })));
  p.content.append(
    el("div", { class: "cs-note cs-provider-note" },
      "火山方舟 Seed-Audio-1.5 · 配音合成约 1 元/分钟 · ", volcAudioDocsLink()),
    el("header", { class: "cs-row cs-identity" },
      el("div", null, el("h3", null, item.name || "角色", " · 自定义音色"), note(sharedHint)), wave),
    el("div", { class: "cs-row" }, el("div", { class: "cs-voice-label" }, label, wand), mode),
    designer, feedback, field, receipt,
    el("strong", null, "试听台词"), sample,
    el("div", { class: "cs-row" }, note("生成试听可能产生语音服务费用。"), listen)
  );
  paintMode();
  const saveClip = kitId && item.id ? characterAudition(p, listen, kitId, item.id) : null;
  return p.dlg;
}


export function comicSoundButton(batchId, topicId, kitId, blocked = "") {
  return button("配音与视频", () => {
    if (blocked) { toast(blocked); return; }
    if (!batchId || !topicId) { toast("请先规划本章分镜"); return; }
    openComicSound({ batchId, topicId, kitId });
  }, "cs-launch");
}

export function openComicSound(target, onVideoReady) {
  const { batchId, topicId } = target;
  const key = JSON.stringify([batchId, topicId]);
  const p = makePanel("配音与视频");
  let data;
  let rate = 1;
  function draw(next) {
    if (!p.dlg.open) return;
    data = next;
    const [narr, ...cast] = data.cast;
    const narrator = el("select", { class: "select", "aria-label": "旁白音色" },
      option("auto", narr.name?.startsWith("旁白 · ") && data.options.narrator === "auto" ? "自动 · " + narr.name.slice(5) : "自动选择"),
      option("custom", "自定义旁白"),
      cast.length ? el("optgroup", { label: "跟随角色音色" }, ...cast.map(c => option("character:" + c.id, c.name))) : null,
      el("optgroup", { label: "预设音色" }, ...voices.map(v => option("voice:" + v.id, v.name))));
    narrator.value = data.options.narrator;
    const speed = el("select", { class: "select", "aria-label": "语速" },
      ...[0.9,1,1.05,1.1,1.2,1.3].map(v => option(v, v + "×")));
    speed.value = String(data.options.speed);
    const description = el("textarea", { class: "textarea", rows: 2, maxlength: 500,
      "aria-label": "旁白声音描述", placeholder: "例如，清冷的年轻女声，咬字清楚，像在回忆往事，情绪克制。" });
    description.value = data.options.narratorPrompt || "";
    const options = () => ({ narrator: narrator.value, speed: Number(speed.value), narratorPrompt: description.value.trim() });
    const save = button("保存旁白", () => inspect(options(), true), "btn-primary");
    const listen = button("试听旁白", () => {
      const custom = narrator.value === "custom";
      if (custom && !description.value.trim()) return description.focus();
      return p.audition(custom ? "" : narr.voice, narr.sample || "我一直记得，那天的风很轻，天也很蓝。",
        Number(speed.value), custom ? description.value.trim() : narr.prompt, custom ? "" : narr.actor);
    }, "cs-launch");
    listen.title = "用本章旁白试听，可能产生语音费用";
    const hint = note("");
    const settingsPanel = el("section", { class: "cs-narrator" },
      el("div", { class: "cs-row" }, el("strong", null, "旁白音色"), listen),
      el("div", { class: "cs-narrator-fields" }, narrator, el("label", null, "生成语速", speed)),
      description, el("div", { class: "cs-row" }, hint, save));
    function syncEditor() {
      const custom = narrator.value === "custom";
      const dirty = custom && (data.options.narrator !== "custom" ||
        description.value.trim() !== data.options.narratorPrompt || Number(speed.value) !== data.options.speed);
      description.hidden = !custom;
      save.hidden = !dirty;
      save.disabled = listen.disabled = custom && !description.value.trim();
      hint.textContent = dirty ? "保存后用于本章旁白，角色对白不变。" : custom ? "本章自定义旁白 · 火山方舟" :
        (narr.prompt || voiceName(narr.voice)) + " · 仅本章生效";
      for (const btn of p.footer.querySelectorAll("button")) btn.disabled = dirty || (btn === video && missing > 0);
    }
    narrator.onchange = speed.onchange = () => {
      if (narrator.value === "custom") {
        syncEditor();
        if (description.value === "") description.focus();
      } else inspect(options(), true);
    };
    description.oninput = syncEditor;
    const row = c => {
      const preview = c.auditionPath ? button("回放", () => {
        p.stop();
        p.result.querySelector(".cs-audition")?.remove();
        const audio = el("audio", { controls: true, class: "cs-audition", src: localImg(c.auditionPath),
          title: c.auditionText || "", "aria-label": c.name + "的上次试听" });
        p.result.prepend(audio);
        audio.play().catch(() => {});
      }, "cs-launch") : button("试听", () => p.audition(c.voice, c.sample || "", data.options.speed, c.prompt, c.actor));
      const label = c.prompt ? el("details", null, el("summary", null, "自定义音色"), note(c.prompt)) : note(voiceName(c.voice));
      return el("div", { class: "cs-speaker" }, el("strong", null, c.name), label, preview);
    };
    const audible = cast.filter(c => c.sample);
    const summary = el("div", { class: "cs-summary" },
      el("strong", null, data.lines + " 句口播"), note("分镜配图 " + data.ready + " / " + data.pages),
      note(data.linked ? "沿用资产库音色" : "沿用画布音色"));
    const speakers = audible.length ? el("div", { class: "cs-cast" }, ...audible.map(row)) : null;
    const missing = data.pages - data.ready;
    p.content.replaceChildren(
      el("div", { class: "cs-note cs-provider-note" },
        "火山方舟 Seed-Audio-1.5 · 配音合成约 1 元/分钟 · ", volcAudioDocsLink()),
      settingsPanel, summary, speakers,
      note("按改写稿顺序朗读旁白和对白。未匹配角色的对白由旁白代读。"),
      note(missing ? "还差 " + missing + " 张图，可先合成 MP3。补齐图片后可生成视频。" :
        "竖屏 MP4 · 1080 × 1920 · 30 帧。合成视频时自动配音，已有音轨会直接复用。"));
    p.result.replaceChildren();
    if (data.audio) {
      p.result.append(el("div", { class: "cs-row" },
        el("audio", { controls: true, preload: "metadata", src: localImg(data.audio), "aria-label": "完整配音" }),
        button("定位 MP3", () => revealWorkPath({ path: data.audio }))));
    }
    if (data.video) p.result.append(el("div", { class: "cs-row" },
      el("video", { controls: true, preload: "metadata", src: localImg(data.video), "aria-label": "合成视频" }),
      button("定位 MP4", () => revealWorkPath({ path: data.video }))));
    if (data.audio && data.mediaKey) {
      const players = [...p.result.querySelectorAll("audio, video")];
      const duration = el("span", { class: "cs-note", "aria-live": "polite" });
      const actions = el("div", { class: "cs-rate-actions" });
      const clock = ms => {
        const seconds = Math.round(ms / 1000);
        return Math.floor(seconds / 60) + ":" + String(seconds % 60).padStart(2, "0");
      };
      const presets = [0.8, 1, 1.1, 1.2, 1.25, 1.5, 2];
      const choices = presets.map(v => button(v + "×", () => setRate(v)));
      function setRate(v) {
        rate = v;
        for (const player of players) {
          player.preservesPitch = true;
          if (player.defaultPlaybackRate !== v) player.defaultPlaybackRate = v;
          if (player.playbackRate !== v) player.playbackRate = v;
        }
        choices.forEach((btn, i) => btn.setAttribute("aria-pressed", String(presets[i] === v)));
        duration.textContent = (data.durationMs ? clock(data.durationMs) + (v === 1 ? "" : " → " + clock(data.durationMs / v)) : "") +
          (presets.includes(v) ? "" : " · " + v + "×");
        const saved = data.rateExport;
        const controls = [];
        if (v !== 1 && v !== saved?.rate && v >= 0.8 && v <= 2) {
          controls.push(button("导出 " + v + "× " + (data.video ? "音视频" : "配音"), () => make("retime"), "btn-primary"));
        }
        if (saved && (v === 1 || v === saved.rate)) {
          controls.push(button(saved.rate + "× MP3", () => revealWorkPath({ path: saved.audio })));
          if (saved.video) controls.push(button(saved.rate + "× MP4", () => revealWorkPath({ path: saved.video })));
        }
        const hint = saved && (v === 1 || v === saved.rate) ? "已另存 · 点击定位" :
          (v < 0.8 || v > 2 ? "仅预览 · 导出请选择上方倍速" : "本地变速不变调 · 保留原版");
        actions.replaceChildren(note(hint), ...controls);
      }
      for (const player of players) {
        player.addEventListener("ratechange", () => {
          if (player.isConnected && player.playbackRate !== rate && !p.dlg.hasAttribute("aria-busy")) setRate(player.playbackRate);
        });
      }
      p.result.prepend(el("div", { class: "cs-rate" },
        el("div", { class: "cs-row" }, el("strong", null, data.video ? "音视频同步调速" : "配音调速"), duration),
        el("div", { class: "cs-rates", role: "group", "aria-label": "预览和导出倍速" }, ...choices),
        actions));
      setRate(rate);
    }
    if (data.previousAudio || data.previousVideo) {
      const previous = el("details", { class: "cs-previous" },
        el("summary", null, "上次生成的" + (data.previousAudio && data.previousVideo ? "配音与视频" : data.previousAudio ? "配音" : "视频")),
        note("可回放旧版，重新合成时使用当前设置。"));
      for (const [kind, path, label] of [["audio", data.previousAudio, "MP3"], ["video", data.previousVideo, "MP4"]]) {
        if (!path) continue;
        previous.append(el("div", { class: "cs-row" },
          el(kind, { controls: true, preload: "none", src: localImg(path), "aria-label": "上次生成的 " + label }),
          button("定位 " + label, () => revealWorkPath({ path }))));
      }
      p.result.append(previous);
    }
    const video = button(data.video ? "重新合成视频" : "合成视频", () => make("video"), "btn-primary");
    video.disabled = missing > 0;
    const audio = button(data.audio ? "播放配音" : "合成音频", () => data.audio
      ? p.result.querySelector('audio:not(.cs-audition)').play().catch(() => toast("请检查配音文件是否存在"))
      : make("audio"), missing ? "btn-primary" : "");
    p.footer.replaceChildren(note("回放免费，配音合成约 1 元/分钟"), audio, video);
    syncEditor();
  }
  function inspect(options, save = false) {
    return p.run(save ? "正在保存本章旁白" : "正在核对分镜和声线", async () => {
      try {
        draw(await request("script-media", { ...target, action: save ? "configure" : "inspect", options }));
      } catch (err) {
        if (data) draw(data);
        else p.footer.replaceChildren(button("重新检查", () => inspect()));
        throw err;
      }
    });
  }
  function make(action) {
    return p.run(action === "retime" ? "正在同步调速" : action === "video" ? "正在准备视频" : "正在整理台词", async label => {
      if (busyChapters.has(key)) throw new Error("本章正在合成");
      const task = (async () => {
        if (action === "retime") {
          return request("script-media", { ...target, action, options: data.options, signature: data.signature, mediaKey: data.mediaKey, rate });
        }
        if (!data.audio) {
          const speakers = data.cast.filter(c => c.sample);
          await p.requireVoice(speakers.some(c => c.prompt), speakers.some(c => !c.prompt));
        }
        return request("script-media", { ...target, action, options: data.options, signature: data.signature });
      })();
      busyChapters.set(key, task);
      try {
        await track(task, label);
        if (action === "video") void onVideoReady?.();
        if (action === "retime") toast("已另存 " + rate + "× 版本，原文件已保留");
      } catch (err) {
        // Video can fail after the audio has been saved.
        await request("script-media", { ...target, action: "inspect", options: data.options }).then(draw).catch(() => {});
        throw err;
      } finally { busyChapters.delete(key); }
    });
  }
  async function track(task, label) {
    const off = onEvent(msg => {
      const d = msg.data;
      if ((msg.type || msg.kind) === "novel_video_progress" && d?.batchId === batchId && d.topicId === topicId && d.stage) {
        label.textContent = d.stage.replace(/^[^\p{L}\d]+/u, "");
      }
    });
    try { draw(await task); } finally { off(); }
  }
  const current = busyChapters.get(key);
  if (current) p.run("正在合成", label => track(current, label).catch(err => {
    p.footer.replaceChildren(button("查看结果", () => inspect()));
    throw err;
  }));
  else inspect();
}
