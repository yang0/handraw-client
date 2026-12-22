import { api, el, localImg } from "../api.js";

// Keep the library link rather than persisting absolute MP3 paths in the graph.
export function chapterStyle(project, kit, characters) {
  const styles = new Set((characters || []).map(c =>
    c.looks?.find(l => l.id === c.activeLookId)?.styleId || c.styleId).filter(Boolean));
  return [project, kit?.defaultStyleId, styles.size === 1 ? [...styles][0] : ""]
    .map(s => String(s || "").trim()).find(Boolean) || "";
}

export function chapterNarrator(kit) {
  return {
    narratorMode: kit?.narratorMode || "custom",
    narratorCharacterId: kit?.narratorCharacterId || "",
    narratorVoiceId: kit?.narratorVoiceId || "",
    narratorVoicePrompt: kit?.narratorVoicePrompt || "",
    narratorAuditionLine: kit?.narratorAuditionLine || "",
  };
}

export function connectChapterMovie(graph, req, fresh = false) {
  if (req.preserveSnapshot) return;
  const src = graph.nodes.find(n => n.type === "novel_source" && n.sourceMode === "script");
  const bible = graph.nodes.find(n => n.type === "novel_bible" && n.assetMode === "snapshot");
  const director = graph.nodes.find(n => n.type === "novel_director");
  if (!src || !bible || !director || (req.assetKitId && bible.assetKitId && req.assetKitId !== bible.assetKitId)) return;
  if (fresh) director.comicGraphicText ??= true;
  const incoming = req.prepared;
  const code = chapterStyle(req.defaultStyleId, incoming, incoming?.characters);
  if (!bible.styleUserPicked && !director.styleUserPicked && code && (fresh || !bible.style)) {
    bible.style = director.style1 = code;
  }
  bible.assetKitId ||= req.assetKitId || "";
  if (incoming) {
    const sync = (target, source) => {
      if (!source) return;
      for (const field of ["voiceId", "voicePrompt", "auditionLine"]) target[field] = source[field] || "";
    };
    for (const ch of bible.characters || []) {
      const current = incoming.characters?.find(c => c.id === ch.id);
      if (!current) continue;
      sync(ch, current);
      for (const look of ch.looks || []) sync(look, current.looks?.find(l => l.id === look.id));
    }
    if (fresh || !(bible.narratorCharacterId || bible.narratorVoiceId || bible.narratorVoicePrompt)) {
      Object.assign(bible, chapterNarrator(incoming));
    }
  }
  // Reuse an existing video node. Older chapter graphs may already contain the
  // full video node under a different id, so adding novel_video1 would duplicate it.
  const existingVideos = graph.nodes.filter(n => n.type === "novel_video");
  if (existingVideos.length) {
    const video = existingVideos.find(n => !n.chapterMovie) || existingVideos[0];
    if (video.title === "4. 配音与成片") video.title = "4. 漫剧视频合成";
    if (!graph.edges.some(e => e.from === director.id && e.to === video.id)) {
      graph.edges.push({ id: `e_chapter_movie_${video.id}`, from: director.id, to: video.id });
    }
    const generatedDuplicate = existingVideos.find(n => n !== video && n.chapterMovie && n.id === "novel_video1");
    if (generatedDuplicate) {
      graph.nodes = graph.nodes.filter(n => n !== generatedDuplicate);
      graph.edges = graph.edges.filter(e => e.from !== generatedDuplicate.id && e.to !== generatedDuplicate.id);
    }
    return;
  }
  // Upgrade only the original three-node layout. Preserve custom boards and edits.
  if (graph.nodes.length !== 3 || !src.novelStudioRef ||
      graph.edges.some(e => e.id === "e_chapter_movie")) return;
  const video = { id: "novel_video1", type: "novel_video", title: "4. 漫剧视频合成",
    chapterMovie: true, autoRenderOnBatch: false, dialogueEnabled: true, fps: 30,
    x: director.x + 420, y: director.y };
  graph.nodes.push(video);
  graph.edges.push({ id: "e_chapter_movie", from: director.id, to: video.id });
  if (fresh) {
    bible.title = "2. 画风与角色";
    director.title = "3. 分镜审稿与出图";
    // The source is upstream of the bible. Avoid a crossing wire over that card.
    graph.edges = graph.edges.filter(e => !(e.from === src.id && e.to === director.id));
  }
}

