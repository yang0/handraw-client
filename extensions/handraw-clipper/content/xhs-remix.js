(() => {
// Virtual slides are recycled. Keep only the current note's already rendered
// pixels in memory; neither URLs nor pixels leave this tab until a trusted click.
const limit = 36;
let current;
function remember(root) {
  const title = root.querySelector("#detail-title,.title")?.innerText || "";
  const key = location.pathname + ":" + (root.dataset.noteId || "");
  if (!current || current.key !== key || (title && current.title && title !== current.title)) {
    current = {key, title, bySrc:new Map(), failed:new Set(), total:0, bytes:0};
  }
  const note = current;
  if (title) note.title = title;
  const counter = root.querySelector(".swiper-pagination-total,.fraction,.swiper-pagination-fraction,.note-image-count");
  const count = counter?.innerText?.trim().match(/(?:^|\/\s*)(\d+)$/)?.[1];
  const indicated = Number(count || root.querySelectorAll(".swiper-pagination-bullet").length);
  if (indicated > 0 && indicated < 1000) note.total = Math.max(note.total, indicated);
  const slides = root.querySelectorAll(".swiper-slide:not(.swiper-slide-duplicate)");
  if (slides.length > 1) note.total = Math.max(note.total, slides.length);
  const candidates = root.querySelectorAll(".swiper-slide img, .media-container img, img.note-slider-img, .note-image img, .note-slider img, .img-container img");
  for (const img of candidates) {
    const src = img.currentSrc;
    if (!src || !img.complete || Math.min(img.naturalWidth,img.naturalHeight)<160 ||
        img.closest(".comments-container,.comment-item,.avatar,.recommend-container")) continue;
    const slide = img.closest(".swiper-slide");
    const index = slide?.getAttribute("data-swiper-slide-index") ?? slide?.getAttribute("data-index");
    const order = index !== null && index !== undefined && /^\d+$/.test(index) ? Number(index) : null;
    if (order !== null) note.total = Math.max(note.total,order+1);
    if (note.bySrc.has(src) || note.failed.has(src)) continue;
    if (note.bySrc.size >= limit || note.bytes > 42*1024*1024) {
      note.truncated = true;
      break;
    }
    const canvas = document.createElement("canvas");
    const scale = Math.min(1,1440/Math.max(img.naturalWidth,img.naturalHeight));
    canvas.width = img.naturalWidth*scale;
    canvas.height = img.naturalHeight*scale;
    try {
      canvas.getContext("2d").drawImage(img,0,0,canvas.width,canvas.height);
      const data = canvas.toDataURL("image/jpeg",.88);
      if (!data.startsWith("data:image/jpeg;")) continue;
      note.bySrc.set(src,{order:order ?? note.bySrc.size,data});
      note.bytes += data.length;
    } catch { note.failed.add(src); }
    finally { canvas.width=canvas.height=0; }
  }
  return note;
}
function readLoadedNote(root) {
  const note = remember(root);
  const images = [...new Set([...note.bySrc.values()].sort((a,b)=>a.order-b.order).map(i=>i.data))];
  return {title:note.title || document.title,
    text:root.querySelector("#detail-desc,.desc")?.innerText?.slice(0,3000) || "",
    images,total:Math.max(note.total,images.length),blocked:note.failed.size>0,truncated:!!note.truncated};
}

const host = document.createElement("div");
host.style.cssText = "position:fixed;right:24px;bottom:96px;z-index:2147483646";
const shadow = host.attachShadow({mode:"closed"});
const button = document.createElement("button");
button.title = "将标题、正文和已加载图片发送到本机。图片不全时请先手动翻看，再点击复刻。";
button.type = "button";
button.style.cssText = "cursor:pointer;background:#a73521;color:#fffaf2;border:1px solid #ffffff60;border-radius:24px;padding:11px 18px;font:600 14px system-ui;box-shadow:0 4px 18px #43200d35";
const label = "✦ 灵感复刻";
button.textContent = label;
shadow.append(button);
function activeNote() {
  return [...document.querySelectorAll("#noteContainer, .note-container, .note-detail-mask")]
    .find(n=>n.getClientRects().length && n.querySelector("#detail-title,#detail-desc,.swiper-slide img,.note-slider-img"));
}
function sync() {
  const root = activeNote();
  if (root) {
    const note = remember(root);
    if (!button.disabled) button.textContent = label+" · "+note.bySrc.size+(note.total>note.bySrc.size?"/"+note.total:"")+" 张";
    if (!host.isConnected) document.documentElement.append(host);
  } else { current=null; host.remove(); }
}
let scheduled = false;
function schedule(){
  if (scheduled) return;
  scheduled=true;
  requestAnimationFrame(()=>{scheduled=false;sync();});
}
new MutationObserver(schedule).observe(document.body,{subtree:true,childList:true});
document.addEventListener("load",e=>{if(e.target instanceof HTMLImageElement) schedule();},true);
window.addEventListener("pagehide",()=>{current=null;});
window.addEventListener("pageshow",schedule);
sync();

button.onclick = async e => {
  if (!e.isTrusted || button.disabled) return;
  const root = activeNote();
  if (!root) return;
  button.disabled = true;
  button.textContent = "正在打开手绘风…";
  try {
    // Allow requests already in flight to finish without triggering lazy loads.
    const pending = [...root.querySelectorAll(".swiper-slide img, .media-container img, img.note-slider-img")]
      .filter(img=>img.currentSrc && !img.complete);
    if (pending.length) {
      const controller = new AbortController();
      await Promise.race([
        Promise.all(pending.map(img=>new Promise(done=>{
          const opts={once:true,signal:controller.signal};
          img.addEventListener("load",done,opts);
          img.addEventListener("error",done,opts);
        }))),
        new Promise(done=>setTimeout(done,1200)),
      ]);
      controller.abort();
    }
    if (activeNote() !== root) return;
    const note = readLoadedNote(root);
    if (!note) return;
    const send = () => chrome.runtime.sendMessage({type:"xhsRemix",note});
    let result = await send();
    if (result?.offline) {
      location.href="handraw://studio";
      for (const delay of [2800,2500,3500]) {
        await new Promise(resolve=>setTimeout(resolve,delay));
        result=await send();
        if (!result?.offline) break;
      }
    }
    button.textContent = result?.ok ? "已发送到手绘风" : result?.error || "请先打开手绘风再试";
  } catch {
    button.textContent = "请刷新笔记页面后重试";
  } finally {
    setTimeout(()=>{button.textContent=label;button.disabled=false;sync();},1800);
  }
};
})();
