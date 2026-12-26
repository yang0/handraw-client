// Visual & Tactile Craft Components for ⚗️ 蒸馏工坊 (#897, #892, #895)
// Warm Xuan paper surfaces, hand-carved vermilion chop seals (#b5452e),
// deterministic 4-axis DNA radar & trait meters, template showcase with live
// snippets, floating manuscript selection critique toolbar, and ink-alchemy overlay.
// Strictly WebKit 15 safe (no RegExp lookbehind) and honors prefers-reduced-motion.

import { api, clear, el, inkFeedback, localImg, toast, viralCoverImg } from "../api.js";
import { createArticleTreePicker, fetchArticleVaultNotesTree } from "./article-tree-picker.js";

const SVG_NS = "http://www.w3.org/2000/svg";

const PLATFORM_LABELS = {
  xiaohongshu: "小红书",
  wechat_article: "公众号长文",
  x: "X / 推特",
  douyin: "抖音 / 短视频",
  windvane: "每日风向标",
  video_script: "短视频口播",
  general: "通用写作",
};

const GENERIC_NAME_PREFIX_RE = /^(?:小红书|微信公众号|公众号|抖音|短视频|视频号|推特|微博|知乎|B站|AI|专属|官方|个人|我的|自定义|默认|通用)+/i;
const GENERIC_ONLY_ROLE_RE = /^(?:未命名(?:分身)?|分身|选题主编|专栏写手|主编|写手|主笔|作者|模板)$/;

function svgNode(tag, attrs = {}) {
  const n = document.createElementNS(SVG_NS, tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v !== undefined && v !== null && v !== false) {
      n.setAttribute(k, String(v));
    }
  }
  return n;
}

function prefersReducedMotion() {
  try {
    return Boolean(
      typeof window !== "undefined" &&
      typeof window.matchMedia === "function" &&
      window.matchMedia("(prefers-reduced-motion: reduce)").matches
    );
  } catch {
    return false;
  }
}

function clamp(val, min, max) {
  const n = Number(val);
  if (!Number.isFinite(n)) return min;
  return Math.max(min, Math.min(max, n));
}

function clampText(raw, maxLen = 84) {
  const clean = String(raw || "").replace(/\s+/g, " ").trim();
  if (!clean) return "";
  if (clean.length <= maxLen) return clean;
  return clean.slice(0, Math.max(1, maxLen - 1)).trim() + "…";
}

function platformLabel(code) {
  const k = String(code || "").trim();
  return PLATFORM_LABELS[k] || k || "通用";
}

function extractSealChar(persona, normRole, explicitChar = "") {
  const forced = String(explicitChar || "").trim();
  if (forced) return forced.slice(0, 1);

  const fallback = normRole === "editor" ? "审" : "笔";
  const rawName = String(persona?.name || "").trim();
  if (!rawName || GENERIC_ONLY_ROLE_RE.test(rawName)) return fallback;

  let stripped = rawName.replace(/\s+/g, "");
  // Iteratively strip common platform / boilerplate prefixes
  for (let i = 0; i < 3; i++) {
    const next = stripped.replace(GENERIC_NAME_PREFIX_RE, "");
    if (next === stripped) break;
    stripped = next;
  }

  const cjkOnly = stripped.replace(/[^\u4e00-\u9fff]/g, "");
  if (!cjkOnly || GENERIC_ONLY_ROLE_RE.test(cjkOnly)) {
    const rawCjk = rawName.replace(/[^\u4e00-\u9fff]/g, "");
    if (!rawCjk || GENERIC_ONLY_ROLE_RE.test(rawCjk)) return fallback;
    return rawCjk.slice(0, 1);
  }
  return cjkOnly.slice(0, 1);
}

/**
 * 1) Bespoke warm-paper vermilion ink-seal avatar badge.
 * Editor uses Yang-carved style (朱文印); Writer uses Yin-carved cinnabar block (白文印).
 */
export function renderPersonaSealAvatar(persona, role, opts = {}) {
  const normRole = role === "writer" ? "writer" : "editor";
  const size = opts.size === "sm" || opts.size === "lg" ? opts.size : "md";
  const ch = extractSealChar(persona, normRole, opts.sealChar);

  const svg = svgNode("svg", {
    class: "ds-seal-svg",
    viewBox: "0 0 44 44",
    fill: "none",
    "aria-hidden": "true",
  });

  if (normRole === "writer") {
    // Yin-carved solid cinnabar seal (白文印) with organic hand-carved inner border
    svg.appendChild(svgNode("path", {
      d: "M5.5 7.2 Q22 5.8 38.4 7.1 Q39.8 22 38.5 36.9 Q22 38.3 5.6 36.8 Q4.3 22 5.5 7.2 Z",
      class: "ds-seal-fill-solid",
    }));
    svg.appendChild(svgNode("path", {
      d: "M9.2 10.4 Q22 9.5 34.8 10.5 Q35.6 22 34.7 33.6 Q22 34.5 9.3 33.5 Q8.5 22 9.2 10.4 Z",
      class: "ds-seal-carve-line",
    }));
    // Tiny organic stone-carving nick on corner
    svg.appendChild(svgNode("path", {
      d: "M35.5 7.2 L38.6 10.4",
      class: "ds-seal-nick-light",
    }));
  } else {
    // Yang-carved Xuan-paper seal (朱文印) with bold vermilion double border
    svg.appendChild(svgNode("path", {
      d: "M5.6 7.0 Q22 5.9 38.3 7.1 Q39.6 22 38.4 37.0 Q22 38.2 5.7 36.9 Q4.4 22 5.6 7.0 Z",
      class: "ds-seal-fill-paper",
    }));
    svg.appendChild(svgNode("path", {
      d: "M8.8 10.1 H35.2 V33.9 H8.8 Z",
      class: "ds-seal-inner-frame",
    }));
    svg.appendChild(svgNode("circle", {
      cx: "34.2",
      cy: "9.8",
      r: "1.1",
      class: "ds-seal-nick-dot",
    }));
  }

  const txt = svgNode("text", {
    x: "22",
    y: "28.2",
    "text-anchor": "middle",
    class: normRole === "writer" ? "ds-seal-char is-yin" : "ds-seal-char is-yang",
  });
  txt.textContent = ch;
  svg.appendChild(txt);

  const cls = [
    "ds-seal-avatar",
    `is-${size}`,
    `is-${normRole}`,
    opts.active ? "is-active" : "",
  ].filter(Boolean).join(" ");

  return el("div", { class: cls, "aria-hidden": "true" }, svg);
}

function computeWriterDNAAxes(persona, samples) {
  const p = persona || {};
  const list = Array.isArray(samples) ? samples : [];
  const posSamples = list.filter((s) => s && s.isPositive);
  const negSamples = list.filter((s) => s && !s.isPositive);

  // Use persona metrics if present, else average across positive samples
  const pm = p.metrics || {};
  let avgSentenceLen = Number(pm.avgSentenceLen || 0);
  let shortRatio = Number(pm.shortSentenceRatio || 0);
  let numDensity = Number(pm.numberDensity || 0);
  let fpRatio = Number(pm.firstPersonRatio || 0);
  let spRatio = Number(pm.secondPersonRatio || 0);

  const metricSamples = posSamples.filter((s) => Number(s?.metrics?.avgSentenceLen) > 0);
  if (avgSentenceLen <= 0 && metricSamples.length > 0) {
    const cnt = metricSamples.length;
    avgSentenceLen = metricSamples.reduce((a, s) => a + Number(s.metrics.avgSentenceLen || 0), 0) / cnt;
    shortRatio = metricSamples.reduce((a, s) => a + Number(s.metrics.shortSentenceRatio || 0), 0) / cnt;
    numDensity = metricSamples.reduce((a, s) => a + Number(s.metrics.numberDensity || 0), 0) / cnt;
    fpRatio = metricSamples.reduce((a, s) => a + Number(s.metrics.firstPersonRatio || 0), 0) / cnt;
    spRatio = metricSamples.reduce((a, s) => a + Number(s.metrics.secondPersonRatio || 0), 0) / cnt;
  }

  const rhythmRules = Array.isArray(p.rhythmRules) ? p.rhythmRules : [];
  const bannedWords = Array.isArray(p.bannedWords) ? p.bannedWords : [];
  const antiPatterns = Array.isArray(p.antiPatterns) ? p.antiPatterns : [];
  const customRules = Array.isArray(p.customRules) ? p.customRules : [];
  const skeletons = Array.isArray(p.skeletons) ? p.skeletons : [];
  const anchors = Array.isArray(p.anchors) ? p.anchors : [];
  const slopHits = Array.isArray(pm.aiSlopHits) ? pm.aiSlopHits : [];
  const posCount = Math.max(Number(p.positiveCount || 0), posSamples.length);
  const negCount = Math.max(Number(p.negativeCount || 0), negSamples.length);

  // 1. 短句呼吸感
  let breathScore = 36;
  if (avgSentenceLen > 0) {
    const lenComponent = clamp(104 - avgSentenceLen * 2.1, 24, 62);
    const ratioComponent = clamp(shortRatio * 62, 6, 36);
    breathScore = Math.round(clamp(lenComponent + ratioComponent, 26, 97));
  } else if (rhythmRules.length > 0 || p.voiceSummary) {
    breathScore = Math.round(clamp(54 + rhythmRules.length * 8, 42, 88));
  }
  const breathHint = avgSentenceLen > 0
    ? `均句 ${Math.round(avgSentenceLen)} 字 · 短句占 ${Math.round(shortRatio * 100)}%`
    : (rhythmRules.length ? `已提炼 ${rhythmRules.length} 条节奏习惯` : "投喂喜欢样稿后自动测算句长呼吸");

  // 2. 去 AI 净度
  const guardrailCount = bannedWords.length + antiPatterns.length + customRules.length;
  let purityScore = 32;
  if (guardrailCount > 0 || negCount > 0 || p.voiceSummary) {
    purityScore = Math.round(clamp(
      46 + Math.min(28, bannedWords.length * 3.5) + Math.min(20, antiPatterns.length * 7) + Math.min(10, negCount * 5) - slopHits.length * 7,
      24,
      98
    ));
  }
  const purityHint = guardrailCount > 0
    ? `已设 ${bannedWords.length} 个禁词 · ${antiPatterns.length + customRules.length} 条防套话红线`
    : (negCount > 0 ? `已喂 ${negCount} 篇避雷样稿，提炼后自动封禁套话` : "投喂讨厌样稿或点选词句可自动排雷");

  // 3. 细节画面密度
  const sampleGenesWithHook = posSamples.filter((s) => s?.gene?.anchorExcerpt || s?.gene?.openingHook).length;
  let detailScore = 30;
  if (numDensity > 0 || anchors.length > 0 || skeletons.length > 0 || posCount > 0) {
    detailScore = Math.round(clamp(
      38 + Math.min(24, numDensity * 11) + Math.min(20, anchors.length * 10) + Math.min(16, skeletons.length * 8) + Math.min(12, sampleGenesWithHook * 5),
      26,
      96
    ));
  }
  const detailHint = (skeletons.length || anchors.length)
    ? `${skeletons.length} 套叙事骨架 · ${anchors.length || posCount} 处原声示范`
    : (posCount > 0 ? `已收录 ${posCount} 篇样稿细节，可提炼成骨架` : "多喂带具体数字与场景的样稿可拉高");

  // 4. 平视对话温度
  const stanceText = `${p.readerStance || ""} ${p.voiceSummary || ""} ${pm.voiceLabel || ""}`;
  let warmthScore = 38;
  if (stanceText.trim() || fpRatio > 0 || spRatio > 0 || posCount > 0) {
    let bonus = (fpRatio + spRatio) * 180;
    if (/(朋友|平视|同行|聊天|口语|当面|真诚|松弛|吐槽)/.test(stanceText)) bonus += 24;
    else if (/(冷静|克制|客观|观察|凝练|推演)/.test(stanceText)) bonus += 16;
    warmthScore = Math.round(clamp(48 + bonus, 32, 96));
  }
  const warmthHint = clampText(p.readerStance || pm.voiceLabel || (posCount > 0 ? "已从样稿感知读者对话距离" : "设定跟读者说话的姿态（如朋友平视）"), 28);

  return [
    { short: "呼吸", label: "短句呼吸感", score: breathScore, hint: breathHint },
    { short: "净度", label: "去 AI 净度", score: purityScore, hint: purityHint },
    { short: "细节", label: "细节画面密度", score: detailScore, hint: detailHint },
    { short: "温度", label: "平视对话温度", score: warmthScore, hint: warmthHint },
  ];
}

function computeEditorDNAAxes(persona, samples) {
  const p = persona || {};
  const list = Array.isArray(samples) ? samples : [];
  const posSamples = list.filter((s) => s && s.isPositive);
  const negSamples = list.filter((s) => s && !s.isPositive);

  const patterns = Array.isArray(p.patterns) ? p.patterns : [];
  const antiPatterns = Array.isArray(p.antiPatterns) ? p.antiPatterns : [];
  const customRules = Array.isArray(p.customRules) ? p.customRules : [];
  const anchors = Array.isArray(p.anchorSamples) ? p.anchorSamples : [];
  const rejected = Array.isArray(p.rejectedTopics) ? p.rejectedTopics : [];
  const posCount = Math.max(Number(p.positiveCount || 0), posSamples.length);
  const negCount = Math.max(Number(p.negativeCount || 0), negSamples.length);
  const taste = String(p.tasteProfile || p.niche || "");

  // 1. 3 秒钩子锐度
  const hookGenes = posSamples.filter((s) => s?.gene?.hookPattern || s?.gene?.humanTrigger).length;
  let hookScore = 34;
  if (patterns.length > 0 || posCount > 0 || taste) {
    const contrastBonus = /(对比|反差|反常识|3\s*秒|痛点|数字|避坑|直接)/.test(taste) ? 14 : 6;
    hookScore = Math.round(clamp(
      42 + Math.min(26, patterns.length * 11) + Math.min(18, posCount * 5 + hookGenes * 3) + contrastBonus,
      28,
      97
    ));
  }
  const hookHint = patterns[0]?.name
    ? `主打「${clampText(patterns[0].name, 14)}」等高点击切口`
    : (posCount > 0 ? `已从 ${posCount} 篇喜欢样稿捕捉标题钩子` : "投喂爆款样稿可提炼 3 秒抓人钩子");

  // 2. 手绘出图直觉
  const visualPatterns = patterns.filter((pt) => pt && (pt.preferredLayout || (Array.isArray(pt.preferredStyles) && pt.preferredStyles.length)));
  const visualGenes = posSamples.filter((s) => s?.gene?.visualFit || s?.gene?.recommendedLayout).length;
  let visualScore = 32;
  if (visualPatterns.length > 0 || visualGenes > 0 || taste) {
    const visTextBonus = /(画|对比|清单|分栏|封面|图|场景|视觉)/.test(taste) ? 16 : 6;
    visualScore = Math.round(clamp(
      40 + Math.min(32, visualPatterns.length * 15) + Math.min(18, visualGenes * 6) + visTextBonus,
      28,
      98
    ));
  }
  const layouts = Array.from(new Set(visualPatterns.map((pt) => pt.preferredLayout).filter(Boolean)));
  const visualHint = layouts.length > 0
    ? `偏好版式 ${layouts.slice(0, 2).join(" · ")} 一眼可画`
    : (visualGenes > 0 ? `已识别 ${visualGenes} 篇样稿的手绘构图基因` : "自动筛选能画成对比图与清单卡的选题");

  // 3. 毒舌避雷护栏
  const guardCount = antiPatterns.length + customRules.length;
  let shieldScore = 28;
  if (guardCount > 0 || negCount > 0 || rejected.length > 0) {
    shieldScore = Math.round(clamp(
      42 + Math.min(30, antiPatterns.length * 10 + customRules.length * 8) + Math.min(18, negCount * 7) + Math.min(10, rejected.length * 4),
      24,
      98
    ));
  }
  const shieldHint = guardCount > 0
    ? `已立 ${guardCount} 条毙稿红线 · 拦截平庸废话`
    : (negCount > 0 ? `已记下 ${negCount} 篇反面教材，提炼后生效` : "投喂讨厌的标题党/鸡汤可建立毙稿护栏");

  // 4. 爆款公式储备
  let formulaScore = 26;
  if (patterns.length > 0 || anchors.length > 0 || posCount > 0) {
    formulaScore = Math.round(clamp(
      36 + Math.min(36, patterns.length * 14) + Math.min(14, anchors.length * 6) + Math.min(14, posCount * 4),
      24,
      97
    ));
  }
  const formulaHint = patterns.length > 0
    ? `已沉淀 ${patterns.length} 套可复用爆款选题公式`
    : (posCount > 0 ? `已有 ${posCount} 篇正例素材，点击提炼生成公式` : "喂入 3 篇以上喜欢样稿效果最佳");

  return [
    { short: "钩子", label: "3 秒钩子锐度", score: hookScore, hint: hookHint },
    { short: "出图", label: "手绘出图直觉", score: visualScore, hint: visualHint },
    { short: "护栏", label: "毒舌避雷护栏", score: shieldScore, hint: shieldHint },
    { short: "公式", label: "爆款公式储备", score: formulaScore, hint: formulaHint },
  ];
}

