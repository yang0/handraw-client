import { assetAutosave } from "./asset-autosave.js";
import { createScanNotebook } from "./scan-notebook.js";
import { api, clear, closeModal, el, showModal, toast } from "../api.js";
import { createTextModelPicker } from "../skills-ui.js";
import { openChapterFilterModal } from "./novel-chapter-picker.js";
import { renderAssetKits } from "./asset-kits.js";

const NOVEL_SCAN_MODEL_KEY = "handraw.novelAssetScan.model.v1";
const NOVEL_SCAN_FAST_MODEL_KEY = "handraw.novelAssetScan.fastModel.v1";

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
  focusAssetChapter = "",
  scanRange = {},
  onRangeReady = null,
  modRes = {},
  ctx = null,
  returnToNovel = null,
  onApplied = null,
  onKitLoaded = null,
  onWorkspaceReady = null,
} = {}) {
  clear(host);
  const chapters = new Map(flatChapters.map(ch => [ch.key, ch]));
  const current = chapters.get(currentChapterKey);
  const limit = 200;
  const st = {
    scope: scanRange.scope || (flatChapters.length > limit && current ? "range" : volumes.length > 1 ? "volume" : "book"),
    volumeDir: scanRange.volumeDir ?? volumes.find(v => v.chapters?.some(c => c.key === currentChapterKey))?.dir ?? volumes[0]?.dir ?? "",
    chapterKeys: (scanRange.keys || (current ? [currentChapterKey] : [])).filter(k => chapters.has(k)),
    textSource: "adaptation_first",
    userPrompt: "",
    genre: manifest?.genre || "",
    eraSpec: manifest?.eraSpec || "",
    worldSetting: manifest?.worldSetting || "",
    modelRef: (() => { try { return localStorage.getItem(NOVEL_SCAN_MODEL_KEY) || ""; } catch { return ""; } })() || modRes?.sceneModels?.canvas || modRes?.defaultTextModel || "",
    fastModelRef: (() => { try { return localStorage.getItem(NOVEL_SCAN_FAST_MODEL_KEY) || ""; } catch { return ""; } })(),
    designEphemeral: false,
    job: null,
    report: null,
    designingIds: new Set(),
    stopping: false,
    kitId: "",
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
  const notebook = createScanNotebook();
  const progressBox = el("div", { class: "nsas-card scan-paper", hidden: true },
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
    notebook.root,
    el("div", { class: "nsrw-batch-bar" }, progFillEl)
  );

  let finishTimer;
  function syncProgressBox() {
    const job = st.job;
    if (job?.status === "done" && finishTimer && job.sketches?.length) {
      progStopBtn.hidden = true;
      progLabelEl.textContent = "盘点完成";
      progMetaEl.textContent = `${job.scanned} 章 · ${job.foundChars} 个角色和生物`;
      progFillEl.classList.remove("is-indeterminate");
      progFillEl.style.width = "100%";
      notebook.update(job);
      progressBox.hidden = false;
      return;
    }
    progStopBtn.hidden = false;
    if (!job || job.status !== "running") {
      progressBox.hidden = true;
      return;
    }
    if (job.phase === "design") {
      const done = job.designDone || 0;
      const tot = Math.max(1, job.designTotal || 1);
      const pct = Math.min(100, Math.round((done / tot) * 100));
      progLabelEl.textContent = `贰 · 补全美术设定`;
      progMetaEl.textContent = `${done}/${job.designTotal || 0} 项 · ${pct}% · 共 ${job.foundChars || 0} 个角色/妖兽`;
      progFillEl.classList.toggle("is-indeterminate", done === 0);
      progFillEl.style.width = done === 0 ? "32%" : `${pct}%`;
    } else {
      const done = job.windowIdx || 0;
      const tot = Math.max(1, job.windowTotal || 1);
      const pct = Math.min(100, Math.round((done / tot) * 100));
      const cacheNote = job.cacheHits > 0 ? ` · 缓存命中 ${job.cacheHits}` : "";
      progLabelEl.textContent = `壹 · 摘录原文线索`;
      progMetaEl.textContent = `${job.scanned || 0} / ${job.total || 0} 章${cacheNote} · ${pct}%`;
      progFillEl.classList.toggle("is-indeterminate", done === 0);
      progFillEl.style.width = done === 0 ? "32%" : `${pct}%`;
    }
    notebook.update(job);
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

  const worldSave = assetAutosave(message => toast(message, { type: "error" }));
  const worldFields = el("div", { style: { display: "contents" } });
  const worldAuto = worldSave.bind(worldFields, async () => {
    const fields = { genre: st.genre.trim(), eraSpec: st.eraSpec.trim(), worldSetting: st.worldSetting.trim() };
    await api("POST", "/api/novel-studio/projects/meta", { dir: projectDir, ...fields });
    if (manifest && typeof manifest === "object") Object.assign(manifest, fields);
  });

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
          st.kitId = st.report.importedKitId || st.kitId;
          mountAssets(true);
          adoptInferredWorld(st.report);
        }
        if (st.job?.id && !_notifiedScanJobs.has(st.job.id)) {
          if (st.job.status === "done") {
            _notifiedScanJobs.add(st.job.id);
            clearTimeout(finishTimer);
            finishTimer = setTimeout(() => {
              finishTimer = null;
              if (!disposed && st.job?.status === "done") progressBox.hidden = true;
            }, 4200);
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
    api("POST", "/api/novel-studio/assets/sync", { dir: projectDir }).catch(e => { toast(e.message, { type: "error" }); return null; }),
    api("GET", `/api/novel-studio/assets/scan/status?dir=${encodeURIComponent(projectDir)}`).catch(() => null),
    api("GET", `/api/novel-studio/assets/scan/last?dir=${encodeURIComponent(projectDir)}`).catch(() => null),
  ]).then(([sync, sRes, lRes]) => {
    st.kitId = sync?.assetKitId || manifest.assetKitId || "";
    if (disposed) return;
    if (lRes?.report) {
      st.report = lRes.report;
      adoptInferredWorld(st.report);
    }
    if (sRes?.job) {
      st.job = sRes.job;
      if (sRes.job.report) {
        st.report = sRes.job.report;
        adoptInferredWorld(st.report);
      }
      if (sRes.job.status === "running") {
        stopPoll();
        st.pollTimer = setInterval(() => void pollStatus(), 1300);
      }
    }
    paint();
  });

  async function startScan() {
    if (!await worldSave.flush()) return;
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
      if (!st.chapterKeys.length || st.chapterKeys.length > limit) return chooseChapters();
      payload.chapterKeys = [...st.chapterKeys];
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
      st.pollTimer = setInterval(() => void pollStatus(), 1300);
      paint();
    } catch (e) {
      toast(e?.message || "启动扫描失败", { type: "error" });
    }
  }

  async function designOneItem(kind, item) {
    const key = `${kind}:${item.id || item.name}`;
    if (st.designingIds.has(key)) return;
    st.designingIds.add(key);
    try {
      const payload = {
        dir: projectDir,
        kind,
        id: item.id || "",
        name: item.name || "",
        roleTag: item.roleTag || "",
        identity: item.identity || item.roleTag || "",
        outfitScene: item.outfitScene || "",
        aliases: item.aliases || [],
        clues: kind === "character" || kind === "creature" ? (item.appearance || "") : (item.description || ""),
        looks: (item.looks || []).map((lk) => ({ label: lk.label || "", periodTag: lk.periodTag || "", identity: lk.identity || item.roleTag || "", outfitScene: lk.outfitScene || lk.periodTag || "", clues: lk.appearance || "" })),
        modelRef: st.modelRef,
        genre: st.genre.trim(),
        eraSpec: st.eraSpec.trim(),
        worldSetting: st.worldSetting.trim(),
        userPrompt: st.userPrompt,
      };
      const res = await api("POST", "/api/novel-studio/assets/scan/design-one", payload);
      const upd = res?.item;
      if (upd && !disposed) {
        return upd;
      }
    } catch (e) {
      toast(`「${item.name}」补全失败：${e?.message || "请重试"}`, { type: "error" });
    } finally {
      st.designingIds.delete(key);
    }
  }

  // Keep the shared grid mounted while the scan configuration is repainted.
  const workspace = el("div", { class: "nsas-assets" });
  let disposeWorkspace, refreshWorkspace;
  let mountedKit = "";
  let showOptions = false;
  function mountAssets(refresh = false) {
    if (!st.kitId || disposed) return;
    if (mountedKit === st.kitId) {
      if (refresh) {
        void refreshWorkspace?.();
        onApplied?.(st.kitId);
      }
      return;
    }
    mountedKit = st.kitId;
    disposeWorkspace?.();
    disposeWorkspace = renderAssetKits(workspace, ctx, {
      onRefreshReady: (reload, flush) => {
        refreshWorkspace = reload;
        onWorkspaceReady?.({ reload, flush });
      },
      projectStyle: () => manifest.defaultStyleId || "",
      onKitLoaded,
      kitId: st.kitId, embedded: true, projectDir, currentChapterKey, focusAssetChapter, returnToNovel, designOneItem,
    });
    onApplied?.(st.kitId);
  }

  function rememberRange() {
    Object.assign(scanRange, { scope: st.scope, volumeDir: st.volumeDir, keys: [...st.chapterKeys] });
  }

  function selectChapters(keys) {
    if (disposed) return;
    st.scope = "range";
    st.chapterKeys = keys.filter(key => chapters.has(key));
    rememberRange();
    paint();
    root.scrollTop = 0;
  }

  function chooseChapters() {
    openChapterFilterModal({
      title: "选择要盘点的章节", volumes, flatChapters, currentChapterKey,
      selectedKeys: st.scope === "range" ? st.chapterKeys : [],
      scanLimit: limit, onApply: selectChapters,
    });
  }

  onRangeReady?.(selectChapters);

  function paint() {
    const scroll = root.scrollTop;
    clear(root);
    const isRunning = st.job?.status === "running";

    const scopeSel = el("select", { class: "select select-sm", "aria-label": "盘点范围" },
      el("option", { value: "book", selected: st.scope === "book" }, `整本书 · ${flatChapters.length > 200 ? "前 200" : flatChapters.length} 章`),
      ...(volumes.length ? [el("option", { value: "volume", selected: st.scope === "volume" }, "按卷盘点")] : []),
      el("option", { value: "range", selected: st.scope === "range" }, "指定章节")
    );
    scopeSel.addEventListener("change", () => {
      if (scopeSel.value === "range") {
        scopeSel.value = st.scope;
        chooseChapters();
        return;
      }
      st.scope = scopeSel.value;
      rememberRange();
      paint();
    });

    const volSel = el("select", { class: "select select-sm" },
      ...volumes.map((v) => el("option", { value: v.dir, selected: v.dir === st.volumeDir }, `${v.title}（${v.totalChapters > limit ? "前 " + limit : v.totalChapters} 章）`))
    );
    volSel.addEventListener("change", () => { st.volumeDir = volSel.value; rememberRange(); });

    const names = st.chapterKeys.map(key => chapters.get(key)?.title || key);
    const chooseLabel = st.scope !== "range" || !names.length ? "按章名选择"
      : names.length === 1 ? names[0] : `${names.length} 章 · ${names[0]} 等`;
    const chooseBtn = el("button", {
      type: "button", class: "btn btn-sm nsas-pick-chapters", "aria-label": "选择盘点章节",
      title: st.scope === "range" ? names.join("\n") : "按章节标题搜索，可跨卷多选",
      onClick: chooseChapters,
    }, el("span", null, chooseLabel), "⌄");
    const useCurrent = current && !(st.scope === "range" && names.length === 1 && st.chapterKeys[0] === currentChapterKey)
      ? el("button", { type: "button", class: "btn btn-sm", title: current.title, onClick: () => selectChapters([currentChapterKey]) }, "仅当前章") : null;

    const srcSel = el("select", { class: "select select-sm", "aria-label": "盘点稿件", title: "优先使用当前改编本，未改写的章节使用原作" },
      el("option", { value: "adaptation_first", selected: st.textSource === "adaptation_first" }, "优先改写稿"),
      el("option", { value: "original_only", selected: st.textSource === "original_only" }, "仅用原作")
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
      const fmp = createTextModelPicker(modRes, st.fastModelRef, "canvas", (v) => { st.fastModelRef = v; try { localStorage.setItem(NOVEL_SCAN_FAST_MODEL_KEY, v || ""); } catch {} }, { allowEmpty: true });
      if (fmp?.el) {
        modelWrap.append(el("label", { class: "row", style: { alignItems: "center", gap: "4px", fontSize: "11.5px" }, title: "阶段 1 抽取名单与线索的快速模型（可选，留空则共用右侧设计模型；建议选 Flash / Turbo 类快模型）" },
          el("span", { class: "muted", style: { whiteSpace: "nowrap" } }, "快扫"),
          fmp.el
        ));
      }
      const mp = createTextModelPicker(modRes, st.modelRef, "canvas", (v) => { st.modelRef = v; try { localStorage.setItem(NOVEL_SCAN_MODEL_KEY, v || ""); } catch {} }, { allowEmpty: true });
      if (mp?.el) {
        modelWrap.append(el("label", { class: "row", style: { alignItems: "center", gap: "4px", fontSize: "11.5px" }, title: "阶段 2 生成完整概念美术设计的模型" },
          el("span", { class: "muted", style: { whiteSpace: "nowrap" } }, "设计"),
          mp.el
        ));
      }
    } catch {}

    const options = el("div", { class: "nsas-options", hidden: !showOptions },
      el("div", { class: "row nsas-option-row" }, modelWrap,
        el("label", {
          class: "row",
          style: { gap: "4px", alignItems: "center", fontSize: "11.5px", cursor: "pointer", whiteSpace: "nowrap" },
          title: "默认仅对核心/本篇资产做 AI 概念美术扩写，龙套保留原文静态短线索以节省时间；勾选后龙套也会全部补全（耗时增加）",
        }, ephDesignChk, el("span", { class: "muted" }, "同时扩写龙套")),
        promptIn,
      )
    );
    const configCard = el("div", { class: "nsas-card nsas-config" },
      el("div", { class: "row nsas-scan-row" },
        scopeSel,
        st.scope === "volume" ? volSel : null,
        chooseBtn, useCurrent,
        srcSel,
        el("button", { type: "button", class: "btn btn-sm nsas-options-toggle", "aria-expanded": String(showOptions),
          onClick: e => {
            showOptions = !showOptions;
            options.hidden = !showOptions;
            e.currentTarget.setAttribute("aria-expanded", String(showOptions));
          } }, "盘点设置"),
        isRunning
          ? el("button", {
              type: "button",
              class: "btn btn-sm btn-danger",
              disabled: st.stopping,
              onClick: () => void stopScan(),
            }, st.stopping ? "终止中…" : "⏹ 终止扫描")
          : el("button", { type: "button", class: "btn btn-primary", disabled: flatChapters.length === 0, onClick: () => void startScan() }, st.scope === "range" ? `开始盘点（${st.chapterKeys.length} 章）` : "✨ 开始通盘扫描"),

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

    const artBibleBtn = el("button", {
      type: "button",
      class: "pc-link-btn",
      style: { fontSize: "11.5px" },
      title: "默认在首次改写/盘点时自动生成；需要重新校准全书色板、材质与禁忌时可点此刷新",
      onClick: async (e) => {
        const b = e.currentTarget;
        const origTxt = b.textContent;
        b.disabled = true;
        b.textContent = "⏳ 刷新中…";
        try {
          const res = await api("POST", "/api/novel-studio/art-bible/generate", {
            dir: projectDir,
            modelRef: st.modelRef || "",
          });
          if (res?.genre) st.genre = res.genre;
          if (res?.eraSpec) st.eraSpec = res.eraSpec;
          if (res?.worldSetting) st.worldSetting = res.worldSetting;
          if (manifest && typeof manifest === "object") {
            manifest.genre = st.genre;
            manifest.eraSpec = st.eraSpec;
            manifest.worldSetting = st.worldSetting;
          }
          paint();
          toast(`✓ 已刷新全书美术圣经（抽样 ${res?.sampledCount || 0} 章），已同步至改写与资产库`);
        } catch (err) {
          toast(`刷新失败：${err?.message || "请重试"}`, { type: "error" });
        } finally {
          b.disabled = false;
          b.textContent = origTxt;
        }
      },
    }, "↻ 重新推导");

    const worldCard = el("div", { class: "nsas-card nsas-world-card" },
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap", marginBottom: "6px" } },
        el("div", { class: "row", style: { gap: "8px", alignItems: "baseline", flexWrap: "wrap" } },
          el("strong", { style: { fontSize: "13.5px" } }, "世界观与时代设定"),
          el("span", { class: "muted", style: { fontSize: "11.5px" } }, "首次改写/盘点时自动生成，并同步至资产库")
        ),
        el("div", { class: "row", style: { gap: "8px", alignItems: "center" } },
          artBibleBtn,
          worldAuto.status
        )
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
            worldAuto.schedule();
            void worldSave.flush();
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
    worldFields.replaceChildren(worldCard);
    options.appendChild(worldFields);
    configCard.appendChild(options);
    root.append(configCard, progressBox);

    if (st.kitId) {
      root.appendChild(workspace);
      mountAssets();
    } else {
      root.appendChild(el("div", { class: "ns-empty-stage" }, "盘点后自动建立本书资产库，可直接在这里编辑设定和生图。"));
    }
    root.scrollTop = scroll;
  }

  paint();
  return () => { void worldSave.flush(); disposed = true; clearTimeout(finishTimer); stopPoll(); disposeWorkspace?.(); };
}
