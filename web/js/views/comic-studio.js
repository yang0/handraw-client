import { api, clear, el, getCachedApi } from "../api.js";
import { studioMount } from "./studio-controls.js";
import { renderNovelStudio } from "./novel-studio.js";

export function ensureComicStudioStyles() {
  if (typeof document === "undefined" || document.getElementById("comic-studio-styles")) return;
  const styleEl = document.createElement("style");
  styleEl.id = "comic-studio-styles";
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

    /* Sidebar distinct stage dots & micro badges */
    .ns-dot.is-planned {
      background: #2563eb;
    }
    .ns-dot.is-video {
      background: #ba3e27;
    }
    .ns-ch-stage-tag {
      flex-shrink: 0;
      padding: 1px 5px;
      border-radius: 999px;
      font-size: 10px;
      font-weight: 600;
      line-height: 1.35;
      color: var(--muted, #6b6156);
      background: rgba(35, 31, 27, 0.06);
      white-space: nowrap;
    }
    .ns-ch-stage-tag.is-video {
      color: var(--accent, #ba3e27);
      background: rgba(186, 62, 39, 0.12);
    }
    .ns-ch-stage-tag.is-images {
      color: #15803d;
      background: rgba(22, 163, 74, 0.12);
    }
    .ns-ch-stage-tag.is-planned {
      color: #1d4ed8;
      background: rgba(37, 99, 235, 0.11);
    }
    .ns-ch-stage-tag.is-rewritten {
      color: #b45309;
      background: rgba(217, 119, 6, 0.12);
    }

    /* =====================================================================
       Stage ④ Native Storyboard & Batch Image Studio (csb-*)
       ===================================================================== */
    .csb-shell {
      flex: 1 1 auto;
      min-height: 0;
      display: flex;
      flex-direction: column;
      overflow-y: auto;
      padding: 14px 18px 28px;
      gap: 12px;
      background: var(--paper, #faf6ef);
      color: var(--ink, #231f1b);
    }
    .csb-guided-card {
      margin: auto;
      max-width: 520px;
      width: 100%;
      padding: 28px 24px;
      border-radius: 14px;
      border: 1px solid var(--line, #e6dccd);
      background: var(--card, #fffdf9);
      display: flex;
      flex-direction: column;
      align-items: center;
      text-align: center;
      gap: 10px;
    }
    .csb-cast-strip {
      padding: 10px 14px;
      border-radius: 11px;
      border: 1px solid var(--line, #e6dccd);
      background: var(--card, #fffdf9);
      display: flex;
      flex-direction: column;
      gap: 8px;
    }
    .csb-cast-head {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 10px;
      flex-wrap: wrap;
    }
    .csb-cast-items {
      display: flex;
      align-items: center;
      gap: 8px;
      flex-wrap: wrap;
    }
    .csb-cast-chip {
      display: inline-flex;
      align-items: center;
      gap: 7px;
      padding: 4px 10px 4px 5px;
      border-radius: 999px;
      border: 1px solid var(--line, #e6dccd);
      background: var(--paper, #faf6ef);
      font-size: 12px;
      color: var(--ink, #231f1b);
      max-width: 260px;
    }
    .csb-cast-avatar {
      width: 24px;
      height: 24px;
      border-radius: 999px;
      object-fit: cover;
      background: rgba(35, 31, 27, 0.08);
      flex-shrink: 0;
      display: inline-flex;
      align-items: center;
      justify-content: center;
      font-size: 11px;
      font-weight: 700;
    }
    .csb-cast-look {
      padding: 1px 6px;
      border-radius: 999px;
      background: rgba(186, 62, 39, 0.1);
      color: var(--accent, #ba3e27);
      font-size: 10.5px;
      font-weight: 600;
      white-space: nowrap;
      overflow: hidden;
      text-overflow: ellipsis;
      max-width: 110px;
    }
    .csb-cast-look.is-text-ref {
      background: #f2ece1;
      color: #6b5842;
      border: 1px solid #dfd3c0;
      max-width: 120px;
    }
    .csb-readiness-warn {
      padding: 10px 14px;
      border-radius: 10px;
      border: 1px solid rgba(217, 119, 6, 0.36);
      background: #fff9eb;
      color: #7c3a03;
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 12px;
      flex-wrap: wrap;
      font-size: 12.5px;
    }
    .csb-readiness-info {
      padding: 7px 12px;
      border-radius: 8px;
      border: 1px solid var(--line, #e6dccd);
      background: rgba(35, 31, 27, 0.03);
      color: var(--muted, #6b6156);
      font-size: 11.5px;
    }
    .csb-director-panel {
      padding: 12px 14px;
      border-radius: 12px;
      border: 1px solid var(--line, #e6dccd);
      background: var(--card, #fffdf9);
      display: flex;
      flex-direction: column;
      gap: 10px;
    }
    .csb-strategy-grid {
      display: grid;
      grid-template-columns: repeat(6, minmax(0, 1fr));
      gap: 7px;
    }
    @media (max-width: 1280px) {
      .csb-strategy-grid {
        grid-template-columns: repeat(3, minmax(0, 1fr));
      }
    }
    @media (max-width: 760px) {
      .csb-strategy-grid {
        grid-template-columns: repeat(2, minmax(0, 1fr));
      }
    }
    .csb-strategy-btn {
      padding: 7px 9px;
      border-radius: 9px;
      border: 1px solid var(--line, #e6dccd);
      background: var(--paper, #faf6ef);
      color: var(--ink, #231f1b);
      display: flex;
      flex-direction: column;
      gap: 2px;
      text-align: left;
      cursor: pointer;
      transition: border-color 0.14s ease, background 0.14s ease;
    }
    .csb-strategy-btn:hover {
      border-color: var(--accent, #ba3e27);
      background: var(--card, #fffdf9);
    }
    .csb-strategy-btn.is-active {
      border-color: var(--accent, #ba3e27);
      background: rgba(186, 62, 39, 0.08);
    }
    .csb-strategy-title {
      font-size: 12px;
      font-weight: 700;
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 4px;
    }
    .csb-strategy-sub {
      font-size: 10.5px;
      color: var(--muted, #6b6156);
      line-height: 1.35;
      display: -webkit-box;
      -webkit-line-clamp: 2;
      -webkit-box-orient: vertical;
      overflow: hidden;
    }
    .csb-params-row {
      display: flex;
      align-items: center;
      gap: 10px;
      flex-wrap: wrap;
    }
    .csb-param-group {
      display: inline-flex;
      align-items: center;
      gap: 4px;
      padding: 3px;
      border-radius: 8px;
      border: 1px solid var(--line, #e6dccd);
      background: var(--paper, #faf6ef);
    }
    .csb-pill-btn {
      border: 0;
      background: transparent;
      color: var(--muted, #6b6156);
      font-size: 12px;
      font-weight: 600;
      padding: 4px 9px;
      border-radius: 6px;
      cursor: pointer;
      white-space: nowrap;
      transition: background 0.12s ease, color 0.12s ease;
    }
    .csb-pill-btn:hover {
      color: var(--ink, #231f1b);
      background: rgba(35, 31, 27, 0.05);
    }
    .csb-pill-btn.is-active {
      background: var(--accent, #ba3e27);
      color: #ffffff;
    }
    .csb-stepper-val {
      min-width: 48px;
      text-align: center;
      font-size: 12px;
      font-weight: 700;
      font-variant-numeric: tabular-nums;
      color: var(--ink, #231f1b);
    }
    .csb-auto-page-hint {
      padding: 0 7px 0 4px;
      font-size: 11.5px;
      color: var(--muted, #6b6156);
      white-space: nowrap;
    }
    .csb-param-sep {
      width: 1px;
      height: 16px;
      background: var(--line, #e6dccd);
      margin: 0 2px;
      flex-shrink: 0;
    }
    .csb-model-trigger {
      height: 30px;
      padding: 0 10px;
      border-radius: 8px;
      border: 1px solid var(--line, #e6dccd);
      background: var(--paper, #faf6ef);
      color: var(--ink, #231f1b);
      font-size: 12px;
      font-weight: 600;
      display: inline-flex;
      align-items: center;
      gap: 6px;
      cursor: pointer;
      max-width: 240px;
    }
    .csb-model-trigger:hover {
      border-color: var(--accent, #ba3e27);
    }
    .csb-quote-badge {
      padding: 3px 9px;
      border-radius: 999px;
      background: rgba(186, 62, 39, 0.09);
      color: var(--accent, #ba3e27);
      font-size: 11.5px;
      font-weight: 600;
      white-space: nowrap;
    }
    .csb-action-bar {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 10px;
      flex-wrap: wrap;
      padding-top: 6px;
      border-top: 1px dashed var(--line, #e6dccd);
    }
    .csb-progress-wrap {
      display: inline-flex;
      align-items: center;
      gap: 8px;
      min-width: 200px;
    }
    .csb-progress-track {
      width: 120px;
      height: 7px;
      border-radius: 999px;
      background: rgba(35, 31, 27, 0.1);
      overflow: hidden;
    }
    .csb-progress-fill {
      height: 100%;
      border-radius: 999px;
      background: var(--accent, #ba3e27);
      transition: width 0.25s ease;
    }
    .csb-grid {
      display: grid;
      grid-template-columns: repeat(auto-fill, minmax(305px, 1fr));
      gap: 12px;
      align-items: start;
    }
    .csb-grid.is-wide {
      grid-template-columns: minmax(0, 1fr);
      max-width: 980px;
    }
    .csb-card {
      border-radius: 12px;
      border: 1px solid var(--line, #e6dccd);
      background: var(--card, #fffdf9);
      padding: 11px 12px;
      display: flex;
      flex-direction: column;
      gap: 9px;
      transition: border-color 0.14s ease;
    }
    .csb-card.is-done {
      border-color: rgba(22, 163, 74, 0.35);
    }
    .csb-card.is-failed {
      border-color: rgba(220, 38, 38, 0.42);
    }
    .csb-card-head {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 6px;
      flex-wrap: wrap;
    }
    .csb-p-badge {
      padding: 2px 8px;
      border-radius: 6px;
      background: rgba(35, 31, 27, 0.08);
      color: var(--ink, #231f1b);
      font-size: 12px;
      font-weight: 700;
      font-variant-numeric: tabular-nums;
    }
    .csb-layout-btn {
      padding: 2px 8px;
      border-radius: 6px;
      border: 1px solid var(--line, #e6dccd);
      background: var(--paper, #faf6ef);
      color: var(--ink, #231f1b);
      font-size: 11.5px;
      font-weight: 600;
      cursor: pointer;
      display: inline-flex;
      align-items: center;
      gap: 4px;
      max-width: 190px;
    }
    .csb-layout-btn:hover {
      border-color: var(--accent, #ba3e27);
    }
    .csb-preview-box {
      width: 100%;
      max-height: 330px;
      border-radius: 9px;
      border: 1px solid var(--line, #e6dccd);
      background: #f3ede2;
      position: relative;
      overflow: hidden;
      display: flex;
      flex-direction: column;
      align-items: center;
      justify-content: center;
      margin: 0 auto;
    }
    .csb-preview-box.has-image {
      cursor: zoom-in;
      background: #1c1917;
    }
    .csb-preview-box img {
      width: 100%;
      height: 100%;
      max-height: 330px;
      object-fit: contain;
      display: block;
    }
    .csb-preview-empty {
      padding: 18px 14px;
      display: flex;
      flex-direction: column;
      align-items: center;
      justify-content: center;
      text-align: center;
      gap: 8px;
      color: var(--muted, #6b6156);
      font-size: 12px;
    }
    .csb-img-actions {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 6px;
      flex-wrap: wrap;
    }
    .csb-field {
      display: flex;
      flex-direction: column;
      gap: 4px;
    }
    .csb-field-label {
      font-size: 11.5px;
      font-weight: 600;
      color: var(--muted, #6b6156);
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 6px;
    }
    .csb-textarea {
      width: 100%;
      min-height: 76px;
      padding: 7px 9px;
      border-radius: 8px;
      border: 1px solid var(--line, #e6dccd);
      background: var(--paper, #faf6ef);
      color: var(--ink, #231f1b);
      font-size: 12.5px;
      line-height: 1.55;
      resize: vertical;
      font-family: inherit;
    }
    .csb-textarea.is-dialogue {
      min-height: 54px;
    }
    .csb-textarea:focus {
      outline: none;
      border-color: var(--accent, #ba3e27);
      background: #ffffff;
    }
    .csb-card-foot {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 6px;
      flex-wrap: wrap;
      padding-top: 4px;
      border-top: 1px solid rgba(230, 220, 205, 0.65);
    }

    /* =====================================================================
       Stage ⑤ Native Voiceover & Video Synthesis Studio (cvd-*)
       ===================================================================== */
    .cvd-shell {
      flex: 1 1 auto;
      min-height: 0;
      display: grid;
      grid-template-columns: minmax(0, 1fr) 340px;
      gap: 16px;
      padding: 14px 18px;
      overflow: hidden;
      background: var(--paper, #faf6ef);
      color: var(--ink, #231f1b);
    }
    @media (max-width: 1080px) {
      .cvd-shell {
        grid-template-columns: 1fr;
        overflow-y: auto;
      }
    }
    .cvd-left-col {
      min-height: 0;
      overflow-y: auto;
      display: flex;
      flex-direction: column;
      gap: 12px;
      padding-right: 4px;
      padding-bottom: 24px;
    }
    .cvd-right-col {
      min-height: 0;
      overflow-y: auto;
      display: flex;
      flex-direction: column;
      gap: 10px;
      align-items: stretch;
    }
    .cvd-section {
      padding: 12px 14px;
      border-radius: 12px;
      border: 1px solid var(--line, #e6dccd);
      background: var(--card, #fffdf9);
      display: flex;
      flex-direction: column;
      gap: 10px;
    }
    .cvd-section-head {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 8px;
      flex-wrap: wrap;
    }
    .cvd-engine-grid {
      display: grid;
      grid-template-columns: repeat(3, minmax(0, 1fr));
      gap: 8px;
    }
    @media (max-width: 820px) {
      .cvd-engine-grid {
        grid-template-columns: 1fr;
      }
    }
    .cvd-voice-card {
      padding: 10px 12px;
      border-radius: 10px;
      border: 1px solid var(--line, #e6dccd);
      background: var(--paper, #faf6ef);
      display: flex;
      flex-direction: column;
      gap: 8px;
    }
    .cvd-voice-top {
      display: flex;
      align-items: center;
      justify-content: space-between;
      gap: 8px;
      flex-wrap: wrap;
    }
    .cvd-voice-badge-btn {
      padding: 4px 10px;
      border-radius: 999px;
      border: 1px solid var(--line, #e6dccd);
      background: var(--card, #fffdf9);
      color: var(--ink, #231f1b);
      font-size: 12px;
      font-weight: 600;
      cursor: pointer;
      display: inline-flex;
      align-items: center;
      gap: 5px;
    }
    .cvd-voice-badge-btn:hover {
      border-color: var(--accent, #ba3e27);
    }
    .cvd-preset-chips {
      display: flex;
      align-items: center;
      gap: 5px;
      flex-wrap: wrap;
    }
    .cvd-chip {
      padding: 3px 8px;
      border-radius: 999px;
      border: 1px solid var(--line, #e6dccd);
      background: var(--card, #fffdf9);
      color: var(--muted, #6b6156);
      font-size: 11px;
      cursor: pointer;
      transition: border-color 0.12s ease, color 0.12s ease, background 0.12s ease;
    }
    .cvd-chip:hover {
      border-color: var(--accent, #ba3e27);
      color: var(--ink, #231f1b);
    }
    .cvd-chip.is-active {
      border-color: var(--accent, #ba3e27);
      background: rgba(186, 62, 39, 0.1);
      color: var(--accent, #ba3e27);
      font-weight: 600;
    }
    .cvd-shot-card {
      padding: 10px 12px;
      border-radius: 10px;
      border: 1px solid var(--line, #e6dccd);
      background: var(--paper, #faf6ef);
      display: grid;
      grid-template-columns: 74px minmax(0, 1fr);
      gap: 10px;
      align-items: start;
    }
    .cvd-shot-thumb {
      width: 74px;
      aspect-ratio: 3 / 4;
      border-radius: 7px;
      object-fit: cover;
      border: 1px solid var(--line, #e6dccd);
      background: #e9e1d4;
    }
    .cvd-beat-row {
      display: flex;
      align-items: flex-start;
      gap: 6px;
      flex-wrap: wrap;
      padding: 6px 8px;
      border-radius: 8px;
      background: var(--card, #fffdf9);
      border: 1px solid var(--line, #e6dccd);
    }
    .cvd-cinema-card {
      padding: 12px;
      border-radius: 14px;
      border: 1px solid var(--line, #e6dccd);
      background: var(--card, #fffdf9);
      display: flex;
      flex-direction: column;
      gap: 10px;
    }
    .cvd-stage-frame {
      width: 100%;
      max-width: 280px;
      max-height: min(58vh, 496px);
      aspect-ratio: 9 / 16;
      margin: 0 auto;
      border-radius: 12px;
      overflow: hidden;
      background: #171412;
      border: 1px solid rgba(35, 31, 27, 0.22);
      position: relative;
      display: flex;
      align-items: center;
      justify-content: center;
    }
    .cvd-stage-frame video,
    .cvd-stage-frame img {
      width: 100%;
      height: 100%;
      object-fit: contain;
      display: block;
    }
    .cvd-stage-overlay {
      position: absolute;
      left: 0;
      right: 0;
      bottom: 0;
      padding: 12px 10px 10px;
      background: linear-gradient(180deg, rgba(0, 0, 0, 0) 0%, rgba(0, 0, 0, 0.78) 100%);
      color: #ffffff;
      display: flex;
      flex-direction: column;
      gap: 3px;
      pointer-events: none;
    }
    .cvd-progress-box {
      padding: 9px 11px;
      border-radius: 9px;
      border: 1px solid rgba(186, 62, 39, 0.32);
      background: rgba(186, 62, 39, 0.06);
      display: flex;
      flex-direction: column;
      gap: 6px;
      font-size: 12px;
    }
    @media (prefers-reduced-motion: reduce) {
      .cs-proj-trigger,
      .cs-picker-item,
      .cs-overview-pipe-card,
      .csb-strategy-btn,
      .csb-pill-btn,
      .csb-progress-fill,
      .csb-card,
      .cvd-chip {
        transition: none !important;
      }
    }
  `;
  document.head.appendChild(styleEl);
}

/**
 * Top-level standalone Audio-Comic Studio (`🎬 有声漫`, `#comic`, #987, #989).
 * Consolidates the entire Novel-to-Comic lifecycle natively inside `#comic`
 * (Import & Chapter Split -> Script Rewrite -> Asset Casting -> Storyboard & Batch Images -> Voiceover Video Synthesis).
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