function buildDiamondRadarSVG(axes) {
  const cx = 92;
  const cy = 74;
  const maxR = 46;

  const svg = svgNode("svg", {
    class: "ds-dna-radar-svg",
    viewBox: "0 0 184 148",
    fill: "none",
    "aria-hidden": "true",
  });

  // 3 concentric diamond rings (33%, 66%, 100%)
  [0.34, 0.67, 1].forEach((ratio) => {
    const r = maxR * ratio;
    const pts = [
      `${cx},${(cy - r).toFixed(1)}`,
      `${(cx + r).toFixed(1)},${cy}`,
      `${cx},${(cy + r).toFixed(1)}`,
      `${(cx - r).toFixed(1)},${cy}`,
    ].join(" ");
    svg.appendChild(svgNode("polygon", {
      points: pts,
      class: ratio === 1 ? "ds-dna-grid-outer" : "ds-dna-grid-ring",
    }));
  });

  // Crosshair axes
  svg.appendChild(svgNode("line", {
    x1: cx,
    y1: cy - maxR,
    x2: cx,
    y2: cy + maxR,
    class: "ds-dna-grid-axis",
  }));
  svg.appendChild(svgNode("line", {
    x1: cx - maxR,
    y1: cy,
    x2: cx + maxR,
    y2: cy,
    class: "ds-dna-grid-axis",
  }));

  // Compute 4 cardinal vertices: Top (0), Right (1), Bottom (2), Left (3)
  const dirs = [
    [0, -1],
    [1, 0],
    [0, 1],
    [-1, 0],
  ];
  const coords = axes.slice(0, 4).map((ax, i) => {
    const ratio = clamp(ax.score, 12, 100) / 100;
    const r = maxR * ratio;
    return [cx + dirs[i][0] * r, cy + dirs[i][1] * r];
  });

  svg.appendChild(svgNode("polygon", {
    points: coords.map(([x, y]) => `${x.toFixed(1)},${y.toFixed(1)}`).join(" "),
    class: "ds-dna-poly",
  }));

  coords.forEach(([x, y]) => {
    svg.appendChild(svgNode("circle", {
      cx: x.toFixed(1),
      cy: y.toFixed(1),
      r: "3.2",
      class: "ds-dna-dot",
    }));
  });

  // Cardinal short labels
  const labelPos = [
    { x: cx, y: cy - maxR - 9, anchor: "middle" },
    { x: cx + maxR + 8, y: cy + 4, anchor: "start" },
    { x: cx, y: cy + maxR + 15, anchor: "middle" },
    { x: cx - maxR - 8, y: cy + 4, anchor: "end" },
  ];
  axes.slice(0, 4).forEach((ax, i) => {
    const lp = labelPos[i];
    const t = svgNode("text", {
      x: lp.x,
      y: lp.y,
      "text-anchor": lp.anchor,
      class: "ds-dna-vertex-lbl",
    });
    t.textContent = ax.short;
    svg.appendChild(t);
  });

  return svg;
}

/**
 * 2) 4-axis visual trait meter & SVG diamond radar with plain-Chinese interpretation.
 */
export function renderPersonaDNACard(persona, role, samples = [], opts = {}) {
  const normRole = role === "writer" ? "writer" : "editor";
  const p = persona || {};
  const list = Array.isArray(samples) ? samples : [];
  const axes = normRole === "writer"
    ? computeWriterDNAAxes(p, list)
    : computeEditorDNAAxes(p, list);

  const avgScore = Math.round(axes.reduce((s, a) => s + a.score, 0) / axes.length);
  const rawSummary = normRole === "writer"
    ? (p.voiceSummary || p.bio || "")
    : (p.tasteProfile || p.niche || "");

  const summaryText = rawSummary
    ? clampText(rawSummary, 64)
    : (list.length > 0
      ? `已喂入 ${list.length} 篇参考样稿（综合成型度 ${avgScore}%），点击「提炼风格基因」即可凝固成正式性格。`
      : "尚未投喂样稿。先贴 1~3 篇你喜欢的代表作，基因图谱会随样稿实时生长。");

  const reduced = prefersReducedMotion();

  const inspectorBtn = typeof opts.onOpenInspector === "function"
    ? el("button", {
        type: "button",
        class: "btn btn-sm btn-ghost ds-inspector-btn",
        onClick: () => opts.onOpenInspector(),
      }, "🔍 查看风格底牌")
    : null;

  const barFills = [];
  const axesEl = el("div", { class: "ds-dna-axes" },
    ...axes.map((ax) => {
      const fillEl = el("div", {
        class: "ds-dna-bar-fill",
        style: { width: reduced ? `${ax.score}%` : "0%" },
      });
      barFills.push({ node: fillEl, score: ax.score });
      return el("div", { class: "ds-dna-axis" },
        el("div", { class: "ds-dna-axis-top" },
          el("span", { class: "ds-dna-axis-label" }, ax.label),
          el("span", { class: "ds-dna-axis-val" }, `${ax.score}`)
        ),
        el("div", { class: "ds-dna-bar-track" }, fillEl),
        el("div", { class: "ds-dna-axis-hint" }, ax.hint)
      );
    })
  );

  if (!reduced && typeof window !== "undefined" && typeof window.requestAnimationFrame === "function") {
    window.requestAnimationFrame(() => {
      barFills.forEach(({ node, score }) => {
        node.style.width = `${score}%`;
      });
    });
  }

  const dnaCurVer = Number(p.version || 1) || 1;
  const dnaVerSet = new Set([dnaCurVer]);
  (Array.isArray(p.versions) ? p.versions : []).forEach((v) => {
    const vn = Number(v?.version || 0);
    if (vn > 0) dnaVerSet.add(vn);
  });
  const dnaVerLabel = dnaVerSet.size > 1 ? `v${dnaCurVer} · 共${dnaVerSet.size}版` : `v${dnaCurVer}`;

  return el("div", { class: "ds-dna-card" + (opts.compact ? " is-compact" : "") },
    el("div", { class: "ds-dna-head" },
      el("div", { class: "ds-dna-title" },
        el("span", null, "🧬 风格基因图谱"),
        el("span", { class: "ds-ver-pill", title: `共 ${dnaVerSet.size} 个版本，当前正在使用 v${dnaCurVer}` }, dnaVerLabel)
      ),
      inspectorBtn
    ),
    el("p", { class: "ds-dna-summary" }, summaryText),
    el("div", { class: "ds-dna-body" },
      el("div", { class: "ds-dna-radar-wrap" }, buildDiamondRadarSVG(axes)),
      axesEl
    )
  );
}

/**
 * 3) Gallery cards with real style/title preview snippets + 1-click clone + local-vault hero card.
 */
export function renderTemplateShowcaseGrid(templates, role, opts = {}) {
  const normRole = role === "writer" ? "writer" : "editor";
  const list = Array.isArray(templates) ? templates : [];
  const isBusy = Boolean(opts.busy);

  let vaultHero = null;
  if (typeof opts.onAutoDistillVault === "function") {
    const vaultBtn = el("button", {
      type: "button",
      class: "btn btn-primary ds-showcase-cta",
      disabled: isBusy,
      onClick: async () => {
        if (vaultBtn.disabled) return;
        const orig = vaultBtn.textContent;
        vaultBtn.disabled = true;
        vaultBtn.textContent = "⏳ 正在通读本地库…";
        try {
          await opts.onAutoDistillVault();
        } finally {
          if (vaultBtn.isConnected) {
            vaultBtn.disabled = Boolean(opts.busy);
            vaultBtn.textContent = orig;
          }
        }
      },
    }, "📚 一键读本地库捏分身");

    vaultHero = el("div", { class: "ds-vault-hero-card" },
      renderPersonaSealAvatar(
        { name: normRole === "editor" ? "藏书审" : "藏书笔" },
        normRole,
        { size: "md", active: true, sealChar: "藏" }
      ),
      el("div", { class: "ds-vault-hero-copy" },
        el("strong", null, "📚 通读本地素材库，零打字自动捏出专属分身"),
        el("span", { class: "muted" },
          normRole === "editor"
            ? "自动翻阅你的对标雷达、爆款收藏与历史作品，30 秒归纳赛道品味并备好试炼考题"
            : "自动翻阅你本地文章库里的历史原稿，提取你的真实句长呼吸感、常用骨架与禁词习惯"
        )
      ),
      vaultBtn
    );
  }

  const cards = list.map((tpl, idx) => {
    const highlightBadge = tpl.badge || tpl.metrics?.voiceLabel || "官方精选";
    const bioText = clampText(tpl.description || tpl.bio || tpl.niche || "", 76);

    let previewLabel = "";
    let previewTag = "";
    let previewSnippet = "";

    if (normRole === "editor") {
      const pat = Array.isArray(tpl.patterns) && tpl.patterns[0] ? tpl.patterns[0] : null;
      previewLabel = "🎯 拍板示范";
      previewTag = [pat?.preferredLayout, pat?.pageRange].filter(Boolean).join(" · ");
      const rawEx = pat?.exampleTitle || pat?.formula || tpl.tasteProfile || "";
      previewSnippet = pat?.exampleTitle ? `「${clampText(rawEx, 52)}」` : clampText(rawEx, 72);
    } else {
      const anc = Array.isArray(tpl.anchors) && tpl.anchors[0] ? tpl.anchors[0] : null;
      const avgLen = Math.round(Number(tpl.metrics?.avgSentenceLen || 18));
      const rhythmLbl = tpl.metrics?.rhythmLabel || "自然呼吸感";
      previewLabel = "✍️ 试写片段";
      previewTag = `均句 ${avgLen} 字 · ${rhythmLbl}`;
      const rawEx = anc?.excerpt || tpl.voiceSummary || "";
      previewSnippet = rawEx ? `“${clampText(rawEx, 84)}”` : "";
    }

    const ctaBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary ds-showcase-cta",
      disabled: isBusy,
      onClick: async () => {
        if (ctaBtn.disabled || typeof opts.onSelectTemplate !== "function") return;
        const orig = ctaBtn.textContent;
        ctaBtn.disabled = true;
        ctaBtn.textContent = "⏳ 正在请入工坊…";
        try {
          await opts.onSelectTemplate(tpl);
        } finally {
          if (ctaBtn.isConnected) {
            ctaBtn.disabled = Boolean(opts.busy);
            ctaBtn.textContent = orig;
          }
        }
      },
    }, "🚀 用它直接开练");

    return el("article", {
      class: "ds-showcase-card",
      style: { "--ds-stagger": String(Math.min(idx, 8)) },
    },
      el("div", { class: "ds-showcase-head" },
        renderPersonaSealAvatar(tpl, normRole, { size: "sm" }),
        el("div", { class: "col", style: { gap: "3px", minWidth: "0", flex: "1" } },
          el("strong", { class: "ds-showcase-title" }, tpl.name || "精选模板"),
          el("div", { class: "ds-showcase-meta" },
            el("span", { class: "badge" }, platformLabel(tpl.platform)),
            el("span", { class: "badge badge-accent" }, highlightBadge)
          )
        )
      ),
      bioText ? el("p", { class: "ds-showcase-bio" }, bioText) : null,
      previewSnippet ? el("div", { class: "ds-showcase-preview" },
        el("div", { class: "ds-showcase-preview-label" },
          el("span", null, previewLabel),
          previewTag ? el("span", { class: "mono" }, previewTag) : null
        ),
        el("div", { class: "ds-showcase-preview-text" }, previewSnippet)
      ) : null,
      ctaBtn
    );
  });

  return el("div", { class: "ds-showcase-wrap" },
    vaultHero,
    cards.length ? el("div", { class: "ds-showcase-grid" }, ...cards) : null
  );
}

function buildAlchemySceneSVG(sealChar = "炼") {
  const svg = svgNode("svg", {
    class: "ds-alchemy-svg",
    viewBox: "0 0 168 118",
    width: "156",
    height: "110",
    fill: "none",
    "aria-hidden": "true",
  });

  // Warm Xuan paper scroll backdrop
  svg.appendChild(svgNode("path", {
    d: "M20 18 Q84 13 148 18 Q152 59 147 98 Q84 103 21 98 Q16 59 20 18 Z",
    class: "ds-alc-paper",
  }));

  // Flowing calligraphy sample streams converging toward the center seal
  svg.appendChild(svgNode("path", {
    d: "M34 36 Q58 34 74 48",
    class: "ds-alc-stream ds-alc-stream-1",
  }));
  svg.appendChild(svgNode("path", {
    d: "M32 60 Q56 58 72 58",
    class: "ds-alc-stream ds-alc-stream-2",
  }));
  svg.appendChild(svgNode("path", {
    d: "M36 82 Q58 80 74 68",
    class: "ds-alc-stream ds-alc-stream-3",
  }));

  // Hand-drawn alchemy gourd / ink crucible outline in the center-left
  svg.appendChild(svgNode("path", {
    d: "M76 38 Q84 38 86 45 Q95 51 94 64 Q93 78 80 79 Q67 78 66 64 Q65 51 74 45 Q76 38 76 38 Z",
    class: "ds-alc-vessel",
  }));

  // Vermilion essence arc leaping from vessel into the carved seal
  svg.appendChild(svgNode("path", {
    d: "M94 58 Q106 46 116 54",
    class: "ds-alc-essence-arc",
  }));

  // Glowing carved vermilion chop seal on the right
  const sealG = svgNode("g", { class: "ds-alc-seal-group" });
  sealG.appendChild(svgNode("rect", {
    x: "110",
    y: "43",
    width: "30",
    height: "30",
    rx: "5",
    class: "ds-alc-seal-box",
  }));
  sealG.appendChild(svgNode("rect", {
    x: "113.5",
    y: "46.5",
    width: "23",
    height: "23",
    rx: "3",
    class: "ds-alc-seal-inner",
  }));
  const txt = svgNode("text", {
    x: "125",
    y: "63.5",
    "text-anchor": "middle",
    class: "ds-alc-seal-char",
  });
  txt.textContent = String(sealChar || "炼").slice(0, 1);
  sealG.appendChild(txt);
  svg.appendChild(sealG);

  // Subtle floating ink-gold sparks
  svg.appendChild(svgNode("circle", { cx: "80", cy: "62", r: "3", class: "ds-alc-drop" }));
  svg.appendChild(svgNode("path", {
    d: "M138 28 Q139 32 143 33 Q139 34 138 38 Q137 34 133 33 Q137 32 138 28 Z",
    class: "ds-alc-spark",
  }));

  return svg;
}

function buildAlchemyStepDotSVG(state) {
  const svg = svgNode("svg", {
    class: "ds-alc-step-svg",
    viewBox: "0 0 18 18",
    width: "16",
    height: "16",
    fill: "none",
    "aria-hidden": "true",
  });
  if (state === "done") {
    svg.appendChild(svgNode("circle", { cx: "9", cy: "9", r: "7.3", class: "ds-alc-ring-done" }));
    svg.appendChild(svgNode("path", { d: "M5.4 9.2 L7.9 11.7 L12.8 6.5", class: "ds-alc-check" }));
  } else if (state === "active") {
    svg.appendChild(svgNode("circle", { cx: "9", cy: "9", r: "7.1", class: "ds-alc-ring-active" }));
    svg.appendChild(svgNode("circle", { cx: "9", cy: "9", r: "3.1", class: "ds-alc-dot-active" }));
  } else {
    svg.appendChild(svgNode("circle", { cx: "9", cy: "9", r: "6.8", class: "ds-alc-ring-wait" }));
  }
  return svg;
}

function resolveAlchemyDefaults(opts = {}) {
  const mode = opts.mode || "distill";
  const isEd = opts.role !== "writer";
  if (mode === "bootstrap") {
    return {
      title: "✨ AI 正在为你捏制专属分身…",
      subtitle: "自动归纳擅长方向、避雷习惯与首批试炼考题",
      sealChar: "创",
      steps: [
        { label: "读取你的方向与参考素材…", durationMs: 2200 },
        { label: "提炼核心语气、喜好与避雷边界…", durationMs: 3400 },
        { label: "生成专属试炼考题，准备开练…", durationMs: 4200 },
      ],
    };
  }
  if (mode === "audition") {
    return {
      title: isEd ? "🎯 主编正在现场审题拍板…" : "✍️ 写手正在现场提笔试写…",
      subtitle: "按当前版本的专属习惯实测输出，并逐项点亮四维体检灯",
      sealChar: isEd ? "审" : "笔",
      steps: [
        { label: "唤醒当前版本的品味与专属习惯…", durationMs: 1600 },
        { label: isEd ? "推演高点击封面切角与可画场景…" : "按句长节奏与呼吸感现场行文…", durationMs: 3000 },
        { label: "完成四维质量体检…", durationMs: 3600 },
      ],
    };
  }
  if (mode === "tune") {
    return {
      title: "✨ AI 正在吸收你的调教意见…",
      subtitle: "把你的原话转化为长期记住的习惯，并保留旧版供同题 PK",
      sealChar: "调",
      steps: [
        { label: "理解你的批注与纠偏重点…", durationMs: 1500 },
        { label: "写入避雷词条与专属习惯…", durationMs: 2500 },
        { label: "保存新版风格，准备同题 PK 验效…", durationMs: 3200 },
      ],
    };
  }
  return {
    title: "⚗️ 正在从样稿中提炼风格基因…",
    subtitle: "比对你喜欢的样稿与讨厌的套路，凝练成可随时微调的专属分身",
    sealChar: "炼",
    steps: [
      { label: "逐篇拆解样稿的开篇钩子与句长节奏…", durationMs: 2400 },
      { label: "比对正反样稿，划定坚决不碰的雷区…", durationMs: 3600 },
      { label: "生成专属风格档案并升级版本…", durationMs: 4400 },
    ],
  };
}

