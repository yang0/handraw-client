import { api, el, localImg } from "../api.js";

// A switch of look/tab can rebuild the editor while the provider is responding.
// Share only in-flight work. The durable record lives alongside the local MP3s.
const generating = new Map();

export function characterAudition(panel, button, kitId, characterId) {
  const endpoint = "/api/asset-kits/" + encodeURIComponent(kitId)
    + "/characters/" + encodeURIComponent(characterId) + "/audition";
  const { dlg, result, run } = panel;
  const active = () => dlg.isConnected && dlg.closest("dialog")?.open;
  let revision = 0;

  function show(clip, autoplay) {
    if (!active() || !clip?.audioPath) return;
    const player = el("audio", { class: "cs-audition", controls: true, preload: "metadata",
      src: localImg(clip.audioPath), "aria-label": "回放上次试听" });
    const caption = el("small", { class: "cs-note", style: { overflowWrap: "anywhere" } }, clip.text || "");
    player.addEventListener("error", () => { caption.textContent = "无法播放本地音频，请检查文件或重新生成。"; });
    result.querySelector("audio")?.pause();
    result.replaceChildren(el("div", { class: "cs-row" }, el("strong", null, "上次试听"),
      el("small", { class: "cs-note" }, "本地回放 · 不消耗额度")), player, caption);
    button.textContent = "重新生成";
    if (autoplay) player.play().catch(() => {});
  }

  async function restore() {
    const initial = revision;
    try {
      const clip = await api("GET", endpoint, null, { noCache: true });
      if (revision === initial) show(clip, false);
    } catch (err) {
      if (active() && revision === initial) {
        result.replaceChildren(el("small", { class: "cs-note" }, err.message || "暂时无法读取上次试听"));
      }
    }
  }

  async function follow(task, autoplay) {
    await run("正在生成试听", async () => {
      const clip = await task;
      revision++;
      show(clip, autoplay);
    });
  }

  void restore();
  const pending = generating.get(endpoint);
  if (pending) void follow(pending, false);

  return async generate => {
    if (generating.has(endpoint) || dlg.hasAttribute("aria-busy")) return;
    const task = generate({ kitId, characterId });
    generating.set(endpoint, task);
    try {
      await follow(task, true);
    } finally {
      generating.delete(endpoint);
    }
  };
}
