// This function runs in the active tab. Never load an image or advance the carousel.
function readLoadedNote() {
  const root = document.querySelector("#noteContainer, .note-container, .note-detail-mask");
  if (!root) return null;
  const seen = new Set(), images = [];
  let crop = null;
  let position = 0;
  for (const img of root.querySelectorAll(".swiper-slide img, .media-container img, img.note-slider-img, .note-image img")) {
    if (!img.complete || Math.min(img.naturalWidth, img.naturalHeight) < 160) continue;
    const r = img.getBoundingClientRect();
    const slide = img.closest(".swiper-slide");
    const order = Number(slide?.dataset.swiperSlideIndex ?? position);
    position++;
    if (r.width > 120 && r.height > 120 && r.left >= 0 && r.top >= 0 &&
        r.right <= innerWidth && r.bottom <= innerHeight &&
        (!slide || slide.classList.contains("swiper-slide-active") || !root.querySelector(".swiper-slide-active")) &&
        document.elementsFromPoint(r.x+r.width/2,r.y+r.height/2).includes(img)) {
      // Do not include letterboxing or adjacent content.
      let w = r.width, h = r.height;
      if (getComputedStyle(img).objectFit === "contain") {
        const k = Math.min(w/img.naturalWidth,h/img.naturalHeight);
        w = img.naturalWidth*k; h = img.naturalHeight*k;
      }
      crop = {x:(r.x+(r.width-w)/2)/innerWidth,y:(r.y+(r.height-h)/2)/innerHeight,
        w:w/innerWidth,h:h/innerHeight, order};
    }
    if (seen.has(img.currentSrc) || images.length >= 12) continue;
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
    text:root.querySelector("#detail-desc,.desc")?.innerText?.slice(0,3000) || "", images, crop};
}

const byId = id => document.getElementById(id);
const info = byId("note-info");
const panel = byId("remix");
async function start() {
  const [tab] = await chrome.tabs.query({active:true,currentWindow:true});
  if (!/^https:\/\/([\w-]+\.)*xiaohongshu\.com\//i.test(tab?.url)) return;
  panel.hidden = false;
  byId("btn-clip-now").hidden = true;
  const [{result:note}] = await chrome.scripting.executeScript({target:{tabId:tab.id},func:readLoadedNote});
  if (!note) { info.textContent = "请打开一篇图文笔记，再点击灵感捕手。"; return; }
  byId("note-name").textContent = note.title;
  // A short-lived, tab-scoped collection lets users turn pages themselves.
  const noteID = new URL(tab.url).pathname.match(/\/(?:explore|discovery\/item|user\/profile\/[^/]+)\/([a-z0-9]{12,})/i)?.[1];
  const cache = noteID && chrome.storage?.session;
  const key = "xhs-preview-"+tab.id;
  if (cache) {
    const previous = (await cache.get(key))[key];
    if (previous?.id === noteID && Date.now()-previous.time < 600000) {
      for (const item of previous.images) {
        if (!note.images.some(i=>i.order===item.order)) note.images.push(item);
      }
    } else if (previous) await cache.remove(key);
  }
  const selected = new Set();
  function render() {
    const list = byId("note-images");
    list.replaceChildren();
    for (const {data,order} of note.images.sort((a,b)=>a.order-b.order)) {
      const btn = document.createElement("button"), img = new Image();
      img.src = data;
      img.alt = "参考图 " + (order+1);
      btn.append(img);
      btn.setAttribute("aria-pressed",selected.has(data));
      btn.onclick = () => {
        if (selected.has(data)) selected.delete(data); else selected.add(data);
        btn.setAttribute("aria-pressed",selected.has(data));
        update();
      };
      list.append(btn);
    }
    update();
  }
  function update() {
    info.textContent = selected.size ? "已选 "+selected.size+" 张 · 最多 6 张，点击缩略图调整" : "未选中图片。可在客户端粘贴截图或添加本地图片。";
    byId("send-remix").disabled = byId("collect").disabled = !selected.size || selected.size>6;
    if (selected.size>6) info.textContent="最多选择 6 张，请取消部分图片。";
  }
  const c = note.crop;
  if (c && !note.images.some(i=>i.order===c.order) && note.images.length<12) {
    const capture = document.createElement("button");
    capture.className = "btn";
    capture.textContent = "截取当前可见配图";
    info.after(capture);
    capture.onclick = async () => {
      try {
        const [active] = await chrome.tabs.query({active:true,currentWindow:true});
        if (active.id!==tab.id || active.url!==tab.url) throw Error();
        const img = new Image();
        img.src = await chrome.tabs.captureVisibleTab(tab.windowId,{format:"png"});
        await img.decode();
        const canvas = document.createElement("canvas");
        const w=c.w*img.width,h=c.h*img.height,k=Math.min(1,1440/Math.max(w,h));
        canvas.width=w*k; canvas.height=h*k;
        canvas.getContext("2d").drawImage(img,c.x*img.width,c.y*img.height,w,h,0,0,canvas.width,canvas.height);
        const data=canvas.toDataURL("image/jpeg",.88);
        note.images.push({order:c.order,data}); selected.add(data);
        capture.remove(); render();
        info.textContent = "已裁剪，请检查预览后再导入。";
        if (cache) {
          const images = note.images.filter(i=>selected.has(i.data)).slice(0,6);
          try {
            await cache.set({[key]:{id:noteID,time:Date.now(),images}});
            info.textContent = "请检查预览。手动翻页后重新打开插件可追加配图（10 分钟内）。";
          } catch { info.textContent="已裁剪，临时空间不足，请直接导入。"; }
        }
      } catch { info.textContent="无法截取，请在客户端手动粘贴截图。"; }
    };
  }
  note.images.slice(0,6).forEach(i=>selected.add(i.data));
  render();
  byId("strength").oninput = e => byId("strength-value").textContent=e.target.value+"%";
  async function submit(collectOnly) {
    byId("send-remix").disabled = byId("collect").disabled = true;
    try {
      const base = new URL(byId("in-client-url").value);
      const token = byId("in-clip-token").value.trim();
      if (base.protocol!=="http:" || !["127.0.0.1","localhost"].includes(base.hostname) || !token) throw Error();
      const images=note.images.filter(i=>selected.has(i.data)).map(i=>i.data);
      const res = await fetch(base.origin+"/api/inspirations/clip/remix",{
        method:"POST",redirect:"error",credentials:"omit",signal:AbortSignal.timeout(20000),
        headers:{"Content-Type":"application/json","X-Handraw-Clip-Token":token},
        body:JSON.stringify({images,collectOnly,title:note.title,text:note.text,
          strength:Number(byId("strength").value),theme:byId("rewrite").value,suite:byId("suite").checked})
      });
      if (!res.ok) throw Error();
      if (cache) await cache.remove(key).catch(()=>{});
      info.textContent=collectOnly?"已存入本机灵感库":"已发送到手绘风，可在灵感库重新打开。";
    } catch {
      update();
      info.textContent="导入失败，请检查本机客户端版本和配对。未转存云端。";
    }
  }
  byId("collect").onclick=()=>submit(true);
  byId("send-remix").onclick=()=>submit(false);
}
start().catch(()=>{info.textContent="请重新打开笔记或手动粘贴配图。";});
