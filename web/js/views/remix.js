import { api, el, clear, localImg, toast, showModal, openURL } from "../api.js";
import { createTextModelPicker } from "../skills-ui.js";
import { bindPageImagePaste, importTempReferenceFile } from "./ref-picker.js";

let draft;
function newDraft(note = {}) {
  const images = [...new Set(note.refs || [])];
  return { ...note, images, selected: new Set(images.slice(0,12)), strength:note.strength || 65,
    count:Math.min(12,images.length || 1), characters:"auto", request:"", plan:null };
}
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
  if (params.note || !draft) draft=newDraft(params.note);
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
  function invalidate(){
    d.revision=(d.revision||0)+1;
    if(d.plan){ d.plan=null; renderPlan(); }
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
    right.append(el("h2",null,"出图方案 · "+plan.pages.length+" 页"),
      ...(plan.warnings||[]).map(text=>el("p",{class:"rm-summary",role:"alert",style:{color:"var(--accent)"}},text)),
      ...(plan.summary?[el("p",{class:"rm-summary"},plan.summary)]:[]),
      edit(plan,"style","全套视觉设定",3));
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
    right.append(el("h2",null,"笔记文案"),edit(plan,"title","新标题"),edit(plan,"content","改写正文",6),
      edit(plan,"tagLine","话题 · 空格分隔"),button("确认方案，进入生图工作台 →",()=>{
        if(!plan.style.trim()||plan.pages.some(p=>!p.subject.trim())||!plan.title.trim()||!plan.content.trim())return toast("请补全画面、视觉设定和笔记文案");
        if(d.characters==="fixed"&&!cast.length)return toast("请添加固定角色，或切换为不固定");
        if(cast.some((v,i)=>!v.trim()||!plan.pages.some(p=>p.cast.includes(i+1))))return toast("请补全角色特征，并至少勾选一个出镜页");
        const pages=plan.pages.map(p=>({title:p.title,subject:p.subject,copy:p.copy,
          characterGuide:p.cast.map(n=>"角色 "+n+"："+cast[n-1]).join("\n")}));
        ctx.go("create",{preparedRemix:{pages,style:plan.style,title:plan.title,content:plan.content,
          tags:plan.tagLine.split(/[\s,，#＃]+/).filter(Boolean)}});
      },true));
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
      renderPlan();
      status.textContent=plan.warnings?.length ? "已保留可用分镜，请查看方案中的提示。" : "已完成 "+plan.pages.length+" 页方案，请检查并调整。";
      if (right.isConnected) right.scrollIntoView({block:"start"});
    }catch(e){status.textContent=e.message||"识图失败，请更换模型重试";}finally{left.disabled=false;}
  }
  function renderImages(){
    clear(grid);
    counter.textContent="已导入 "+d.images.length+(d.total>d.images.length?" / "+d.total:"")+" 张 · 选中 "+d.selected.size+" 张";
    d.images.forEach((path,i)=>{
      const selected=d.selected.has(path);
      const thumb=el("button",{type:"button","aria-pressed":String(selected),"aria-label":"选择原图 "+(i+1),
        onClick:()=>{
          if(selected)d.selected.delete(path);
          else if(d.selected.size<12)d.selected.add(path);
          else return toast("一次最多分析 12 张原图");
          const scroll=grid.scrollTop;invalidate();renderImages();grid.scrollTop=scroll;
        }},el("img",{src:localImg(path,240),loading:"lazy",alt:"原图 "+(i+1)}),
        el("span",null,(selected?"✓ ":"")+(i+1)));
      grid.append(el("div",{class:"rm-thumb"},thumb,button("放大",()=>showModal("原图 "+(i+1),
        el("img",{src:localImg(path),style:{maxWidth:"100%",maxHeight:"70vh",objectFit:"contain"}})))));
    });
  }
  async function add(files){
    if(left.disabled)return;
    const empty=!d.images.length;
    for(const f of files){
      if(!f.type.startsWith("image/"))continue;
      try{
        const path=await importTempReferenceFile(f);
        if(!d.images.includes(path))d.images.push(path);
        if(d.selected.size<12)d.selected.add(path);
      }catch(e){toast(e.message);}
    }
    if(empty){d.count=Math.max(1,d.selected.size);pageCount.querySelector("select").value=String(d.count);}
    invalidate();renderImages();
  }
  const input=el("input",{type:"file",hidden:true,multiple:true,accept:"image/*",onChange:()=>{add([...input.files]);input.value="";}});
  const unbind=bindPageImagePaste(page,add);
  root._onUnmount=unbind;
  page.ondragover=e=>e.preventDefault();
  page.ondrop=e=>{e.preventDefault();add([...e.dataTransfer.files]);};
  const pageCount=choice(d,"count","生成页数",Array.from({length:12},(_,i)=>[i+1,(i+1)+" 页"]),invalidate);
  const amount=el("strong",null,d.strength+"%");
  const slider=el("input",{type:"range","aria-label":"相似度",min:20,max:95,step:5,value:d.strength,
    onInput:e=>{d.strength=Number(e.target.value);amount.textContent=d.strength+"%";invalidate();}});
  const link=el("input",{class:"input",placeholder:"粘贴小红书分享链接","aria-label":"小红书链接"});
  left.append(el("div",{class:"rm-line"},el("h2",null,"原始素材"),counter,input,button("＋ 添加图片",()=>input.click())),
    grid,el("small",{class:"muted"},d.blocked||d.total>d.images.length||d.truncated?"图片不全时可手动翻看笔记后重新导入，或在此粘贴截图。":"点击选择，最多分析 12 张。也可以直接粘贴或拖入图片。"),
    el("div",{class:"rm-line"},link,button("打开笔记 ↗",()=>{
      const url=link.value.match(/https:\/\/(?:[\w-]+\.)*(?:xiaohongshu\.com|xhslink\.(?:com|cn))\/[^\s，。！）<>"'【】]+/i)?.[0];
      if(!url)return toast("请粘贴小红书笔记链接");
      openURL(url);toast("打开后点击笔记页的「灵感复刻」");
    })),edit(d,"title","原笔记标题",1,invalidate),edit(d,"text","原笔记描述",3,invalidate),
    edit(d,"request","改写要求（可选）",2,invalidate),
    el("div",{class:"rm-options"},choice(d,"characters","角色一致性",[["auto","自动判断"],["fixed","固定角色"],["off","不固定"]],invalidate),pageCount),
    el("div",{class:"rm-line"},"相似度",slider,amount),el("div",{class:"rm-line"},"识图模型",picker.el),
    el("small",{class:"muted"},"读图时会将所选图片与笔记内容发给所选模型。此步骤不会生成图片。"),analyze,status);
  page.append(el("div",{class:"rm-line"},button("← 返回生图",()=>ctx.go("create")),el("h1",null,"灵感复刻"),button("清空并重新开始",()=>ctx.go("remix",{note:{}}))),
    el("div",{class:"rm-columns"},left,right));
  renderImages();renderPlan();
}