const previews = new WeakMap();
export function invalidateChapterTakes(bible) {
  previews.delete(bible);
}
// Limit local reads on long chapters and reuse them across canvas redraws.
function savedTakes(bible) {
  if (!previews.has(bible)) {
    const clips = new Map();
    const queue = bible.assetKitId ? [...new Set(bible.characters.map(c => c.id).filter(Boolean))] : [];
    const load = async () => {
      while (queue.length) {
        const id = queue.shift();
        const url = "/api/asset-kits/" + encodeURIComponent(bible.assetKitId) + "/characters/" + encodeURIComponent(id) + "/audition";
        try { clips.set(id, await api("GET", url, null, { noCache: true })); }
        catch (e) { clips.set(id, { error: e.message }); }
      }
    };
    previews.set(bible, Promise.all([load(), load(), load()]).then(() => clips));
  }
  return previews.get(bible);
}

export function chapterVoiceList(bible, dialogue, editVoice) {
  if (!bible.characters?.length) return null;
  const clips = savedTakes(bible);
  const player = el("div", { class: "cm-player" });
  const list = el("div", { class: "cm-voices" });
  for (const c of bible.characters) {
    const look = c.looks?.find(l => l.id === c.activeLookId);
    const binding = look?.voicePrompt || look?.voiceId ? look : c;
    const desc = binding.voiceId || binding.voicePrompt || "未设置音色";
    const play = el("button", { type: "button", class: "btn btn-sm cm-play",
      "aria-label": "回放" + c.name + "的上次试听", title: "回放角色工作台保存的试听" }, "▶ 回放");
    play.hidden = true;
    const copy = el("details", null, el("summary", null, c.name),
      el("div", { class: "cm-description" }, binding === look ? "造型专属 · " : "", desc));
    const preview = el("span", { class: "cm-snippet", title: desc }, desc);
    const mark = dialogue?.badge(c, look, editVoice && (() => editVoice(c)));
    list.append(el("div", { class: "cm-voice" }, el("div", null, copy, preview), mark, play));
    clips.then(saved => {
      const clip = saved.get(c.id);
      if (!clip?.audioPath) {
        if (clip?.error) preview.title = desc + " · " + clip.error;
        return;
      }
      play.hidden = false;
      play.onclick = () => {
        player.querySelector("audio")?.pause();
        const audio = el("audio", { controls: true, src: localImg(clip.audioPath, undefined, bible.assetRefreshVersion), "aria-label": c.name + "的上次试听" });
        player.replaceChildren(el("small", null, c.name + " · " + (clip.text || "上次试听")), audio);
        audio.play().catch(() => {});
      };
    });
  }
  return el("section", { class: "cm-section" }, el("strong", null, "角色音色"), list, player);
}

export function chapterMovieCard(director, bible, live, focus, refresh, videoNode, openVideoStudio) {
  const item = live?.batch?.items?.find(i => i.enabled !== false);
  const total = item?.planSlides?.length || 0;
  const done = Math.min(total, live?.stats?.doneImages || 0);
  const ready = total > 0 && done === total;
  const canOpen = Boolean(videoNode && director?.batchId && total);
  const title = item?.videoPath ? "成片已生成" : ready ? "配图已齐，可以合成" : total ? "等待分镜出图" : "等待分镜";
  const action = el("button", {
    type: "button",
    class: canOpen ? "btn btn-primary" : "btn",
    title: canOpen ? "打开漫剧视频台，配置配音、音效、背景音乐并合成 MP4" : "先在分镜审稿与出图节点完成分镜规划",
    onClick: () => {
      if (!canOpen) {
        focus?.(director?.id);
        return;
      }
      openVideoStudio?.(videoNode, item?.id || "");
    },
  }, !canOpen ? "查看分镜节点" : item?.videoPath ? "查看漫剧视频台" : "🎬 打开漫剧视频台");
  action.disabled = !canOpen && !director;
  const stage = (label, value, ok) => el("div", { class: "cm-stage" + (ok ? " is-ready" : "") },
    el("span", null, label), el("strong", null, value));
  return [el("section", { class: "cm-output" },
    el("div", { class: "cm-head" }, el("strong", null, title), el("small", null, "竖屏 MP4")),
    stage("分镜配图", total ? done + " / " + total + " 张" : "待规划", ready),
    stage("配音、音效与视频", canOpen ? "在漫剧视频台完成" : "等待分镜", canOpen),
    el("p", null, !canOpen ? "先在分镜审稿与出图节点完成规划和出图。"
      : ready ? "进入漫剧视频台，可配置角色配音、音效和背景音乐并导出 MP4。"
      : "可以先查看配音设置，补齐分镜图片后再合成视频。"),
    action)];
}
