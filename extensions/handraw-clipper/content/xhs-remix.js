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
function readMetricText(root, selectors) {
  for (const sel of selectors) {
    const el = root.querySelector(sel);
    const txt = el?.innerText?.trim() || "";
    if (txt && /[0-9]/.test(txt)) return txt;
  }
  return "";
}
function readLoadedNote(root) {
  const note = remember(root);
  const images = [...new Set([...note.bySrc.values()].sort((a,b)=>a.order-b.order).map(i=>i.data))];
  const authorName = root.querySelector(".author-wrapper .username, .author .name, .user-name, .nickname")?.innerText?.trim() || "";
  const likes = readMetricText(root, [".like-wrapper .count", ".engage-bar .like-wrapper span.count", "[class*='like'] .count"]);
  const collects = readMetricText(root, [".collect-wrapper .count", ".engage-bar .collect-wrapper span.count", "[class*='collect'] .count"]);
  const comments = readMetricText(root, [".chat-wrapper .count", ".engage-bar .chat-wrapper span.count", "[class*='comment'] .count"]);
  const noteId = root.dataset.noteId || (location.pathname.match(/\/(?:explore|discovery\/item)\/([A-Za-z0-9]+)/)?.[1] || "");
  return {
    title: note.title || document.title,
    text: root.querySelector("#detail-desc,.desc")?.innerText?.slice(0,3000) || "",
    sourceUrl: location.href,
    noteId,
    authorName,
    likes,
    collects,
    comments,
    images,
    total: Math.max(note.total, images.length),
    blocked: note.failed.size > 0,
    truncated: !!note.truncated,
  };
}

const host = document.createElement("div");
host.style.cssText = "position:fixed;right:24px;bottom:96px;z-index:2147483646";
const shadow = host.attachShadow({mode:"closed"});
const bar = document.createElement("div");
bar.style.cssText = "display:inline-flex;align-items:center;border-radius:24px;overflow:hidden;border:1px solid #ffffff60;box-shadow:0 4px 18px #43200d35;background:#a73521";
const button = document.createElement("button");
button.title = "将标题、正文、社媒数据和已加载图片发送到本机进行灵感复刻。";
button.type = "button";
button.style.cssText = "cursor:pointer;background:transparent;color:#fffaf2;border:none;padding:11px 16px;font:600 14px system-ui";
const label = "✦ 灵感复刻";
button.textContent = label;
const divider = document.createElement("span");
divider.style.cssText = "width:1px;height:20px;background:#ffffff45";
const saveBtn = document.createElement("button");
saveBtn.title = "静默将当前笔记图片、标题描述和赞/藏/评社媒数据收藏到本机手绘风「爆款」库，不打断浏览";
saveBtn.type = "button";
saveBtn.style.cssText = "cursor:pointer;background:#8c2817;color:#fffaf2;border:none;padding:11px 14px;font:600 13.5px system-ui";
const saveLabel = "🔥 收藏";
saveBtn.textContent = saveLabel;
bar.append(button, divider, saveBtn);
shadow.append(bar);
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

async function waitLoadedImages(root) {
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
}

button.onclick = async e => {
  if (!e.isTrusted || button.disabled) return;
  const root = activeNote();
  if (!root) return;
  button.disabled = true;
  button.textContent = "正在打开手绘风…";
  try {
    await waitLoadedImages(root);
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

saveBtn.onclick = async e => {
  if (!e.isTrusted || saveBtn.disabled) return;
  const root = activeNote();
  if (!root) return;
  saveBtn.disabled = true;
  saveBtn.textContent = "收藏中…";
  try {
    await waitLoadedImages(root);
    if (activeNote() !== root) return;
    const note = readLoadedNote(root);
    if (!note) return;
    const hasVideo = Boolean(root.querySelector("video"));
    const res = await chrome.runtime.sendMessage({
      type: "viralClip",
      payload: {
        platform: "xiaohongshu",
        contentType: hasVideo ? "video" : "note",
        title: note.title,
        summary: note.text.slice(0, 240),
        rawText: note.text,
        sourceUrl: note.sourceUrl,
        authorName: note.authorName,
        likes: note.likes,
        collects: note.collects,
        comments: note.comments,
        imageCount: note.total,
        images: note.images.slice(0, 24),
        ingestMode: "clipper",
      },
    });
    saveBtn.textContent = res?.ok ? (res.merged ? "✓ 已更新" : "✓ 已收藏") : (res?.offline ? "客户端未开" : (res?.error || "收藏失败"));
  } catch {
    saveBtn.textContent = "收藏失败";
  } finally {
    setTimeout(()=>{saveBtn.textContent=saveLabel;saveBtn.disabled=false;}, 2200);
  }
};
})();
