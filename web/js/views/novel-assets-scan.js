import { api, clear, closeModal, el, showModal, toast } from "../api.js";
import { createTextModelPicker } from "../skills-ui.js";
import { openChapterFilterModal } from "./novel-chapter-picker.js";

const SCOPE_LABELS = { core: "核心", arc: "本篇", ephemeral: "龙套" };
const _notifiedScanJobs = new Set();

const WORLD_PRESETS = [
  {
    genre: "古代修仙",
    label: "古代修仙 / 仙侠",
    eraSpec: "中国古代架空东方修仙界（参考唐宋）：交领宽袖道袍与粗麻短打、束发玉冠或木簪、青砖飞檐楼阁、木石车驾与法器灵具，严禁现代服饰与电子产品",
    worldSetting: "灵气氤氲的东方古风修仙世界，荒漠、山门与仙城并存；服制材质以棉麻、丝绸、兽皮、玄铁甲片为主，色调沉稳厚重（青、墨、褐、玄金点缀灵光）",
  },
  {
    genre: "古代武侠",
    label: "古代武侠 / 权谋",
    eraSpec: "中国古代武侠与朝堂（参考唐宋明）：交领长衫、劲装箭袖、皮质护腕与斗笠、夯土青瓦酒楼与官署，冷兵器为主，严禁现代服饰与玄幻发光特效",
    worldSetting: "写实厚重的古代江湖与市井氛围，强调布料纹理、风尘做旧与自然光影，暖黄灯笼与青灰石巷对比鲜明",
  },
  {
    genre: "现代都市",
    label: "现代都市",
    eraSpec: "中国当代现代都市（2020年代）：日常通勤装/西装/针织衫/运动鞋、写字楼、住宅小区、咖啡馆与智能手机汽车，自然写实",
    worldSetting: "真实接地气的现代城市生活质感，光线明快自然，场景细节贴合当代日常",
  },
  {
    genre: "民国悬疑",
    label: "民国悬疑",
    eraSpec: "中国民国时期（1920–1940年代）：长衫马褂、改良旗袍、呢子大衣与礼帽、洋楼石库门、黄包车、煤油灯与旧式电话机，禁当代电子设备",
    worldSetting: "低饱和复古电影氛围，暖褐与阴雨青灰交织，强调木质百叶窗光影与旧物肌理",
  },
  {
    genre: "西方奇幻",
    label: "西方奇幻 / 剑与魔法",
    eraSpec: "中世纪架空西方奇幻：皮甲锁子甲、斗篷长袍、中世纪石砌城堡与尖顶木屋酒馆、冷兵器与魔杖法阵，禁现代服装与枪械电子产品",
    worldSetting: "史诗感奇幻世界，厚重石材、做旧皮革与金属甲胄质感，冷暖魔法光影层次分明",
  },
  {
    genre: "末世废土",
    label: "末世废土",
    eraSpec: "近未来灾变后废土：破旧做旧战术服、护目镜、拼接护具、锈蚀钢筋废墟与改装越野车，禁光鲜崭新日常装",
    worldSetting: "荒凉压抑的废土求生氛围，风沙灰黄与铁锈暗红为主色调，强调磨损、污渍与粗粝工业质感",
  },
  {
    genre: "科幻赛博",
    label: "科幻 / 赛博朋克",
    eraSpec: "近未来科幻赛博都市：机能风外套、义体与光学目镜、高密度霓虹摩天楼、全息投影与悬浮载具",
    worldSetting: "高对比霓虹夜景与潮湿金属质感，青蓝、品红霓虹与深灰工业阴影强烈碰撞",
  },
];

/**
 * Full-book / per-volume / chapter-range rolling asset scanner & review staging UI (#663).
 */
