(() => {
// This function runs in the active tab. Never load an image or advance the carousel.
function readLoadedNote(root) {
  if (!root) return null;
  const seen = new Set(), images = [];

  let position = 0;
  for (const img of root.querySelectorAll(".swiper-slide img, .media-container img, img.note-slider-img, .note-image img")) {
    if (!img.currentSrc || !img.complete || Math.min(img.naturalWidth, img.naturalHeight) < 160) continue;

    const slide = img.closest(".swiper-slide");
    const order = Number(slide?.dataset.swiperSlideIndex ?? position);
    position++;
    if (seen.has(img.currentSrc) || images.length >= 6 || seen.size >= 18) continue;
    seen.add(img.currentSrc);
    const canvas = document.createElement("canvas");
    const scale = Math.min(1,1440/Math.max(img.naturalWidth,img.naturalHeight));
    canvas.width = img.naturalWidth*scale;
    canvas.height = img.naturalHeight*scale;
    try {
      canvas.getContext("2d").drawImage(img,0,0,canvas.width,canvas.height);
      images.push({order,data:canvas.toDataURL("image/jpeg",.88)});
    } catch { /* Cross-origin pixels are unavailable. No URL fallback. */ }
  }
  return {title:root.querySelector("#detail-title,.title")?.innerText || document.title,
    text:root.querySelector("#detail-desc,.desc")?.innerText?.slice(0,3000) || "", images: images.sort((a,b)=>a.order-b.order).map(i=>i.data), blocked: seen.size > images.length};
}

const host = document.createElement("div");
host.style.cssText = "position:fixed;right:24px;bottom:96px;z-index:2147483646";
const shadow = host.attachShadow({mode:"closed"});
const button = document.createElement("button");
button.title = "将当前笔记的标题、正文和已加载图片发送到本机手绘风";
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
  if (activeNote()) {
    if (!host.isConnected) document.documentElement.append(host);
  } else host.remove();
}
let scheduled = false;
new MutationObserver(()=>{
  if (scheduled) return;
  scheduled=true;
  requestAnimationFrame(()=>{scheduled=false;sync();});
}).observe(document.body,{subtree:true,childList:true});
sync();

button.onclick = async e => {
  if (!e.isTrusted || button.disabled) return;
  const root = activeNote();
  if (!root) return;
  button.disabled = true;
  button.textContent = "正在打开手绘风…";
  try {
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
    setTimeout(()=>{button.textContent=label;button.disabled=false;},3000);
  }
};
})();