/**
 * 4) Hand-drawn ink-alchemy distillation ritual animation with step readout & reduced-motion fallback.
 */
export function playDistillAlchemyOverlay(hostEl, opts = {}) {
  const defs = resolveAlchemyDefaults(opts);
  const rawSteps = Array.isArray(opts.steps) && opts.steps.length ? opts.steps : defs.steps;
  const steps = rawSteps.map((s) => (
    typeof s === "string"
      ? { label: s, durationMs: 2800 }
      : { label: String(s?.label || ""), durationMs: Number(s?.durationMs || 2800) }
  ));

  const reduced = prefersReducedMotion();
  let curStep = 0;
  let destroyed = false;
  let modifiedHostPos = false;
  let prevPosition = "";
  const startedAt = Date.now();
  const timers = [];

  const titleEl = el("strong", { class: "ds-alchemy-title" }, String(opts.title || defs.title));
  const timerEl = el("span", { class: "ds-alchemy-timer" }, "已用 0s");
  const subEl = el("p", { class: "ds-alchemy-sub" }, String(opts.subtitle || defs.subtitle));
  const stepsBox = el("div", { class: "ds-alchemy-steps" });

  const renderSteps = () => {
    while (stepsBox.firstChild) stepsBox.removeChild(stepsBox.firstChild);
    steps.forEach((st, idx) => {
      const state = idx < curStep ? "done" : (idx === curStep ? "active" : "wait");
      const row = el("div", { class: `ds-alchemy-step is-${state}` },
        buildAlchemyStepDotSVG(state),
        el("span", null, st.label)
      );
      stepsBox.appendChild(row);
    });
  };
  renderSteps();

  const overlayCls = [
    "ds-alchemy-overlay",
    opts.inline ? "is-inline" : "",
    reduced ? "is-reduced-motion" : "",
  ].filter(Boolean).join(" ");

  const root = el("div", {
    class: overlayCls,
    role: "status",
    "aria-live": "polite",
  },
    el("div", { class: "ds-alchemy-card" },
      el("div", { class: "ds-alchemy-visual" }, buildAlchemySceneSVG(opts.sealChar || defs.sealChar)),
      el("div", { class: "ds-alchemy-copy" },
        el("div", { class: "ds-alchemy-head" }, titleEl, timerEl),
        subEl,
        stepsBox
      )
    )
  );

  if (hostEl instanceof HTMLElement) {
    if (!opts.inline && typeof window !== "undefined") {
      const cs = window.getComputedStyle(hostEl);
      if (cs.position === "static") {
        prevPosition = hostEl.style.position || "";
        hostEl.style.position = "relative";
        modifiedHostPos = true;
      }
    }
    hostEl.appendChild(root);
  }

  if (typeof window !== "undefined") {
    const tickId = window.setInterval(() => {
      if (destroyed) return;
      const sec = Math.max(0, Math.floor((Date.now() - startedAt) / 1000));
      timerEl.textContent = `已用 ${sec}s`;
    }, 1000);
    timers.push({ kind: "interval", id: tickId });

    let accMs = 0;
    for (let i = 1; i < steps.length; i++) {
      accMs += steps[i - 1].durationMs;
      const targetIdx = i;
      const tid = window.setTimeout(() => {
        if (destroyed) return;
        if (curStep < targetIdx) {
          curStep = targetIdx;
          renderSteps();
        }
      }, accMs);
      timers.push({ kind: "timeout", id: tid });
    }
  }

  function destroy() {
    if (destroyed) return;
    destroyed = true;
    if (typeof window !== "undefined") {
      timers.forEach((t) => {
        if (t.kind === "interval") window.clearInterval(t.id);
        else window.clearTimeout(t.id);
      });
    }
    root.remove();
    if (modifiedHostPos && hostEl && hostEl.style.position === "relative") {
      hostEl.style.position = prevPosition;
    }
  }

  return {
    el: root,
    setStep(idx, customLabel = "") {
      if (destroyed) return;
      curStep = Math.max(0, Math.min(steps.length, Number(idx) || 0));
      if (customLabel && steps[curStep]) steps[curStep].label = String(customLabel);
      renderSteps();
    },
    setMessage(msg) {
      if (destroyed) return;
      subEl.textContent = String(msg || "");
    },
    finish(doneText = "") {
      if (destroyed) return;
      curStep = steps.length;
      if (doneText) titleEl.textContent = String(doneText);
      renderSteps();
    },
    destroy,
  };
}

function findFloatingHostFor(targetEl) {
  if (typeof document === "undefined") return null;
  const dlg = targetEl instanceof Element ? targetEl.closest("dialog[open]") : null;
  if (dlg) return dlg;
  return document.body || document.documentElement;
}

/**
 * 5) Floating manuscript selection popover on preview text:
 *    "🚫 以后别这么写" / "👍 保持这句感觉" / "✏️ 微调这句…" -> 1-click AI tune.
 */
export function bindInlineCritiqueSelection(proseEl, onCritique, opts = {}) {
  if (!(proseEl instanceof HTMLElement) || typeof onCritique !== "function") {
    return () => {};
  }
  proseEl.classList.add("ds-critique-ready");
  if (opts.disabled || typeof window === "undefined" || typeof document === "undefined") {
    return () => {
      proseEl.classList.remove("ds-critique-ready");
    };
  }

  const normRole = opts.role === "editor" ? "editor" : "writer";
  let popoverEl = null;
  let settleTimer = 0;
  let disposed = false;

  function closePopover() {
    if (settleTimer) {
      window.clearTimeout(settleTimer);
      settleTimer = 0;
    }
    if (popoverEl) {
      popoverEl.remove();
      popoverEl = null;
    }
  }

  async function triggerCritique(kind, selectedText, instruction) {
    closePopover();
    try {
      const sel = window.getSelection();
      if (sel) sel.removeAllRanges();
    } catch {}
    await onCritique({ kind, selectedText, instruction });
  }

  function openPopoverForSelection(selectedText, anchorRect) {
    closePopover();
    const host = findFloatingHostFor(proseEl);
    if (!host) return;

    const customInput = el("input", {
      type: "text",
      class: "input",
      placeholder: "说说这句怎么改更对味（回车发送）…",
    });

    const sendCustom = () => {
      const note = customInput.value.trim();
      if (!note) {
        customInput.focus();
        return;
      }
      const instruction = `针对「${selectedText}」这句：${note}`;
      void triggerCritique("custom", selectedText, instruction);
    };

    customInput.addEventListener("keydown", (ev) => {
      if (ev.isComposing || ev.keyCode === 229) return;
      if (ev.key === "Enter") {
        ev.preventDefault();
        sendCustom();
      } else if (ev.key === "Escape") {
        ev.preventDefault();
        closePopover();
      }
    });

    const customRow = el("div", {
      class: "ds-critique-input-row hidden",
    },
      customInput,
      el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: sendCustom,
      }, "发送")
    );

    const banInstruction = normRole === "editor"
      ? `以后标题和切角里严禁出现「${selectedText}」这种套路表达，坚决避雷`
      : `以后别用「${selectedText}」这种表达或句式，遇到类似意思请改成更自然直接的说法`;

    const keepInstruction = normRole === "editor"
      ? `我很喜欢「${selectedText}」这个切角和表达张力，请保留并强化这种路数`
      : `我很喜欢「${selectedText}」这句的语气和节奏感，请把这种语感保留为固定示范`;

    const pop = el("div", {
      class: "ds-critique-popover",
      role: "toolbar",
      "aria-label": "划词批注调教",
      onPointerdown: (ev) => {
        // Keep text selection alive while clicking toolbar buttons
        if (ev.target !== customInput) {
          ev.stopPropagation();
        }
      },
    },
      el("div", { class: "ds-critique-quote" }, `“${clampText(selectedText, 36)}”`),
      el("div", { class: "ds-critique-actions" },
        el("button", {
          type: "button",
          class: "ds-critique-btn is-ban",
          onClick: () => void triggerCritique("ban", selectedText, banInstruction),
        }, "🚫 以后别这么写"),
        el("button", {
          type: "button",
          class: "ds-critique-btn is-keep",
          onClick: () => void triggerCritique("keep", selectedText, keepInstruction),
        }, "👍 保持这句感觉"),
        el("button", {
          type: "button",
          class: "ds-critique-btn is-custom",
          onClick: () => {
            customRow.classList.toggle("hidden");
            if (!customRow.classList.contains("hidden")) {
              repositionPopover(pop, anchorRect);
              window.setTimeout(() => customInput.focus(), 20);
            }
          },
        }, "✏️ 微调这句…")
      ),
      customRow
    );

    host.appendChild(pop);
    popoverEl = pop;
    repositionPopover(pop, anchorRect);

    if (!prefersReducedMotion() && typeof window.requestAnimationFrame === "function") {
      window.requestAnimationFrame(() => {
        if (pop.isConnected) pop.classList.add("is-visible");
      });
    } else {
      pop.classList.add("is-visible");
    }
  }

  function repositionPopover(pop, rect) {
    const vw = window.innerWidth || 1280;
    const vh = window.innerHeight || 800;
    const pr = pop.getBoundingClientRect();
    const pw = pr.width || 320;
    const ph = pr.height || 74;

    const cx = rect.left + rect.width / 2;
    let left = cx - pw / 2;
    let top = rect.top - ph - 10;
    let below = false;

    if (top < 12) {
      top = rect.bottom + 10;
      below = true;
    }
    left = clamp(left, 12, Math.max(12, vw - pw - 12));
    top = clamp(top, 12, Math.max(12, vh - ph - 12));

    pop.style.left = `${Math.round(left)}px`;
    pop.style.top = `${Math.round(top)}px`;
    pop.classList.toggle("is-below", below);
  }

  function evaluateSelection() {
    if (disposed || !proseEl.isConnected) {
      closePopover();
      return;
    }
    let sel = null;
    try {
      sel = window.getSelection();
    } catch {}
    if (!sel || sel.isCollapsed || sel.rangeCount === 0) return;

    const aNode = sel.anchorNode;
    const fNode = sel.focusNode;
    if (!aNode || !fNode || !proseEl.contains(aNode) || !proseEl.contains(fNode)) {
      return;
    }

    const text = sel.toString().replace(/\s+/g, " ").trim();
    if (text.length < 2 || text.length > 120) {
      closePopover();
      return;
    }

    let rect = null;
    try {
      const r = sel.getRangeAt(0).getBoundingClientRect();
      if (r && (r.width > 0 || r.height > 0)) rect = r;
    } catch {}
    if (!rect) rect = proseEl.getBoundingClientRect();

    openPopoverForSelection(text, rect);
  }

  function scheduleEvaluate() {
    if (settleTimer) window.clearTimeout(settleTimer);
    settleTimer = window.setTimeout(evaluateSelection, 24);
  }

  function onDocPointerDown(ev) {
    if (!popoverEl) return;
    if (popoverEl.contains(ev.target)) return;
    closePopover();
  }

  function onDocKeyDown(ev) {
    if (ev.isComposing || ev.keyCode === 229) return;
    if (ev.key === "Escape" && popoverEl) {
      closePopover();
    }
  }

  function onDocFocusIn(ev) {
    if (!popoverEl) return;
    const t = ev?.target;
    if (t instanceof Node && (popoverEl.contains(t) || proseEl.contains(t))) return;
    closePopover();
  }

  function onProseKeyUp(ev) {
    if (ev?.isComposing || ev?.keyCode === 229) return;
    scheduleEvaluate();
  }

  function onWindowScroll(ev) {
    if (!popoverEl) return;
    if (ev?.target instanceof Node && popoverEl.contains(ev.target)) return;
    closePopover();
  }

  proseEl.addEventListener("mouseup", scheduleEvaluate);
  proseEl.addEventListener("keyup", onProseKeyUp);
  proseEl.addEventListener("touchend", scheduleEvaluate, { passive: true });
  document.addEventListener("pointerdown", onDocPointerDown, { capture: true });
  document.addEventListener("focusin", onDocFocusIn, { capture: true });
  document.addEventListener("keydown", onDocKeyDown);
  window.addEventListener("scroll", onWindowScroll, { capture: true, passive: true });
  window.addEventListener("resize", closePopover, { passive: true });

  return () => {
    disposed = true;
    closePopover();
    proseEl.classList.remove("ds-critique-ready");
    proseEl.removeEventListener("mouseup", scheduleEvaluate);
    proseEl.removeEventListener("keyup", onProseKeyUp);
    proseEl.removeEventListener("touchend", scheduleEvaluate);
    document.removeEventListener("pointerdown", onDocPointerDown, { capture: true });
    document.removeEventListener("focusin", onDocFocusIn, { capture: true });
    document.removeEventListener("keydown", onDocKeyDown);
    window.removeEventListener("scroll", onWindowScroll, { capture: true });
    window.removeEventListener("resize", closePopover);
  };
}

/**
 * 6) Animated tactile diff card with + / - / ~ pills, A/B PK re-test CTA, and 1-click undo.
 * Returns null if !ruleDiff.
 */
export function renderRuleDiffToastCard(ruleDiff, role, actions = {}) {
  if (!ruleDiff || typeof ruleDiff !== "object") return null;

  const normRole = role === "editor" ? "editor" : "writer";
  const prevVer = Number(ruleDiff.prevVersion || 0) || 0;
  const nextVer = Number(ruleDiff.nextVersion || 0) || 0;
  const isBusy = Boolean(actions.busy);

  const pills = [];
  const lines = [];
  const seenDiffTexts = new Set();

  const pushUnique = (targetArr, kind, text) => {
    const key = `${kind}:${text}`;
    if (seenDiffTexts.has(key)) return;
    seenDiffTexts.add(key);
    targetArr.push({ kind, text });
  };

  const partitionDiffItem = (kind, rawVal, formatPill, formatLine) => {
    const clean = String(rawVal || "").replace(/\s+/g, " ").trim();
    if (!clean) return;
    if (clean.length <= 22) {
      pushUnique(pills, kind, formatPill(clean));
    } else {
      pushUnique(lines, kind, formatLine(clean));
    }
  };

  (Array.isArray(ruleDiff.addedCustomRules) ? ruleDiff.addedCustomRules : []).forEach((r) => {
    partitionDiffItem("add", r, (s) => `+ 习惯：${s}`, (s) => `+ 新增专属习惯：${s}`);
  });
  (Array.isArray(ruleDiff.addedAntiPatterns) ? ruleDiff.addedAntiPatterns : []).forEach((r) => {
    partitionDiffItem("add", r, (s) => `+ 避雷：${s}`, (s) => `+ 新增坚决不碰的雷区：${s}`);
  });
  (Array.isArray(ruleDiff.addedBannedWords) ? ruleDiff.addedBannedWords : []).forEach((w) => {
    partitionDiffItem("add", w, (s) => `+ 禁说「${s}」`, (s) => `+ 禁说 AI 套话：${s}`);
  });
  (Array.isArray(ruleDiff.addedPatterns) ? ruleDiff.addedPatterns : []).forEach((pt) => {
    partitionDiffItem("add", pt, (s) => `+ 新公式「${s}」`, (s) => `+ 新增爆款公式：${s}`);
  });
  (Array.isArray(ruleDiff.removedPatterns) ? ruleDiff.removedPatterns : []).forEach((pt) => {
    partitionDiffItem("del", pt, (s) => `- 移除「${s}」`, (s) => `- 移除旧公式：${s}`);
  });
  if (ruleDiff.voiceChanged || ruleDiff.tasteChanged) {
    const label = normRole === "editor" ? "审题品味基调" : "核心语感基调";
    pushUnique(pills, "mod", `~ 已微调${label}`);
  }

  let cardEl = null;

  const retestBtn = prevVer > 0 && typeof actions.onRetestAB === "function"
    ? el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        disabled: isBusy,
        onClick: () => actions.onRetestAB(prevVer, nextVer),
      }, `⚔️ 同题 PK 验效（v${prevVer} vs v${nextVer || "新"}）`)
    : null;

  const undoBtn = prevVer > 0 && typeof actions.onUndo === "function"
    ? el("button", {
        type: "button",
        class: "btn btn-sm",
        disabled: isBusy,
        onClick: () => actions.onUndo(prevVer),
      }, `↺ 撤销回退 v${prevVer}`)
    : null;

  const dismissBtn = el("button", {
    type: "button",
    class: "btn btn-sm btn-ghost",
    "aria-label": "收起变更提示",
    title: "收起",
    onClick: () => {
      if (typeof actions.onDismiss === "function") {
        actions.onDismiss();
      } else if (cardEl) {
        cardEl.remove();
      }
    },
  }, "✕");

  const verTitle = prevVer && nextVer
    ? `✨ 风格已进化：v${prevVer} → v${nextVer}`
    : (nextVer ? `✨ 风格已升级至 v${nextVer}` : "✨ 已按你的意见更新风格习惯");

  cardEl = el("div", { class: "ds-diff-card" },
    el("div", { class: "ds-diff-head" },
      el("div", { class: "col", style: { gap: "2px", minWidth: "0" } },
        el("strong", null, verTitle),
        ruleDiff.changelog ? el("span", { class: "muted", style: { fontSize: "12px" } }, String(ruleDiff.changelog)) : null
      ),
      el("div", { class: "ds-diff-actions" }, retestBtn, undoBtn, dismissBtn)
    ),
    pills.length ? el("div", { class: "ds-diff-pills" },
      ...pills.slice(0, 8).map((p) => el("span", { class: `ds-diff-pill is-${p.kind}` }, p.text))
    ) : null,
    lines.length > 0 ? el("div", { class: "ds-diff-lines" },
      ...lines.slice(0, 6).map((ln) => el("div", { class: `ds-diff-line is-${ln.kind}` }, ln.text))
    ) : null
  );

  return cardEl;
}

