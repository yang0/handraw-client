// Writer Distiller Workbench (写作分身工坊) (#879)
// Multi-source style distillation, quantitative stylometry, white-box SKILL.md,
// 300-word blind audition + 4D traffic-light audit, and 1-sentence calibration.
// Strictly macOS 12 WebKit 15 compatible.
import { api, clear, closeModal, copyText, el, inkFeedback, showModal, toast } from "../api.js";
import { createTextModelPicker } from "../skills-ui.js";

const PLATFORM_LABELS = {
  wechat_article: "公众号长文",
  xiaohongshu: "小红书图文",
  x: "X / 推特",
  video_script: "短视频口播",
  general: "通用写作",
};

const POS_TAGS = ["开篇抓人", "短句呼吸感", "观点犀利不端着", "案例具体有画面", "口语像朋友聊天", "克制留白"];
const NEG_TAGS = ["AI 味太重", "结尾强行升华", "空话套话多", "爹味说教", "结构太八股"];
const AUDITION_PRESETS = [
  "为什么功能越全的 AI 工具，普通人反而越容易放弃",
  "一个人做内容半年没起色，最该先砍掉什么",
  "大模型能力每隔几个月就追平一次，真正的护城河到底是什么",
];

function lightIcon(status) {
  if (status === "green") return "🟢";
  if (status === "red") return "🔴";
  return "🟡";
}

function flattenVaultFiles(nodes, out = []) {
  for (const n of (Array.isArray(nodes) ? nodes : [])) {
    if (!n) continue;
    if (n.kind === "file" && n.path) {
      out.push({ path: n.path, name: n.name || n.path });
    } else if (n.kind === "dir" && Array.isArray(n.children)) {
      flattenVaultFiles(n.children, out);
    }
  }
  return out;
}