export function renderNovelAssetsScan(host, {
  projectDir,
  manifest = {},
  volumes = [],
  flatChapters = [],
  currentChapterKey = "",
  modRes = {},
  ctx = null,
  returnToNovel = null,
  onApplied = null,
} = {}) {
  clear(host);
  const st = {
    scope: volumes.length > 1 ? "volume" : "book", // book | volume | range
    volumeDir: volumes[0]?.dir || "",
    fromNum: 1,
    toNum: Math.min(20, Math.max(1, flatChapters.length)),
    textSource: "adaptation_first",
    userPrompt: "",
    genre: manifest?.genre || "",
    eraSpec: manifest?.eraSpec || "",
    worldSetting: manifest?.worldSetting || "",
    savingWorld: false,
    modelRef: modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "",
    fastModelRef: "",
    designEphemeral: false,
    job: null,
    report: null,
    tombstones: { characters: [], props: [], scenes: [] },
    chapterFilterKeys: [],
    chapterFilterTitles: [],
    chapterMatch: null, // { charIds: Set, propIds: Set, sceneIds: Set }
    chapterFiltering: false,
    showEphemeral: false,
    expandedLooks: new Set(),
    designingIds: new Set(),
    stopping: false,
    applying: false,
    pollTimer: null,
  };

  let disposed = false;
  let pollingInFlight = false;

  const root = el("div", { class: "nsas-shell" });
  host.appendChild(root);

  async function stopScan() {
    if (st.stopping) return;
    st.stopping = true;
    progStopBtn.disabled = true;
    progStopBtn.textContent = "终止中…";
    try {
      await api("POST", "/api/novel-studio/assets/scan/stop", { jobId: st.job?.id || "", dir: projectDir });
      if (st.job) st.job.status = "stopped";
      if (st.job?.id) _notifiedScanJobs.add(st.job.id);
      stopPoll();
      toast("已终止扫描（已完成窗口已自动保存）");
      paint();
    } catch (e) {
      toast(`终止失败：${e?.message || "请重试"}`, { type: "error" });
    } finally {
      st.stopping = false;
      progStopBtn.disabled = false;
      progStopBtn.textContent = "⏹ 终止扫描";
    }
  }

  // Persistent smooth two-phase progress card updated in-place (#674).
  const progLabelEl = el("span", { style: { fontWeight: "600", fontSize: "12.5px" } });
  const progMetaEl = el("span", { class: "mono muted", style: { fontSize: "11.5px", fontVariantNumeric: "tabular-nums" } });
  const progStopBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-danger",
    style: { height: "24px", padding: "0 10px", fontSize: "11.5px" },
    onClick: () => void stopScan(),
  }, "⏹ 终止扫描");
  const progFillEl = el("div", { class: "nsrw-batch-fill" });
  const progressBox = el("div", { class: "nsas-card", hidden: true },
    el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap", marginBottom: "7px" } },
      el("div", { class: "row", style: { gap: "7px", alignItems: "center" } },
        el("span", { class: "nsrw-batch-dot", "aria-hidden": "true" }),
        progLabelEl
      ),
      el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
        progMetaEl,
        progStopBtn
      )
    ),
    el("div", { class: "nsrw-batch-bar" }, progFillEl)
  );

  function syncProgressBox() {
    const job = st.job;
    if (!job || job.status !== "running") {
      progressBox.hidden = true;
      return;
    }
    if (job.phase === "design") {
      const done = job.designDone || 0;
      const tot = Math.max(1, job.designTotal || 1);
      const pct = Math.min(100, Math.round((done / tot) * 100));
      progLabelEl.textContent = `阶段 2/2 · 并发概念美术补全（${job.currentLabel || "龙套已跳过"}）`;
      progMetaEl.textContent = `${done}/${job.designTotal || 0} 项 · ${pct}% · 共 ${job.foundChars || 0} 个角色/妖兽`;
      progFillEl.classList.toggle("is-indeterminate", done === 0);
      progFillEl.style.width = done === 0 ? "32%" : `${pct}%`;
    } else {
      const done = job.windowIdx || 0;
      const tot = Math.max(1, job.windowTotal || 1);
      const pct = Math.min(100, Math.round((done / tot) * 100));
      const cacheNote = job.cacheHits > 0 ? ` · 缓存命中 ${job.cacheHits}` : "";
      progLabelEl.textContent = `阶段 1/2 · 4 路并发抽取线索：${job.currentLabel || "准备中…"}`;
      progMetaEl.textContent = `窗口 ${done}/${job.windowTotal || 0}（${job.scanned || 0}/${job.total || 0} 章${cacheNote}）· ${pct}%`;
      progFillEl.classList.toggle("is-indeterminate", done === 0);
      progFillEl.style.width = done === 0 ? "32%" : `${pct}%`;
    }
    progressBox.hidden = false;
  }

  function stopPoll() {
    if (st.pollTimer) { clearInterval(st.pollTimer); st.pollTimer = null; }
  }

  function adoptInferredWorld(rep) {
    if (!rep) return;
    if (!st.genre && rep.genre) { st.genre = rep.genre; if (manifest) manifest.genre = rep.genre; }
    if (!st.eraSpec && rep.eraSpec) { st.eraSpec = rep.eraSpec; if (manifest) manifest.eraSpec = rep.eraSpec; }
    if (!st.worldSetting && rep.worldSetting) { st.worldSetting = rep.worldSetting; if (manifest) manifest.worldSetting = rep.worldSetting; }
  }

  async function saveWorldSettings(silent = false) {
    if (st.savingWorld) return;
    st.savingWorld = true;
    if (!silent) paint();
    try {
      await api("POST", "/api/novel-studio/projects/meta", {
        dir: projectDir,
        genre: st.genre.trim(),
        eraSpec: st.eraSpec.trim(),
        worldSetting: st.worldSetting.trim(),
      });
      if (manifest && typeof manifest === "object") {
        manifest.genre = st.genre.trim();
        manifest.eraSpec = st.eraSpec.trim();
        manifest.worldSetting = st.worldSetting.trim();
      }
      if (!silent) toast("✓ 全局世界观与时代设定已保存");
    } catch (e) {
      if (!silent) toast(e?.message || "保存设定失败", { type: "error" });
    } finally {
      st.savingWorld = false;
      if (!disposed && !silent) paint();
    }
  }

  async function pollStatus() {
    if (disposed || pollingInFlight) return;
    pollingInFlight = true;
    try {
      const res = await api("GET", `/api/novel-studio/assets/scan/status?dir=${encodeURIComponent(projectDir)}`);
      if (disposed) return;
      st.job = res?.job || null;
      if (st.job?.status === "running") {
        syncProgressBox();
      } else {
        stopPoll();
        if (st.job?.report) {
          st.report = st.job.report;
          adoptInferredWorld(st.report);
        }
        if (st.job?.id && !_notifiedScanJobs.has(st.job.id)) {
          if (st.job.status === "done") {
            _notifiedScanJobs.add(st.job.id);
            const cacheNote = st.job.cacheHits > 0 ? `（命中缓存 ${st.job.cacheHits} 窗）` : "";
            const missCnt = st.report?.undesignedCount || 0;
            const missNote = missCnt > 0 ? `，${missCnt} 项待手动点「补全设计」` : "";
            toast(`✓ 通盘资产盘点完成，共识别 ${st.job.foundChars || 0} 个角色/妖兽${cacheNote}${missNote}`);
          } else if (st.job.status === "error") {
            _notifiedScanJobs.add(st.job.id);
            toast(`资产盘点失败（${st.job.lastError || "请重试"}）`, { type: "error" });
          } else if (st.job.status === "stopped") {
            _notifiedScanJobs.add(st.job.id);
            toast("资产盘点已停止（已完成窗口已保存）");
          }
        }
        paint();
      }
    } catch {
      stopPoll();
    } finally {
      pollingInFlight = false;
    }
  }

  void Promise.all([
    api("GET", `/api/novel-studio/assets/scan/status?dir=${encodeURIComponent(projectDir)}`).catch(() => null),
    api("GET", `/api/novel-studio/assets/scan/last?dir=${encodeURIComponent(projectDir)}`).catch(() => null),
  ]).then(([sRes, lRes]) => {
    if (disposed) return;
    if (lRes?.report) {
      st.report = lRes.report;
      adoptInferredWorld(st.report);
    }
    if (lRes?.tombstones) {
      st.tombstones = {
        characters: lRes.tombstones.characters || [],
        props: lRes.tombstones.props || [],
        scenes: lRes.tombstones.scenes || [],
      };
    }
    if (sRes?.job) {
      st.job = sRes.job;
      if (sRes.job.report) {
        st.report = sRes.job.report;
        adoptInferredWorld(st.report);
      }
      if (sRes.job.status === "running") {
        stopPoll();
        st.pollTimer = setInterval(() => void pollStatus(), 2000);
      }
    }
    paint();
  });

  async function startScan() {
    const payload = {
      dir: projectDir,
      scope: st.scope,
      volumeDir: st.volumeDir,
      textSource: st.textSource,
      userPrompt: st.userPrompt,
      genre: st.genre.trim(),
      eraSpec: st.eraSpec.trim(),
      worldSetting: st.worldSetting.trim(),
      modelRef: st.modelRef,
      fastModelRef: st.fastModelRef,
      designEphemeral: st.designEphemeral,
    };
    if (st.scope === "range") {
      const lo = Math.max(0, st.fromNum - 1);
      const hi = Math.min(flatChapters.length, st.toNum);
      payload.chapterKeys = flatChapters.slice(lo, hi).map((c) => c.key);
    }
    try {
      const res = await api("POST", "/api/novel-studio/assets/scan/start", payload);
      st.job = res.job;
      if (res.job?.id) _notifiedScanJobs.delete(res.job.id);
      if (manifest && typeof manifest === "object" && (payload.eraSpec || payload.worldSetting)) {
        if (payload.genre) manifest.genre = payload.genre;
        if (payload.eraSpec) manifest.eraSpec = payload.eraSpec;
        if (payload.worldSetting) manifest.worldSetting = payload.worldSetting;
      }
      stopPoll();
      st.pollTimer = setInterval(() => void pollStatus(), 2000);
      paint();
    } catch (e) {
      toast(e?.message || "启动扫描失败", { type: "error" });
    }
  }

  async function designOneItem(kind, item) {
    const key = `${kind}:${item.id || item.name}`;
    if (st.designingIds.has(key)) return;
    st.designingIds.add(key);
    paint();
    try {
      const payload = {
        dir: projectDir,
        kind,
        id: item.id || "",
        name: item.name || "",
        roleTag: item.roleTag || "",
        aliases: item.aliases || [],
        clues: kind === "character" || kind === "creature" ? (item.appearance || "") : (item.description || ""),
        looks: (item.looks || []).map((lk) => ({ label: lk.label || "", periodTag: lk.periodTag || "", clues: lk.appearance || "" })),
        modelRef: st.modelRef,
        genre: st.genre.trim(),
        eraSpec: st.eraSpec.trim(),
        worldSetting: st.worldSetting.trim(),
        userPrompt: st.userPrompt,
      };
      const res = await api("POST", "/api/novel-studio/assets/scan/design-one", payload);
      const upd = res?.item;
      if (upd && !disposed) {
        if (kind === "character" || kind === "creature") {
          if (upd.baseFeatures) item.baseFeatures = upd.baseFeatures;
          if (upd.appearance) item.appearance = upd.appearance;
          if (Array.isArray(upd.looks) && Array.isArray(item.looks)) {
            upd.looks.forEach((ul, i) => {
              if (item.looks[i] && ul.appearance) item.looks[i].appearance = ul.appearance;
            });
          }
        } else if (upd.description) {
          item.description = upd.description;
        }
        toast(`✓ 已为「${item.name}」补全概念美术设计`);
      }
    } catch (e) {
      toast(`「${item.name}」补全失败：${e?.message || "请重试"}`, { type: "error" });
    } finally {
      st.designingIds.delete(key);
      if (!disposed) paint();
    }
  }

  function setTombstones(tb) {
    if (!tb) return;
    st.tombstones = {
      characters: Array.isArray(tb.characters) ? tb.characters : [],
      props: Array.isArray(tb.props) ? tb.props : [],
      scenes: Array.isArray(tb.scenes) ? tb.scenes : [],
    };
  }

  function tombstoneTotal() {
    return (st.tombstones?.characters?.length || 0) + (st.tombstones?.props?.length || 0) + (st.tombstones?.scenes?.length || 0);
  }

  function openTombstonesModal() {
    const body = el("div", { class: "col", style: { gap: "10px", maxHeight: "60vh", overflowY: "auto" } });
    const renderBody = () => {
      clear(body);
      const tot = tombstoneTotal();
      if (tot === 0) {
        body.appendChild(el("p", { class: "muted", style: { margin: "8px 0" } }, "当前屏蔽名单为空。"));
        return;
      }
      body.appendChild(el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px" } }, "名单中的名称在重新扫描时会被自动跳过；点击条目上的 ✕ 可解除屏蔽，或点击底部「清空全部屏蔽名单」。"));
      const groups = [
        ["character", "👤 角色 / 妖兽", st.tombstones.characters || []],
        ["prop", "🗡️ 道具", st.tombstones.props || []],
        ["scene", "🏞️ 场景", st.tombstones.scenes || []],
      ];
      groups.forEach(([kind, label, list]) => {
        if (!list.length) return;
        const wrap = el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
          ...list.map((name) => el("span", { class: "ani-info-chip", style: { display: "inline-flex", alignItems: "center", gap: "4px", padding: "3px 8px" } },
            name,
            el("button", {
              type: "button",
              class: "pc-link-btn",
              style: { fontSize: "11px", lineHeight: 1, padding: "0 2px" },
              title: `解除屏蔽「${name}」`,
              onClick: async () => {
                try {
                  const res = await api("POST", "/api/novel-studio/assets/scan/tombstones/clear", { dir: projectDir, kind, name });
                  setTombstones(res?.tombstones);
                  renderBody();
                  paint();
                } catch (e) {
                  toast(e?.message || "操作失败", { type: "error" });
                }
              },
            }, "✕")
          ))
        );
        body.appendChild(el("div", { class: "col", style: { gap: "4px" } },
          el("strong", { style: { fontSize: "12.5px" } }, `${label}（${list.length}）`),
          wrap
        ));
      });
    };
    renderBody();
    const closeBtn = el("button", { type: "button", class: "btn btn-sm", onClick: () => closeModal() }, "关闭");
    const clearAllBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-danger",
      disabled: tombstoneTotal() === 0,
      onClick: async () => {
        clearAllBtn.disabled = true;
        try {
          const res = await api("POST", "/api/novel-studio/assets/scan/tombstones/clear", { dir: projectDir, clearAll: true });
          setTombstones(res?.tombstones || { characters: [], props: [], scenes: [] });
          closeModal();
          paint();
          toast("✓ 已清空屏蔽名单，现在可以重新扫描（已有缓存将秒级命中）");
        } catch (e) {
          clearAllBtn.disabled = false;
          toast(e?.message || "清空失败", { type: "error" });
        }
      },
    }, `清空全部屏蔽名单 (${tombstoneTotal()})`);
    showModal("扫描屏蔽名单", body, [closeBtn, clearAllBtn], { className: "modal-wide" });
  }

  function promptDeleteScanItem(kind, item) {
    const label = item?.name || "该条目";
    const blockChk = el("input", { type: "checkbox", checked: false });
    const confirmBtn = el("button", { type: "button", class: "btn btn-sm btn-danger" }, "确认移除");
    blockChk.addEventListener("change", () => {
      confirmBtn.textContent = blockChk.checked ? "删除并屏蔽" : "确认移除";
    });
    confirmBtn.addEventListener("click", async () => {
      const block = blockChk.checked;
      confirmBtn.disabled = true;
      confirmBtn.textContent = "删除中…";
      try {
        const res = await api("POST", "/api/novel-studio/assets/scan/delete", {
          dir: projectDir,
          kind,
          id: item?.id || "",
          name: item?.name || "",
          block,
        });
        if (st.report) {
          const isMatch = (x) => (item?.id && x.id === item.id) || (item?.name && x.name === item.name);
          if (kind === "character" || kind === "creature") {
            const idx = (st.report.characters || []).findIndex(isMatch);
            if (idx >= 0) st.report.characters.splice(idx, 1);
          } else if (kind === "prop") {
            const idx = (st.report.props || []).findIndex(isMatch);
            if (idx >= 0) st.report.props.splice(idx, 1);
          } else if (kind === "scene") {
            const idx = (st.report.scenes || []).findIndex(isMatch);
            if (idx >= 0) st.report.scenes.splice(idx, 1);
          }
        }
        setTombstones(res?.tombstones);
        closeModal();
        paint();
        if (block) {
          toast(res?.blocked ? `✓ 已删除「${label}」并加入屏蔽名单` : `已从列表移除「${label}」（尚未关联资产库）`);
        } else {
          toast(`✓ 已从扫描结果移除「${label}」`);
        }
      } catch (e) {
        confirmBtn.disabled = false;
        confirmBtn.textContent = block ? "删除并屏蔽" : "确认移除";
        toast(`删除失败：${e?.message || "请重试"}`, { type: "error" });
      }
    });
    const cancelBtn = el("button", { type: "button", class: "btn btn-sm", onClick: () => closeModal() }, "取消");
    showModal(
      `移除「${label}」`,
      el("div", { class: "col", style: { gap: "10px" } },
        el("p", { class: "muted", style: { margin: 0, fontSize: "13px", lineHeight: "1.6" } },
          "将从当前扫描结果中移除该条目（不影响已写入资产库的正式条目；重新扫描本身也会覆盖旧列表）。"
        ),
        el("label", { class: "row", style: { gap: "6px", alignItems: "center", fontSize: "12.5px", cursor: "pointer" } },
          blockChk,
          el("span", null, "同时加入屏蔽名单（以后重新扫描时自动跳过，可在扫描栏随时清空）")
        )
      ),
      [cancelBtn, confirmBtn]
    );
  }

  function promptBatchDeleteScanItems(entries) {
    if (!entries?.length) return;
    const count = entries.length;
    const blockChk = el("input", { type: "checkbox", checked: false });
    const confirmBtn = el("button", { type: "button", class: "btn btn-sm btn-danger" }, `确认移除 (${count})`);
    blockChk.addEventListener("change", () => {
      confirmBtn.textContent = blockChk.checked ? `删除并屏蔽 (${count})` : `确认移除 (${count})`;
    });
    confirmBtn.addEventListener("click", async () => {
      const block = blockChk.checked;
      confirmBtn.disabled = true;
      confirmBtn.textContent = "删除中…";
      try {
        const res = await api("POST", "/api/novel-studio/assets/scan/delete", {
          dir: projectDir,
          items: entries.map(({ kind, item }) => ({ kind, id: item?.id || "", name: item?.name || "" })),
          block,
        });
        if (st.report) {
          const dropSet = new Set(entries.map(({ item }) => item));
          st.report.characters = (st.report.characters || []).filter((x) => !dropSet.has(x));
          st.report.props = (st.report.props || []).filter((x) => !dropSet.has(x));
          st.report.scenes = (st.report.scenes || []).filter((x) => !dropSet.has(x));
        }
        setTombstones(res?.tombstones);
        closeModal();
        paint();
        if (block) {
          toast(res?.blocked ? `✓ 已删除 ${count} 项并加入屏蔽名单` : `已从列表移除 ${count} 项（尚未关联资产库）`);
        } else {
          toast(`✓ 已从扫描结果移除 ${count} 项`);
        }
      } catch (e) {
        confirmBtn.disabled = false;
        confirmBtn.textContent = block ? `删除并屏蔽 (${count})` : `确认移除 (${count})`;
        toast(`批量删除失败：${e?.message || "请重试"}`, { type: "error" });
      }
    });
    const cancelBtn = el("button", { type: "button", class: "btn btn-sm", onClick: () => closeModal() }, "取消");
    showModal(
      `批量移除选中的 ${count} 项`,
      el("div", { class: "col", style: { gap: "10px" } },
        el("p", { class: "muted", style: { margin: 0, fontSize: "13px", lineHeight: "1.6" } },
          "将从当前扫描结果中移除这些条目（如果只是想重新扫描，直接点「开始通盘扫描」即可覆盖旧列表）。"
        ),
        el("label", { class: "row", style: { gap: "6px", alignItems: "center", fontSize: "12.5px", cursor: "pointer" } },
          blockChk,
          el("span", null, "同时加入屏蔽名单（谨慎：勾选后这些名称在后续重扫中都会被跳过）")
        )
      ),
      [cancelBtn, confirmBtn]
    );
  }

  async function applyChapterFilter(keys) {
    const clean = Array.isArray(keys) ? keys.filter(Boolean) : [];
    if (!clean.length) {
      st.chapterFilterKeys = [];
      st.chapterFilterTitles = [];
      st.chapterMatch = null;
      paint();
      return;
    }
    st.chapterFiltering = true;
    paint();
    try {
      const res = await api("POST", "/api/novel-studio/chapters/match-assets", {
        dir: projectDir,
        adaptation: manifest?.activeAdaptation || "",
        assetKitId: manifest?.assetKitId || "",
        chapterKeys: clean,
      });
      if (disposed) return;
      st.chapterFilterKeys = res?.chapterKeys || clean;
      st.chapterFilterTitles = res?.chapterTitles || [];
      st.chapterMatch = {
        charIds: new Set(res?.scan?.charIds || []),
        propIds: new Set(res?.scan?.propIds || []),
        sceneIds: new Set(res?.scan?.sceneIds || []),
      };
    } catch (e) {
      toast(e?.message || "章节资产匹配失败", { type: "error" });
    } finally {
      st.chapterFiltering = false;
      if (!disposed) paint();
    }
  }

  function isItemInChapterFilter(kind, item) {
    if (!st.chapterMatch) return true;
    if (st.chapterFilterKeys.length > 0 && Array.isArray(item?.chapterKeys)) {
      if (item.chapterKeys.some((k) => st.chapterFilterKeys.includes(k))) return true;
    }
    if (kind === "character" || kind === "creature") return st.chapterMatch.charIds.has(item.id);
    if (kind === "prop") return st.chapterMatch.propIds.has(item.id);
    if (kind === "scene") return st.chapterMatch.sceneIds.has(item.id);
    return true;
  }

  async function applyReport(goToKit = false) {
    if (!st.report || st.applying) return;
    st.applying = true;
    paint();
    try {
      const charsPayload = (st.report.characters || []).map((c) => st.chapterMatch ? { ...c, selected: Boolean(c.selected && isItemInChapterFilter("character", c)) } : c);
      const propsPayload = (st.report.props || []).map((p) => st.chapterMatch ? { ...p, selected: Boolean(p.selected && isItemInChapterFilter("prop", p)) } : p);
      const scenesPayload = (st.report.scenes || []).map((s) => st.chapterMatch ? { ...s, selected: Boolean(s.selected && isItemInChapterFilter("scene", s)) } : s);
      const res = await api("POST", "/api/novel-studio/assets/scan/apply", {
        dir: projectDir,
        assetKitId: manifest.assetKitId || "",
        genre: st.genre.trim(),
        eraSpec: st.eraSpec.trim(),
        worldSetting: st.worldSetting.trim(),
        characters: charsPayload,
        props: propsPayload,
        scenes: scenesPayload,
      });
      toast(`✓ 已写入资产库：新增 ${res.addedChars} / 合并 ${res.mergedChars} 角色与妖兽 · ${res.addedProps} 道具 · ${res.addedScenes} 场景`);
      onApplied?.(res.assetKitId);
      if (goToKit && res.assetKitId) {
        ctx?.go?.("asset-kits", { kitId: res.assetKitId, ...(returnToNovel ? { returnToNovel } : {}) });
      }
    } catch (e) {
      toast(e?.message || "写入资产库失败", { type: "error" });
    } finally {
      st.applying = false;
      paint();
    }
  }

  function mergeCharacterInto(srcIdx, dstIdx) {
    const list = st.report?.characters || [];
    if (srcIdx === dstIdx || !list[srcIdx] || !list[dstIdx]) return;
    const src = list[srcIdx];
    const dst = list[dstIdx];
    const aliases = new Set([...(dst.aliases || []), src.name, ...(src.aliases || [])].filter((x) => x && x !== dst.name));
    dst.aliases = Array.from(aliases);
    dst.appearCount = (dst.appearCount || 1) + (src.appearCount || 1);
    if ((src.appearance || "").length > (dst.appearance || "").length) dst.appearance = src.appearance;
    if ((src.baseFeatures || "").length > (dst.baseFeatures || "").length) dst.baseFeatures = src.baseFeatures;
    if (Array.isArray(src.looks) && src.looks.length) {
      dst.looks = Array.isArray(dst.looks) ? dst.looks : [];
      src.looks.forEach((lk) => {
        if (lk?.label && !dst.looks.some((e) => (e.label || "").trim() === lk.label.trim())) {
          dst.looks.push({ ...lk, lockBaseRef: lk.lockBaseRef !== false });
        }
      });
    }
    list.splice(srcIdx, 1);
    toast(`已将「${src.name}」合并到「${dst.name}」`);
    paint();
  }

  function paint() {
    clear(root);
    const isRunning = st.job?.status === "running";

    const scopeSel = el("select", { class: "select select-sm" },
      el("option", { value: "book", selected: st.scope === "book" }, `整本书（${flatChapters.length} 章，单次最多 200 章）`),
      ...(volumes.length ? [el("option", { value: "volume", selected: st.scope === "volume" }, "按指定篇 / 卷")] : []),
      el("option", { value: "range", selected: st.scope === "range" }, "按章节序号区间")
    );
    scopeSel.addEventListener("change", () => { st.scope = scopeSel.value; paint(); });

    const volSel = el("select", { class: "select select-sm" },
      ...volumes.map((v) => el("option", { value: v.dir, selected: v.dir === st.volumeDir }, `${v.title}（${v.totalChapters} 章）`))
    );
    volSel.addEventListener("change", () => { st.volumeDir = volSel.value; });

    const fromIn = el("input", { class: "input", type: "number", min: "1", value: String(st.fromNum), style: { width: "74px", height: "30px" } });
    const toIn = el("input", { class: "input", type: "number", min: "1", value: String(st.toNum), style: { width: "74px", height: "30px" } });
    fromIn.addEventListener("input", () => { st.fromNum = Number(fromIn.value) || 1; });
    toIn.addEventListener("input", () => { st.toNum = Number(toIn.value) || st.fromNum; });

    const srcSel = el("select", { class: "select select-sm" },
      el("option", { value: "adaptation_first", selected: st.textSource === "adaptation_first" }, "优先使用改写稿（推荐，过滤删掉的路人）"),
      el("option", { value: "original_only", selected: st.textSource === "original_only" }, "全部使用原作")
    );
    srcSel.addEventListener("change", () => { st.textSource = srcSel.value; });

    const promptIn = el("input", {
      class: "input",
      style: { flex: "1", minWidth: "240px", height: "30px" },
      placeholder: "可选选角/风格偏好（如：古风写实少年感，忽略次要路人）",
      value: st.userPrompt,
    });
    promptIn.addEventListener("input", () => { st.userPrompt = promptIn.value; });

    const ephDesignChk = el("input", { type: "checkbox", checked: st.designEphemeral });
    ephDesignChk.addEventListener("change", () => { st.designEphemeral = ephDesignChk.checked; });

    const modelWrap = el("div", { class: "row", style: { alignItems: "center", gap: "8px", flexWrap: "wrap" } });
    try {
      const fmp = createTextModelPicker(modRes, st.fastModelRef, "canvas", (v) => { st.fastModelRef = v; }, { allowEmpty: true });
      if (fmp?.el) {
        modelWrap.append(el("label", { class: "row", style: { alignItems: "center", gap: "4px", fontSize: "11.5px" }, title: "阶段 1 抽取名单与线索的快速模型（可选，留空则共用右侧设计模型；建议选 Flash / Turbo 类快模型）" },
          el("span", { class: "muted", style: { whiteSpace: "nowrap" } }, "快扫"),
          fmp.el
        ));
      }
      const mp = createTextModelPicker(modRes, st.modelRef, "canvas", (v) => { st.modelRef = v; }, { allowEmpty: true });
      if (mp?.el) {
        modelWrap.append(el("label", { class: "row", style: { alignItems: "center", gap: "4px", fontSize: "11.5px" }, title: "阶段 2 生成完整概念美术设计的模型" },
          el("span", { class: "muted", style: { whiteSpace: "nowrap" } }, "设计"),
          mp.el
        ));
      }
    } catch {}

    const configCard = el("div", { class: "nsas-card" },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", flexWrap: "wrap", gap: "8px", marginBottom: "10px" } },
        el("div", { class: "col", style: { gap: "2px" } },
          el("strong", { style: { fontSize: "15px" } }, "🎭 通盘资产盘点（整书 / 按卷 / 多章）"),
          el("span", { class: "muted", style: { fontSize: "12px" } }, "AI 按概念美术师标准补全角色、妖兽/灵兽/坐骑、道具与场景设计，自动合并别名、按「核心 / 本篇 / 龙套」分级。")
        ),
        modelWrap
      ),
      el("div", { class: "row", style: { gap: "10px", flexWrap: "wrap", alignItems: "center" } },
        scopeSel,
        st.scope === "volume" ? volSel : null,
        st.scope === "range" ? el("div", { class: "row", style: { gap: "4px", alignItems: "center", fontSize: "12px" } }, "第", fromIn, "至", toIn, "章") : null,
        srcSel,
        el("label", {
          class: "row",
          style: { gap: "4px", alignItems: "center", fontSize: "11.5px", cursor: "pointer", whiteSpace: "nowrap" },
          title: "默认仅对核心/本篇资产做 AI 概念美术扩写，龙套保留原文静态短线索以节省时间；勾选后龙套也会全部补全（耗时增加）",
        }, ephDesignChk, el("span", { class: "muted" }, "同时扩写龙套")),
        promptIn,
        isRunning
          ? el("button", {
              type: "button",
              class: "btn btn-sm btn-danger",
              disabled: st.stopping,
              onClick: () => void stopScan(),
            }, st.stopping ? "终止中…" : "⏹ 终止扫描")
          : el("button", { type: "button", class: "btn btn-primary", disabled: flatChapters.length === 0, onClick: () => void startScan() }, "✨ 开始通盘扫描"),
        tombstoneTotal() > 0 ? el("button", {
          type: "button",
          class: "btn btn-sm",
          style: { color: "#9a3412", borderColor: "rgba(194,65,12,0.35)", background: "rgba(194,65,12,0.06)" },
          title: "查看或清空扫描屏蔽名单（名单中的条目重扫时会自动跳过）",
          onClick: () => openTombstonesModal(),
        }, `🚫 已屏蔽 ${tombstoneTotal()} 条 · 管理/清空`) : null
      )
    );

    const eraIn = el("input", {
      class: "input",
      style: { width: "100%", height: "30px", fontSize: "12.5px" },
      placeholder: "如：中国古代架空东方修仙界（参考唐宋）：交领宽袖道袍与短打、青砖飞檐、木石车驾，禁现代服饰与电子产品",
      value: st.eraSpec,
      "aria-label": "时代与服制建筑基准",
    });
    eraIn.addEventListener("input", () => { st.eraSpec = eraIn.value; });

    const worldTa = el("textarea", {
      class: "textarea",
      rows: "2",
      style: { width: "100%", fontSize: "12px", lineHeight: "1.5" },
      placeholder: "可选：世界观基调、地理氛围、主色调、材质质感与视觉禁忌（留空直接扫描时，AI 会自动根据书名与首组章节推断）",
      "aria-label": "世界观与整体视觉氛围",
    }, st.worldSetting);
    worldTa.addEventListener("input", () => { st.worldSetting = worldTa.value; });

    const worldCard = el("div", { class: "nsas-card nsas-world-card" },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap", marginBottom: "6px" } },
        el("div", { class: "row", style: { gap: "8px", alignItems: "baseline", flexWrap: "wrap" } },
          el("strong", { style: { fontSize: "13.5px" } }, "🌍 全局世界观与时代设定"),
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, "框定古今与大氛围，避免生图串台；写入资产库时同步生效到下游生图")
        ),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: st.savingWorld,
          onClick: () => void saveWorldSettings(false),
        }, st.savingWorld ? "保存中…" : "💾 保存设定")
      ),
      el("div", { class: "nsas-preset-row" },
        ...WORLD_PRESETS.map((wp) => el("button", {
          type: "button",
          class: "nsrw-chip" + (st.genre === wp.genre ? " is-used" : ""),
          onClick: () => {
            st.genre = wp.genre;
            st.eraSpec = wp.eraSpec;
            st.worldSetting = wp.worldSetting;
            paint();
            void saveWorldSettings(true);
            toast(`已套用「${wp.label}」全局设定`);
          },
        }, wp.label))
      ),
      el("div", { class: "col", style: { gap: "6px", marginTop: "6px" } },
        el("label", { class: "col", style: { gap: "3px" } },
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, "时代与服制建筑基准"),
          eraIn
        ),
        el("label", { class: "col", style: { gap: "3px" } },
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, "世界观与整体视觉氛围"),
          worldTa
        )
      )
    );

    syncProgressBox();
    root.append(worldCard, configCard, progressBox);

    if (!st.report) {
      root.appendChild(el("div", { class: "ns-empty-stage" },
        el("div", { style: { fontSize: "32px" } }, "🗺️"),
        el("strong", null, "尚未执行通盘扫描"),
        el("span", { class: "muted", style: { fontSize: "12.5px" } }, "建议先改写核心章节，再按「整卷」或「前 10–30 章」运行一次扫描；默认只勾选核心与本篇角色，不会把龙套全部塞进资产库。")
      ));
      return;
    }

    const rep = st.report;
    const allChars = rep.characters || [];
    const allProps = rep.props || [];
    const allScenes = rep.scenes || [];
    const inCh = (kind, it) => isItemInChapterFilter(kind, it);
    const chChars = allChars.filter((c) => inCh("character", c));
    const chProps = allProps.filter((p) => inCh("prop", p));
    const chScenes = allScenes.filter((s) => inCh("scene", s));
    const humans = allChars.map((c, idx) => ({ c, idx })).filter(({ c }) => c.entityKind !== "creature" && inCh("character", c));
    const creatures = allChars.map((c, idx) => ({ c, idx })).filter(({ c }) => c.entityKind === "creature" && inCh("character", c));
    const ephCnt = chChars.filter((c) => c.scope === "ephemeral").length
      + chProps.filter((p) => p.scope === "ephemeral").length
      + chScenes.filter((s) => s.scope === "ephemeral").length;
    const selHumans = humans.filter(({ c }) => c.selected).length;
    const selCreatures = creatures.filter(({ c }) => c.selected).length;
    const selProps = chProps.filter((p) => p.selected).length;
    const selScenes = chScenes.filter((s) => s.selected).length;

    const fmtDur = (ms) => {
      const s = Math.max(0, Math.round((ms || 0) / 1000));
      if (s < 60) return `${s} 秒`;
      const m = Math.floor(s / 60);
      const r = s % 60;
      return r > 0 ? `${m} 分 ${r} 秒` : `${m} 分`;
    };
    const fmtRunes = (n) => {
      if (!n || n <= 0) return "";
      if (n >= 10000) return `${(n / 10000).toFixed(1)} 万字`;
      return `${n.toLocaleString()} 字`;
    };
    const totalAssets = allChars.length + allProps.length + allScenes.length;
    const coreCnt = allChars.filter((c) => c.scope === "core").length + allProps.filter((p) => p.scope === "core").length + allScenes.filter((s) => s.scope === "core").length;
    const arcCnt = allChars.filter((c) => c.scope === "arc").length + allProps.filter((p) => p.scope === "arc").length + allScenes.filter((s) => s.scope === "arc").length;
    const statChips = [];
    if (rep.durationMs > 0) {
      const sub = (rep.extractMs > 0 || rep.designMs > 0) ? `（抽线索 ${fmtDur(rep.extractMs)} · 补设计 ${fmtDur(rep.designMs)}）` : "";
      statChips.push(`⏱ 耗时 ${fmtDur(rep.durationMs)}${sub}`);
    }
    const runeTxt = fmtRunes(rep.totalRunes);
    const winTxt = rep.windowTotal > 0 ? ` · ${rep.windowTotal} 窗${rep.cacheHits > 0 ? `（命中缓存 ${rep.cacheHits}）` : ""}` : "";
    statChips.push(`📖 ${rep.scanned || 0} 章${runeTxt ? ` · 累计 ${runeTxt}` : ""}${winTxt}`);
    statChips.push(`📦 共 ${totalAssets} 项（核心 ${coreCnt} / 本篇 ${arcCnt} / 龙套 ${ephCnt}）· 角色 ${humans.length} · 妖兽 ${creatures.length} · 道具 ${allProps.length} · 场景 ${allScenes.length}`);
    if (rep.designCount > 0 || rep.skippedEphemeral > 0 || rep.undesignedCount > 0) {
      const parts = [];
      if (rep.designCount > 0) parts.push(`已 AI 扩写 ${rep.designCount} 项`);
      if (rep.skippedEphemeral > 0) parts.push(`跳过龙套 ${rep.skippedEphemeral} 项`);
      if (rep.undesignedCount > 0) parts.push(`待补全 ${rep.undesignedCount} 项`);
      statChips.push(`🎨 ${parts.join(" · ")}`);
    }
    const statsBar = el("div", {
      class: "row",
      style: {
        gap: "8px",
        flexWrap: "wrap",
        alignItems: "center",
        padding: "8px 12px",
        borderRadius: "8px",
        background: "rgba(35, 31, 27, 0.035)",
        border: "1px solid var(--border)",
        fontSize: "11.5px",
        color: "var(--muted)",
      },
    }, ...statChips.map((txt) => el("span", { class: "ani-info-chip", style: { background: "var(--surface)", fontSize: "11.5px" } }, txt)));

    const isVisible = (it) => st.showEphemeral || it.scope !== "ephemeral";
    const visibleEntries = [
      ...humans.filter(({ c }) => isVisible(c)).map(({ c }) => ({ kind: "character", item: c })),
      ...creatures.filter(({ c }) => isVisible(c)).map(({ c }) => ({ kind: "creature", item: c })),
      ...chProps.filter(isVisible).map((p) => ({ kind: "prop", item: p })),
      ...chScenes.filter(isVisible).map((s) => ({ kind: "scene", item: s })),
    ];
    const visibleSelected = visibleEntries.filter((e) => e.item.selected);
    const allVisibleSelected = visibleEntries.length > 0 && visibleSelected.length === visibleEntries.length;

    const makeSectionSelectBtn = (items) => {
      const vis = (items || []).filter(isVisible);
      if (!vis.length) return null;
      const allSel = vis.every((x) => x.selected);
      return el("button", {
        type: "button",
        class: "pc-link-btn",
        style: { fontSize: "11.5px" },
        onClick: () => {
          vis.forEach((x) => { x.selected = !allSel; });
          paint();
        },
      }, allSel ? "取消全选" : "全选");
    };

    const chFilterChip = st.chapterFilterKeys.length > 0 ? el("span", {
      class: "ak-ch-filter-chip",
      title: st.chapterFilterTitles.join("、"),
    },
      el("span", null, `📖 仅看 ${st.chapterFilterKeys.length} 章${st.chapterFilterKeys.length === 1 && st.chapterFilterTitles[0] ? `（${st.chapterFilterTitles[0].slice(0, 12)}）` : ""}`),
      el("button", {
        type: "button",
        class: "pc-link-btn",
        style: { fontSize: "11px", lineHeight: 1, padding: "0 2px" },
        title: "清除章节筛选，恢复查看全部扫描资产",
        onClick: () => void applyChapterFilter([]),
      }, "✕")
    ) : null;

    const actionBar = el("div", { class: "nsas-action-bar" },
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        el("strong", null, `扫描结果：${rep.scopeLabel || ""}`),
        el("span", { class: "muted", style: { fontSize: "12px" } }, `已选 ${selHumans} 角色 · ${selCreatures} 妖兽 · ${selProps} 道具 · ${selScenes} 场景`),
        flatChapters.length > 0 ? el("button", {
          type: "button",
          class: "btn btn-sm",
          disabled: st.chapterFiltering,
          title: "多选章节，仅查看并操作选定章节涉及的资产",
          onClick: () => openChapterFilterModal({
            title: "📖 仅看选定章节的资产（可多选）",
            subtitle: "筛选后只显示所选章节涉及的角色、妖兽、道具与场景，全选/写入/删除均只作用于当前视图。",
            volumes,
            flatChapters,
            selectedKeys: st.chapterFilterKeys,
            currentChapterKey,
            onApply: (keys) => void applyChapterFilter(keys),
          }),
        }, st.chapterFiltering ? "筛选中…" : (st.chapterFilterKeys.length > 0 ? `📖 改选章节 (${st.chapterFilterKeys.length})` : "📖 按章节筛选")) : null,
        currentChapterKey && st.chapterFilterKeys.length === 0 ? el("button", {
          type: "button",
          class: "pc-link-btn",
          style: { fontSize: "12px" },
          onClick: () => void applyChapterFilter([currentChapterKey]),
        }, "📍 只看当前章") : null,
        chFilterChip,
        ephCnt > 0 ? el("button", {
          type: "button",
          class: "pc-link-btn",
          style: { fontSize: "12px" },
          onClick: () => { st.showEphemeral = !st.showEphemeral; paint(); },
        }, st.showEphemeral ? `隐藏龙套 (${ephCnt})` : `展开已折叠龙套 (${ephCnt})`) : null,
        visibleEntries.length > 0 ? el("button", {
          type: "button",
          class: "pc-link-btn",
          style: { fontSize: "12px" },
          onClick: () => {
            visibleEntries.forEach((e) => { e.item.selected = !allVisibleSelected; });
            paint();
          },
        }, allVisibleSelected ? "取消全选" : `全选当前 (${visibleEntries.length})`) : null
      ),
      el("div", { class: "row", style: { gap: "8px", flexWrap: "wrap" } },
        el("button", {
          type: "button",
          class: "btn btn-sm btn-danger",
          disabled: visibleSelected.length === 0 || st.applying,
          title: "删除当前已勾选的可见条目（可选同时加入屏蔽名单）",
          onClick: () => promptBatchDeleteScanItems(visibleSelected),
        }, `🗑 删除已选 (${visibleSelected.length})`),
        el("button", { type: "button", class: "btn btn-sm", disabled: st.applying, onClick: () => void applyReport(false) }, st.applying ? "写入中…" : "✓ 写入资产库"),
        el("button", { type: "button", class: "btn btn-sm btn-primary", disabled: st.applying, onClick: () => void applyReport(true) }, "✓ 写入资产库并生图 →")
      )
    );

    const buildCharCard = (ch, idx) => {
      const chk = el("input", { type: "checkbox", checked: Boolean(ch.selected) });
      chk.addEventListener("change", () => { ch.selected = chk.checked; paint(); });

      const scSel = el("select", { class: "select select-sm", style: { height: "24px", fontSize: "11px" } },
        ...Object.entries(SCOPE_LABELS).map(([k, v]) => el("option", { value: k, selected: ch.scope === k }, v))
      );
      scSel.addEventListener("change", () => { ch.scope = scSel.value; ch.selected = scSel.value !== "ephemeral"; paint(); });

      const mergeSel = allChars.length > 1 ? el("select", { class: "select select-sm", style: { height: "24px", fontSize: "11px", maxWidth: "110px" } },
        el("option", { value: "" }, "合并到…"),
        ...allChars.map((o, oi) => oi !== idx ? el("option", { value: String(oi) }, o.name) : null)
      ) : null;
      mergeSel?.addEventListener("change", () => {
        if (mergeSel.value !== "") mergeCharacterInto(idx, Number(mergeSel.value));
      });

      const appTa = el("textarea", {
        class: "textarea",
        rows: "3",
        style: { fontSize: "12px", lineHeight: "1.55" },
        placeholder: ch.scope === "ephemeral" ? "原文未提及静态外貌（龙套默认跳过扩写，可点下方「✨ 补全设计」由 AI 按时代设定补全）" : "静态外貌与服饰定妆描述…",
      }, ch.appearance || "");
      appTa.addEventListener("input", () => { ch.appearance = appTa.value; });

      const lookKey = ch.id || ch.name;
      const looksArr = Array.isArray(ch.looks) ? ch.looks : [];
      const isLooksOpen = st.expandedLooks.has(lookKey);
      const lookToggleBtn = el("button", {
        type: "button",
        class: looksArr.length > 0 ? "nsas-look-toggle has-looks" : "pc-link-btn",
        style: looksArr.length > 0 ? undefined : { fontSize: "11px" },
        title: "查看、编辑或新增该角色的跨时期/换装造型（默认开启锁脸）",
        onClick: () => {
          if (st.expandedLooks.has(lookKey)) st.expandedLooks.delete(lookKey);
          else st.expandedLooks.add(lookKey);
          paint();
        },
      }, looksArr.length > 0 ? `👗 ${looksArr.length} 套附加造型 ${isLooksOpen ? "▴" : "▾"}` : (isLooksOpen ? "收起造型 ▴" : "＋ 造型 / 骨相"));

      let looksPanel = null;
      if (isLooksOpen) {
        const baseIn = el("input", {
          class: "input",
          style: { width: "100%", height: "26px", fontSize: "11.5px" },
          placeholder: "跨造型恒定骨相五官与辨识印记（如：皮肤黝黑、相貌平平、左眉尾细疤）",
          value: ch.baseFeatures || "",
        });
        baseIn.addEventListener("input", () => { ch.baseFeatures = baseIn.value; });

        const lookItems = looksArr.map((lk, li) => {
          const lblIn = el("input", { class: "input", style: { flex: "1", minWidth: "100px", height: "24px", fontSize: "11.5px" }, placeholder: "造型名（如：沙漠·灰布短打）", value: lk.label || "" });
          lblIn.addEventListener("input", () => { lk.label = lblIn.value; });
          const perIn = el("input", { class: "input", style: { flex: "1", minWidth: "90px", height: "24px", fontSize: "11px" }, placeholder: "适用时期/场景（可选）", value: lk.periodTag || "" });
          perIn.addEventListener("input", () => { lk.periodTag = perIn.value; });
          const lockChk = el("input", { type: "checkbox", checked: lk.lockBaseRef !== false });
          lockChk.addEventListener("change", () => { lk.lockBaseRef = lockChk.checked; });
          const descTa = el("textarea", { class: "textarea", rows: "2", style: { fontSize: "11.5px", lineHeight: "1.5" }, placeholder: "该造型的完整外貌与服饰描述" }, lk.appearance || "");
          descTa.addEventListener("input", () => { lk.appearance = descTa.value; });
          return el("div", { class: "nsas-look-item" },
            el("div", { class: "row", style: { gap: "4px", alignItems: "center", flexWrap: "wrap" } },
              lblIn,
              perIn,
              el("label", { class: "row", style: { gap: "3px", alignItems: "center", fontSize: "11px", whiteSpace: "nowrap", cursor: "pointer" }, title: "生成此造型三视图时自动垫入首套主定妆图锁脸" }, lockChk, el("span", { class: "muted" }, "🔗 锁脸")),
              el("button", { type: "button", class: "icon-btn", style: { width: "22px", height: "22px", fontSize: "11px" }, title: "删除此造型", onClick: () => { ch.looks.splice(li, 1); paint(); } }, "✕")
            ),
            descTa
          );
        });

        looksPanel = el("div", { class: "nsas-looks-panel" },
          el("label", { class: "col", style: { gap: "2px" } },
            el("span", { class: "muted", style: { fontSize: "11px" } }, "跨造型恒定骨相五官"),
            baseIn
          ),
          ...lookItems,
          el("button", {
            type: "button",
            class: "btn btn-sm",
            style: { alignSelf: "flex-start", height: "24px", fontSize: "11px" },
            onClick: () => {
              if (!Array.isArray(ch.looks)) ch.looks = [];
              ch.looks.push({ label: "", periodTag: "", appearance: ch.appearance || "", lockBaseRef: true });
              paint();
            },
          }, "＋ 新增一套造型")
        );
      }

      const charKind = ch.entityKind === "creature" ? "creature" : "character";
      const dKey = `${charKind}:${ch.id || ch.name}`;
      const isDesigning = st.designingIds.has(dKey);
      const needsDesign = !((ch.baseFeatures || "").trim() && (ch.appearance || "").trim().length >= 50);
      const designBtn = el("button", {
        type: "button",
        class: "pc-link-btn",
        style: { fontSize: "11px" },
        disabled: isDesigning,
        title: "使用右侧「设计」模型为该条目生成完整静态定妆描述（自动剔除动作与剧情）",
        onClick: () => void designOneItem(charKind, ch),
      }, isDesigning ? "设计中…" : (needsDesign ? "✨ 补全设计" : "✨ 重写设计"));

      return el("div", { class: `nsas-item${ch.selected ? "" : " is-dim"}` },
        el("div", { class: "row", style: { gap: "6px", alignItems: "center", justifyContent: "space-between" } },
          el("div", { class: "row", style: { gap: "6px", alignItems: "center", minWidth: "0", flexWrap: "wrap" } },
            chk,
            el("strong", null, ch.name),
            ch.entityKind === "creature" ? el("span", { class: "nsas-creature-tag" }, `🐾 ${ch.roleTag || "妖兽"}`) : (ch.roleTag ? el("span", { class: "ani-info-chip" }, ch.roleTag) : null),
            ch.matchedKitId ? el("span", { class: "anb-st is-done" }, "已有·合并") : null,
            needsDesign ? el("span", { class: "ani-info-chip", style: { color: "#9a3412", background: "rgba(194,65,12,0.10)" } }, ch.scope === "ephemeral" ? "龙套·未扩写" : "待补全") : null
          ),
          el("div", { class: "row", style: { gap: "4px", alignItems: "center" } },
            scSel,
            mergeSel,
            el("button", {
              type: "button",
              class: "icon-btn",
              title: "删除此条目（可选屏蔽）",
              style: { width: "24px", height: "24px", fontSize: "11px" },
              onClick: () => promptDeleteScanItem(charKind, ch),
            }, "✕")
          )
        ),
        ch.aliases?.length ? el("div", { class: "muted", style: { fontSize: "11px" } }, `别名：${ch.aliases.join("、")}`) : null,
        appTa,
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", fontSize: "11px", gap: "6px", flexWrap: "wrap" } },
          el("span", { class: "muted" }, `出场 ${ch.appearCount || 1} 窗 · 首见 ${ch.firstChapter || "—"}`),
          el("div", { class: "row", style: { gap: "8px", alignItems: "center" } }, designBtn, lookToggleBtn)
        ),
        looksPanel
      );
    };

    const charGrid = el("div", { class: "nsas-grid" });
    humans.forEach(({ c, idx }) => {
      if (!st.showEphemeral && c.scope === "ephemeral") return;
      charGrid.appendChild(buildCharCard(c, idx));
    });

    const creatureGrid = el("div", { class: "nsas-grid" });
    creatures.forEach(({ c, idx }) => {
      if (!st.showEphemeral && c.scope === "ephemeral") return;
      creatureGrid.appendChild(buildCharCard(c, idx));
    });

    const renderSimpleSection = (title, kind, items) => {
      if (!items?.length) return null;
      const g = el("div", { class: "nsas-grid" });
      items.forEach((it) => {
        if (!st.showEphemeral && it.scope === "ephemeral") return;
        const chk = el("input", { type: "checkbox", checked: Boolean(it.selected) });
        chk.addEventListener("change", () => { it.selected = chk.checked; paint(); });
        const dIn = el("textarea", {
          class: "textarea",
          rows: "3",
          style: { fontSize: "12px", lineHeight: "1.55" },
          placeholder: it.scope === "ephemeral" ? "原文未提及静态细节（龙套默认跳过扩写，可点右上「✨ 补全设计」补全）" : "静态视觉描述…",
        }, it.description || "");
        dIn.addEventListener("input", () => { it.description = dIn.value; });
        const dKey = `${kind}:${it.id || it.name}`;
        const isDesigning = st.designingIds.has(dKey);
        const needsDesign = (it.description || "").trim().length < 35;
        g.appendChild(el("div", { class: `nsas-item${it.selected ? "" : " is-dim"}` },
          el("div", { class: "row", style: { gap: "6px", alignItems: "center", justifyContent: "space-between" } },
            el("div", { class: "row", style: { gap: "6px", alignItems: "center", flexWrap: "wrap" } },
              chk,
              el("strong", null, it.name),
              el("span", { class: "ani-info-chip" }, SCOPE_LABELS[it.scope] || "本篇"),
              needsDesign ? el("span", { class: "ani-info-chip", style: { color: "#9a3412", background: "rgba(194,65,12,0.10)" } }, it.scope === "ephemeral" ? "龙套·未扩写" : "待补全") : null
            ),
            el("div", { class: "row", style: { gap: "4px", alignItems: "center" } },
              el("button", {
                type: "button",
                class: "pc-link-btn",
                style: { fontSize: "11px" },
                disabled: isDesigning,
                onClick: () => void designOneItem(kind, it),
              }, isDesigning ? "设计中…" : (needsDesign ? "✨ 补全设计" : "✨ 重写")),
              el("button", {
                type: "button",
                class: "icon-btn",
                title: "删除此条目（可选屏蔽）",
                style: { width: "22px", height: "22px", fontSize: "11px" },
                onClick: () => promptDeleteScanItem(kind, it),
              }, "✕")
            )
          ),
          dIn
        ));
      });
      if (!g.childNodes.length) return null;
      return el("section", { class: "col", style: { gap: "8px" } },
        el("div", { class: "row", style: { gap: "8px", alignItems: "baseline" } },
          el("h3", { class: "nsas-sec-title" }, title),
          makeSectionSelectBtn(items)
        ),
        g
      );
    };

    const sections = [
      charGrid.childNodes.length > 0
        ? el("section", { class: "col", style: { gap: "8px" } },
            el("div", { class: "row", style: { gap: "8px", alignItems: "baseline" } },
              el("h3", { class: "nsas-sec-title" }, `👤 人物角色（${humans.length}）`),
              makeSectionSelectBtn(humans.map(({ c }) => c))
            ),
            charGrid
          )
        : null,
      creatures.length > 0 && creatureGrid.childNodes.length > 0
        ? el("section", { class: "col", style: { gap: "8px" } },
            el("div", { class: "row", style: { gap: "8px", alignItems: "baseline", flexWrap: "wrap" } },
              el("h3", { class: "nsas-sec-title" }, `🐾 妖兽 / 灵兽 / 坐骑（${creatures.length}）`),
              makeSectionSelectBtn(creatures.map(({ c }) => c)),
              el("span", { class: "muted", style: { fontSize: "11.5px" } }, "写入资产库后同样生成独立定妆三视图，方便跨章保持一致")
            ),
            creatureGrid
          )
        : null,
      renderSimpleSection(`🗡️ 道具 / 法宝（${chProps.length}）`, "prop", chProps),
      renderSimpleSection(`🏞️ 场景（${chScenes.length}）`, "scene", chScenes),
    ].filter(Boolean);

    root.append(statsBar, actionBar, ...sections);
    if (sections.length === 0) {
      const tbTot = tombstoneTotal();
      const msg = st.chapterFilterKeys.length > 0
        ? `所选 ${st.chapterFilterKeys.length} 个章节在当前扫描结果中暂无匹配的资产（可点击上方「✕」恢复查看全部，或展开已折叠龙套）。`
        : (tbTot > 0
            ? `当前有 ${tbTot} 条处于屏蔽名单中（重扫时已被跳过），可点击上方「🚫 已屏蔽 ${tbTot} 条」清空后重新扫描。`
            : (!st.showEphemeral && ephCnt > 0
                ? `当前核心/本篇条目已清空，还有 ${ephCnt} 条已折叠龙套（可点击上方展开查看），或重新扫描。`
                : "扫描结果为空，可重新运行「开始通盘扫描」。"));
      root.append(el("div", { class: "ns-empty-stage", style: { padding: "28px 16px" } },
        el("span", { class: "muted", style: { fontSize: "13px" } }, msg)
      ));
    }
  }

  paint();
  return () => { disposed = true; stopPoll(); };
}