const PICKER_AI_SLOP_PHRASES = [
  "值得注意的是",
  "值得一提的是",
  "总而言之",
  "综上所述",
  "不仅如此",
  "是一把双刃剑",
  "随着时代的",
  "在这个快节奏",
  "不可否认",
  "毋庸置疑",
  "归根结底",
  "显而易见",
  "不难发现",
  "赋能",
  "抓手",
  "闭环",
  "底层逻辑",
  "降维打击",
  "让我们一起",
  "希望这篇文章对你有帮助",
];

const PICKER_SOURCE_LABELS = {
  radar: "📡 雷达",
  self: "🏠 主号实战",
  vault: "🔥 爆款库",
  windvane: "🧭 每日风向标",
  archive: "🗂 档案",
  works: "🖼️ 作品",
  article: "📰 文章库",
  manual: "✍️ 粘贴文稿",
  text: "✍️ 粘贴文稿",
  url: "🔗 网页抓取",
};

const DEFAULT_WRITER_POS_TAGS = ["开篇抓人", "短句呼吸感", "观点犀利不端着", "案例具体有画面", "口语像朋友聊天", "克制留白"];
const DEFAULT_WRITER_NEG_TAGS = ["AI 味太重", "结尾强行升华", "空话套话多", "爹味说教", "结构太八股"];
const DEFAULT_EDITOR_POS_TAGS = ["反常识戳痛点", "一眼能画出画面", "收藏型强干货", "评论区天然有争议", "标题3秒钩子强", "极度贴合我人设"];
const DEFAULT_EDITOR_NEG_TAGS = ["太大太空假大空", "太像营销号套路", "全是抽象概念画不出", "正确废话没新意", "审美疲劳老掉牙"];

function fmtCompactNum(n) {
  const v = Number(n || 0);
  if (!Number.isFinite(v) || v <= 0) return "0";
  if (v >= 100000) return `${Math.round(v / 10000)}万`;
  if (v >= 10000) return `${(v / 10000).toFixed(1).replace(/\.0$/, "")}万`;
  return String(Math.round(v));
}

function normTitleKey(s) {
  return String(s || "").toLowerCase().replace(/\s+/g, " ").trim();
}

function pickerItemKey(it) {
  if (!it) return "";
  return `${it.sourceType || "local"}:${it.id || it.sourceUrl || it.title || ""}`;
}

function cleanMarkdownToReadableProse(raw) {
  let s = String(raw || "").replace(/\r\n/g, "\n");
  if (s.startsWith("---\n")) {
    const endIdx = s.indexOf("\n---", 4);
    if (endIdx >= 0) {
      s = s.slice(endIdx + 4);
    }
  }
  // Remove fenced code block delimiters while keeping readable lines
  s = s.replace(/^```[^\n]*$/gm, "");
  // Remove markdown image embeds ![alt](url)
  s = s.replace(/!\[([^\]]*)\]\([^)]*\)/g, "$1");
  // Convert markdown links [label](url) -> label
  s = s.replace(/\[([^\]]+)\]\([^)]*\)/g, "$1");
  // Strip heading hashes, blockquote markers, and inline emphasis tokens
  s = s.replace(/^#{1,6}\s+/gm, "");
  s = s.replace(/^>\s?/gm, "");
  s = s.replace(/\*\*|__|~~|`/g, "");
  return s.trim();
}

function computeSampleQuickVitals(rawText, persona) {
  const clean = cleanMarkdownToReadableProse(rawText);
  const compactChars = clean.replace(/\s+/g, "");
  const charCount = compactChars.length;

  const rawSentences = clean
    .split(/[。！？!?；;\n]+/)
    .map((x) => x.replace(/\s+/g, "").trim())
    .filter((x) => x.length >= 2);

  const sentenceCount = rawSentences.length;
  const totalSentChars = rawSentences.reduce((sum, x) => sum + x.length, 0);
  const shortSentCount = rawSentences.filter((x) => x.length <= 15).length;
  const avgSentenceLen = sentenceCount > 0 ? Math.round(totalSentChars / sentenceCount) : 0;
  const shortPct = sentenceCount > 0 ? Math.round((shortSentCount / sentenceCount) * 100) : 0;

  const extraBanned = Array.isArray(persona?.bannedWords) ? persona.bannedWords : [];
  const checkWords = Array.from(new Set(
    [...PICKER_AI_SLOP_PHRASES, ...extraBanned]
      .map((w) => String(w || "").trim())
      .filter((w) => w.length >= 2)
  ));
  const slopHits = clean ? checkWords.filter((w) => clean.includes(w)) : [];

  return {
    clean,
    charCount,
    sentenceCount,
    avgSentenceLen,
    shortPct,
    slopHits,
  };
}

function splitReadableParagraphs(cleanText) {
  const src = String(cleanText || "").trim();
  if (!src) return [];
  const byBlank = src.split(/\n{2,}/).map((p) => p.trim()).filter(Boolean);
  if (byBlank.length >= 2) {
    return byBlank;
  }
  return src.split(/\n+/).map((p) => p.trim()).filter(Boolean);
}

function resolveCoverThumbUrl(item) {
  if (item?.coverPath) return localImg(item.coverPath, 240);
  if (item?.coverUrl) return viralCoverImg(item.coverUrl);
  return "";
}

const VIDEO_SAMPLE_PLATFORMS = new Set([
  "douyin",
  "wechat_channels",
  "bilibili",
  "youtube",
  "video_script",
]);

function isVideoSampleCandidate(item) {
  if (!item) return false;
  if (item.hasVideo || item.mediaType === "video") return true;
  if (item.videoPath || item.videoUrl) return true;
  const plat = String(item.platform || "").toLowerCase().trim();
  return VIDEO_SAMPLE_PLATFORMS.has(plat);
}

function formatTranscriptSourceLabel(source, cached) {
  const s = String(source || "").toLowerCase().trim();
  if (s === "native_subtitle") return "原生字幕";
  if (s === "byok_asr") return "自定义语音转写";
  if (s === "cloud_asr") return "云端语音转写";
  if (s === "cached" || cached) return "已缓存字幕";
  return "语音转写";
}

/**
 * 7) Effortless Split-Pane Visual Sample Reader & Lightroom/Linear-Triage Culling Picker (#900).
 * Zero <select> elements; supports instant 3-second vitals, full readable Xuan-paper prose,
 * auto-advance on 1-click verdict, 1/2/Space/Arrow keyboard culling, AI pre-screening,
 * drag-and-drop .md/.txt paste, read-first URL preview, and non-destructive batch staging tray.
 */