export async function openWriterDistillerModal(opts = {}) {
  const st = {
    writers: [],
    templates: [],
    selectedId: "",
    samples: [],
    mode: "workbench", // workbench | templates | create
    tab: "samples", // samples | rules | audition
    activeSkillId: String(opts.activeSkillId || ""),
    modelRef: String(opts.modelRef || ""),
    modelsInfo: opts.modelsInfo || null,
    vaultFiles: Array.isArray(opts.vaultFiles) ? opts.vaultFiles : [],
    viralItems: null,
    busy: false,
    // Feeder form state
    feedPolarity: true,
    feedSource: "text", // text | vault | url | viral
    feedTags: [],
    // Audition state
    auditionTopic: AUDITION_PRESETS[0],
    auditionRes: null,
    calibrating: false,
  };

  if (!st.modelsInfo) {
    try { st.modelsInfo = await api("GET", "/api/models"); } catch { st.modelsInfo = {}; }
  }

  const root = el("div", { class: "wd-shell" });
  const sidebarEl = el("aside", { class: "wd-sidebar" });
  const mainEl = el("section", { class: "wd-main" });
  root.append(sidebarEl, mainEl);

  const selectedWriter = () => st.writers.find((w) => w.id === st.selectedId) || null;

  const notifyChanged = () => {
    if (typeof opts.onWritersChanged === "function") {
      opts.onWritersChanged(st.writers.slice());
    }
  };

  const loadList = async (keepSelectedId = "") => {
    try {
      const res = await api("GET", "/api/writers");
      st.writers = Array.isArray(res?.items) ? res.items : [];
      st.templates = Array.isArray(res?.templates) ? res.templates : [];
      if (keepSelectedId && st.writers.some((w) => w.id === keepSelectedId)) {
        st.selectedId = keepSelectedId;
      } else if (st.activeSkillId) {
        const hit = st.writers.find((w) => w.skillId === st.activeSkillId);
        if (hit) st.selectedId = hit.id;
      }
      if (!st.selectedId && st.writers.length) {
        st.selectedId = st.writers[0].id;
      }
      if (!st.writers.length) {
        st.mode = "templates";
      } else if (st.selectedId && st.mode === "workbench") {
        await loadDetail(st.selectedId);
      }
      notifyChanged();
    } catch (e) {
      toast(e?.message || "加载写作分身列表失败");
    }
  };

  const loadDetail = async (wid) => {
    if (!wid) return;
    try {
      const res = await api("GET", `/api/writers/${encodeURIComponent(wid)}`);
      if (res?.writer) {
        const idx = st.writers.findIndex((x) => x.id === res.writer.id);
        if (idx >= 0) st.writers[idx] = res.writer;
        else st.writers.unshift(res.writer);
        st.selectedId = res.writer.id;
      }
      st.samples = Array.isArray(res?.samples) ? res.samples : [];
    } catch (e) {
      toast(e?.message || "加载分身详情失败");
    }
  };

  const ensureVaultFiles = async () => {
    if (st.vaultFiles.length) return st.vaultFiles;
    try {
      const res = await api("GET", "/api/article/vault/tree");
      st.vaultFiles = flattenVaultFiles(res?.tree || []);
    } catch {
      st.vaultFiles = [];
    }
    return st.vaultFiles;
  };

  const ensureViralItems = async () => {
    if (Array.isArray(st.viralItems)) return st.viralItems;
    try {
      const res = await api("GET", "/api/viral");
      st.viralItems = Array.isArray(res?.items) ? res.items : [];
    } catch {
      st.viralItems = [];
    }
    return st.viralItems;
  };

  const renderSidebar = () => {
    clear(sidebarEl);
    sidebarEl.appendChild(el("div", { class: "wd-side-head" },
      el("strong", null, `我的写作分身 (${st.writers.length})`)
    ));

    const listBox = el("div", { class: "wd-side-list" });
    if (!st.writers.length) {
      listBox.appendChild(el("div", { class: "wd-side-empty muted" }, "暂无写作分身，可从右侧一键克隆内置模板或新建。"));
    } else {
      st.writers.forEach((w) => {
        const isSel = st.mode === "workbench" && st.selectedId === w.id;
        const isActiveMain = Boolean(st.activeSkillId && w.skillId === st.activeSkillId);
        listBox.appendChild(el("button", {
          type: "button",
          class: "wd-side-item" + (isSel ? " is-selected" : "") + (isActiveMain ? " is-mounted" : ""),
          onClick: async () => {
            st.mode = "workbench";
            st.auditionRes = null;
            await loadDetail(w.id);
            renderAll();
          },
        },
          el("div", { class: "wd-side-item-top" },
            el("strong", { class: "wd-side-name" }, w.name),
            el("span", { class: "wd-ver-pill mono" }, `v${w.version || 1}`)
          ),
          el("div", { class: "wd-side-item-meta" },
            el("span", null, PLATFORM_LABELS[w.platform] || w.platform || "通用"),
            el("span", null, `正 ${w.positiveCount || 0} · 反 ${w.negativeCount || 0}`),
            isActiveMain ? el("span", { class: "wd-mounted-dot" }, "当前主笔") : null
          )
        ));
      });
    }
    sidebarEl.appendChild(listBox);

    sidebarEl.appendChild(el("div", { class: "wd-side-foot" },
      el("button", {
        type: "button",
        class: "btn btn-sm" + (st.mode === "templates" ? " btn-primary" : ""),
        style: { width: "100%", justifyContent: "center" },
        onClick: () => { st.mode = "templates"; renderAll(); },
      }, "✨ 从模板冷启动"),
      el("button", {
        type: "button",
        class: "btn btn-sm" + (st.mode === "create" ? " btn-primary" : ""),
        style: { width: "100%", justifyContent: "center" },
        onClick: () => { st.mode = "create"; renderAll(); },
      }, "＋ 新建空白分身")
    ));
  };

  const renderTemplatesView = () => {
    mainEl.appendChild(el("div", { class: "wd-pane-head" },
      el("div", { class: "col", style: { gap: "3px" } },
        el("h3", { style: { margin: 0, fontSize: "15.5px" } }, "✨ 内置冷启动写作分身模板"),
        el("p", { class: "muted", style: { margin: 0, fontSize: "12.5px" } },
          "零样本开箱即用：点「克隆启用」立刻生成可编辑的 SKILL.md，随后随时喂入你的代表作持续进化成专属文风。"
        )
      )
    ));

    const grid = el("div", { class: "wd-tpl-grid" });
    st.templates.forEach((tpl) => {
      const anchor = Array.isArray(tpl.anchors) && tpl.anchors[0] ? tpl.anchors[0].excerpt : "";
      const cloneBtn = el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        onClick: async () => {
          cloneBtn.disabled = true;
          cloneBtn.textContent = "创建中…";
          try {
            const res = await api("POST", "/api/writers", {
              name: tpl.name,
              templateId: tpl.id,
            });
            if (res?.writer) {
              st.writers.unshift(res.writer);
              st.selectedId = res.writer.id;
              st.samples = [];
              st.mode = "workbench";
              st.tab = "samples";
              st.auditionRes = null;
              notifyChanged();
              inkFeedback(`已启用「${res.writer.name}」`, { icon: "check" });
              renderAll();
            }
          } catch (e) {
            toast(e?.message || "克隆模板失败");
            cloneBtn.disabled = false;
            cloneBtn.textContent = "⚡ 克隆启用";
          }
        },
      }, "⚡ 克隆启用");

      grid.appendChild(el("div", { class: "wd-tpl-card" },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "6px" } },
          el("strong", { style: { fontSize: "14px" } }, tpl.name),
          el("span", { class: "badge" }, PLATFORM_LABELS[tpl.platform] || tpl.platform)
        ),
        el("p", { class: "wd-tpl-bio" }, tpl.bio),
        tpl.metrics?.avgSentenceLen
          ? el("div", { class: "wd-tpl-metrics mono" },
              `均句 ${tpl.metrics.avgSentenceLen} 字 · 短句 ${Math.round((tpl.metrics.shortSentenceRatio || 0) * 100)}% · ${tpl.metrics.rhythmLabel || ""}`
            )
          : null,
        anchor ? el("blockquote", { class: "wd-tpl-quote" }, anchor) : null,
        el("div", { class: "row", style: { justifyContent: "flex-end", marginTop: "auto" } }, cloneBtn)
      ));
    });
    mainEl.appendChild(grid);
  };

  const renderCreateBlankView = () => {
    const nameIn = el("input", { class: "input", placeholder: "例如：我的公众号深度专栏 / 毒舌小红书干货" });
    const platSel = el("select", { class: "select" },
      ...Object.entries(PLATFORM_LABELS).map(([k, v]) => el("option", { value: k }, v))
    );
    const audienceIn = el("input", { class: "input", placeholder: "目标读者，例如：一线产品经理与独立开发者（选填）" });
    const bioIn = el("textarea", { class: "textarea", rows: "3", placeholder: "一句话描述你希望这位写手是什么调性（选填）…" });

    const submitBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      onClick: async () => {
        const name = nameIn.value.trim();
        if (!name) return toast("请填写写作分身名称");
        submitBtn.disabled = true;
        submitBtn.textContent = "创建中…";
        try {
          const res = await api("POST", "/api/writers", {
            name,
            platform: platSel.value,
            audience: audienceIn.value.trim(),
            bio: bioIn.value.trim(),
          });
          if (res?.writer) {
            st.writers.unshift(res.writer);
            st.selectedId = res.writer.id;
            st.samples = [];
            st.mode = "workbench";
            st.tab = "samples";
            notifyChanged();
            toast(`已创建写作分身「${res.writer.name}」，现在去喂入 2-5 篇代表作吧`);
            renderAll();
          }
        } catch (e) {
          toast(e?.message || "创建失败");
          submitBtn.disabled = false;
          submitBtn.textContent = "创建并进入喂料";
        }
      },
    }, "创建并进入喂料");

    mainEl.appendChild(el("div", { class: "wd-create-box" },
      el("h3", { style: { margin: "0 0 4px" } }, "新建空白写作分身"),
      el("p", { class: "muted", style: { margin: "0 0 12px", fontSize: "12.5px" } },
        "建好后喂入 3–10 篇你喜欢的目标文风代表作（+ 1–3 篇讨厌的 AI 腔反例），即可蒸馏编译专属 SKILL.md。"
      ),
      el("label", { class: "wd-field" }, el("span", null, "分身名称"), nameIn),
      el("label", { class: "wd-field" }, el("span", null, "主要平台"), platSel),
      el("label", { class: "wd-field" }, el("span", null, "目标读者（选填）"), audienceIn),
      el("label", { class: "wd-field" }, el("span", null, "调性说明（选填）"), bioIn),
      el("div", { class: "row", style: { justifyContent: "flex-end", gap: "8px", marginTop: "8px" } },
        st.writers.length ? el("button", { type: "button", class: "btn", onClick: () => { st.mode = "workbench"; renderAll(); } }, "取消") : null,
        submitBtn
      )
    ));
    requestAnimationFrame(() => nameIn.focus());
  };

  const renderSamplesTab = (w) => {
    const m = w.metrics || {};
    mainEl.appendChild(el("div", { class: "wd-metrics-bar" },
      el("div", { class: "wd-metric-tile" },
        el("span", { class: "wd-metric-lbl" }, "平均句长"),
        el("strong", { class: "mono" }, m.avgSentenceLen ? `${m.avgSentenceLen} 字` : "待喂料")
      ),
      el("div", { class: "wd-metric-tile" },
        el("span", { class: "wd-metric-lbl" }, "短句占比 (≤15字)"),
        el("strong", { class: "mono" }, m.avgSentenceLen ? `${Math.round((m.shortSentenceRatio || 0) * 100)}%` : "—")
      ),
      el("div", { class: "wd-metric-tile" },
        el("span", { class: "wd-metric-lbl" }, "平均段长"),
        el("strong", { class: "mono" }, m.avgParagraphLen ? `${Math.round(m.avgParagraphLen)} 字` : "—")
      ),
      el("div", { class: "wd-metric-tile" },
        el("span", { class: "wd-metric-lbl" }, "语态 / 节奏指纹"),
        el("strong", null, m.voiceLabel ? `${m.voiceLabel} · ${m.rhythmLabel || ""}` : "等待样本统计")
      )
    ));

    // Multi-source feeder
    const feederCard = el("div", { class: "wd-feeder-card" });
    const polSeg = el("div", { class: "wd-seg" },
      el("button", {
        type: "button",
        class: "wd-seg-btn" + (st.feedPolarity ? " is-active" : ""),
        onClick: () => { st.feedPolarity = true; st.feedTags = []; renderMain(); },
      }, "👍 正例代表作（像这样写）"),
      el("button", {
        type: "button",
        class: "wd-seg-btn" + (!st.feedPolarity ? " is-active is-neg" : ""),
        onClick: () => { st.feedPolarity = false; st.feedTags = []; renderMain(); },
      }, "👎 反例避坑（别这样写）")
    );

    const srcTabs = el("div", { class: "wd-src-tabs" },
      ...[
        ["text", "📄 粘贴/上传正文"],
        ["vault", "📚 从文章库选"],
        ["url", "🔗 抓外部链接"],
        ["viral", "🔥 从爆款库选"],
      ].map(([k, lbl]) => el("button", {
        type: "button",
        class: "wd-src-btn" + (st.feedSource === k ? " is-active" : ""),
        onClick: async () => {
          st.feedSource = k;
          if (k === "vault") await ensureVaultFiles();
          if (k === "viral") await ensureViralItems();
          renderMain();
        },
      }, lbl))
    );

    let titleIn = null;
    let contentIn = null;
    let urlIn = null;
    let vaultSel = null;
    let viralSel = null;
    const srcBody = el("div", { class: "col", style: { gap: "8px" } });

    if (st.feedSource === "text") {
      const fileUploadIn = el("input", {
        type: "file",
        accept: ".md,.markdown,.txt",
        hidden: true,
        onChange: () => {
          const f = fileUploadIn.files?.[0];
          if (!f) return;
          const reader = new FileReader();
          reader.onload = () => {
            if (titleIn && !titleIn.value.trim()) titleIn.value = f.name.replace(/\.(md|markdown|txt)$/i, "");
            if (contentIn) contentIn.value = String(reader.result || "");
          };
          reader.readAsText(f);
          fileUploadIn.value = "";
        },
      });
      titleIn = el("input", { class: "input", placeholder: "样本标题（选填，留空自动提取首行）" });
      contentIn = el("textarea", {
        class: "textarea",
        rows: "4",
        placeholder: st.feedPolarity
          ? "粘贴你喜欢的文章正文、口播稿或精彩片段（建议 300–4000 字）…"
          : "粘贴你觉得 AI 味太重、假大空或说教感太强的反例段落…",
      });
      srcBody.append(
        el("div", { class: "row", style: { gap: "8px" } },
          el("div", { style: { flex: "1" } }, titleIn),
          fileUploadIn,
          el("button", { type: "button", class: "btn btn-sm", onClick: () => fileUploadIn.click() }, "📂 导入 .md/.txt")
        ),
        contentIn
      );
    } else if (st.feedSource === "vault") {
      vaultSel = el("select", { class: "select" },
        el("option", { value: "" }, st.vaultFiles.length ? `选择文章库笔记（共 ${st.vaultFiles.length} 篇）…` : "当前文章库暂无笔记"),
        ...st.vaultFiles.slice(0, 120).map((f) => el("option", { value: f.path }, f.path))
      );
      srcBody.append(vaultSel);
    } else if (st.feedSource === "url") {
      urlIn = el("input", { class: "input", placeholder: "粘贴公众号、X / 推特、小红书或任意博客文章链接…" });
      srcBody.append(urlIn);
    } else if (st.feedSource === "viral") {
      const list = Array.isArray(st.viralItems) ? st.viralItems : [];
      viralSel = el("select", { class: "select" },
        el("option", { value: "" }, list.length ? `选择爆款库条目/口播稿（共 ${list.length} 条）…` : "爆款库暂无条目"),
        ...list.slice(0, 120).map((v) => el("option", { value: v.id }, `${v.title || v.id}${v.platform ? ` (${v.platform})` : ""}`))
      );
      srcBody.append(viralSel);
    }

    const tagCandidates = st.feedPolarity ? POS_TAGS : NEG_TAGS;
    const tagRow = el("div", { class: "wd-tag-row" },
      el("span", { class: "muted", style: { fontSize: "11.5px" } }, "直觉标签："),
      ...tagCandidates.map((t) => {
        const active = st.feedTags.includes(t);
        return el("button", {
          type: "button",
          class: "wd-tag-pill" + (active ? " is-active" : ""),
          onClick: () => {
            if (st.feedTags.includes(t)) st.feedTags = st.feedTags.filter((x) => x !== t);
            else st.feedTags = [...st.feedTags, t];
            renderMain();
          },
        }, t);
      })
    );

    const addBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary",
      disabled: st.busy,
      onClick: async () => {
        const payload = {
          isPositive: st.feedPolarity,
          sourceType: st.feedSource,
          reasonTags: st.feedTags,
          modelRef: st.modelRef || "",
        };
        if (st.feedSource === "text") {
          payload.title = titleIn?.value.trim() || "";
          payload.content = contentIn?.value.trim() || "";
          if (!payload.content) return toast("请先粘贴或导入正文内容");
        } else if (st.feedSource === "vault") {
          payload.sourceId = vaultSel?.value || "";
          if (!payload.sourceId) return toast("请选择一篇文章库笔记");
        } else if (st.feedSource === "url") {
          payload.sourceUrl = urlIn?.value.trim() || "";
          if (!payload.sourceUrl) return toast("请粘贴文章链接");
        } else if (st.feedSource === "viral") {
          payload.sourceId = viralSel?.value || "";
          if (!payload.sourceId) return toast("请选择一条爆款库条目");
        }
        st.busy = true;
        addBtn.disabled = true;
        addBtn.textContent = "拆解文风基因中…";
        try {
          const res = await api("POST", `/api/writers/${encodeURIComponent(w.id)}/samples`, payload);
          if (res?.writer) {
            const idx = st.writers.findIndex((x) => x.id === res.writer.id);
            if (idx >= 0) st.writers[idx] = res.writer;
          }
          if (Array.isArray(res?.samples)) st.samples = res.samples;
          st.feedTags = [];
          if (res?.sample?.driftWarning) {
            toast(`⚠️ ${res.sample.driftWarning}`);
          } else {
            inkFeedback("已收录并拆解样本基因", { icon: "check" });
          }
          notifyChanged();
        } catch (e) {
          toast(e?.message || "添加样本失败");
        } finally {
          st.busy = false;
          renderAll();
        }
      },
    }, "＋ 喂入并拆解文风基因");

    feederCard.append(
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } }, polSeg, srcTabs),
      srcBody,
      el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px", flexWrap: "wrap" } }, tagRow, addBtn)
    );
    mainEl.appendChild(feederCard);

    // Compile action bar
    const modelPicker = createTextModelPicker(st.modelsInfo || {}, st.modelRef, "articleEdit", (v) => {
      st.modelRef = v || "";
    }, { allowEmpty: true, emptyLabel: "默认文字模型" });

    const compileBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      disabled: st.busy,
      onClick: async () => {
        st.busy = true;
        compileBtn.disabled = true;
        compileBtn.textContent = "✨ 正在蒸馏编译 SKILL.md…";
        try {
          const res = await api("POST", `/api/writers/${encodeURIComponent(w.id)}/compile`, {
            modelRef: st.modelRef || "",
          });
          if (res?.writer) {
            const idx = st.writers.findIndex((x) => x.id === res.writer.id);
            if (idx >= 0) st.writers[idx] = res.writer;
          }
          notifyChanged();
          inkFeedback(`已蒸馏升级至 v${res?.writer?.version || (w.version + 1)}`, { icon: "check" });
          st.tab = "rules";
        } catch (e) {
          toast(e?.message || "蒸馏编译失败");
        } finally {
          st.busy = false;
          renderAll();
        }
      },
    }, `✨ 蒸馏编译 SKILL.md（正 ${w.positiveCount || 0} / 反 ${w.negativeCount || 0}）`);

    mainEl.appendChild(el("div", { class: "wd-compile-bar" },
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        el("span", { class: "muted", style: { fontSize: "12px" } }, "蒸馏模型："),
        modelPicker.el
      ),
      compileBtn
    ));

    // Samples list
    const listWrap = el("div", { class: "wd-sample-list" });
    if (!st.samples.length) {
      listWrap.appendChild(el("div", { class: "wd-empty-note muted" },
        "还没有喂入样本。推荐喂入 3–10 篇正例代表作 + 1–3 篇讨厌的 AI 腔反例，蒸馏效果会非常犀利。"
      ));
    } else {
      st.samples.forEach((sm) => {
        const delBtn = el("button", {
          type: "button",
          class: "btn btn-sm",
          title: "删除该样本",
          onClick: async () => {
            try {
              const res = await api("DELETE", `/api/writers/${encodeURIComponent(w.id)}/samples/${encodeURIComponent(sm.id)}`);
              if (res?.writer) {
                const idx = st.writers.findIndex((x) => x.id === res.writer.id);
                if (idx >= 0) st.writers[idx] = res.writer;
              }
              st.samples = Array.isArray(res?.samples) ? res.samples : st.samples.filter((x) => x.id !== sm.id);
              notifyChanged();
              renderAll();
            } catch (e) { toast(e?.message || "删除样本失败"); }
          },
        }, "✕");

        listWrap.appendChild(el("div", { class: "wd-sample-card" + (sm.isPositive ? "" : " is-neg") },
          el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", gap: "8px" } },
            el("div", { class: "row", style: { gap: "6px", alignItems: "center", minWidth: "0", flexWrap: "wrap" } },
              el("span", { class: "badge" + (sm.isPositive ? " badge-accent" : "") }, sm.isPositive ? "👍 正例" : "👎 反例"),
              el("strong", { style: { fontSize: "13px" } }, sm.title),
              el("span", { class: "muted mono", style: { fontSize: "11px" } },
                `${sm.metrics?.charCount || 0} 字 · 均句 ${sm.metrics?.avgSentenceLen || 0} 字 · ${sm.metrics?.voiceLabel || ""}`
              )
            ),
            delBtn
          ),
          sm.driftWarning ? el("div", { class: "wd-drift-warn" }, `⚠️ ${sm.driftWarning}`) : null,
          sm.gene?.openingHook || sm.gene?.voiceTraits
            ? el("div", { class: "wd-gene-meta" },
                sm.gene?.openingHook ? el("div", null, el("strong", null, "开篇："), sm.gene.openingHook) : null,
                sm.gene?.structureSkeleton ? el("div", null, el("strong", null, "骨架："), sm.gene.structureSkeleton) : null,
                sm.gene?.voiceTraits ? el("div", null, el("strong", null, "语感："), sm.gene.voiceTraits) : null
              )
            : null,
          sm.reasonTags?.length
            ? el("div", { class: "row", style: { gap: "5px", flexWrap: "wrap" } },
                ...sm.reasonTags.map((t) => el("span", { class: "badge" }, t))
              )
            : null
        ));
      });
    }
    mainEl.appendChild(listWrap);
  };

  const renderRulesTab = (w) => {
    const voiceTa = el("textarea", { class: "textarea", rows: "2" });
    voiceTa.value = w.voiceSummary || "";
    const stanceTa = el("textarea", { class: "textarea", rows: "2" });
    stanceTa.value = w.readerStance || "";
    const bannedIn = el("input", { class: "input", placeholder: "用逗号或顿号分隔禁用词，如：值得注意的是、总而言之、赋能、闭环" });
    bannedIn.value = (w.bannedWords || []).join("、");

    const customRulesWrap = el("div", { class: "col", style: { gap: "6px" } });
    const customRuleIn = el("input", { class: "input", placeholder: "追加一条硬铁律，如：绝不在结尾强行上价值…" });

    const savePatch = async (patch) => {
      try {
        const res = await api("PATCH", `/api/writers/${encodeURIComponent(w.id)}`, patch);
        if (res?.writer) {
          const idx = st.writers.findIndex((x) => x.id === res.writer.id);
          if (idx >= 0) st.writers[idx] = res.writer;
          notifyChanged();
          inkFeedback("已保存并同步 SKILL.md", { icon: "check" });
          renderAll();
        }
      } catch (e) {
        toast(e?.message || "保存失败");
      }
    };

    const addCustomRule = () => {
      const v = customRuleIn.value.trim();
      if (!v) return;
      customRuleIn.value = "";
      void savePatch({ customRules: [...(w.customRules || []), v] });
    };

    (w.customRules || []).forEach((rule) => {
      customRulesWrap.appendChild(el("div", { class: "wd-rule-row" },
        el("span", null, `📌 ${rule}`),
        el("button", {
          type: "button",
          class: "btn btn-sm",
          onClick: () => void savePatch({ customRules: (w.customRules || []).filter((x) => x !== rule) }),
        }, "✕")
      ));
    });

    mainEl.appendChild(el("div", { class: "wd-rules-box" },
      el("div", { class: "wd-sync-banner" },
        el("span", null, `✓ 已双轨同步为标准 Skill：`),
        el("code", { class: "mono" }, w.skillId),
        el("span", { class: "muted" }, "（文章工作台、画布文案、通用助手均可直接挂载）")
      ),
      el("label", { class: "wd-field" }, el("span", null, "核心语感定位"), voiceTa),
      el("label", { class: "wd-field" }, el("span", null, "读者站位关系"), stanceTa),
      el("label", { class: "wd-field" }, el("span", null, "禁用 AI 套话 / 黑名单词表"), bannedIn),
      el("div", { class: "row", style: { justifyContent: "flex-end" } },
        el("button", {
          type: "button",
          class: "btn btn-sm btn-primary",
          onClick: () => void savePatch({
            voiceSummary: voiceTa.value.trim(),
            readerStance: stanceTa.value.trim(),
            bannedWords: bannedIn.value.split(/[,，、;\n]+/).map((x) => x.trim()).filter(Boolean),
          }),
        }, "💾 保存修改并同步 SKILL.md")
      ),
      el("div", { class: "wd-sec-block" },
        el("strong", null, "用户自定义死命令"),
        customRulesWrap,
        el("div", { class: "row", style: { gap: "6px" } },
          el("div", { style: { flex: "1" } }, customRuleIn),
          el("button", { type: "button", class: "btn btn-sm", onClick: addCustomRule }, "＋ 添加铁律")
        )
      ),
      (w.skeletons || []).length
        ? el("div", { class: "wd-sec-block" },
            el("strong", null, "叙事与论证骨架"),
            ...(w.skeletons || []).map((sk) => el("div", { class: "wd-skel-item" },
              el("strong", null, sk.name),
              el("span", { class: "muted" }, sk.steps)
            ))
          )
        : null,
      (w.anchors || []).length
        ? el("div", { class: "wd-sec-block" },
            el("strong", null, "原生风格锚点（Few-Shot 原句）"),
            ...(w.anchors || []).map((a) => el("blockquote", { class: "wd-tpl-quote" },
              el("strong", { style: { display: "block", marginBottom: "4px" } }, a.title || "代表句段"),
              a.excerpt
            ))
          )
        : null,
      (w.versions || []).length > 1
        ? el("div", { class: "wd-sec-block" },
            el("strong", null, "历史版本回滚"),
            el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
              ...(w.versions || []).slice(0, 6).map((v) => el("button", {
                type: "button",
                class: "btn btn-sm",
                title: v.changelog || "",
                disabled: v.version === w.version,
                onClick: async () => {
                  try {
                    const res = await api("POST", `/api/writers/${encodeURIComponent(w.id)}/rollback`, { version: v.version });
                    if (res?.writer) {
                      const idx = st.writers.findIndex((x) => x.id === res.writer.id);
                      if (idx >= 0) st.writers[idx] = res.writer;
                      notifyChanged();
                      toast(`已回滚恢复 v${v.version} 的规则配置`);
                      renderAll();
                    }
                  } catch (e) { toast(e?.message || "回滚失败"); }
                },
              }, v.version === w.version ? `v${v.version} (当前)` : `↺ 恢复 v${v.version}`))
            )
          )
        : null,
      el("details", { class: "wd-skill-md-details" },
        el("summary", null, `查看完整编译版 SKILL.md（v${w.version || 1}）`),
        el("div", { class: "row", style: { justifyContent: "flex-end", marginBottom: "6px" } },
          el("button", {
            type: "button",
            class: "btn btn-sm",
            onClick: async () => toast((await copyText(w.compiledMd || "")) ? "已复制 SKILL.md" : "复制失败"),
          }, "📋 复制 SKILL.md")
        ),
        el("pre", { class: "wd-skill-pre mono" }, w.compiledMd || "")
      )
    ));
  };

  const renderAuditionTab = (w) => {
    const topicIn = el("input", {
      class: "input",
      value: st.auditionTopic,
      placeholder: "输入任意测试题，让这位写手现场写 300 字验货…",
      onInput: () => { st.auditionTopic = topicIn.value; },
    });

    const runAudition = async () => {
      st.busy = true;
      renderMain();
      try {
        const res = await api("POST", `/api/writers/${encodeURIComponent(w.id)}/audition`, {
          topic: st.auditionTopic.trim(),
          modelRef: st.modelRef || "",
        });
        st.auditionRes = res?.audition || null;
      } catch (e) {
        toast(e?.message || "试写失败");
      } finally {
        st.busy = false;
        renderMain();
      }
    };

    const runBtn = el("button", {
      type: "button",
      class: "btn btn-primary",
      disabled: st.busy,
      onClick: () => void runAudition(),
    }, st.busy ? "试写验货中…" : "▶ 现场试写 300 字");

    mainEl.appendChild(el("div", { class: "wd-aud-top" },
      el("div", { class: "row", style: { gap: "8px" } },
        el("div", { style: { flex: "1" } }, topicIn),
        runBtn
      ),
      el("div", { class: "row", style: { gap: "6px", flexWrap: "wrap" } },
        el("span", { class: "muted", style: { fontSize: "11.5px" } }, "快速测试题："),
        ...AUDITION_PRESETS.map((p) => el("button", {
          type: "button",
          class: "wd-tag-pill",
          onClick: () => { st.auditionTopic = p; void runAudition(); },
        }, p.slice(0, 18) + (p.length > 18 ? "…" : "")))
      )
    ));

    const aud = st.auditionRes;
    if (!aud) {
      mainEl.appendChild(el("div", { class: "wd-empty-note muted" },
        "点击「现场试写 300 字」，马上检验这位写作分身的真实语感、AI 味命中率与节奏呼吸感；不满意可以直接一句话调教并重测。"
      ));
      return;
    }

    const lights = aud.lights || {};
    const lightDefs = [
      ["像不像本尊", lights.voiceMatch],
      ["有没有 AI 味", lights.noAISlop],
      ["节奏呼吸感", lights.rhythmFit],
      ["开头 120 字钩子", lights.openingHook],
    ];

    const fbIn = el("input", {
      class: "input",
      placeholder: "不满意直接一句话调教，例如：语气再松弛点，别用反问句，结尾别强行升华…",
    });
    const calBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary",
      disabled: st.calibrating || st.busy,
      onClick: async () => {
        const fb = fbIn.value.trim();
        if (!fb) return toast("请输入一句调教意见");
        st.calibrating = true;
        calBtn.disabled = true;
        calBtn.textContent = "调教并重测中…";
        try {
          const res = await api("POST", `/api/writers/${encodeURIComponent(w.id)}/calibrate`, {
            feedback: fb,
            sampleText: aud.sampleText || "",
            modelRef: st.modelRef || "",
          });
          if (res?.writer) {
            const idx = st.writers.findIndex((x) => x.id === res.writer.id);
            if (idx >= 0) st.writers[idx] = res.writer;
            notifyChanged();
            inkFeedback(`已调教升级至 v${res.writer.version}`, { icon: "check" });
          }
          await runAudition();
        } catch (e) {
          toast(e?.message || "调教失败");
        } finally {
          st.calibrating = false;
          renderAll();
        }
      },
    }, "✨ 写入规则并重测");

    mainEl.appendChild(el("div", { class: "wd-aud-result" },
      el("div", { class: "wd-aud-paper" },
        el("div", { class: "row", style: { justifyContent: "space-between", alignItems: "center", marginBottom: "8px" } },
          el("strong", null, `📝 ${w.name}（v${w.version || 1}）试写样段`),
          el("span", { class: "muted mono", style: { fontSize: "11px" } },
            `${aud.metrics?.charCount || 0} 字 · 均句 ${aud.metrics?.avgSentenceLen || 0} 字 · 短句 ${Math.round((aud.metrics?.shortSentenceRatio || 0) * 100)}%`
          )
        ),
        el("div", { class: "wd-aud-text" }, aud.sampleText)
      ),
      el("div", { class: "wd-lights-grid" },
        ...lightDefs.map(([lbl, item]) => el("div", { class: `wd-light-card is-${item?.status || "yellow"}` },
          el("div", { class: "wd-light-head" },
            el("span", null, lightIcon(item?.status)),
            el("strong", null, lbl)
          ),
          el("div", { class: "wd-light-reason" }, item?.reason || ""),
          item?.fixTip ? el("div", { class: "wd-light-tip" }, `建议：${item.fixTip}`) : null
        ))
      ),
      el("div", { class: "wd-calibrate-bar" },
        el("span", { style: { fontWeight: "600", fontSize: "12.5px", whiteSpace: "nowrap" } }, "💬 一句话调教"),
        el("div", { style: { flex: "1" } }, fbIn),
        calBtn
      )
    ));
  };

  const renderMain = () => {
    clear(mainEl);
    if (st.mode === "templates") {
      renderTemplatesView();
      return;
    }
    if (st.mode === "create") {
      renderCreateBlankView();
      return;
    }
    const w = selectedWriter();
    if (!w) {
      renderTemplatesView();
      return;
    }

    const isMounted = Boolean(st.activeSkillId && w.skillId === st.activeSkillId);
    const mountBtn = typeof opts.onSelectWriter === "function"
      ? el("button", {
          type: "button",
          class: "btn btn-sm" + (isMounted ? "" : " btn-primary"),
          onClick: () => {
            st.activeSkillId = isMounted ? "" : w.skillId;
            opts.onSelectWriter(isMounted ? null : w);
            inkFeedback(isMounted ? "已取消当前主笔" : `已切换主笔：${w.name}`, { icon: "check" });
            renderAll();
          },
        }, isMounted ? "✓ 当前文章主笔（点击取消）" : "🎯 设为文章主笔")
      : null;

    const delBtn = el("button", {
      type: "button",
      class: "btn btn-sm",
      title: "删除此写作分身及同步的 Skill",
      onClick: async () => {
        if (!window.confirm(`确认删除写作分身「${w.name}」？已同步的 Skill 也会一并移除。`)) return;
        try {
          await api("DELETE", `/api/writers/${encodeURIComponent(w.id)}`);
          if (st.activeSkillId === w.skillId) {
            st.activeSkillId = "";
            opts.onSelectWriter?.(null);
          }
          st.writers = st.writers.filter((x) => x.id !== w.id);
          st.selectedId = st.writers[0]?.id || "";
          st.samples = [];
          if (!st.selectedId) st.mode = "templates";
          else await loadDetail(st.selectedId);
          notifyChanged();
          renderAll();
        } catch (e) { toast(e?.message || "删除失败"); }
      },
    }, "🗑");

    mainEl.appendChild(el("div", { class: "wd-pane-head" },
      el("div", { class: "col", style: { gap: "3px", minWidth: "0" } },
        el("div", { class: "row", style: { gap: "7px", alignItems: "center", flexWrap: "wrap" } },
          el("h3", { style: { margin: 0, fontSize: "16px" } }, w.name),
          el("span", { class: "badge" }, PLATFORM_LABELS[w.platform] || w.platform),
          el("span", { class: "badge badge-accent mono" }, `v${w.version || 1}`)
        ),
        w.lastChangelog ? el("span", { class: "muted", style: { fontSize: "11.5px" } }, `最近更新：${w.lastChangelog}`) : null
      ),
      el("div", { class: "row", style: { gap: "6px", flexShrink: "0" } }, mountBtn, delBtn)
    ));

    mainEl.appendChild(el("div", { class: "wd-tabs" },
      ...[
        ["samples", `📥 喂料与蒸馏 (${(w.positiveCount || 0) + (w.negativeCount || 0)})`],
        ["rules", "📜 规则配方 & SKILL.md"],
        ["audition", "🧪 300 字试写验货"],
      ].map(([k, lbl]) => el("button", {
        type: "button",
        class: "wd-tab" + (st.tab === k ? " is-active" : ""),
        onClick: () => { st.tab = k; renderMain(); },
      }, lbl))
    ));

    if (st.tab === "samples") renderSamplesTab(w);
    else if (st.tab === "rules") renderRulesTab(w);
    else renderAuditionTab(w);
  };

  const renderAll = () => {
    renderSidebar();
    renderMain();
  };

  showModal("🎭 写作分身工坊（文风蒸馏 · 白盒 SKILL.md）", root, [
    el("button", { type: "button", class: "btn", onClick: closeModal }, "关闭"),
  ], { className: "modal-writer-distiller" });

  await loadList();
  renderAll();
}
