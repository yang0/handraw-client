import { el, showModal } from "../api.js";

// Resume never requires current artwork. Rebuild starts a separate preflight.
export function chooseComicContinuation({ title, changed, action, cancel, resume, rebuild }) {
  const choice = (label, note, run, icon) => {
    const btn = action(label, run);
    btn.className = "ns-comic-choice";
    btn.replaceChildren(el("span", { "aria-hidden": "true" }, icon),
      el("div", null, el("strong", null, label), el("small", null, note)), el("i", { "aria-hidden": "true" }, "›"));
    btn.setAttribute("aria-label", label);
    return btn;
  };
  return showModal("继续制作漫画", el("div", { class: "ns-comic-choices" },
    el("strong", null, title || "本章", changed ? " · 改写稿已更新" : ""),
    choice("继续原画布", "从上次进度继续，保留画布内的稿件、造型、分镜和已出图片。", resume, "↗"),
    choice("用最新资产新建", "读取最新改写稿、画风、角色造型、音色和试听，重新规划分镜。", rebuild, "＋"),
    el("small", null, "新建后本章会关联新画布，原画布仍可在画布列表打开。")
  ), [cancel], { className: "ns-preflight-modal" });
}
