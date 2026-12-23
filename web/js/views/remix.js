import { SAVE_SHORTCUT_HINT, api, el, clear, localImg, registerSaveShortcut, toast, openURL, viralVideoSrc } from "../api.js";
import { openMediaLightbox } from "../lightbox.js";
import { createTextModelPicker } from "../skills-ui.js";
import { bindPageImagePaste, importTempReferenceFile } from "./ref-picker.js";
import { ensureYouTubeLocalVideo } from "../yt-ejs-solver.js";

const REMIX_AUTO_SAVE_VIRAL_KEY = "handraw_remix_auto_save_viral";
function getAutoSaveViralPref() {
  try { return localStorage.getItem(REMIX_AUTO_SAVE_VIRAL_KEY) === "1"; } catch { return false; }
}
function setAutoSaveViralPref(v) {
  try { localStorage.setItem(REMIX_AUTO_SAVE_VIRAL_KEY, v ? "1" : "0"); } catch {}
}
function fmtRemixMetric(n) {
  const v = Number(n || 0);
  if (!v) return "";
  if (v >= 10000) return (v / 10000).toFixed(1).replace(/\.0$/, "") + "万";
  if (v >= 1000) return (v / 1000).toFixed(1).replace(/\.0$/, "") + "k";
  return String(v);
}