export function renderVisualSamplePicker(opts = {}) {
  const normRole = opts.role === "writer" ? "writer" : "editor";
  const posTagsPool = Array.isArray(opts.positiveTags) && opts.positiveTags.length
    ? opts.positiveTags
    : (normRole === "writer" ? DEFAULT_WRITER_POS_TAGS : DEFAULT_EDITOR_POS_TAGS);
  const negTagsPool = Array.isArray(opts.negativeTags) && opts.negativeTags.length
    ? opts.negativeTags
    : (normRole === "writer" ? DEFAULT_WRITER_NEG_TAGS : DEFAULT_EDITOR_NEG_TAGS);

  const validSources = ["all", "article", "vault", "radar", "paste", "url"];
  const defaultSource = validSources.includes(opts.initialSource)
    ? opts.initialSource
    : (normRole === "writer" ? "article" : "all");

  const st = {
    source: defaultSource,
    query: "",
    platform: "all",
    folder: "all",
    accountId: "all",
    accountSearch: "",
    onlyUnjudged: false,
    excludeSampled: false,
    onlyHot: false,
    loading: false,
    didAutoFallback: false,
    items: [],
    counts: { radar: 0, vault: 0, windvane: 0, archive: 0, works: 0, articles: 0 },
    platforms: {},
    articleFolders: [],
    articleVaults: [],
    activeVaultDir: "",
    radarAccounts: [],
    sampledIds: {},
    treeLoaded: false,
    treeLoading: false,
    activeKey: "",
    readerTab: "body", // "body" | "transcript"
    lastRenderedReaderKey: "",
    lastRenderedReaderTab: "",
    extractingKeys: new Set(),
    asrStatusByKey: new Map(), // key -> { kind: "ok"|"warn"|"err", text: string, hook?: string }
    origBodyByKey: new Map(),
    fullContentCache: new Map(),
    loadingContentKey: "",
    staged: new Map(), // key -> { key, item, isPositive, reasonTags: Set<string>, userNote: string }
    skipped: new Set(),
    draftTags: new Set(),
    draftNote: "",
    aiScreening: false,
    aiSummary: "",
    aiBannerDismissed: false,
    aiRecs: new Map(), // key -> { polarity, reason, reasonTags, highlightMetric }
    autoCompile: true,
    committing: false,
    // Paste / Drop state
    pasteTitle: "",
    pasteContent: "",
    pasteTags: new Set(),
    pasteNote: "",
    // URL preview state
    urlInput: "",
    urlFetching: false,
    urlPreview: null,
    urlError: "",
    urlTags: new Set(),
    urlNote: "",
  };

  if (Array.isArray(opts.initialStaged)) {
    opts.initialStaged.forEach((ent) => {
      if (!ent || !ent.item) return;
      const k = pickerItemKey(ent.item);
      if (!k) return;
      st.staged.set(k, {
        key: k,
        item: ent.item,
        isPositive: ent.isPositive !== false,
        reasonTags: new Set(Array.isArray(ent.reasonTags) ? ent.reasonTags : []),
        userNote: String(ent.userNote || ""),
      });
    });
  }

  let disposed = false;
  let fetchSeq = 0;
  let searchTimer = 0;
  let searchComposing = false;

  // Build client-side lookup of already-fed samples
  function buildExistingLookup() {
    const byId = new Map();
    const byTitle = new Map();
    const list = Array.isArray(opts.existingSamples) ? opts.existingSamples : [];
    list.forEach((sm) => {
      if (!sm) return;
      const pol = sm.isPositive === false ? "negative" : "positive";
      const sid = String(sm.sourceId || "").trim();
      if (sid) byId.set(sid, pol);
      const tk = normTitleKey(sm.title);
      if (tk) byTitle.set(tk, pol);
    });
    return { byId, byTitle };
  }

  function isTreeMode() {
    return st.source === "article";
  }

  function getStagedCounts() {
    let pos = 0;
    let neg = 0;
    st.staged.forEach((ent) => {
      if (ent.isPositive) pos++;
      else neg++;
    });
    return { pos, neg, total: pos + neg };
  }

  function getSampledPolarity(item) {
    if (!item) return "";
    if (item.alreadySampled) {
      return item.sampledPolarity === "negative" ? "negative" : "positive";
    }
    const sid = String(item.id || "").trim();
    if (sid && st.sampledIds && st.sampledIds[sid]) {
      return st.sampledIds[sid] === "negative" ? "negative" : "positive";
    }
    const { byId, byTitle } = buildExistingLookup();
    if (sid && byId.has(sid)) return byId.get(sid);
    const tk = normTitleKey(item.title);
    if (tk && byTitle.has(tk)) return byTitle.get(tk);
    return "";
  }

  function isItemJudged(item) {
    const k = pickerItemKey(item);
    return Boolean(getSampledPolarity(item) || st.staged.has(k) || st.skipped.has(k));
  }

  function getOriginalBodyText(item) {
    if (!item) return "";
    const k = pickerItemKey(item);
    if (k && st.fullContentCache.has(k)) {
      return String(st.fullContentCache.get(k) || "").trim();
    }
    if (k && st.origBodyByKey.has(k)) {
      return String(st.origBodyByKey.get(k) || "").trim();
    }
    const raw = String(item.fullText || item.content || item.summary || "").trim();
    const tr = String(item.transcript || "").trim();
    // If fullText was only hydrated from transcript, keep body distinct
    const cleanBody = (tr && raw === tr) ? String(item.summary || "").trim() : raw;
    if (k) st.origBodyByKey.set(k, cleanBody);
    return cleanBody;
  }

  function getFeedableItemText(item) {
    if (!item) return "";
    const body = getOriginalBodyText(item);
    const tr = String(item.transcript || "").trim();
    if (!tr) return body;
    if (!body || body === tr || tr.includes(body)) return tr;
    if (body.includes(tr)) return body;
    return `${body}\n\n【视频口播稿】\n${tr}`;
  }

  function getBestItemText(item) {
    return getFeedableItemText(item);
  }

  function defaultReaderTabFor(item) {
    if (!item) return "body";
    const tr = String(item.transcript || "").trim();
    if (!tr) return "body";
    const body = getOriginalBodyText(item);
    if (!body || isVideoSampleCandidate(item)) return "transcript";
    return "body";
  }

  async function runExtractTranscript(item, { force = false } = {}) {
    if (!item) return;
    const k = pickerItemKey(item);
    if (!k || st.extractingKeys.has(k)) return;

    // Preserve original post caption before transcript updates fullText
    getOriginalBodyText(item);
    st.extractingKeys.add(k);
    st.asrStatusByKey.delete(k);
    renderReaderPane();

    try {
      const reqBody = {
        sourceType: item.sourceType || "vault",
        id: item.id || "",
        platform: item.platform || "",
        sourceUrl: item.sourceUrl || "",
        videoUrl: item.videoUrl || "",
        videoPath: item.videoPath || "",
        title: item.title || "",
        force: Boolean(force),
      };
      const res = typeof opts.onExtractTranscript === "function"
        ? await opts.onExtractTranscript(item, { force: Boolean(force) })
        : await api("POST", "/api/topic-editors/samples/extract-transcript", reqBody);

      if (disposed) return;

      const transcript = String(res?.transcript || res?.cleanScript || res?.rawText || "").trim();
      const compactLen = transcript.replace(/\s+/g, "").length;
      const charCount = Number(res?.charCount ?? compactLen) || 0;

      if (!transcript || charCount <= 0) {
        const warnMsg = "该视频未检测到清晰人声口播（可能为纯配乐或纯画面视频）";
        st.asrStatusByKey.set(k, { kind: "warn", text: warnMsg });
        toast(warnMsg);
      } else {
        item.transcript = transcript;
        item.hasVideo = true;
        if (res?.videoPath) item.videoPath = String(res.videoPath);
        item.fullText = getFeedableItemText(item);
        const stagedEntry = st.staged.get(k);
        if (stagedEntry) {
          stagedEntry.item = {
            ...stagedEntry.item,
            transcript,
            hasVideo: true,
            videoPath: item.videoPath || stagedEntry.item?.videoPath || "",
            fullText: item.fullText,
          };
        }
        st.readerTab = "transcript";
        const srcLbl = formatTranscriptSourceLabel(res?.source, res?.cached);
        const durSec = Number(res?.durationSec || 0);
        const durPart = durSec > 0 ? ` · ${Math.round(durSec)}秒` : "";
        st.asrStatusByKey.set(k, {
          kind: "ok",
          text: `已提取口播逐字稿（${compactLen} 字 · ${srcLbl}${durPart}）`,
          hook: String(res?.hook || "").trim(),
        });
        inkFeedback("🎙 已提取视频口播字幕", { tone: "seal" });
      }
    } catch (e) {
      if (!disposed) {
        const msg = String(e?.message || "提取视频字幕失败").trim();
        st.asrStatusByKey.set(k, { kind: "err", text: msg });
        toast(msg);
      }
    } finally {
      st.extractingKeys.delete(k);
      if (!disposed) {
        if (!isTreeMode()) renderListPane();
        renderReaderPane();
      }
    }
  }

  function getVisibleItems() {
    if (isTreeMode()) {
      return articleTreePicker.getVisibleItems();
    }
    const kw = st.query.trim().toLowerCase();
    return st.items.filter((it) => {
      if (!it) return false;
      const sampledPol = getSampledPolarity(it);
      if (st.excludeSampled && sampledPol) return false;
      if (st.onlyUnjudged && isItemJudged(it)) return false;
      if (st.onlyHot) {
        const hot = Number(it.likes || 0) >= 500 || Number(it.outlier || 0) >= 2.0 || it.rating === "hot" || Number(it.collects || 0) >= 300;
        if (!hot) return false;
      }
      if (kw) {
        const hay = `${it.title || ""} ${it.summary || ""} ${it.fullText || ""} ${it.authorName || ""} ${(it.tags || []).join(" ")}`.toLowerCase();
        if (!hay.includes(kw)) return false;
      }
      return true;
    });
  }

  function syncDraftFromSelection(key) {
    const stagedHit = key ? st.staged.get(key) : null;
    if (stagedHit) {
      st.draftTags = new Set(stagedHit.reasonTags);
      st.draftNote = stagedHit.userNote || "";
      return;
    }
    const aiHit = key ? st.aiRecs.get(key) : null;
    st.draftTags = new Set(Array.isArray(aiHit?.reasonTags) ? aiHit.reasonTags.slice(0, 2) : []);
    st.draftNote = "";
  }

  function ensureFullContentLoaded(item) {
    if (!item || typeof opts.onLoadFullContent !== "function") return;
    const k = pickerItemKey(item);
    if (!k || st.fullContentCache.has(k) || st.loadingContentKey === k) return;
    // Lazy load whenever article vault file or truncated body might have fuller text
    const needsLoad = item.sourceType === "article" || !item.fullText || String(item.fullText).length >= 3800;
    if (!needsLoad) return;

    st.loadingContentKey = k;
    renderReaderPane();
    Promise.resolve(opts.onLoadFullContent(item))
      .then((full) => {
        if (disposed) return;
        const txt = String(full || "").trim();
        if (txt) {
          st.fullContentCache.set(k, txt);
          item.fullText = txt;
        }
      })
      .catch(() => {})
      .finally(() => {
        if (disposed) return;
        if (st.loadingContentKey === k) st.loadingContentKey = "";
        if (st.activeKey === k) {
          if (isTreeMode()) {
            articleTreePicker.syncActive(st.activeKey);
          } else {
            renderListPane();
          }
          renderReaderPane();
        }
      });
  }

  function resolveActiveItem(visible) {
    const list = Array.isArray(visible) ? visible : getVisibleItems();
    if (st.activeKey) {
      const hit = list.find((x) => pickerItemKey(x) === st.activeKey);
      if (hit) return hit;
      if (isTreeMode() && st.activeKey.startsWith("article:")) {
        const treeHit = articleTreePicker.getItemByPath(st.activeKey.slice("article:".length));
        if (treeHit) return treeHit;
      }
      const fromItems = st.items.find((x) => pickerItemKey(x) === st.activeKey);
      if (fromItems) return fromItems;
    }
    return null;
  }

  function setActiveItemByKey(key, { scrollCard = false } = {}) {
    const prevKey = st.activeKey;
    st.activeKey = key || "";
    const visible = getVisibleItems();
    const activeItem = resolveActiveItem(visible);
    if (st.activeKey !== prevKey) {
      syncDraftFromSelection(st.activeKey);
      st.readerTab = defaultReaderTabFor(activeItem);
    }
    if (activeItem) {
      ensureFullContentLoaded(activeItem);
    }
    if (isTreeMode()) {
      if (scrollCard && st.activeKey.startsWith("article:")) {
        articleTreePicker.revealItem(st.activeKey.slice("article:".length));
      } else {
        articleTreePicker.syncActive(st.activeKey);
      }
      renderReaderPane();
      return;
    }
    renderListPane();
    renderReaderPane();
    if (scrollCard && st.activeKey) {
      const cardNodes = listContainerEl.querySelectorAll(".ds-picker-card");
      for (let i = 0; i < cardNodes.length; i++) {
        if (cardNodes[i].dataset?.itemKey === st.activeKey) {
          try {
            cardNodes[i].scrollIntoView({
              block: "nearest",
              behavior: prefersReducedMotion() ? "auto" : "smooth",
            });
          } catch {
            cardNodes[i].scrollIntoView();
          }
          break;
        }
      }
    }
  }

  function findNextUnjudgedKeyAfter(currentKey, visibleBeforeVerdict) {
    const arr = Array.isArray(visibleBeforeVerdict) ? visibleBeforeVerdict : getVisibleItems();
    if (!arr.length) return "";
    const curIdx = arr.findIndex((x) => pickerItemKey(x) === currentKey);
    const start = curIdx >= 0 ? curIdx + 1 : 0;
    for (let offset = 0; offset < arr.length; offset++) {
      const cand = arr[(start + offset) % arr.length];
      const ck = pickerItemKey(cand);
      if (ck === currentKey) continue;
      if (!isItemJudged(cand)) return ck;
    }
    // Fallback to next visible item if all remaining items are already judged
    if (curIdx >= 0 && curIdx + 1 < arr.length) {
      return pickerItemKey(arr[curIdx + 1]);
    }
    return "";
  }

  function applyVerdictAndAutoAdvance(item, verdict /* "pos" | "neg" | "skip" */) {
    if (!item) return;
    const key = pickerItemKey(item);
    const visibleBefore = getVisibleItems();
    const nextKey = findNextUnjudgedKeyAfter(key, visibleBefore);

    if (verdict === "skip") {
      st.staged.delete(key);
      st.skipped.add(key);
    } else {
      const isPositive = verdict === "pos";
      st.skipped.delete(key);
      // Keep only tags valid for the chosen polarity
      const validPool = isPositive ? posTagsPool : negTagsPool;
      const cleanTags = Array.from(st.draftTags).filter((t) => validPool.includes(t));
      const fullTxt = getBestItemText(item);
      if (fullTxt && !item.fullText) item.fullText = fullTxt;
      st.staged.set(key, {
        key,
        item,
        isPositive,
        reasonTags: new Set(cleanTags),
        userNote: st.draftNote.trim(),
      });
    }

    const nextVisible = getVisibleItems();
    let targetKey = nextKey;
    if (targetKey && !nextVisible.some((x) => pickerItemKey(x) === targetKey)) {
      targetKey = nextVisible[0] ? pickerItemKey(nextVisible[0]) : "";
    }
    if (!targetKey && nextVisible.some((x) => pickerItemKey(x) === key)) {
      targetKey = key;
    } else if (!targetKey && nextVisible.length > 0) {
      targetKey = pickerItemKey(nextVisible[0]);
    }

    st.activeKey = targetKey;
    syncDraftFromSelection(st.activeKey);
    const nextItem = nextVisible.find((x) => pickerItemKey(x) === st.activeKey);
    st.readerTab = defaultReaderTabFor(nextItem);
    if (nextItem) ensureFullContentLoaded(nextItem);

    renderToolbar();
    if (isTreeMode()) {
      articleTreePicker.syncBadges();
      if (st.activeKey && st.activeKey.startsWith("article:")) {
        articleTreePicker.revealItem(st.activeKey.slice("article:".length));
      }
    } else {
      renderListPane();
    }
    renderReaderPane();
    renderTray();

    if (!isTreeMode() && st.activeKey) {
      const cardNodes = listContainerEl.querySelectorAll(".ds-picker-card");
      for (let i = 0; i < cardNodes.length; i++) {
        if (cardNodes[i].dataset?.itemKey === st.activeKey) {
          try {
            cardNodes[i].scrollIntoView({
              block: "nearest",
              behavior: prefersReducedMotion() ? "auto" : "smooth",
            });
          } catch {}
          break;
        }
      }
    }
  }

  // Persistent Structural Containers
  const headEl = el("div", { class: "ds-picker-head" });
  const tabsEl = el("div", { class: "ds-picker-tabs", role: "tablist", "aria-label": "样稿来源" });
  const toolbarEl = el("div", { class: "ds-picker-toolbar" });
  const facetsEl = el("div", { class: "ds-picker-facets hidden" });
  const aiBannerHostEl = el("div", null);
  const bodyHostEl = el("div", null);

  let accountSearchComposing = false;
  const accountSearchInputEl = el("input", {
    type: "search",
    class: "input ds-picker-facet-search",
    placeholder: "🔍 搜对标账号…",
    "aria-label": "筛选对标账号",
  });
  accountSearchInputEl.addEventListener("compositionstart", () => { accountSearchComposing = true; });
  accountSearchInputEl.addEventListener("compositionend", () => {
    accountSearchComposing = false;
    st.accountSearch = accountSearchInputEl.value.trim();
    renderFacetsBar();
  });
  accountSearchInputEl.addEventListener("input", (ev) => {
    st.accountSearch = accountSearchInputEl.value.trim();
    if (accountSearchComposing || ev.isComposing) return;
    renderFacetsBar();
  });

  async function switchInlineVaultDir(dir) {
    const clean = String(dir || "").trim();
    if (!clean) return;
    try {
      await api("POST", "/api/article/vault/root", { dir: clean });
      st.fullContentCache.clear();
      st.folder = "all";
      st.activeKey = "";
      st.treeLoaded = false;
      articleTreePicker.setBodyMatchPaths(null);
      inkFeedback("已切换文章库项目目录", { tone: "seal" });
      await loadPool();
    } catch (e) {
      toast(e?.message || "切换文章库目录失败");
    }
  }

  async function pickInlineVaultDir() {
    try {
      const picked = await api("POST", "/api/host/pick-directory", {
        title: "选择文章库项目目录",
        defaultDir: st.activeVaultDir || "",
      });
      if (picked?.cancelled || !picked?.path) return;
      await switchInlineVaultDir(picked.path);
    } catch (e) {
      toast(e?.message || "打开系统目录选择失败");
    }
  }

  const articleTreePicker = createArticleTreePicker({
    showQuickJudge: false,
    compact: true,
    getActiveKey: () => st.activeKey,
    getStaged: (key) => st.staged.get(key) || null,
    getSampledPolarity: (item) => getSampledPolarity(item),
    isSkipped: (key) => st.skipped.has(key),
    getAIRec: (key) => st.aiRecs.get(key) || null,
    getQuery: () => st.query,
    getOnlyUnjudged: () => st.onlyUnjudged,
    getExcludeSampled: () => st.excludeSampled,
    getStagedCounts: () => getStagedCounts(),
    onSelect: (item) => {
      setActiveItemByKey(pickerItemKey(item), { scrollCard: false });
    },
    onPickVaultDir: () => void pickInlineVaultDir(),
    onClearSearch: () => {
      st.query = "";
      searchInputEl.value = "";
      articleTreePicker.setBodyMatchPaths(null);
      articleTreePicker.render();
      renderReaderPane();
    },
  });
  const listColEl = el("div", { class: "ds-picker-list-col" });
  const listMetaEl = el("div", { class: "ds-picker-list-meta" });
  const listContainerEl = el("div", { class: "ds-picker-list" });
  listColEl.appendChild(listMetaEl);
  listColEl.appendChild(listContainerEl);

  const readerColEl = el("div", { class: "ds-picker-reader" });
  const splitEl = el("div", { class: "ds-picker-split" }, listColEl, readerColEl);
  const trayHostEl = el("div", null);

  // Persistent search input so typing & IME composition never lose focus
  const searchInputEl = el("input", {
    type: "search",
    class: "input ds-picker-search",
    placeholder: "🔍 搜标题、正文关键词、作者…",
    "aria-label": "搜索候选样稿",
  });

  function triggerDebouncedPoolFetch(val) {
    st.query = String(val || "");
    // Immediate client-side filter feedback
    if (isTreeMode()) {
      if (!st.query.trim()) articleTreePicker.setBodyMatchPaths(null);
      articleTreePicker.render();
      renderReaderPane();
    } else {
      renderListPane();
      renderReaderPane();
    }
    if (searchTimer && typeof window !== "undefined") window.clearTimeout(searchTimer);
    if (typeof window !== "undefined") {
      searchTimer = window.setTimeout(() => {
        void loadPool();
      }, 210);
    }
  }

  searchInputEl.addEventListener("compositionstart", () => {
    searchComposing = true;
  });
  searchInputEl.addEventListener("compositionend", () => {
    searchComposing = false;
    triggerDebouncedPoolFetch(searchInputEl.value);
  });
  searchInputEl.addEventListener("input", (ev) => {
    if (ev.isComposing || searchComposing) return;
    triggerDebouncedPoolFetch(searchInputEl.value);
  });
  searchInputEl.addEventListener("keydown", (ev) => {
    if (ev.isComposing || ev.keyCode === 229 || searchComposing) return;
    if (ev.key === "Enter") {
      ev.preventDefault();
      if (searchTimer && typeof window !== "undefined") window.clearTimeout(searchTimer);
      st.query = searchInputEl.value;
      void loadPool();
    }
  });

  const searchWrapEl = el("div", { class: "ds-picker-search-wrap" }, searchInputEl);
  const filtersWrapEl = el("div", { class: "ds-picker-filters" });
  toolbarEl.appendChild(searchWrapEl);
  toolbarEl.appendChild(filtersWrapEl);

  const pickerEl = el("div", {
    class: "ds-picker",
    tabindex: "0",
  },
    headEl,
    tabsEl,
    toolbarEl,
    facetsEl,
    aiBannerHostEl,
    bodyHostEl,
    trayHostEl
  );

  // Keyboard Triage Listener on pickerEl (strictly guarded against inputs & IME)
  pickerEl.addEventListener("keydown", (ev) => {
    if (ev.isComposing || ev.keyCode === 229) return;
    if (st.source === "paste" || st.source === "url") return;
    const t = ev.target;
    if (t instanceof HTMLElement) {
      const tag = t.tagName;
      if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT" || t.isContentEditable) {
        return;
      }
      if (ev.key === " " && tag === "BUTTON" && !t.classList.contains("ds-picker-card")) {
        return;
      }
    }
    const visible = getVisibleItems();
    if (!visible.length) return;
    const curIdx = visible.findIndex((x) => pickerItemKey(x) === st.activeKey);
    const activeItem = curIdx >= 0 ? visible[curIdx] : visible[0];

    if (ev.key === "ArrowDown" || ev.key === "j" || ev.key === "J") {
      ev.preventDefault();
      const nextIdx = curIdx < 0 ? 0 : Math.min(visible.length - 1, curIdx + 1);
      setActiveItemByKey(pickerItemKey(visible[nextIdx]), { scrollCard: true });
    } else if (ev.key === "ArrowUp" || ev.key === "k" || ev.key === "K") {
      ev.preventDefault();
      const prevIdx = curIdx <= 0 ? 0 : curIdx - 1;
      setActiveItemByKey(pickerItemKey(visible[prevIdx]), { scrollCard: true });
    } else if (ev.key === "1") {
      ev.preventDefault();
      applyVerdictAndAutoAdvance(activeItem, "pos");
    } else if (ev.key === "2") {
      ev.preventDefault();
      applyVerdictAndAutoAdvance(activeItem, "neg");
    } else if (ev.key === " " || ev.key === "ArrowRight") {
      ev.preventDefault();
      applyVerdictAndAutoAdvance(activeItem, "skip");
    }
  });

  function renderHeader() {
    clear(headEl);
    const posFed = (Array.isArray(opts.existingSamples) ? opts.existingSamples : []).filter((s) => s && s.isPositive !== false).length;
    const negFed = (Array.isArray(opts.existingSamples) ? opts.existingSamples : []).filter((s) => s && s.isPositive === false).length;

    const expandBtn = typeof opts.onOpenFullscreen === "function"
      ? el("button", {
          type: "button",
          class: "btn btn-sm ds-picker-expand-btn",
          onClick: () => opts.onOpenFullscreen({
            stagedEntries: pickerEl.getStagedEntries(),
            currentSource: st.source,
          }),
        }, "⤢ 全屏样稿挑拣台")
      : null;

    headEl.appendChild(el("div", { class: "ds-picker-head-copy" },
      el("strong", null, "📖 展卷挑拣参考样稿（先看原文，再定喜欢或避雷）"),
      el("span", { class: "muted" },
        `已喂入 👍 ${posFed} 篇喜欢 · 🚫 ${negFed} 篇避雷 —— 点左侧卡片即可展卷细读，按 1 喜欢 / 2 避雷自动翻下一篇`
      )
    ));
    if (expandBtn) {
      headEl.appendChild(el("div", { class: "ds-picker-head-actions" }, expandBtn));
    }
  }

  function renderTabs() {
    clear(tabsEl);
    const c = st.counts || {};
    const totalAll =
      Number(c.articles || 0) +
      Number(c.vault || 0) +
      Number(c.windvane || 0) +
      Number(c.radar || 0) +
      Number(c.archive || 0) +
      Number(c.works || 0);
    const tabDefs = [
      { id: "all", label: "🗂 全部本地库", count: totalAll },
      { id: "article", label: "📰 文章库", count: Number(c.articles || 0) },
      { id: "vault", label: "🔥 爆款库", count: Number(c.vault || 0) },
      { id: "windvane", label: "🧭 每日风向标", count: Number(c.windvane || 0) },
      { id: "radar", label: "📡 对标雷达", count: Number(c.radar || 0) },
      { id: "archive", label: "🗂 已购档案", count: Number(c.archive || 0) },
      { id: "paste", label: "✍️ 粘贴 / 拖入文稿", count: null },
      { id: "url", label: "🔗 抓文章链接", count: null },
    ];

    tabDefs.forEach((tb) => {
      const isAct = st.source === tb.id;
      const btn = el("button", {
        type: "button",
        role: "tab",
        "aria-selected": String(isAct),
        class: "ds-picker-tab" + (isAct ? " is-active" : ""),
        onClick: () => {
          if (st.source === tb.id) return;
          st.source = tb.id;
          // Reset cross-source filters on tab switch (#903)
          st.platform = "all";
          st.folder = "all";
          st.accountId = "all";
          st.accountSearch = "";
          accountSearchInputEl.value = "";
          articleTreePicker.setBodyMatchPaths(null);
          renderTabs();
          renderToolbar();
          renderFacetsBar();
          renderMainBody();
          if (tb.id !== "paste" && tb.id !== "url") {
            void loadPool();
          }
        },
      },
        el("span", null, tb.label),
        tb.count !== null && tb.count > 0
          ? el("span", { class: "ds-picker-tab-cnt" }, String(tb.count))
          : null
      );
      tabsEl.appendChild(btn);
    });
  }

  async function runAIScreen() {
    if (st.aiScreening || typeof opts.onAIScreen !== "function") return;
    let pool = [];
    if (isTreeMode()) {
      const visTree = articleTreePicker.getVisibleItems().filter((it) => !getSampledPolarity(it));
      const baseList = visTree.length ? visTree : articleTreePicker.getAllMatchingItems(30).filter((it) => !getSampledPolarity(it));
      const poolById = new Map((st.items || []).map((x) => [x.id, x]));
      pool = baseList.slice(0, 30).map((it) => {
        const k = pickerItemKey(it);
        const cached = st.fullContentCache.get(k);
        if (cached) return { ...it, fullText: cached };
        const poolHit = poolById.get(it.id);
        if (poolHit && (poolHit.fullText || poolHit.summary)) return poolHit;
        return it;
      });
      if ((!pool.length || pool.every((x) => !x.fullText && !x.summary)) && typeof opts.onFetchPool === "function") {
        try {
          const fresh = await opts.onFetchPool({
            source: "article",
            query: st.query.trim(),
            excludeSampled: true,
          });
          if (Array.isArray(fresh?.items) && fresh.items.length) {
            pool = fresh.items.filter((it) => !getSampledPolarity(it)).slice(0, 30);
          }
        } catch {}
      }
    } else {
      pool = getVisibleItems().filter((it) => !getSampledPolarity(it));
    }
    if (!pool.length) {
      toast("当前列表没有待初筛的候选样稿");
      return;
    }
    st.aiScreening = true;
    renderToolbar();
    try {
      const subset = pool.slice(0, 30);
      const res = await opts.onAIScreen(subset);
      if (disposed) return;
      const recs = Array.isArray(res?.recommendations) ? res.recommendations : [];
      const hasZeroIdx = recs.some((r) => Number(r?.idx) === 0);
      st.aiRecs.clear();
      const matchedPaths = [];
      recs.forEach((rec) => {
        if (!rec) return;
        let hit = null;
        if (rec.id) {
          hit = subset.find((it) => String(it.id) === String(rec.id)) || null;
        }
        if (!hit && Number.isInteger(rec.idx)) {
          const i = hasZeroIdx ? rec.idx : rec.idx - 1;
          if (i >= 0 && i < subset.length) hit = subset[i];
        }
        if (!hit) return;
        const k = pickerItemKey(hit);
        st.aiRecs.set(k, {
          polarity: rec.polarity === "negative" ? "negative" : "positive",
          reason: String(rec.reason || ""),
          reasonTags: Array.isArray(rec.reasonTags) ? rec.reasonTags : [],
          highlightMetric: String(rec.highlightMetric || ""),
        });
        if (hit.sourceType === "article" && hit.id) {
          matchedPaths.push(hit.id);
        }
      });
      st.aiSummary = String(res?.summary || `AI 已帮你初筛出 ${st.aiRecs.size} 篇高价值参考样稿`);
      st.aiBannerDismissed = false;
      if (st.activeKey) syncDraftFromSelection(st.activeKey);
      renderAIBanner();
      if (isTreeMode()) {
        if (matchedPaths.length) {
          articleTreePicker.revealPaths(matchedPaths, { scrollFirst: true });
        }
        articleTreePicker.syncBadges();
      } else {
        renderListPane();
      }
      renderReaderPane();
      inkFeedback(`✨ AI 已标出 ${st.aiRecs.size} 篇推荐样稿`, { tone: "seal" });
    } catch (e) {
      toast(e?.message || "AI 初筛失败");
    } finally {
      if (!disposed) {
        st.aiScreening = false;
        renderToolbar();
      }
    }
  }

  function renderToolbar() {
    const isManual = st.source === "paste" || st.source === "url";
    toolbarEl.classList.toggle("hidden", isManual);
    if (isManual) return;

    clear(filtersWrapEl);

    const makeFilterChip = (label, active, onToggle) => el("button", {
      type: "button",
      class: "ds-picker-filter-chip" + (active ? " is-on" : ""),
      "aria-pressed": String(Boolean(active)),
      onClick: onToggle,
    }, label);

    filtersWrapEl.appendChild(makeFilterChip("🎯 只看未挑", st.onlyUnjudged, () => {
      st.onlyUnjudged = !st.onlyUnjudged;
      renderToolbar();
      if (isTreeMode()) {
        articleTreePicker.render();
      }
      const vis = getVisibleItems();
      if (!vis.some((x) => pickerItemKey(x) === st.activeKey)) {
        st.activeKey = vis[0] ? pickerItemKey(vis[0]) : "";
        syncDraftFromSelection(st.activeKey);
      }
      if (!isTreeMode()) renderListPane();
      renderReaderPane();
    }));

    filtersWrapEl.appendChild(makeFilterChip("👀 隐藏已喂", st.excludeSampled, () => {
      st.excludeSampled = !st.excludeSampled;
      renderToolbar();
      if (isTreeMode()) {
        articleTreePicker.render();
        renderReaderPane();
      } else {
        void loadPool();
      }
    }));

    if (st.source !== "article") {
      filtersWrapEl.appendChild(makeFilterChip("🔥 高赞爆款", st.onlyHot, () => {
        st.onlyHot = !st.onlyHot;
        renderToolbar();
        void loadPool();
      }));
    }

    if (typeof opts.onAIScreen === "function") {
      filtersWrapEl.appendChild(el("button", {
        type: "button",
        class: "btn btn-sm btn-accent-soft ds-picker-ai-btn",
        disabled: st.aiScreening || st.loading || st.treeLoading,
        onClick: () => void runAIScreen(),
      }, st.aiScreening ? "⏳ AI 初筛中…" : "✨ AI 帮我先初筛"));
    }
  }

  function renderFacetsBar() {
    const wasAccFocused = document.activeElement === accountSearchInputEl;
    const selStart = wasAccFocused ? accountSearchInputEl.selectionStart : null;
    const selEnd = wasAccFocused ? accountSearchInputEl.selectionEnd : null;

    clear(facetsEl);
    if (st.source === "paste" || st.source === "url") {
      facetsEl.classList.add("hidden");
      return;
    }

    const rows = [];
    const mkChip = (label, active, onClick, title = "") => el("button", {
      type: "button",
      class: "ds-picker-filter-chip" + (active ? " is-on" : ""),
      title: title || undefined,
      onClick,
    }, label);

    if (st.source === "article") {
      rows.push(el("div", { class: "ds-picker-facet-row" },
        el("span", { class: "ds-picker-facet-label" }, "📚 文章库："),
        ...(st.articleVaults || []).map((v) =>
          mkChip(v.name || v.dir, Boolean(v.active), () => {
            if (!v.active) void switchInlineVaultDir(v.dir);
          }, v.dir || "")
        ),
        mkChip("📂 选择项目目录…", false, () => void pickInlineVaultDir(), "切换其他本地文章库文件夹")
      ));
    }

    if (st.source === "radar" && ((st.radarAccounts || []).length > 0 || st.accountId !== "all")) {
      const kw = st.accountSearch.toLowerCase();
      const filteredAccs = kw
        ? (st.radarAccounts || []).filter((a) => `${a.name} ${platformLabel(a.platform)}`.toLowerCase().includes(kw))
        : (st.radarAccounts || []);
      rows.push(el("div", { class: "ds-picker-facet-row" },
        el("span", { class: "ds-picker-facet-label" }, "👥 对标账号："),
        (st.radarAccounts || []).length > 8 ? accountSearchInputEl : null,
        mkChip(`全部账号 (${st.radarAccounts.length})`, st.accountId === "all", () => {
          st.accountId = "all";
          renderFacetsBar();
          void loadPool();
        }),
        ...filteredAccs.slice(0, 18).map((acc) =>
          mkChip(`@${acc.name} (${acc.count})`, st.accountId === acc.id, () => {
            st.accountId = acc.id;
            renderFacetsBar();
            void loadPool();
          }, `${acc.name}${acc.platform ? " · " + platformLabel(acc.platform) : ""}`)
        )
      ));
    }

    const platKeys = Object.keys(st.platforms || {}).sort((a, b) => (st.platforms[b] || 0) - (st.platforms[a] || 0));
    if (st.source !== "article" && st.source !== "works" && st.source !== "windvane" && (platKeys.length >= 1 || st.platform !== "all")) {
      rows.push(el("div", { class: "ds-picker-facet-row" },
        el("span", { class: "ds-picker-facet-label" }, "🌐 平台："),
        mkChip("全平台", st.platform === "all", () => {
          st.platform = "all";
          renderFacetsBar();
          void loadPool();
        }),
        ...platKeys.slice(0, 10).map((pk) =>
          mkChip(`${platformLabel(pk)} (${st.platforms[pk]})`, st.platform === pk, () => {
            st.platform = pk;
            renderFacetsBar();
            void loadPool();
          })
        ),
        st.platform !== "all" && !platKeys.includes(st.platform)
          ? mkChip(`${platformLabel(st.platform)} ×`, true, () => {
              st.platform = "all";
              renderFacetsBar();
              void loadPool();
            })
          : null
      ));
    }

    facetsEl.classList.toggle("hidden", rows.length === 0);
    rows.forEach((r) => facetsEl.appendChild(r));

    if (wasAccFocused && accountSearchInputEl.isConnected) {
      accountSearchInputEl.focus({ preventScroll: true });
      if (selStart !== null && selEnd !== null) {
        try { accountSearchInputEl.setSelectionRange(selStart, selEnd); } catch {}
      }
    }
  }

  function renderAIBanner() {
    clear(aiBannerHostEl);
    if (st.source === "paste" || st.source === "url") return;
    if (!st.aiSummary || st.aiBannerDismissed || st.aiRecs.size === 0) return;

    const adoptAllBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary",
      onClick: () => {
        let added = 0;
        const pool = isTreeMode()
          ? Array.from(st.aiRecs.keys()).map((k) => {
              const rel = k.startsWith("article:") ? k.slice("article:".length) : "";
              return (rel && articleTreePicker.getItemByPath(rel)) || st.items.find((x) => pickerItemKey(x) === k) || null;
            }).filter(Boolean)
          : st.items;
        pool.forEach((it) => {
          const k = pickerItemKey(it);
          const rec = st.aiRecs.get(k);
          if (!rec || getSampledPolarity(it)) return;
          st.skipped.delete(k);
          st.staged.set(k, {
            key: k,
            item: it,
            isPositive: rec.polarity !== "negative",
            reasonTags: new Set(Array.isArray(rec.reasonTags) ? rec.reasonTags : []),
            userNote: "",
          });
          added++;
        });
        if (isTreeMode()) articleTreePicker.syncBadges();
        else renderListPane();
        renderReaderPane();
        renderTray();
        if (added > 0) {
          inkFeedback(`⚡ 已将 ${added} 篇推荐样稿加入底部待投栏`, { tone: "seal" });
        } else {
          toast("推荐项均已在样稿库中");
        }
      },
    }, `⚡ 一键采纳推荐（${st.aiRecs.size} 篇）`);

    aiBannerHostEl.appendChild(el("div", { class: "ds-picker-ai-banner" },
      el("span", { class: "ds-picker-ai-badge" }, "✨ AI 初筛结论"),
      el("span", { class: "ds-picker-ai-copy" }, st.aiSummary),
      el("div", { class: "ds-picker-ai-actions" },
        adoptAllBtn,
        el("button", {
          type: "button",
          class: "btn btn-sm btn-ghost",
          "aria-label": "收起初筛横幅",
          onClick: () => {
            st.aiBannerDismissed = true;
            renderAIBanner();
          },
        }, "✕")
      )
    ));
  }

  function renderVitalsBar(vitals, item = null) {
    const pills = [];
    if (normRole === "writer" && vitals.charCount > 0 && vitals.charCount < 40) {
      pills.push(el("span", { class: "ds-picker-vital-pill is-warn" }, `⚠️ 仅 ${vitals.charCount} 字（不足 40 字，建议换长文喂写手）`));
    } else {
      pills.push(el("span", { class: "ds-picker-vital-pill" }, `📄 约 ${vitals.charCount} 字`));
    }

    if (vitals.avgSentenceLen > 0) {
      const goodRhythm = vitals.avgSentenceLen >= 9 && vitals.avgSentenceLen <= 25;
      pills.push(el("span", {
        class: "ds-picker-vital-pill" + (goodRhythm ? " is-good" : ""),
      }, `🎵 均句 ${vitals.avgSentenceLen} 字 · 短句 ${vitals.shortPct}%`));
    }

    if (vitals.charCount >= 16) {
      if (vitals.slopHits.length === 0) {
        pills.push(el("span", { class: "ds-picker-vital-pill is-good" }, "🟢 零常见 AI 套话"));
      } else {
        const hitStr = vitals.slopHits.slice(0, 2).join("、") + (vitals.slopHits.length > 2 ? ` 等${vitals.slopHits.length}处` : "");
        pills.push(el("span", { class: "ds-picker-vital-pill is-warn" }, `🟡 含套话：${hitStr}`));
      }
    }

    if (item) {
      if (Number(item.outlier || 0) >= 1.8) {
        pills.push(el("span", { class: "ds-picker-vital-pill is-hot" }, `🔥 ${Number(item.outlier).toFixed(1)}× 爆款倍率`));
      }
      if (Number(item.likes || 0) > 0 || Number(item.collects || 0) > 0) {
        pills.push(el("span", { class: "ds-picker-vital-pill" },
          `👍 ${fmtCompactNum(item.likes)} · ⭐ ${fmtCompactNum(item.collects)}`
        ));
      }
    }

    return el("div", { class: "ds-picker-vitals" }, ...pills);
  }

  function renderListPane() {
    if (isTreeMode()) {
      listMetaEl.classList.add("hidden");
      listContainerEl.classList.add("is-tree-mode");
      if (articleTreePicker.el.parentNode !== listContainerEl) {
        clear(listContainerEl);
        listContainerEl.appendChild(articleTreePicker.el);
      }
      articleTreePicker.render();
      return;
    }

    listMetaEl.classList.remove("hidden");
    listContainerEl.classList.remove("is-tree-mode");
    const savedScrollTop = listContainerEl.scrollTop;
    clear(listMetaEl);
    clear(listContainerEl);

    const visible = getVisibleItems();
    let posStaged = 0;
    let negStaged = 0;
    st.staged.forEach((ent) => {
      if (ent.isPositive) posStaged++;
      else negStaged++;
    });

    listMetaEl.appendChild(el("span", null, `已挑 👍 ${posStaged} · 🚫 ${negStaged} / 候选 ${visible.length} 篇`));
    listMetaEl.appendChild(el("span", { class: "ds-picker-kbd-hint" }, "↑↓ 翻篇 · 1 喜欢 · 2 避雷 · Space 跳过"));

    if (st.loading && !st.items.length) {
      listContainerEl.appendChild(el("div", { class: "ds-picker-empty muted" }, "⏳ 正在翻阅本地素材库…"));
      return;
    }

    if (!visible.length) {
      const emptyMsg = st.onlyUnjudged && st.items.length > 0
        ? "🎉 当前列表全部挑完啦！可点底部「一键投喂所选样稿」或切换其他来源。"
        : "当前筛选条件下暂无候选样稿，可切换上方标签或直接去「✍️ 粘贴 / 拖入文稿」。";
      listContainerEl.appendChild(el("div", { class: "ds-picker-empty muted" }, emptyMsg));
      return;
    }

    // Ensure activeKey points to a valid item
    if (!st.activeKey || !visible.some((x) => pickerItemKey(x) === st.activeKey)) {
      st.activeKey = pickerItemKey(visible[0]);
      syncDraftFromSelection(st.activeKey);
      ensureFullContentLoaded(visible[0]);
    }

    visible.forEach((it) => {
      const k = pickerItemKey(it);
      const isAct = k === st.activeKey;
      const stagedHit = st.staged.get(k);
      const isSkipped = st.skipped.has(k);
      const sampledPol = getSampledPolarity(it);
      const aiHit = st.aiRecs.get(k);

      const cardClasses = [
        "ds-picker-card",
        isAct ? "is-active" : "",
        stagedHit ? (stagedHit.isPositive ? "is-staged-pos" : "is-staged-neg") : "",
        !stagedHit && isSkipped ? "is-skipped" : "",
        sampledPol ? "is-sampled" : "",
        !stagedHit && !sampledPol && aiHit ? (aiHit.polarity === "negative" ? "has-ai-neg" : "has-ai-pos") : "",
      ].filter(Boolean).join(" ");

      let stampEl = null;
      if (stagedHit) {
        stampEl = el("span", {
          class: "ds-picker-stamp " + (stagedHit.isPositive ? "is-pos" : "is-neg"),
        }, stagedHit.isPositive ? "👍 待投喜欢" : "🚫 待投避雷");
      } else if (sampledPol) {
        stampEl = el("span", { class: "ds-picker-stamp is-sampled" },
          sampledPol === "negative" ? "✓ 已喂避雷" : "✓ 已喂喜欢"
        );
      } else if (aiHit) {
        stampEl = el("span", {
          class: "ds-picker-stamp " + (aiHit.polarity === "negative" ? "is-ai-neg" : "is-ai-pos"),
        }, aiHit.polarity === "negative" ? "⚠️ AI 避雷" : "✨ AI 荐学");
      }

      const thumbUrl = resolveCoverThumbUrl(it);
      let thumbEl = null;
      if (thumbUrl) {
        const img = el("img", {
          class: "ds-picker-thumb",
          src: thumbUrl,
          alt: "",
          loading: "lazy",
          "data-local-fallback": "1",
        });
        img.addEventListener("error", () => img.remove());
        thumbEl = img;
      }

      const rawBody = getBestItemText(it);
      const vitals = computeSampleQuickVitals(rawBody, opts.persona);
      const excerpt = clampText(vitals.clean || it.summary || "", 86);

      const metaNodes = [];
      if (it.platform) {
        metaNodes.push(el("span", null, platformLabel(it.platform)));
      }
      if (isVideoSampleCandidate(it) || String(it.transcript || "").trim()) {
        const hasTr = Boolean(String(it.transcript || "").trim());
        metaNodes.push(el("span", {
          class: "ds-picker-video-pill" + (hasTr ? " is-ready" : ""),
        }, hasTr ? "🎙 已提字幕" : "🎬 视频"));
      }
      if (Number(it.outlier || 0) >= 2.0) {
        metaNodes.push(el("span", { class: "ds-picker-metric is-hot" }, `🔥 ${Number(it.outlier).toFixed(1)}×`));
      }
      if (Number(it.likes || 0) > 0 || Number(it.collects || 0) > 0) {
        metaNodes.push(el("span", { class: "ds-picker-metric" }, `👍 ${fmtCompactNum(it.likes)} · ⭐ ${fmtCompactNum(it.collects)}`));
      } else if (vitals.charCount > 0) {
        metaNodes.push(el("span", { class: "ds-picker-metric" },
          vitals.avgSentenceLen > 0 ? `${vitals.charCount} 字 · 均句 ${vitals.avgSentenceLen} 字` : `${vitals.charCount} 字`
        ));
      }

      const srcLabel = PICKER_SOURCE_LABELS[it.sourceType] || "📄 本地";

      const card = el("div", {
        class: cardClasses,
        role: "button",
        tabindex: "-1",
        dataset: { itemKey: k },
        onClick: () => setActiveItemByKey(k, { scrollCard: false }),
      },
        el("div", { class: "ds-picker-card-top" },
          thumbEl,
          el("div", { class: "col", style: { gap: "4px", minWidth: "0", flex: "1" } },
            el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
              el("span", { class: "ds-picker-src-pill" }, srcLabel),
              stampEl
            ),
            el("div", { class: "ds-picker-card-title" }, it.title || "未命名稿件")
          )
        ),
        excerpt ? el("div", { class: "ds-picker-card-excerpt" }, excerpt) : null,
        metaNodes.length ? el("div", { class: "ds-picker-card-meta" }, ...metaNodes) : null
      );

      listContainerEl.appendChild(card);
    });
    if (savedScrollTop > 0) {
      listContainerEl.scrollTop = savedScrollTop;
    }
  }

  function renderReaderPane() {
    const prevProseEl = readerColEl.querySelector(".ds-picker-prose");
    const prevProseScrollTop = prevProseEl ? prevProseEl.scrollTop : 0;

    clear(readerColEl);
    const visible = getVisibleItems();
    const activeItem = resolveActiveItem(visible);

    if (!activeItem) {
      st.lastRenderedReaderKey = "";
      st.lastRenderedReaderTab = "";
      readerColEl.appendChild(el("div", { class: "ds-picker-reader-empty muted" },
        "👈 在左侧点选任意一篇稿件，这里会铺开完整原文与 3 秒速读指标，方便你从容判断是否对味。"
      ));
      return;
    }

    const k = pickerItemKey(activeItem);
    const stagedHit = st.staged.get(k);
    const sampledPol = getSampledPolarity(activeItem);
    const aiHit = st.aiRecs.get(k);

    const origBody = getOriginalBodyText(activeItem);
    const transcriptText = String(activeItem.transcript || "").trim();
    const isVideo = isVideoSampleCandidate(activeItem) || Boolean(transcriptText);
    const isExtracting = st.extractingKeys.has(k);
    const asrStatus = st.asrStatusByKey.get(k) || null;
    const hasBothTabs = Boolean(origBody && transcriptText && origBody !== transcriptText);

    const effectiveTab = transcriptText && (st.readerTab === "transcript" || !origBody)
      ? "transcript"
      : "body";
    const shownText = effectiveTab === "transcript" ? transcriptText : (origBody || transcriptText);
    const vitals = computeSampleQuickVitals(shownText, opts.persona);
    const paragraphs = splitReadableParagraphs(vitals.clean);
    const trChars = transcriptText ? transcriptText.replace(/\s+/g, "").length : 0;

    // Header
    const headMeta = [
      PICKER_SOURCE_LABELS[activeItem.sourceType] || "📄 本地素材",
      activeItem.platform && !(activeItem.sourceType === "windvane" && activeItem.platform === "windvane") ? platformLabel(activeItem.platform) : "",
      isVideo ? "🎬 视频素材" : "",
      activeItem.authorName ? `作者：${activeItem.authorName}` : "",
      activeItem.group ? `分组：${activeItem.group}` : "",
    ].filter(Boolean).join(" · ");

    const asrActionBtn = isVideo
      ? el("button", {
          type: "button",
          class: "btn btn-sm ds-picker-asr-btn " + (transcriptText ? "is-reextract" : "is-primary"),
          disabled: isExtracting,
          title: transcriptText ? "重新提取并覆盖当前视频口播字幕" : "提取视频口播台词转成文字样稿",
          onClick: () => void runExtractTranscript(activeItem, { force: Boolean(transcriptText) }),
        },
          isExtracting ? el("span", { class: "ds-picker-asr-spin", "aria-hidden": "true" }) : null,
          el("span", null, isExtracting ? "正在提取字幕…" : (transcriptText ? "🔄 重提字幕" : "🎙 提取字幕"))
        )
      : null;

    const vitalsBarEl = renderVitalsBar(vitals, activeItem);
    if (transcriptText) {
      vitalsBarEl.insertBefore(
        el("span", { class: "ds-picker-vital-pill is-good" }, `🎙 口播稿 ${trChars} 字`),
        vitalsBarEl.firstChild
      );
    }

    const subtabsEl = hasBothTabs
      ? el("div", { class: "ds-picker-subtabs", role: "tablist", "aria-label": "原文与口播字幕切换" },
          el("button", {
            type: "button",
            role: "tab",
            "aria-selected": String(effectiveTab === "transcript"),
            class: "ds-picker-subtab" + (effectiveTab === "transcript" ? " is-active" : ""),
            onClick: () => {
              st.readerTab = "transcript";
              renderReaderPane();
            },
          }, `🎙 视频口播稿（${trChars} 字）`),
          el("button", {
            type: "button",
            role: "tab",
            "aria-selected": String(effectiveTab === "body"),
            class: "ds-picker-subtab" + (effectiveTab === "body" ? " is-active" : ""),
            onClick: () => {
              st.readerTab = "body";
              renderReaderPane();
            },
          }, "📄 原帖文案")
        )
      : null;

    const readerHead = el("div", { class: "ds-picker-reader-head" },
      el("div", { class: "ds-picker-reader-top" },
        el("div", { class: "muted", style: { fontSize: "11.5px" } }, headMeta),
        asrActionBtn
      ),
      el("h4", { class: "ds-picker-reader-title" }, activeItem.title || "未命名样稿"),
      vitalsBarEl,
      subtabsEl
    );
    readerColEl.appendChild(readerHead);

    // Inline ASR extraction loading / result / error status banner
    if (isExtracting) {
      readerColEl.appendChild(el("div", {
        class: "ds-picker-asr-banner is-loading",
        role: "status",
        "aria-live": "polite",
      },
        el("span", { class: "ds-picker-asr-spin", "aria-hidden": "true" }),
        el("span", null, "🎙 正在提取视频口播台词（优先读取原生字幕，无字幕时自动语音识别），请稍候…")
      ));
    } else if (asrStatus) {
      readerColEl.appendChild(el("div", {
        class: `ds-picker-asr-banner is-${asrStatus.kind}`,
      },
        el("span", null,
          asrStatus.kind === "ok"
            ? `✓ ${asrStatus.text}`
            : (asrStatus.kind === "warn" ? `⚠️ ${asrStatus.text}` : `⚠️ 提取失败：${asrStatus.text}`)
        ),
        asrStatus.hook
          ? el("span", { class: "muted" }, `｜开场钩子：「${clampText(asrStatus.hook, 38)}」`)
          : null
      ));
    }

    // AI recommendation 1-line note if present
    if (aiHit && aiHit.reason) {
      readerColEl.appendChild(el("div", {
        class: "ds-picker-ai-note " + (aiHit.polarity === "negative" ? "is-neg" : "is-pos"),
      },
        el("strong", null, aiHit.polarity === "negative" ? "⚠️ AI 建议标为避雷：" : "✨ AI 推荐作为代表作学习："),
        el("span", null, aiHit.reason)
      ));
    }

    // Readable Editorial Prose Body
    const proseBox = el("div", { class: "ds-picker-prose" });
    if (isVideo && !transcriptText && !isExtracting) {
      proseBox.appendChild(el("div", { class: "ds-picker-asr-callout" },
        el("span", null, "🎬 这是视频内容，提取口播字幕后可按完整台词测算句长节奏，并把真实口播语感投喂给分身。"),
        el("button", {
          type: "button",
          class: "btn btn-sm btn-accent-soft ds-picker-asr-btn",
          onClick: () => void runExtractTranscript(activeItem, { force: false }),
        }, "🎙 立即提取字幕")
      ));
    }

    if (st.loadingContentKey === k && !paragraphs.length) {
      proseBox.appendChild(el("p", { class: "muted" }, "⏳ 正在展开完整原稿…"));
    } else if (paragraphs.length > 0) {
      paragraphs.forEach((para) => {
        proseBox.appendChild(el("p", null, para));
      });
      if (st.loadingContentKey === k) {
        proseBox.appendChild(el("p", { class: "muted", style: { fontSize: "12px" } }, "⏳ 正在加载全文剩余段落…"));
      }
    } else if (!isVideo || transcriptText) {
      proseBox.appendChild(el("p", { class: "muted" }, "（该条目仅有标题，暂无正文摘要）"));
    }

    // Optional top audience comments (valuable for Topic Editor taste!)
    if (Array.isArray(activeItem.topComments) && activeItem.topComments.length > 0) {
      proseBox.appendChild(el("div", { class: "ds-picker-comments" },
        el("strong", { style: { fontSize: "12px" } }, "💬 读者高赞评论摘录"),
        ...activeItem.topComments.slice(0, 4).map((cm) =>
          el("div", { class: "ds-picker-comment-item" }, `“${cm}”`)
        )
      ));
    }
    readerColEl.appendChild(proseBox);

    if (st.lastRenderedReaderKey === k && st.lastRenderedReaderTab === effectiveTab && prevProseScrollTop > 0) {
      proseBox.scrollTop = prevProseScrollTop;
    }
    st.lastRenderedReaderKey = k;
    st.lastRenderedReaderTab = effectiveTab;

    // Sticky Effortless Verdict Bar at bottom of Reader
    const activePol = stagedHit ? (stagedHit.isPositive ? "pos" : "neg") : "pos";
    const tagPool = activePol === "neg" ? negTagsPool : posTagsPool;

    const tagsRow = el("div", { class: "ds-picker-tags-row" },
      el("span", { class: "muted", style: { fontSize: "11.5px" } }, "直觉标签（可选）："),
      ...tagPool.map((tag) => {
        const on = st.draftTags.has(tag);
        return el("button", {
          type: "button",
          class: "ds-chip" + (on ? " is-active" : ""),
          onClick: () => {
            if (on) st.draftTags.delete(tag);
            else st.draftTags.add(tag);
            if (stagedHit) {
              stagedHit.reasonTags = new Set(st.draftTags);
            }
            renderReaderPane();
          },
        }, tag);
      })
    );

    const noteIn = el("input", {
      type: "text",
      class: "input ds-picker-note-input",
      placeholder: "可选：补一句为什么喜欢或讨厌这篇（如：喜欢它前三句直接亮观点的节奏）…",
      value: st.draftNote,
      onInput: (ev) => {
        st.draftNote = ev.target.value;
        if (stagedHit) stagedHit.userNote = st.draftNote.trim();
      },
    });

    const verdictBar = el("div", { class: "ds-picker-verdict-bar" },
      sampledPol
        ? el("div", { class: "muted", style: { fontSize: "12px" } },
            sampledPol === "negative"
              ? "✓ 这篇已在当前分身的避雷样稿中（仍可重新点选覆盖）"
              : "✓ 这篇已在当前分身的喜欢样稿中（仍可重新点选覆盖）"
          )
        : null,
      el("div", { class: "ds-picker-verdict-btns" },
        el("button", {
          type: "button",
          class: "ds-picker-verdict-btn is-pos" + (stagedHit?.isPositive === true ? " is-active" : ""),
          onClick: () => applyVerdictAndAutoAdvance(activeItem, "pos"),
        },
          el("span", null, "👍 喜欢这篇（让 AI 学）"),
          el("kbd", { class: "ds-picker-kbd" }, "1")
        ),
        el("button", {
          type: "button",
          class: "ds-picker-verdict-btn is-neg" + (stagedHit?.isPositive === false ? " is-active" : ""),
          onClick: () => applyVerdictAndAutoAdvance(activeItem, "neg"),
        },
          el("span", null, "🚫 避雷这篇（绝不这么写）"),
          el("kbd", { class: "ds-picker-kbd" }, "2")
        ),
        el("button", {
          type: "button",
          class: "ds-picker-verdict-btn is-skip",
          onClick: () => applyVerdictAndAutoAdvance(activeItem, "skip"),
        },
          el("span", null, "⏭ 跳过看下一篇"),
          el("kbd", { class: "ds-picker-kbd" }, "Space")
        )
      ),
      tagsRow,
      noteIn
    );

    readerColEl.appendChild(verdictBar);
  }

  function renderPasteBody() {
    const wrap = el("div", { class: "ds-picker-paste" });

    const fileInput = el("input", {
      type: "file",
      accept: ".md,.markdown,.txt,text/plain,text/markdown",
      class: "hidden",
    });

    const titleIn = el("input", {
      type: "text",
      class: "input",
      placeholder: "可选：样稿标题（留空则自动取首句）",
      value: st.pasteTitle,
      onInput: (ev) => { st.pasteTitle = ev.target.value; },
    });

    const vitalsHost = el("div", null);
    const updatePasteVitals = () => {
      clear(vitalsHost);
      if (st.pasteContent.trim()) {
        vitalsHost.appendChild(renderVitalsBar(computeSampleQuickVitals(st.pasteContent, opts.persona)));
      }
    };

    const contentTa = el("textarea", {
      class: "textarea ds-picker-textarea",
      rows: "8",
      placeholder: "直接粘贴你喜欢的代表作段落（或讨厌的反面教材），也可以把本地 .md / .txt 文稿直接拖进虚线框…",
      onInput: (ev) => {
        st.pasteContent = ev.target.value;
        updatePasteVitals();
      },
    });
    contentTa.value = st.pasteContent;
    updatePasteVitals();

    const readDroppedFile = (file) => {
      if (!file) return;
      const reader = new FileReader();
      reader.onload = () => {
        const txt = String(reader.result || "");
        st.pasteContent = txt;
        contentTa.value = txt;
        if (!st.pasteTitle.trim() && file.name) {
          st.pasteTitle = file.name.replace(/\.[^.]+$/, "");
          titleIn.value = st.pasteTitle;
        }
        updatePasteVitals();
        inkFeedback(`📄 已载入「${file.name}」`, { tone: "ink" });
      };
      reader.readAsText(file, "utf-8");
    };

    fileInput.addEventListener("change", () => {
      const f = fileInput.files && fileInput.files[0];
      if (f) readDroppedFile(f);
      fileInput.value = "";
    });

    const dropzone = el("div", {
      class: "ds-picker-dropzone",
      onDragover: (ev) => {
        ev.preventDefault();
        dropzone.classList.add("is-dragover");
      },
      onDragleave: (ev) => {
        if (!dropzone.contains(ev.relatedTarget)) {
          dropzone.classList.remove("is-dragover");
        }
      },
      onDrop: (ev) => {
        ev.preventDefault();
        dropzone.classList.remove("is-dragover");
        const f = ev.dataTransfer?.files && ev.dataTransfer.files[0];
        if (f) readDroppedFile(f);
      },
    },
      el("div", { class: "ds-picker-drop-hint" },
        el("span", null, "📥 支持直接粘贴原文，或把本地 .md / .txt 稿件拖入此处"),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => fileInput.click(),
        }, "📂 选择本地文稿")
      ),
      fileInput,
      titleIn,
      contentTa,
      vitalsHost
    );

    const noteIn = el("input", {
      type: "text",
      class: "input ds-picker-note-input",
      placeholder: "可选：补一句备注（如：特别喜欢这段的短句收尾）…",
      value: st.pasteNote,
      onInput: (ev) => { st.pasteNote = ev.target.value; },
    });

    const stageManualPaste = (isPositive) => {
      const raw = st.pasteContent.trim();
      if (!raw) {
        toast("请先粘贴或拖入一段样稿正文");
        contentTa.focus();
        return;
      }
      const vitals = computeSampleQuickVitals(raw, opts.persona);
      if (normRole === "writer" && vitals.charCount < 40) {
        toast("专栏写手样稿至少需要 40 个有效汉字，好让 AI 准确捕捉句长与语感");
        contentTa.focus();
        return;
      }
      const firstLine = vitals.clean.split(/\n+/)[0] || raw;
      const autoTitle = st.pasteTitle.trim() || clampText(firstLine, 28) || "粘贴参考样稿";
      const manualItem = {
        id: `manual_${Date.now()}_${Math.random().toString(36).slice(2, 6)}`,
        sourceType: "manual",
        title: autoTitle,
        summary: clampText(vitals.clean, 160),
        fullText: raw,
        content: raw,
      };
      const k = pickerItemKey(manualItem);
      st.staged.set(k, {
        key: k,
        item: manualItem,
        isPositive,
        reasonTags: new Set(st.pasteTags),
        userNote: st.pasteNote.trim(),
      });
      st.pasteTitle = "";
      st.pasteContent = "";
      st.pasteTags.clear();
      st.pasteNote = "";
      renderMainBody();
      renderTray();
      inkFeedback(isPositive ? "👍 已加入底部喜欢待投栏" : "🚫 已加入底部避雷待投栏", { tone: "seal" });
    };

    wrap.appendChild(dropzone);
    wrap.appendChild(noteIn);
    wrap.appendChild(el("div", { class: "ds-picker-verdict-btns" },
      el("button", {
        type: "button",
        class: "ds-picker-verdict-btn is-pos",
        onClick: () => stageManualPaste(true),
      }, "👍 加入喜欢待投（让 AI 学）"),
      el("button", {
        type: "button",
        class: "ds-picker-verdict-btn is-neg",
        onClick: () => stageManualPaste(false),
      }, "🚫 加入避雷待投（让 AI 避开）")
    ));

    return wrap;
  }

  function renderUrlBody() {
    const wrap = el("div", { class: "ds-picker-url" });

    const urlIn = el("input", {
      type: "url",
      class: "input",
      style: { flex: "1", minWidth: "220px" },
      placeholder: "粘贴公众号 / 小红书 / 博客文章链接，先抓出正文过目再决定喜欢或避雷…",
      value: st.urlInput,
      onInput: (ev) => { st.urlInput = ev.target.value; },
    });

    const doFetchPreview = async () => {
      const u = st.urlInput.trim();
      if (!u) {
        toast("请先粘贴文章链接");
        urlIn.focus();
        return;
      }
      if (typeof opts.onFetchUrlPreview !== "function") {
        st.urlError = "当前环境暂不支持预览，可直接加入待投由后台抓取";
        renderMainBody();
        return;
      }
      st.urlFetching = true;
      st.urlError = "";
      renderMainBody();
      try {
        const res = await opts.onFetchUrlPreview(u);
        if (disposed) return;
        const content = String(res?.content || res?.markdown || res?.text || "").trim();
        const title = String(res?.title || "").trim() || clampText(cleanMarkdownToReadableProse(content).split(/\n+/)[0] || u, 36);
        if (!content) {
          st.urlPreview = null;
          st.urlError = "未能从该链接提取到正文（可能受平台防爬限制），建议复制正文去「✍️ 粘贴 / 拖入文稿」投喂。";
        } else {
          st.urlPreview = {
            title,
            content,
            platform: res?.platform || "",
            sourceUrl: u,
          };
        }
      } catch (e) {
        st.urlPreview = null;
        st.urlError = e?.message || "抓取正文失败，建议直接复制原文粘贴投喂";
      } finally {
        if (!disposed) {
          st.urlFetching = false;
          renderMainBody();
        }
      }
    };

    urlIn.addEventListener("keydown", (ev) => {
      if (ev.isComposing || ev.keyCode === 229) return;
      if (ev.key === "Enter") {
        ev.preventDefault();
        void doFetchPreview();
      }
    });

    wrap.appendChild(el("div", { class: "ds-picker-url-bar" },
      urlIn,
      el("button", {
        type: "button",
        class: "btn btn-primary",
        disabled: st.urlFetching,
        onClick: () => void doFetchPreview(),
      }, st.urlFetching ? "⏳ 正在抓取原文…" : "🔍 抓取正文预览")
    ));

    if (st.urlError) {
      const stageRawUrlBtn = normRole === "writer" && st.urlInput.trim()
        ? el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: () => {
              const u = st.urlInput.trim();
              const item = {
                id: `url_${Date.now()}`,
                sourceType: "url",
                sourceUrl: u,
                title: u,
                fullText: "",
              };
              const k = pickerItemKey(item);
              st.staged.set(k, { key: k, item, isPositive: true, reasonTags: new Set(), userNote: "" });
              st.urlInput = "";
              st.urlError = "";
              renderMainBody();
              renderTray();
              inkFeedback("已将链接加入待投栏", { tone: "ink" });
            },
          }, "仍直接按链接加入喜欢待投")
        : null;

      wrap.appendChild(el("div", { class: "ds-drift-warn row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } },
        el("span", null, `⚠️ ${st.urlError}`),
        stageRawUrlBtn
      ));
    }

    if (st.urlPreview) {
      const pv = st.urlPreview;
      const vitals = computeSampleQuickVitals(pv.content, opts.persona);
      const paragraphs = splitReadableParagraphs(vitals.clean);

      const stageFetchedUrl = (isPositive) => {
        const fetchedItem = {
          id: `url_text_${Date.now()}`,
          sourceType: "text",
          sourceUrl: pv.sourceUrl,
          platform: pv.platform || "",
          title: pv.title,
          summary: clampText(vitals.clean, 160),
          fullText: pv.content,
          content: pv.content,
        };
        const k = pickerItemKey(fetchedItem);
        st.staged.set(k, {
          key: k,
          item: fetchedItem,
          isPositive,
          reasonTags: new Set(st.urlTags),
          userNote: st.urlNote.trim(),
        });
        st.urlInput = "";
        st.urlPreview = null;
        st.urlTags.clear();
        st.urlNote = "";
        renderMainBody();
        renderTray();
        inkFeedback(isPositive ? "👍 已加入喜欢待投栏" : "🚫 已加入避雷待投栏", { tone: "seal" });
      };

      wrap.appendChild(el("div", { class: "ds-picker-reader" },
        el("div", { class: "ds-picker-reader-head" },
          el("h4", { class: "ds-picker-reader-title" }, pv.title),
          renderVitalsBar(vitals)
        ),
        el("div", { class: "ds-picker-prose" },
          ...paragraphs.map((p) => el("p", null, p))
        ),
        el("div", { class: "ds-picker-verdict-bar" },
          el("div", { class: "ds-picker-verdict-btns" },
            el("button", {
              type: "button",
              class: "ds-picker-verdict-btn is-pos",
              onClick: () => stageFetchedUrl(true),
            }, "👍 读完了，加入喜欢待投"),
            el("button", {
              type: "button",
              class: "ds-picker-verdict-btn is-neg",
              onClick: () => stageFetchedUrl(false),
            }, "🚫 读完了，加入避雷待投")
          )
        )
      ));
    }

    return wrap;
  }

  function renderMainBody() {
    clear(bodyHostEl);
    renderAIBanner();
    if (st.source === "paste") {
      bodyHostEl.appendChild(renderPasteBody());
    } else if (st.source === "url") {
      bodyHostEl.appendChild(renderUrlBody());
    } else {
      bodyHostEl.appendChild(splitEl);
      renderListPane();
      renderReaderPane();
    }
  }

  function renderTray() {
    clear(trayHostEl);
    if (st.staged.size === 0) return;

    const entries = Array.from(st.staged.values());
    const posCnt = entries.filter((e) => e.isPositive).length;
    const negCnt = entries.length - posCnt;

    const chips = entries.map((ent) => el("div", {
      class: "ds-picker-tray-chip " + (ent.isPositive ? "is-pos" : "is-neg"),
    },
      el("span", {
        style: { cursor: "pointer" },
        title: "点击回到该篇原文",
        onClick: () => {
          if (ent.item?.sourceType === "article" && ent.item.id) {
            if (st.source !== "article") {
              st.source = "article";
              renderTabs();
              renderToolbar();
              renderFacetsBar();
              renderMainBody();
            }
            setActiveItemByKey(ent.key, { scrollCard: true });
            return;
          }
          if (st.source === "paste" || st.source === "url") {
            st.source = "all";
            renderTabs();
            renderToolbar();
            renderMainBody();
          }
          setActiveItemByKey(ent.key, { scrollCard: true });
        },
      }, `${ent.isPositive ? "👍" : "🚫"} ${clampText(ent.item?.title || "未命名样稿", 18)}`),
      el("button", {
        type: "button",
        class: "ds-picker-tray-flip",
        title: "一键切换喜欢 / 避雷",
        "aria-label": "切换喜欢或避雷",
        onClick: () => {
          ent.isPositive = !ent.isPositive;
          if (isTreeMode()) articleTreePicker.syncBadges();
          else renderListPane();
          renderReaderPane();
          renderTray();
        },
      }, "⇄"),
      el("button", {
        type: "button",
        class: "ds-picker-tray-del",
        title: "从待投栏移出",
        "aria-label": "移出待投栏",
        onClick: () => {
          st.staged.delete(ent.key);
          if (isTreeMode()) articleTreePicker.syncBadges();
          else renderListPane();
          renderReaderPane();
          renderTray();
        },
      }, "✕")
    ));

    const autoChk = el("input", {
      type: "checkbox",
      checked: st.autoCompile,
      onChange: (ev) => { st.autoCompile = Boolean(ev.target.checked); },
    });

    const commitBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      disabled: st.committing,
      onClick: async () => {
        if (st.committing || typeof opts.onCommitBatch !== "function") return;
        st.committing = true;
        renderTray();
        try {
          await opts.onCommitBatch(pickerEl.getStagedEntries(), { autoCompile: st.autoCompile });
          if (disposed) return;
          st.staged.clear();
          renderTray();
          await loadPool();
        } catch (e) {
          toast(e?.message || "批量投喂失败");
        } finally {
          if (!disposed) {
            st.committing = false;
            renderTray();
          }
        }
      },
    }, st.committing ? "⏳ 正在投喂并提炼基因…" : `✨ 一键投喂所选样稿（共 ${entries.length} 篇）`);

    trayHostEl.appendChild(el("div", { class: "ds-picker-tray" },
      el("div", { class: "ds-picker-tray-left" },
        el("strong", { class: "ds-picker-tray-counts" }, `已挑好：👍 ${posCnt} 篇喜欢 · 🚫 ${negCnt} 篇避雷`),
        el("div", { class: "ds-picker-tray-chips" }, ...chips)
      ),
      el("div", { class: "ds-picker-tray-right" },
        el("label", { class: "ds-picker-autocompile" },
          autoChk,
          el("span", null, "⚡ 投喂后顺便提炼升级风格基因")
        ),
        commitBtn
      )
    ));
  }

  async function loadPool() {
    if (disposed || typeof opts.onFetchPool !== "function") return;
    if (st.source === "paste" || st.source === "url") return;

    const mySeq = ++fetchSeq;
    const inArticleSource = isTreeMode();
    const trimmedQ = st.query.trim();
    if (inArticleSource) {
      if (!st.treeLoaded) {
        st.treeLoading = true;
        articleTreePicker.setLoading(true);
      }
    } else {
      st.loading = true;
    }
    renderToolbar();
    renderListPane();

    try {
      const poolPromise = opts.onFetchPool({
        source: st.source,
        query: trimmedQ,
        platform: st.platform,
        folder: inArticleSource ? "all" : st.folder,
        accountId: st.accountId,
        onlyHot: inArticleSource ? false : st.onlyHot,
        excludeSampled: st.excludeSampled,
      });
      const treePromise = inArticleSource && !st.treeLoaded
        ? fetchArticleVaultNotesTree().catch(() => null)
        : Promise.resolve(null);

      const [res, treeRes] = await Promise.all([poolPromise, treePromise]);
      if (disposed || mySeq !== fetchSeq) return;

      const items = Array.isArray(res?.items) ? res.items : [];
      if (res?.counts && typeof res.counts === "object") {
        st.counts = { ...st.counts, ...res.counts };
      }
      st.platforms = res?.platforms && typeof res.platforms === "object" ? res.platforms : {};
      st.articleFolders = Array.isArray(res?.articleFolders) ? res.articleFolders : [];
      st.articleVaults = Array.isArray(res?.articleVaults) ? res.articleVaults : [];
      st.activeVaultDir = String(res?.activeVaultDir || "");
      st.radarAccounts = Array.isArray(res?.radarAccounts) ? res.radarAccounts : [];
      if (res?.sampledIds && typeof res.sampledIds === "object") {
        st.sampledIds = { ...st.sampledIds, ...res.sampledIds };
      }

      if (inArticleSource) {
        if (treeRes) {
          articleTreePicker.setData(treeRes);
          st.treeLoaded = true;
          if (treeRes.noteCount > 0) {
            st.counts = { ...st.counts, articles: treeRes.noteCount };
          }
          if (Array.isArray(treeRes.vaults) && treeRes.vaults.length) {
            st.articleVaults = treeRes.vaults;
          }
          if (treeRes.dir) st.activeVaultDir = treeRes.dir;
        }
        if (trimmedQ) {
          const hitPaths = new Set(items.filter((x) => x?.sourceType === "article" && x.id).map((x) => x.id));
          articleTreePicker.setBodyMatchPaths(hitPaths);
        } else {
          articleTreePicker.setBodyMatchPaths(null);
        }
      }
      renderFacetsBar();

      // Auto-fallback once if initial tab (e.g. writer's "article") is empty while other local pools have content
      const totalOther =
        Number(st.counts.articles || 0) +
        Number(st.counts.vault || 0) +
        Number(st.counts.windvane || 0) +
        Number(st.counts.radar || 0) +
        Number(st.counts.archive || 0) +
        Number(st.counts.works || 0);
      const countHere = inArticleSource ? Number(st.counts.articles || 0) : items.length;
      if (!st.didAutoFallback && st.source !== "all" && !trimmedQ && countHere === 0 && totalOther > 0) {
        st.didAutoFallback = true;
        st.source = "all";
        renderTabs();
        st.loading = false;
        st.treeLoading = false;
        articleTreePicker.setLoading(false);
        return loadPool();
      }
      st.didAutoFallback = true;
      st.items = items;

      articleTreePicker.setLoading(false);
      const vis = getVisibleItems();
      const hasValidActive = st.activeKey && (vis.some((x) => pickerItemKey(x) === st.activeKey) || (inArticleSource && st.activeKey.startsWith("article:") && Boolean(articleTreePicker.getItemByPath(st.activeKey.slice("article:".length)))));
      if (!hasValidActive) {
        const firstUnjudged = vis.find((x) => !isItemJudged(x)) || vis[0] || null;
        st.activeKey = firstUnjudged ? pickerItemKey(firstUnjudged) : "";
        syncDraftFromSelection(st.activeKey);
        st.readerTab = defaultReaderTabFor(firstUnjudged);
        if (firstUnjudged) ensureFullContentLoaded(firstUnjudged);
      }
    } catch (e) {
      if (!disposed && mySeq === fetchSeq) {
        toast(e?.message || "读取本地素材库失败");
      }
    } finally {
      if (!disposed && mySeq === fetchSeq) {
        st.loading = false;
        st.treeLoading = false;
        articleTreePicker.setLoading(false);
        renderHeader();
        renderTabs();
        renderToolbar();
        renderMainBody();
      }
    }
  }

  // Public Imperative Helpers on pickerEl
  pickerEl.getStagedEntries = () => Array.from(st.staged.values()).map((ent) => {
    const feedable = getFeedableItemText(ent.item);
    const tr = String(ent.item?.transcript || "").trim();
    const itemCopy = {
      ...ent.item,
      ...(feedable ? { fullText: feedable } : {}),
      ...(tr ? { transcript: tr } : {}),
    };
    return {
      item: itemCopy,
      isPositive: Boolean(ent.isPositive),
      reasonTags: Array.from(ent.reasonTags),
      userNote: String(ent.userNote || ""),
    };
  });

  pickerEl.clearStaged = () => {
    st.staged.clear();
    renderListPane();
    renderReaderPane();
    renderTray();
  };

  pickerEl.refreshPool = () => loadPool();

  pickerEl.destroy = () => {
    disposed = true;
    if (searchTimer && typeof window !== "undefined") {
      window.clearTimeout(searchTimer);
      searchTimer = 0;
    }
  };

  renderHeader();
  renderTabs();
  renderToolbar();
  renderMainBody();
  renderTray();

  if (st.source !== "paste" && st.source !== "url") {
    void loadPool();
  }

  return pickerEl;
}
