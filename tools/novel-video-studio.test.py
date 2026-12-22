"""Director interactions with local fixtures only. No providers or paid jobs."""
from pathlib import Path
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright

ROOT = Path(__file__).resolve().parents[1]
WEB = ROOT / "web"
OUT = ROOT / ".local" / "816"


def serve(route):
    path = urlsplit(route.request.url).path
    if path == "/":
        return route.fulfill(content_type="text/html", body=(
            '<meta charset=utf-8><link rel=stylesheet href="/css/app.css">'
            '<link rel=stylesheet href="/css/novel-video.css"><link rel=stylesheet href="/css/studio.css">'
            '<main id="root" style="width:410px;margin:24px;background:var(--surface);padding:16px"></main>'
        ))
    if path == "/files/local":
        return route.fulfill(path=WEB / "img/welcome-hero.webp", content_type="image/webp")
    f = (WEB / path.lstrip("/")).resolve()
    if f.is_relative_to(WEB) and f.is_file() and f.suffix in (".js", ".css"):
        return route.fulfill(path=f, content_type="text/javascript" if f.suffix == ".js" else "text/css")
    return route.fulfill(json={})


with sync_playwright() as pw:
    OUT.mkdir(parents=True, exist_ok=True)
    browser = pw.chromium.launch(channel="msedge")
    p = browser.new_page(viewport={"width": 1260, "height": 810})
    p.set_default_timeout(5000)
    p.route("**/*", serve)
    errors = []
    p.on("pageerror", lambda e: errors.append(str(e)))
    p.goto("http://localhost/")
    p.evaluate("""async () => {
      const {setAuthState}=await import('/js/api.js');
      setAuthState({loggedIn:true});
      const {createNovelVideoController}=await import('/js/views/canvas-novel-video.js');
      const node={id:'v',type:'novel_video'};
      const state={graph:{nodes:[node,{id:'d',type:'novel_director',batchId:'b'},
        {id:'a',type:'novel_bible',characters:[{id:'c',name:'阿遥'}]}],edges:[{from:'d',to:'v'},{from:'a',to:'d'}]}};
      const batch={items:[{id:'t',status:'done',topic:'渡口的风'}]};
      window.tasks=[{taskId:'take1',batchId:'b',topicId:'t',stage:'音效编排',pct:14}];
      window.saved={batchId:'b',topicId:'t',totalDurationMs:68000,config:{},
        shots:Array.from({length:17},(_,i)=>({imagePath:i+'.webp',startMs:i*4000,endMs:(i+1)*4000,durationMs:4000,
          sceneFoley:'沿岸传来细碎的浪声，木桨轻轻划过水面。',beats:[
          {id:i+'a',speakerRole:'narrator',text:'那天傍晚，渡口只剩最后一条船。'},
          {id:i+'b',speakerRole:'character',characterId:'c',characterName:'阿遥',text:'等等我！'}]}))};
      const reply=obj=>new Response(JSON.stringify(obj),{headers:{'content-type':'application/json'}});
      window.fetch=async(path,opts={})=>{
        const body=JSON.parse(opts.body||'{}');
        if(path.endsWith('/video/config'))return reply({arkConfigured:true,volcConfigured:true});
        if(path.includes('/video/tasks?'))return reply({tasks});
        if(path.endsWith('/video/stop')){window.stopped=body.taskId; tasks=[]; window.releaseVoice?.(); return reply({stopping:true});}
        if(path.endsWith('/video/b/t')){
          if(opts.method==='PUT'){
            if(window.failSave)return new Response('fail',{status:400});
            window.saved=body.timeline;
          }
          return reply({timeline:saved});
        }
        if(path.endsWith('/video/tts')){
          window.tasks=[{taskId:'take2',batchId:'b',topicId:'t',stage:'配音中',pct:24}];
          await new Promise(resolve=>{window.releaseVoice=resolve});
          return new Response('stopped',{status:400});
        }
        if(path.endsWith('/video/render')){window.rendered=body;return reply({timeline:saved,durationMs:68000});}
        return reply({});
      };
      const paint=()=>root.replaceChildren(...ctrl.renderNovelVideoNodeBody(node));
      const ctrl=createNovelVideoController({state,recordEdit:()=>{},renderWorkspace:paint,
        xhsBatch:{getBatchDetail:()=>({batch}),refreshBatchDetail:async()=>({batch})}});
      paint();
    }""")
    btn = lambda label: p.get_by_role("button", name=label, exact=True)
    expect(btn("合成视频")).to_be_disabled()
    btn("停止").click()
    expect(btn("合成视频")).to_be_enabled()
    assert p.evaluate("window.stopped") == "take1"
    assert btn("合成视频").evaluate("e=>e.classList.contains('btn-primary')")
    assert not btn("打开视频导演台").evaluate("e=>e.classList.contains('btn-primary')")
    p.locator("#root").screenshot(path=OUT / "node.png")
    btn("打开视频导演台").click()
    modal = p.get_by_role("dialog", name="视频导演台")
    expect(modal.locator(".nv-strip button")).to_have_count(17)
    modal.get_by_role("button", name="合成配音", exact=True).click()
    expect(modal.locator(".nv-working strong")).to_have_text("24%")
    modal.get_by_role("button", name="停止", exact=True).click()
    expect(modal.get_by_role("button", name="合成视频", exact=True)).to_be_enabled()
    assert p.evaluate("window.stopped") == "take2"
    btn("第 3 镜").click()
    expect(modal.locator(".nv-shot-head strong")).to_have_text("第 3 镜")
    p.screenshot(path=OUT / "director.png")
    modal.get_by_label("演绎语气").first.select_option("cold")
    modal.get_by_label("台词", exact=True).first.fill("晚风吹过渡口。")
    btn("下移台词").first.click()
    p.wait_for_function("saved.shots[2].beats[1].text==='晚风吹过渡口。' && saved.shots[2].beats[1].emotionTag==='cold'")
    btn("下一镜").click()
    btn("上一镜").click()
    expect(modal.get_by_label("台词", exact=True).last).to_have_value("晚风吹过渡口。")
    btn("全片设置").click()
    expect(modal.get_by_text("AI 编排配乐与音效", exact=False)).to_have_count(1)
    p.screenshot(path=OUT / "settings.png")
    btn("逐镜编辑").click()
    p.set_viewport_size({"width": 760, "height": 720})
    assert modal.evaluate("e=>[e,...e.querySelectorAll('.nv-header,.nv-panel,.pc-nv-studio-body')].every(x=>x.scrollWidth<=x.clientWidth+1)")
    p.evaluate("window.failSave=true")
    modal.get_by_label("台词", exact=True).last.fill("晚风又吹过渡口。")
    modal.get_by_label("台词", exact=True).last.blur()
    expect(btn("保存失败，点击重试")).to_be_visible()
    p.evaluate("window.failSave=false")
    btn("保存失败，点击重试").click()
    expect(btn("已保存")).to_be_visible()
    modal.get_by_role("button", name="合成视频", exact=True).click()
    p.wait_for_function("window.rendered?.timeline?.shots[2].beats[1].text==='晚风又吹过渡口。'")
    btn("关闭导演台").click()
    expect(modal).to_have_count(0)
    assert not errors, errors
    browser.close()
    print("Video studio UI passed")