function suggestRemixStyleName(plan, d) {
  const raw = String(plan?.title || d?.title || "").trim();
  const cleaned = raw
    .replace(/#[^\s#]+/g, "")
    .replace(/^[\s【\[「『（(《]+/, "")
    .replace(/[\s】\]」』）)》!！?？。.,，:：-]+$/, "")
    .trim();
  if (cleaned) {
    const chars = Array.from(cleaned);
    return chars.length > 18 ? chars.slice(0, 18).join("") : cleaned;
  }
  const now = new Date();
  const mm = String(now.getMonth() + 1).padStart(2, "0");
  const dd = String(now.getDate()).padStart(2, "0");
  return `复刻画风 ${mm}-${dd}`;
}

function fmtVideoTime(sec) {
  const s = Math.max(0, Number(sec) || 0);
  const mins = Math.floor(s / 60);
  const rem = Math.floor(s % 60);
  return `${String(mins).padStart(2, "0")}:${String(rem).padStart(2, "0")}`;
}

let draft;
function newDraft(rawNote) {
  const note = rawNote && typeof rawNote === "object" ? rawNote : {};
  const images = [...new Set(note.refs || [])];
  const rawVideo = String(note.videoPath || note.videoUrl || "").trim();
  return { ...note, images, selected: new Set(images.slice(0,20)), strength:note.strength || 65,
    count:Math.min(20,images.length || 1), characters:"auto", request:"", plan:null,
    prevPlan:null, refineText:"", refineStatus:"", refineError:false, refineModelRef:"",
    saveAsStyle:true, styleName:"", savedStyleDocId:"", savedStyleNumber:"",
    savedViralId: note.viralId || "",
    videoSrc: rawVideo ? viralVideoSrc(rawVideo) : "",
    videoName: note.videoName || "",
    videoBlobUrl: "",
    videoCollapsed: false,
    autoFrameCount: 6,
    frameMeta: {},
    ytVideoLoading: false,
    ytVideoStage: "",
    ytVideoError: "",
    ytVideoAutoTried: false };
}
const REFINE_PRESETS = [
  { label:"✍ 文案更口语真诚", prompt:"保持分镜画面和视觉设定不变，把新标题与改写正文改得更口语真诚、有生活温度，去掉说教感和 AI 腔" },
  { label:"✨ 标题更抓人", prompt:"只优化新标题与正文开头两句，增强好奇心或反差感，保留正文核心观点和全部分镜" },
  { label:"🎨 画面更简洁留白", prompt:"保留各页核心主体与叙事，精简全套视觉设定与每页画面描述，增加呼吸感和留白，文案不变" },
  { label:"💬 减少图中文字", prompt:"保留每页画面构图，精简或清空内页「画面文字」，仅保留封面简洁标题文字" },
];
const clonePlan = (p) => (p ? JSON.parse(JSON.stringify(p)) : null);
const button = (label,fn,primary=false) => el("button",{type:"button",class:primary?"btn btn-primary":"btn",onClick:fn},label);
const field = (label,control) => el("label",{class:"rm-field"},el("span",null,label),control);
function edit(obj,key,label,rows=1,changed=()=>{}) {
  const node = el(rows===1?"input":"textarea",{class:"input",rows,"aria-label":label,
    onInput:e=>{obj[key]=e.target.value;changed();}});
  node.value=obj[key] || "";
  return field(label,node);
}
function choice(data,key,label,options,changed) {
  const node=el("select",{class:"input","aria-label":label,onChange:e=>{
    data[key]=typeof data[key]==="number"?Number(e.target.value):e.target.value;
    changed();
  }},...options.map(([v,t])=>el("option",{value:v},t)));
  node.value=String(data[key]);
  return field(label,node);
}

export async function renderRemix(root,ctx,params={}) {
  let incomingNote = params.note || undefined;
  if (!incomingNote && params.fromViral) {
    const taken = await api("POST", "/api/remix/take", {}).catch(() => null);
    if (taken?.note) incomingNote = taken.note;
  }
  if (!root.isConnected) return;
  if (incomingNote || !draft) draft = newDraft(incomingNote);
  const d=draft;
  const page=el("section",{class:"rm-page"});
  root.append(page);
  const models=await api("GET","/api/models").catch(()=>({}));
  if(!root.isConnected)return;
  const left=el("fieldset",{class:"rm-panel"}), right=el("section",{class:"rm-panel rm-result"});
  const grid=el("div",{class:"rm-images"}), counter=el("span",{class:"muted"});
  const status=el("div",{class:"rm-status",role:"status"});
  const analyze=button("读图并生成方案",run,true);
  const picker=createTextModelPicker(models,d.modelRef||models.defaultVisionModel||"site:auto","vision",
    ref=>{d.modelRef=ref;invalidate();},{ariaLabel:"识图模型",className:"hm-trigger-sm"});
  d.modelRef=picker.value;
  const refinePicker=createTextModelPicker(models,d.refineModelRef||models.defaultTextModel||"site:auto","text",
    ref=>{d.refineModelRef=ref;},{ariaLabel:"精修文本模型",className:"hm-trigger-sm"});
  d.refineModelRef=refinePicker.value;
  let isRefining=false;
  function invalidate(){
    d.revision=(d.revision||0)+1;
    if(d.plan){ d.plan=null; d.prevPlan=null; d.refineStatus=""; d.refineError=false; renderPlan(); }
    status.textContent="";
  }
  function renderPlan(){
    clear(right);
    const plan=d.plan;
    if(!plan){
      right.append(el("h2",null,"出图方案"),el("div",{class:"rm-empty"},
        el("strong",null,"先读图，再决定怎么画"),
        el("p",null,"在左侧选图并填写改写要求。分析后可编辑统一画风、角色设定、每页画面和笔记文案。"),
        el("p",{class:"muted"},"确认方案后才进入生图工作台。原图只用于视觉分析，不作为生图参考图。")));
      return;
    }
    const cast=plan.characters ||= [];
    plan.tagLine ??= (plan.tags||[]).join(" ");
    const undoBtn = d.prevPlan ? el("button",{type:"button",class:"btn btn-sm rm-undo-btn",disabled:isRefining,
      title:"回退到上一次 AI 精修前的方案与文案",onClick:()=>{
        d.plan=clonePlan(d.prevPlan);
        d.prevPlan=null;
        d.refineStatus="已恢复到上次精修前的方案";
        d.refineError=false;
        renderPlan();
      }},"↩ 撤销上次精修") : null;

    const refineInput=el("textarea",{class:"input rm-refine-input",rows:2,disabled:isRefining,
      "aria-label":"AI 修改建议",
      placeholder:"说说你想怎么改？如：标题更有悬念、第 2 页换成咖啡桌俯拍、正文去掉说教感…（Ctrl+Enter 提交）",
      onInput:e=>{d.refineText=e.target.value;}});
    refineInput.value=d.refineText||"";
    const refineBtn=el("button",{type:"button",class:"btn btn-primary rm-refine-submit",disabled:isRefining,
      onClick:()=>refinePlan()},"✨ AI 精修方案");
    refineInput.addEventListener("keydown",e=>{
      if((e.ctrlKey||e.metaKey)&&e.key==="Enter"){e.preventDefault();refinePlan();}
    });
    async function refinePlan(){
      const instruction=(refineInput.value||"").trim();
      if(!instruction){refineInput.focus();return toast("请先输入或点选一条修改建议");}
      if(isRefining||!d.plan)return;
      isRefining=true;
      d.refineText=instruction;
      d.refineStatus="";
      d.refineError=false;
      const rev=d.revision;
      const snapshot={
        summary:d.plan.summary||"",style:d.plan.style||"",characters:[...(d.plan.characters||[])],
        pages:(d.plan.pages||[]).map(p=>({title:p.title||"",subject:p.subject||"",copy:p.copy||"",cast:[...(p.cast||[])]})),
        title:d.plan.title||"",content:d.plan.content||"",
        tags:String(d.plan.tagLine ?? (d.plan.tags||[]).join(" ")).split(/[\s,，#＃]+/).filter(Boolean),
      };
      refineBtn.textContent="✨ 精修中…";
      refineBtn.disabled=true;
      refineInput.disabled=true;
      try{
        const next=await api("POST","/api/remix/refine",{
          plan:snapshot,instruction,characters:d.characters||"auto",
          modelRef:d.refineModelRef==="site:auto"?"site:text":d.refineModelRef,
        });
        if(rev!==d.revision||draft!==d)return;
        d.prevPlan=clonePlan(snapshot);
        d.plan=next;
        d.refineText="";
        d.refineError=false;
        d.refineStatus=next.summary ? `✓ ${next.summary}` : "✓ 已按建议完成精修";
        renderPlan();
        toast("✓ 已按你的建议完成 AI 精修");
      }catch(e){
        if(rev!==d.revision||draft!==d)return;
        d.refineError=true;
        d.refineStatus=e?.message||"精修失败，请更换模型或稍后重试";
        renderPlan();
      }finally{
        isRefining=false;
      }
    }

    const refineBox=el("section",{class:"rm-refine"+(isRefining?" is-busy":""),"aria-label":"AI 辅助修改方案与文案"},
      el("div",{class:"rm-refine-head"},
        el("div",{class:"rm-refine-title-group"},
          el("strong",null,"✨ AI 辅助精修"),
          el("span",{class:"muted"},"输入建议，智能修正分镜、画风或正文")),
        refinePicker.el),
      el("div",{class:"rm-refine-chips"},
        ...REFINE_PRESETS.map(p=>el("button",{type:"button",class:"rm-refine-chip",disabled:isRefining,
          onClick:()=>{
            const cur=(refineInput.value||"").trim();
            refineInput.value=cur?(cur.includes(p.prompt)?cur:`${cur}；${p.prompt}`):p.prompt;
            d.refineText=refineInput.value;
            refineInput.focus();
          }},p.label))),
      el("div",{class:"rm-refine-row"},refineInput,refineBtn),
      d.refineStatus?el("div",{class:"rm-refine-note"+(d.refineError?" is-error":""),role:"status"},d.refineStatus):null
    );

    const leadImg = d.images.find(p => d.selected.has(p)) || d.images[0] || "";
    if (!d.styleName) d.styleName = suggestRemixStyleName(plan, d);
    const styleNameIn = el("input", {
      type: "text",
      class: "input rm-style-name-in",
      placeholder: "输入自建画风名称",
      "aria-label": "自建画风名称",
      value: d.styleName,
      disabled: !d.saveAsStyle,
      onInput: (e) => { d.styleName = e.target.value; },
    });
    const styleSaveMeta = el("div", { class: "rm-style-save-meta" + (d.saveAsStyle ? "" : " is-off") },
      leadImg ? el("img", { class: "rm-style-save-thumb", src: localImg(leadImg, 96), alt: "临时封面", title: "先以参考图作临时封面，生成首图后自动替换为你的成图" }) : null,
      styleNameIn,
      d.savedStyleNumber ? el("span", { class: "rm-style-saved-tag" }, `✓ ${d.savedStyleNumber}`) : null
    );
    const saveStyleChk = el("input", {
      type: "checkbox",
      checked: Boolean(d.saveAsStyle),
      onChange: (e) => {
        d.saveAsStyle = Boolean(e.target.checked);
        styleNameIn.disabled = !d.saveAsStyle;
        styleSaveMeta.classList.toggle("is-off", !d.saveAsStyle);
      },
    });
    const styleSaveBar = el("div", { class: "rm-style-save" },
      el("label", { class: "rm-style-save-toggle" },
        saveStyleChk,
        el("span", null, "确认时存入「自建画风」")
      ),
      styleSaveMeta
    );

    right.append(
      el("div",{class:"rm-head-bar"},el("h2",null,"出图方案 · "+plan.pages.length+" 页"),undoBtn),
      refineBox,
      ...(plan.warnings||[]).map(text=>el("p",{class:"rm-summary",role:"alert",style:{color:"var(--accent)"}},text)),
      ...(plan.summary?[el("p",{class:"rm-summary"},plan.summary)]:[]),
      edit(plan,"style","全套视觉设定",3),
      styleSaveBar);
    function renderCast(){
      const box=el("section",{class:"rm-cast"});
      box.append(el("strong",null,cast.length?"固定角色 · "+cast.length+" 位":"不固定角色"),
        el("p",{class:"muted"},cast.length?"只在勾选出镜的页面写入对应角色特征。":"每页独立安排主体，整套沿用统一画风。"));
      cast.forEach((_,i)=>{
        box.append(edit(cast,i,"角色 "+(i+1)+" · 名称与固定特征",3),button("移除此角色",()=>{
          cast.splice(i,1);
          for(const p of plan.pages)p.cast=(p.cast||[]).filter(n=>n!==i+1).map(n=>n>i+1?n-1:n);
          renderPlan();
        }));
      });
      if(d.characters!=="off")box.append(button("＋ 添加固定角色",()=>{cast.push("");renderPlan();}));
      right.append(box);
    }
    renderCast();
    plan.pages.forEach((p,i)=>{
      p.cast ||= [];
      const row=el("section",{class:"rm-slide"},el("strong",null,"第 "+(i+1)+" 页"),
        edit(p,"title","页标题"),edit(p,"subject","画面描述",4),edit(p,"copy","画面文字",2));
      if(cast.length)row.append(el("div",{class:"rm-line"},"出镜",
        ...cast.map((_,idx)=>el("label",null,el("input",{type:"checkbox",checked:p.cast.includes(idx+1),
          onChange:e=>{p.cast=e.target.checked?[...p.cast,idx+1]:p.cast.filter(n=>n!==idx+1);}})," 角色 "+(idx+1)))));
      right.append(row);
    });
    plan.tagLine ??= (plan.tags||[]).join(" ");
    const confirmBtn = button("确认方案，进入生图工作台 →",async ()=>{
        if(!plan.style.trim()||plan.pages.some(p=>!p.subject.trim())||!plan.title.trim()||!plan.content.trim())return toast("请补全画面、视觉设定和笔记文案");
        if(d.characters==="fixed"&&!cast.length)return toast("请添加固定角色，或切换为不固定");
        if(cast.some((v,i)=>!v.trim()||!plan.pages.some(p=>p.cast.includes(i+1))))return toast("请补全角色特征，并至少勾选一个出镜页");
        confirmBtn.disabled = true;
        try {
          let savedStyleMeta = null;
          if (d.saveAsStyle) {
            savedStyleMeta = await saveRemixStyleToMine(plan, leadImg);
          }
          if (getAutoSaveViralPref()) {
            await saveCurrentToViral({ silent: true });
          }
          const pages=plan.pages.map(p=>({title:p.title,subject:p.subject,copy:p.copy,
            characterGuide:p.cast.map(n=>"角色 "+n+"："+cast[n-1]).join("\n")}));
          ctx.go("create",{preparedRemix:{pages,style:plan.style,title:plan.title,content:plan.content,
            tags:plan.tagLine.split(/[\s,，#＃]+/).filter(Boolean),
            savedStyle:savedStyleMeta}});
        } finally {
          confirmBtn.disabled = false;
        }
      },true);
    right.append(el("h2",null,"笔记文案"),edit(plan,"title","新标题"),edit(plan,"content","改写正文",6),
      edit(plan,"tagLine","话题 · 空格分隔"),confirmBtn);
  }
  async function saveRemixStyleToMine(plan, leadImg) {
    const traits = String(plan?.style || "").trim();
    if (!traits) return false;
    const name = String(d.styleName || "").trim() || suggestRemixStyleName(plan, d);
    try {
      const res = await api("POST", "/api/mine/styles", {
        docId: d.savedStyleDocId || "",
        number: d.savedStyleNumber || "",
        name,
        description: traits,
        traits,
        traitsEn: traits,
        image: leadImg || "",
        images: leadImg ? [leadImg] : [],
      });
      const st = res?.style || {};
      if (res?.docId) d.savedStyleDocId = res.docId;
      if (st.number) d.savedStyleNumber = st.number;
      window.dispatchEvent(new CustomEvent("handraw:custom-resource-saved", { detail: { kind: "style", item: st } }));
      toast(`✓ 已存入自建画风「${name}」${st.number ? `（${st.number}）` : ""}，首图生成后将自动替换封面`);
      return {
        docId: res?.docId || d.savedStyleDocId || "",
        number: st.number || d.savedStyleNumber || "",
        name,
        traits,
        coverReplaced: false,
      };
    } catch (e) {
      toast("自建画风保存未成功：" + (e?.message || "可稍后在我的画风中手动添加"));
      return null;
    }
  }
  let savingViral = false;
  let saveViralBtn = null;
  async function saveCurrentToViral({ silent = false } = {}) {
    if (savingViral) return false;
    if (!d.images.length && !String(d.title || "").trim() && !String(d.text || "").trim()) {
      if (!silent) toast("请先导入图片或填写笔记内容再收藏");
      return false;
    }
    savingViral = true;
    if (saveViralBtn) {
      saveViralBtn.disabled = true;
      saveViralBtn.textContent = "收藏中…";
    }
    try {
      const m = d.metrics && typeof d.metrics === "object" ? d.metrics : {};
      const payload = {
        platform: d.platform || "xiaohongshu",
        contentType: d.contentType || (d.videoSrc || d.videoPath || d.videoUrl ? "video" : "note"),
        title: String(d.title || "").trim() || "小红书笔记",
        summary: String(d.text || "").trim().slice(0, 220),
        rawText: String(d.text || "").trim(),
        sourceUrl: String(d.sourceUrl || "").trim(),
        authorName: String(d.authorName || "").trim(),
        authorHandle: String(d.authorHandle || "").trim(),
        localImagePaths: d.images.slice(0, 24),
        ingestMode: "remix",
        metrics: {
          views: Number(m.views || 0),
          likes: Number(m.likes || 0),
          collects: Number(m.collects || 0),
          comments: Number(m.comments || 0),
          shares: Number(m.shares || 0),
          imageCount: Math.max(Number(m.imageCount || 0), d.images.length),
          metricSource: m.metricSource || "clipper",
        },
      };
      if (d.plan) {
        payload.analysis = {
          whyItWorked: d.plan.summary || "",
          visualStyleNotes: d.plan.style || "",
          remixPages: (d.plan.pages || []).map((p, idx) => `第 ${idx + 1} 页 ${p.title || ""}：${p.subject || ""}`.trim()),
          titleTemplates: d.plan.title ? [d.plan.title] : [],
        };
      }
      const res = await api("POST", "/api/viral", payload);
      d.savedViralId = res?.item?.id || d.savedViralId || "saved";
      if (saveViralBtn) saveViralBtn.textContent = d.plan ? "✓ 已更新到爆款库" : "✓ 已收藏到爆款库";
      if (!silent) toast(d.plan ? "✓ 已连同原图、社媒数据与读图方案收藏到爆款库" : "✓ 已将原图、描述与社媒数据收藏到爆款库");
      return true;
    } catch (e) {
      if (saveViralBtn) saveViralBtn.textContent = "🔥 收藏到爆款库";
      if (!silent) toast(e?.message || "收藏失败");
      return false;
    } finally {
      savingViral = false;
      if (saveViralBtn) saveViralBtn.disabled = false;
    }
  }
  async function run(){
    const paths=d.images.filter(p=>d.selected.has(p));
    if(!paths.length)return toast("请先选择要分析的图片");
    left.disabled=true;
    const revision=d.revision;
    status.textContent="正在分析 "+paths.length+" 张图并改写文案…";
    try {
      const plan=await api("POST","/api/remix/plan",{paths,title:d.title||"",text:d.text||"",
        request:d.request,strength:d.strength,count:d.count,characters:d.characters,modelRef:d.modelRef==="site:auto"?"site:vision":d.modelRef});
      if(revision!==d.revision||draft!==d)return;
      d.plan=plan;
      d.prevPlan=null;
      d.refineStatus="";
      d.refineError=false;
      renderPlan();
      if (getAutoSaveViralPref()) {
        void saveCurrentToViral({ silent: true });
      }
      status.textContent=plan.warnings?.length ? "已保留可用分镜，请查看方案中的提示。" : "已完成 "+plan.pages.length+" 页方案，请检查并调整。";
      if (right.isConnected) right.scrollIntoView({block:"start"});
    }catch(e){status.textContent=e.message||"识图失败，请更换模型重试";}finally{left.disabled=false;}
  }
  function renderImages(){
    clear(grid);
    counter.textContent="已导入 "+d.images.length+(d.total>d.images.length?" / "+d.total:"")+" 张 · 选中 "+d.selected.size+" 张";
    const lightboxItems = d.images.map((p, idx) => ({
      path: p,
      thumb: p,
      title: d.frameMeta?.[p] ? `视频帧 ${d.frameMeta[p]} · 第 ${idx + 1} 张` : `原图 ${idx + 1}`,
    }));
    d.images.forEach((path,i)=>{
      const selected=d.selected.has(path);
      const frameTs = d.frameMeta?.[path] || "";
      const thumb=el("button",{type:"button","aria-pressed":String(selected),"aria-label":"选择原图 "+(i+1),
        onClick:()=>{
          if(selected)d.selected.delete(path);
          else if(d.selected.size<20)d.selected.add(path);
          else return toast("一次最多分析 20 张原图");
          const scroll=grid.scrollTop;invalidate();renderImages();grid.scrollTop=scroll;
        }},el("img",{src:localImg(path,240),loading:"lazy",alt:"原图 "+(i+1)}),
        el("span",null,(selected?"✓ ":"")+(i+1)+(frameTs ? ` · ${frameTs}` : "")));
      const delBtn = el("button",{type:"button",class:"rm-thumb-del",title:"移除此图","aria-label":"移除原图 "+(i+1),
        onClick:(e)=>{
          e.stopPropagation();
          d.images = d.images.filter((x)=>x!==path);
          d.selected.delete(path);
          if(d.frameMeta) delete d.frameMeta[path];
          invalidate();renderImages();
        }},"×");
      const zoomBtn = el("button",{type:"button",class:"btn",onClick:()=>{
        openMediaLightbox({ items: lightboxItems, index: i, title: "灵感复刻素材" });
      }},"放大");
      grid.append(el("div",{class:"rm-thumb"},thumb,delBtn,zoomBtn));
    });
  }

  // ---------- Video Frame Capture Workbench (#533) ----------
  const videoHost = el("div", { class: "rm-video-host" });
  let activeVideoEl = null;
  let autoCapturing = false;
  let autoCaptureCancel = false;
  let ownedBlobUrl = "";

  function revokeOwnedBlobUrl() {
    if (ownedBlobUrl) {
      try { URL.revokeObjectURL(ownedBlobUrl); } catch {}
      ownedBlobUrl = "";
    }
  }

  function loadLocalVideoFile(file) {
    if (!file || !file.type.startsWith("video/")) return;
    revokeOwnedBlobUrl();
    const blobUrl = URL.createObjectURL(file);
    ownedBlobUrl = blobUrl;
    d.videoSrc = blobUrl;
    d.videoName = file.name || "本地视频";
    d.contentType = "video";
    d.videoCollapsed = false;
    renderVideoWorkbench();
    toast(`🎬 已载入视频「${d.videoName}」，可手动截帧或一键自动抽帧`);
  }

  async function captureFrameFromVideo(videoEl, tsLabel = "") {
    const vw = videoEl?.videoWidth || 0;
    const vh = videoEl?.videoHeight || 0;
    if (!vw || !vh) throw new Error("视频尚未加载出画面，请稍候或先播放一帧");
    const maxEdge = 1440;
    const scale = Math.min(1, maxEdge / Math.max(vw, vh));
    const canvas = document.createElement("canvas");
    canvas.width = Math.max(1, Math.round(vw * scale));
    canvas.height = Math.max(1, Math.round(vh * scale));
    const ctx2d = canvas.getContext("2d");
    if (!ctx2d) throw new Error("无法创建画布上下文");
    ctx2d.drawImage(videoEl, 0, 0, canvas.width, canvas.height);
    const blob = await new Promise((resolve) => canvas.toBlob(resolve, "image/jpeg", 0.90));
    canvas.width = 0;
    canvas.height = 0;
    if (!blob) throw new Error("视频帧导出失败（可能受跨域限制）");
    const safeTag = (tsLabel || fmtVideoTime(videoEl.currentTime)).replace(/[:\s]+/g, "-");
    const file = new File([blob], `frame_${safeTag}_${Date.now()}.jpg`, { type: "image/jpeg" });
    const savedPath = await importTempReferenceFile(file);
    const wasEmpty = d.images.length === 0;
    if (!d.images.includes(savedPath)) d.images.push(savedPath);
    if (d.selected.size < 20) d.selected.add(savedPath);
    d.frameMeta = d.frameMeta || {};
    d.frameMeta[savedPath] = tsLabel || fmtVideoTime(videoEl.currentTime);
    if (wasEmpty) {
      d.count = Math.max(1, d.selected.size);
      const sel = pageCount.querySelector("select");
      if (sel) sel.value = String(d.count);
    }
    invalidate();
    renderImages();
    return savedPath;
  }

  function seekVideoTo(videoEl, targetSec) {
    return new Promise((resolve, reject) => {
      let settled = false;
      const timer = setTimeout(() => {
        if (settled) return;
        settled = true;
        cleanup();
        resolve();
      }, 3500);
      const onSeeked = () => {
        if (settled) return;
        settled = true;
        cleanup();
        // Wait one animation frame so decoded video frame paints cleanly.
        requestAnimationFrame(() => resolve());
      };
      const onError = () => {
        if (settled) return;
        settled = true;
        cleanup();
        reject(new Error("视频跳转失败"));
      };
      const cleanup = () => {
        clearTimeout(timer);
        videoEl.removeEventListener("seeked", onSeeked);
        videoEl.removeEventListener("error", onError);
      };
      videoEl.addEventListener("seeked", onSeeked, { once: true });
      videoEl.addEventListener("error", onError, { once: true });
      try {
        videoEl.currentTime = Math.max(0, Math.min(targetSec, Math.max(0, (videoEl.duration || 0) - 0.05)));
      } catch (err) {
        settled = true;
        cleanup();
        reject(err);
      }
    });
  }

  async function loadYouTubeVideoIntoWorkbench(forceRetry = false) {
    if (d.videoSrc || d.ytVideoLoading) return;
    if (d.platform !== "youtube" || !d.sourceUrl) return;
    if (!forceRetry && d.ytVideoAutoTried) return;
    d.ytVideoAutoTried = true;
    d.ytVideoLoading = true;
    d.ytVideoError = "";
    d.ytVideoStage = "正在解析 YouTube 视频流…";
    renderVideoWorkbench();
    try {
      const cached = await ensureYouTubeLocalVideo({
        sourceUrl: d.sourceUrl,
        itemId: d.savedViralId || d.viralId || "",
        onStage: (msg) => {
          d.ytVideoStage = msg;
          if (root.isConnected) renderVideoWorkbench();
        },
      });
      if (!root.isConnected) return;
      d.videoPath = cached.videoPath;
      d.videoSrc = viralVideoSrc(cached.videoPath);
      d.videoName = d.videoName || d.title || "YouTube 视频";
      d.contentType = "video";
      d.videoCollapsed = false;
      d.ytVideoLoading = false;
      d.ytVideoError = "";
      d.ytVideoStage = "";
      renderVideoWorkbench();
      toast("🎬 YouTube 视频已载入复刻工作台，可拖动进度条手动选帧");
    } catch (err) {
      if (!root.isConnected) return;
      d.ytVideoLoading = false;
      d.ytVideoError = err?.message || "加载 YouTube 视频失败";
      renderVideoWorkbench();
    }
  }

  function renderVideoWorkbench() {
    clear(videoHost);
    activeVideoEl = null;
    const isPendingYouTube = !d.videoSrc && d.platform === "youtube" && Boolean(d.sourceUrl);
    const hasVideo = Boolean(d.videoSrc);
    if (!hasVideo && !isPendingYouTube) {
      videoHost.hidden = true;
      return;
    }
    videoHost.hidden = false;

    if (isPendingYouTube) {
      const retryBtn = el("button", {
        type: "button",
        class: "btn btn-sm btn-primary",
        disabled: d.ytVideoLoading,
        onClick: () => void loadYouTubeVideoIntoWorkbench(true),
      }, d.ytVideoLoading ? "加载中…" : "↻ 重试载入视频");
      const localBtn = el("button", {
        type: "button",
        class: "btn btn-sm",
        onClick: () => videoInput.click(),
      }, "导入本地视频");
      videoHost.append(
        el("section", { class: "rm-video-card" },
          el("div", { class: "rm-video-head" },
            el("div", { class: "rm-video-title-wrap" },
              el("span", { class: "rm-video-badge" }, "🎬 视频截帧"),
              el("span", { class: "rm-video-name muted" }, d.title || "YouTube 视频")
            ),
            el("div", { class: "rm-video-head-acts" }, localBtn)
          ),
          el("div", { class: "col", style: { gap: "10px", padding: "18px 14px", alignItems: "center", textAlign: "center" } },
            d.ytVideoLoading
              ? el("div", { class: "row", style: { gap: "8px", alignItems: "center", justifyContent: "center" } },
                  el("span", { class: "vr-caching-dot" }),
                  el("span", { style: { fontSize: "13px", color: "var(--ink)" } }, d.ytVideoStage || "正在准备 YouTube 视频以供手动截帧…")
                )
              : el("div", { style: { fontSize: "13px", color: d.ytVideoError ? "var(--danger, #a73521)" : "var(--ink-soft)" } },
                  d.ytVideoError || "点击下方按钮将 YouTube 视频载入工作台，随后可自由拖动进度条手动截帧"
                ),
            el("div", { class: "row", style: { gap: "8px", justifyContent: "center" } }, retryBtn, localBtn)
          )
        )
      );
      if (!d.ytVideoAutoTried) {
        void loadYouTubeVideoIntoWorkbench(false);
      }
      return;
    }

    const toggleBtn = el("button", {
      type: "button",
      class: "rm-video-link-btn",
      onClick: () => {
        d.videoCollapsed = !d.videoCollapsed;
        renderVideoWorkbench();
      },
    }, d.videoCollapsed ? "展开视频截帧" : "收起");

    const swapBtn = el("button", {
      type: "button",
      class: "rm-video-link-btn",
      title: "选择另一段本地视频文件截帧",
      onClick: () => videoInput.click(),
    }, "更换视频");

    const head = el("div", { class: "rm-video-head" },
      el("div", { class: "rm-video-title-wrap" },
        el("span", { class: "rm-video-badge" }, "🎬 视频截帧"),
        el("span", { class: "rm-video-name muted", title: d.videoName || d.title || "" }, d.videoName || "拖动进度条选关键画面，截取后直接用于读图复刻")
      ),
      el("div", { class: "rm-video-head-acts" }, swapBtn, toggleBtn)
    );

    if (d.videoCollapsed) {
      videoHost.append(el("section", { class: "rm-video-card is-collapsed" }, head));
      return;
    }

    const shutterFlash = el("div", { class: "rm-video-flash", "aria-hidden": "true" });
    const videoEl = el("video", {
      class: "rm-video-player",
      src: d.videoSrc,
      controls: true,
      playsinline: true,
      preload: "metadata",
      crossOrigin: "anonymous",
    });
    activeVideoEl = videoEl;

    const timePill = el("span", { class: "rm-video-time mono" }, "00:00 / --:--");
    const syncTimePill = () => {
      const cur = fmtVideoTime(videoEl.currentTime);
      const dur = Number.isFinite(videoEl.duration) && videoEl.duration > 0 ? fmtVideoTime(videoEl.duration) : "--:--";
      timePill.textContent = `${cur} / ${dur}`;
    };
    videoEl.addEventListener("loadedmetadata", syncTimePill);
    videoEl.addEventListener("timeupdate", syncTimePill);

    const stepBackBtn = el("button", {
      type: "button",
      class: "btn btn-sm rm-video-step",
      title: "后退 0.5 秒精调画面",
      onClick: () => {
        videoEl.pause();
        videoEl.currentTime = Math.max(0, (videoEl.currentTime || 0) - 0.5);
        syncTimePill();
      },
    }, "‹ -0.5s");

    const stepFwdBtn = el("button", {
      type: "button",
      class: "btn btn-sm rm-video-step",
      title: "前进 0.5 秒精调画面",
      onClick: () => {
        videoEl.pause();
        const maxT = Number.isFinite(videoEl.duration) && videoEl.duration > 0 ? videoEl.duration : (videoEl.currentTime || 0) + 10;
        videoEl.currentTime = Math.min(maxT, (videoEl.currentTime || 0) + 0.5);
        syncTimePill();
      },
    }, "+0.5s ›");

    const captureBtn = el("button", {
      type: "button",
      class: "btn btn-sm btn-primary rm-video-capture-btn",
      title: "将当前画面截取为高清参考图并自动勾选",
      onClick: async () => {
        if (autoCapturing) return;
        videoEl.pause();
        captureBtn.disabled = true;
        const prevTxt = captureBtn.textContent;
        captureBtn.textContent = "截帧中…";
        try {
          const ts = fmtVideoTime(videoEl.currentTime);
          shutterFlash.classList.remove("is-flash");
          void shutterFlash.offsetWidth;
          shutterFlash.classList.add("is-flash");
          await captureFrameFromVideo(videoEl, ts);
          toast(`📸 已截取 ${ts} 帧并自动勾选用于读图`);
        } catch (err) {
          toast(err?.message || "截帧失败，请确认视频已加载出画面");
        } finally {
          captureBtn.disabled = false;
          captureBtn.textContent = prevTxt;
        }
      },
    }, "📸 截取当前帧");

    const countSel = el("select", {
      class: "input rm-video-count-sel",
      "aria-label": "自动抽帧数量",
      onChange: (e) => { d.autoFrameCount = Number(e.target.value) || 6; },
    },
      el("option", { value: "4", selected: d.autoFrameCount === 4 }, "4 帧"),
      el("option", { value: "6", selected: d.autoFrameCount === 6 }, "6 帧"),
      el("option", { value: "8", selected: d.autoFrameCount === 8 }, "8 帧")
    );

    const autoBtn = el("button", {
      type: "button",
      class: "btn btn-sm rm-video-auto-btn",
      title: "自动跳过片头片尾，按时长等距抽取关键帧",
      onClick: async () => {
        if (autoCapturing) {
          autoCaptureCancel = true;
          return;
        }
        const dur = Number(videoEl.duration || 0);
        if (!Number.isFinite(dur) || dur <= 0.2) {
          toast("请先等待视频加载完成（获取时长后再自动抽帧）");
          return;
        }
        const n = Math.max(2, Math.min(12, Number(d.autoFrameCount) || 6));
        const slotsLeft = Math.max(0, 20 - d.selected.size);
        if (slotsLeft === 0) {
          toast("已选中满 20 张图，请先取消或移除部分图片");
          return;
        }
        const targetCount = Math.min(n, slotsLeft);
        autoCapturing = true;
        autoCaptureCancel = false;
        videoEl.pause();
        captureBtn.disabled = true;
        countSel.disabled = true;
        let okCount = 0;
        const startT = Math.min(dur * 0.06, 1.5);
        const endT = Math.max(startT + 0.1, dur - Math.min(dur * 0.06, 1.5));
        const span = Math.max(0.1, endT - startT);
        try {
          for (let i = 0; i < targetCount; i++) {
            if (autoCaptureCancel || !videoEl.isConnected) break;
            autoBtn.textContent = `抽帧 ${i + 1}/${targetCount} · 停止`;
            const t = targetCount === 1 ? startT : startT + (span * i) / (targetCount - 1);
            await seekVideoTo(videoEl, t);
            syncTimePill();
            await captureFrameFromVideo(videoEl, fmtVideoTime(t));
            okCount++;
          }
          if (okCount > 0) {
            d.count = Math.min(20, Math.max(1, d.selected.size));
            const sel = pageCount.querySelector("select");
            if (sel) sel.value = String(d.count);
            toast(`✨ 已自动抽取 ${okCount} 张关键帧并勾选，可直接点「读图并生成方案」`);
          }
        } catch (err) {
          toast(err?.message || "自动抽帧中断，已保留已截取的帧");
        } finally {
          autoCapturing = false;
          autoCaptureCancel = false;
          captureBtn.disabled = false;
          countSel.disabled = false;
          autoBtn.textContent = "✨ 自动抽帧";
        }
      },
    }, "✨ 自动抽帧");

    const stage = el("div", { class: "rm-video-stage" }, videoEl, shutterFlash);
    const bar = el("div", { class: "rm-video-bar" },
      el("div", { class: "rm-video-bar-group" }, timePill, stepBackBtn, stepFwdBtn),
      el("div", { class: "rm-video-bar-group" },
        captureBtn,
        el("span", { class: "rm-video-sep", "aria-hidden": "true" }),
        countSel,
        autoBtn
      )
    );
    videoHost.append(el("section", { class: "rm-video-card" }, head, stage, bar));
  }

  async function add(files){
    if(left.disabled)return;
    const empty=!d.images.length;
    let addedImg = false;
    for(const f of files){
      if (f.type.startsWith("video/")) {
        loadLocalVideoFile(f);
        continue;
      }
      if(!f.type.startsWith("image/"))continue;
      try{
        const path=await importTempReferenceFile(f);
        if(!d.images.includes(path))d.images.push(path);
        if(d.selected.size<20)d.selected.add(path);
        addedImg = true;
      }catch(e){toast(e.message);}
    }
    if (addedImg) {
      if(empty){d.count=Math.max(1,d.selected.size);pageCount.querySelector("select").value=String(d.count);}
      invalidate();renderImages();
    }
  }
  const input=el("input",{type:"file",hidden:true,multiple:true,accept:"image/*,video/*",onChange:()=>{add([...input.files]);input.value="";}});
  const videoInput=el("input",{type:"file",hidden:true,accept:"video/*",onChange:()=>{
    const f = videoInput.files?.[0];
    if (f) loadLocalVideoFile(f);
    videoInput.value="";
  }});
  const unbind=bindPageImagePaste(page,add);
  root._onUnmount=()=>{ unbind(); revokeOwnedBlobUrl(); autoCaptureCancel = true; };
  page.ondragover=e=>e.preventDefault();
  page.ondrop=e=>{e.preventDefault();add([...e.dataTransfer.files]);};
  const pageCount=choice(d,"count","生成页数",Array.from({length:20},(_,i)=>[i+1,(i+1)+" 页"]),invalidate);
  const amount=el("strong",null,d.strength+"%");
  const slider=el("input",{type:"range","aria-label":"相似度",min:20,max:95,step:5,value:d.strength,
    onInput:e=>{d.strength=Number(e.target.value);amount.textContent=d.strength+"%";invalidate();}});
  const link=el("input",{class:"input",placeholder:"粘贴小红书分享链接","aria-label":"小红书链接"});
  left.append(
    el("div",{class:"rm-line rm-media-head",style:{justifyContent:"space-between",gap:"8px"}},
      el("div",{class:"row",style:{gap:"8px",alignItems:"baseline"}},
        el("h2",null,"原始素材"),
        counter
      ),
      el("div",{class:"row",style:{gap:"6px",alignItems:"center"}},
        input,
        videoInput,
        el("button",{type:"button",class:"btn btn-sm",onClick:()=>input.click()},"＋ 添加图片"),
        el("button",{type:"button",class:"btn btn-sm",title:"导入本地视频进行手动或自动等距截帧",onClick:()=>videoInput.click()},"🎬 视频截帧")
      )
    ),
    videoHost,
    grid,
    el("small",{class:"muted"},d.blocked||d.total>d.images.length||d.truncated?"图片不全时可手动翻看笔记后重新导入，或在此粘贴截图。":"点击选择，最多分析 20 张（支持拖入图片或视频截帧）。也可以直接粘贴截图。"),
    el("div",{class:"rm-line"},link,button("打开笔记 ↗",()=>{
      const url=link.value.match(/https:\/\/(?:[\w-]+\.)*(?:xiaohongshu\.com|xhslink\.(?:com|cn))\/[^\s，。！）<>"'【】]+/i)?.[0];
      if(!url)return toast("请粘贴小红书笔记链接");
      openURL(url);toast("打开后点击笔记页的「灵感复刻」");
    })),edit(d,"title","原笔记标题",1,invalidate),edit(d,"text","原笔记描述",3,invalidate),
    edit(d,"request","改写要求（可选）",2,invalidate),
    el("div",{class:"rm-options"},choice(d,"characters","角色一致性",[["auto","自动判断"],["fixed","固定角色"],["off","不固定"]],invalidate),pageCount),
    el("div",{class:"rm-line"},"相似度",slider,amount),el("div",{class:"rm-line"},"识图模型",picker.el),
    el("small",{class:"muted"},"读图时会将所选图片与笔记内容发给所选模型。此步骤不会生成图片。"),analyze,status);
  saveViralBtn = el("button", {
    type: "button",
    class: "btn btn-sm",
    title: `将当前原图、标题/正文描述、社媒互动数据及读图拆解持久保存到本地「爆款」库（${SAVE_SHORTCUT_HINT}）`,
    onClick: () => saveCurrentToViral(),
  }, d.savedViralId ? "✓ 已收藏到爆款库" : "🔥 收藏到爆款库");

  registerSaveShortcut({
    id: "remix-viral",
    element: page,
    priority: 10,
    when: () => !document.querySelector("dialog[open]"),
    onSave: () => saveCurrentToViral({ silent: false }),
  });

  const autoSaveViralChk = el("input", {
    type: "checkbox",
    checked: getAutoSaveViralPref(),
    onChange: (e) => {
      setAutoSaveViralPref(Boolean(e.target.checked));
      toast(e.target.checked ? "已开启：复刻读图或确认时自动顺便收藏到爆款库" : "已关闭复刻自动收藏");
    },
  });

  const mInfo = d.metrics && typeof d.metrics === "object" ? d.metrics : {};
  const metricBadges = [];
  if (d.authorName) metricBadges.push(el("span", { class: "vr-metric-chip" }, `@${d.authorName}`));
  if (mInfo.likes) metricBadges.push(el("span", { class: "vr-metric-chip" }, `♥ ${fmtRemixMetric(mInfo.likes)}`));
  if (mInfo.collects) metricBadges.push(el("span", { class: "vr-metric-chip" }, `★ ${fmtRemixMetric(mInfo.collects)}`));
  if (mInfo.comments) metricBadges.push(el("span", { class: "vr-metric-chip" }, `💬 ${fmtRemixMetric(mInfo.comments)}`));
  if (d.sourceUrl) {
    metricBadges.push(el("button", { type: "button", class: "btn-link", style: { fontSize: "12px" }, onClick: () => openURL(d.sourceUrl) }, "原笔记 ↗"));
  }
  const socialBar = metricBadges.length
    ? el("div", { class: "row rm-viral-meta-bar", style: { gap: "6px", flexWrap: "wrap", alignItems: "center" } },
        el("span", { class: "muted", style: { fontSize: "12px" } }, "已带入社媒数据："),
        ...metricBadges)
    : null;

  page.append(
    el("div", { class: "rm-line", style: { justifyContent: "space-between", flexWrap: "wrap", gap: "8px" } },
      el("div", { class: "row", style: { gap: "8px", alignItems: "center", flexWrap: "wrap" } },
        button("← 返回生图", () => ctx.go("create")),
        el("h1", null, "灵感复刻"),
        button("清空并重新开始", () => ctx.go("remix", { note: {} }))
      ),
      el("div", { class: "row", style: { gap: "10px", alignItems: "center", flexWrap: "wrap" } },
        el("label", { class: "row muted", style: { gap: "5px", fontSize: "12.5px", cursor: "pointer" } }, autoSaveViralChk, "复刻时顺便收藏"),
        saveViralBtn,
        el("button", { type: "button", class: "btn btn-sm", onClick: () => ctx.go("viral") }, "查看爆款库 →")
      )
    ),
    ...(socialBar ? [socialBar] : []),
    el("div", { class: "rm-columns" }, left, right)
  );
  renderVideoWorkbench();
  renderImages();renderPlan();
}
