import { api, clear, el, getCachedApi } from "../api.js";
import { studioMount } from "./studio-controls.js";
import { renderNovelStudio } from "./novel-studio.js";

const COMIC_STUDIO_STYLE_ID = "comic-studio-styles";

function ensureComicStudioStyles() {
  if (typeof document === "undefined" || document.getElementById(COMIC_STUDIO_STYLE_ID)) return;
  const styleEl = document.createElement("style");
  styleEl.id = COMIC_STUDIO_STYLE_ID;
  styleEl.textContent = `
    .cs-root-host {
      flex: 1 1 auto;
      min-height: 0;
      height: 100%;
      display: flex;
      flex-direction: column;
      overflow: hidden;
      background: var(--paper, #faf6ef);
    }
    .cs-proj-trigger {
      flex: 1 1 auto;
      min-width: 0;
      height: 30px;
      padding: 0 10px;
      border-radius: 7px;
      border: 1px solid var(--line, #e6dccd);
      background: var(--paper, #faf6ef);
      color: var(--ink, #231f1b);
      font-size: 12.5px;
      font-weight: 600;
      display: inline-flex;
      align-items: center;
      justify-content: space-between;
      gap: 6px;
      cursor: pointer;
      text-align: left;
      transition: border-color 0.14s ease, background 0.14s ease;
    }
    .cs-proj-trigger:hover {
      border-color: var(--accent, #ba3e27);
      background: var(--card, #fffdf9);
    }
    .cs-proj-trigger-label {
      flex: 1 1 auto;
      min-width: 0;
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
    }
    .cs-picker-list {
      max-height: 380px;
      overflow-y: auto;
      display: flex;
      flex-direction: column;
      gap: 6px;
      padding: 2px;
    }
    .cs-picker-item {
      width: 100%;
      padding: 9px 12px;
      border-radius: 8px;
      border: 1px solid var(--line, #e6dccd);
      background: var(--card, #fffdf9);
      color: var(--ink, #231f1b);
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 10px;
      text-align: left;
      cursor: pointer;
      transition: border-color 0.14s ease, background 0.14s ease;
    }
    .cs-picker-item:hover {
      border-color: var(--accent, #ba3e27);
      background: rgba(186, 62, 39, 0.04);
    }
    .cs-picker-item.is-active {
      border-color: var(--accent, #ba3e27);
      background: rgba(186, 62, 39, 0.08);
    }
    .cs-empty-steps {
      display: grid;
      grid-template-columns: repeat(3, minmax(0, 1fr));
      gap: 10px;
      max-width: 720px;
      width: 100%;
      margin-top: 8px;
    }
    @media (max-width: 900px) {
      .cs-empty-steps {
        grid-template-columns: 1fr;
      }
    }
    .cs-empty-step-card {
      padding: 12px 14px;
      border-radius: 10px;
      border: 1px solid var(--line, #e6dccd);
      background: var(--card, #fffdf9);
      display: flex;
      flex-direction: column;
      gap: 4px;
      text-align: left;
    }
    .cs-empty-step-num {
      display: inline-flex;
      align-items: center;
      gap: 6px;
      font-size: 12.5px;
      font-weight: 700;
      color: var(--ink, #231f1b);
    }
    .cs-empty-step-badge {
      width: 20px;
      height: 20px;
      border-radius: 999px;
      background: rgba(186, 62, 39, 0.12);
      color: var(--accent, #ba3e27);
      font-size: 11px;
      font-weight: 700;
      display: inline-flex;
      align-items: center;
      justify-content: center;
      flex-shrink: 0;
    }
    .cs-pipeline-action {
      border: 1px solid transparent;
    }
    .cs-pipeline-action.is-ready {
      color: var(--ink, #231f1b);
    }
    .cs-overview-pipe {
      display: grid;
      grid-template-columns: repeat(5, minmax(0, 1fr));
      gap: 8px;
      margin-top: 6px;
    }
    @media (max-width: 1100px) {
      .cs-overview-pipe {
        grid-template-columns: repeat(2, minmax(0, 1fr));
      }
    }
    .cs-overview-pipe-card {
      padding: 10px 12px;
      border-radius: 9px;
      border: 1px solid var(--line, #e6dccd);
      background: var(--card, #fffdf9);
      display: flex;
      flex-direction: column;
      gap: 3px;
      text-align: left;
      cursor: pointer;
      transition: border-color 0.14s ease, background 0.14s ease;
    }
    .cs-overview-pipe-card:hover {
      border-color: var(--accent, #ba3e27);
      background: rgba(186, 62, 39, 0.04);
    }
  `;
  document.head.appendChild(styleEl);
}

/**
 * Top-level standalone Audio-Comic Studio (`🎬 有声漫`, `#comic`, #987).
 * Consolidates the entire Novel-to-Comic lifecycle (Import & Chapter Split ->
 * Script Rewrite -> Asset Casting -> Storyboard & Batch Images -> Voiceover Video Synthesis).
 */
export async function renderComic(root, ctx, params = {}) {
  ensureComicStudioStyles();
  const host = studioMount(root);
  clear(host);

  const stageHost = el("div", { class: "cs-root-host" });
  host.appendChild(stageHost);

  const cachedModels = typeof getCachedApi === "function" ? getCachedApi("/api/models") : null;
  const modRes = cachedModels || (await api("GET", "/api/models").catch(() => ({ site: [], providers: [] })));
  if (!host.isConnected) return;

  if (cachedModels) {
    void api("GET", "/api/models").catch(() => {});
  }

  const initialProjectDir = String(
    params?.projectDir ||
      params?.novelProjectDir ||
      (typeof params?.openNovel === "string" ? params.openNovel : "") ||
      ""
  ).trim();
  const initialTab = String(params?.tab || params?.novelTab || "").trim();
  const initialChapterKey = String(params?.chapterKey || params?.novelChapterKey || "").trim();
  const initialAdaptation = String(params?.adaptation || params?.novelAdaptation || "").trim();
  const initialAdaptationPath = String(params?.adaptationPath || params?.novelAdaptationPath || "").trim();
  const startAtFirst = Boolean(params?.startAtFirst);

  const ctrl = await renderNovelStudio(stageHost, {
    ctx,
    modRes,
    initialProjectDir,
    initialTab,
    initialChapterKey,
    initialAdaptation,
    initialAdaptationPath,
    startAtFirst,
  });

  ctx?.setViewLifecycle?.(host, {
    onUnmount: () => {
      ctrl?.dispose?.();
    },
  });
}
