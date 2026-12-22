"""Edge regression for voice casting and comic audio/video controls with simulated APIs."""

from pathlib import Path
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright

WEB = Path(__file__).resolve().parents[1] / "web"


def serve(route):
    path = urlsplit(route.request.url).path
    if path == "/":
        return route.fulfill(
            content_type="text/html",
            body='<meta charset=utf-8><link rel=stylesheet href="/css/app.css"><link rel=stylesheet href="/css/studio.css"><link rel=stylesheet href="/css/comic-sound.css"><main id="root" style="height:720px"></main>',
        )
    f = (WEB / path.lstrip("/")).resolve()
    if f.is_relative_to(WEB) and f.is_file() and f.suffix in (".js", ".css"):
        return route.fulfill(
            path=f, content_type="text/javascript" if f.suffix == ".js" else "text/css"
        )
    return route.fulfill(json={"items": []})


with sync_playwright() as pw:
    browser = pw.chromium.launch(channel="msedge")
    p = browser.new_page(viewport={"width": 1320, "height": 820})
    p.set_default_timeout(3000)
    p.route("**/*", serve)
    errors = []
    p.on("pageerror", lambda e: errors.append(str(e)))
    p.goto("http://localhost/")
    p.evaluate("""async () => {
      const {setAuthState}=await import('/js/api.js');setAuthState({loggedIn:true});
      const {renderAssetKits}=await import('/js/views/asset-kits.js');
      const {NOVEL_VIDEO_VOICES:v}=await import('/js/views/canvas-novel-video.js');
      const kit={id:'kit1',name:'渡船',characters:[{id:'a',name:'林遥',roleTag:'女主',looks:[{id:'l1',label:'旧衣',appearance:'白衣'}],activeLookId:'l1'}]};
      window.stateTest={kit,ready:1};
      const reply=obj=>new Response(JSON.stringify(obj),{headers:{'content-type':'application/json'}});
      window.fetch=async(path,opts={})=>{
        const body=JSON.parse(opts.body||'{}');
        if(path==='/api/asset-kits/kit1/items')kit.characters=[body.character];
        if(path.startsWith('/api/asset-kits'))return reply({kit,items:[kit]});
        if(path.endsWith('design-voices'))return reply({characters:[{id:'a',voiceId:v[4].id,voicePrompt:'清亮的少女声，语气坚定',auditionLine:'船已经开了。'}]});
        if(path.includes('/video/config'))return reply({ttsConfigured:true,arkConfigured:true});
        if(path.endsWith('audition')){window.sample=body;return reply({audioPath:'test.mp3'})}
        if(path.endsWith('script-media')){
          window.requested=body;
          if(!['inspect','configure'].includes(body.action))await new Promise(resolve=>window.finish=resolve);
          const s=stateTest;
          if (body.action==='retime') s.exported={rate:body.rate,audio:'faster.mp3',video:'faster.mp4'};
          const previous = body.action==='inspect' && !body.options ? {previousAudio:'past.mp3',previousVideo:'past.mp4'} : {};
          return reply({...previous,mediaKey:'key',durationMs:100000,rateExport:s.exported,cast:[{name:'旁白 · 林遥',voice:v[4].id},{id:'a',name:'林遥',sample:'好。',voice:v[4].id},{id:'b',name:'船夫',sample:'明天再来吧',voice:v[6].id}],options:body.options||{speed:1.05,narrator:'auto'},signature:'sig',lines:3,ready:s.ready,pages:2,linked:true,audio:!['inspect','configure'].includes(body.action)?'audio.mp3':'',video:['video','retime'].includes(body.action)?'movie.mp4':''});
        }
        return reply({items:[]});
      }
      window.cleanup=renderAssetKits(root,{go(){}},{embedded:true,kitId:'kit1'});
    }""")

    p.locator(".cs-launch").first.click()
    dlg = p.locator(".comic-sound")
    dlg.get_by_text("帮我选声").click()
    expect(dlg.locator("[aria-pressed=true]")).to_contain_text("小何")

    dlg.get_by_text("试听", exact=True).click()
    p.wait_for_function("window.sample !== undefined")
    assert p.evaluate(
        "sample.text==='船已经开了。' && sample.audioEngine==='seed_tts_2_0'"
    )
    dlg.get_by_text("保存音色").click()
    expect(dlg).to_have_count(0)
    assert p.evaluate(
        "stateTest.kit.characters[0].voiceId.includes('xiaohe') && stateTest.kit.characters[0].looks[0].appearance==='白衣'"
    )
    p.evaluate("""async () => {
      cleanup?.();root.replaceChildren();
      const {createNovelPromoController}=await import('/js/views/canvas-novel-promo.js');
      const dir={id:'d',type:'novel_director',x:420,y:50,batchId:'batch',gateMode:'plan_first'};
      const state={graph:{nodes:[dir,{id:'bi',type:'novel_bible',assetMode:'snapshot',assetKitId:'kit1'}],edges:[{from:'bi',to:'d'}]}};
      const {connectChapterMovie}=await import('/js/views/chapter-movie.js');
      state.graph.nodes.push({id:'src',type:'novel_source',sourceMode:'script',novelStudioRef:{}});
      state.graph.edges.push({from:'src',to:'bi'});
      connectChapterMovie(state.graph,{assetKitId:'kit1'},true);
      const video=state.graph.nodes.find(n=>n.type==='novel_video');
      if (!video || video.chapterMovie || video.autoRenderOnBatch) throw Error('unexpected chapter video defaults');
      window.testState=state;
      const episode={id:'ep',topic:'渡船',planSlides:[{},{}]};
      const detail={batch:{id:'batch',status:'paused_plan_review',items:[episode]},
        stats:{done:0,partial:0,enabled:1,totalImages:2,doneImages:0}};
      const ctrl=createNovelPromoController({state,catalog:{styles:[],layouts:[]},modRes:{},
        recordEdit(){}, renderWorkspace(){}, xhsBatch:{getBatchDetail:()=>detail}});
      window.finishImages = () => {
        episode.status='done';
        detail.batch.status='completed';
        detail.stats.done=1;
        detail.stats.doneImages=2;
        root.replaceChildren(...ctrl.renderNovelVideoNodeBody(video));
      };
      const bible = state.graph.nodes.find(n=>n.type==='novel_bible');
      bible.style='MY-S-001';
      bible.styleUserPicked=true;
      dir.style1='MY-S-002';
      root.append(...ctrl.renderNovelDirectorNodeBody(dir), ...ctrl.renderNovelVideoNodeBody(video));
      if(dir.style1!==bible.style || root.textContent.includes("本章画风") || root.textContent.includes("MY-S-001"))
        throw Error("director must inherit the upstream style without duplicating its UI");
      window.renderLegacy = () => {
        Object.assign(video,{chapterMovie:true,title:'4. 配音与成片',bgmPrompt:'古琴'});
        connectChapterMovie(state.graph,{preserveSnapshot:true});
        root.replaceChildren(...ctrl.renderNovelVideoNodeBody(video));
        return video.title;
      };
    }""")
    expect(p.get_by_text("配音与视频", exact=True)).to_have_count(0)
    for legacy in (False, True):
        if legacy:
            assert p.evaluate("renderLegacy()") == "4. 漫剧视频合成"
            expect(p.locator('input[value="古琴"]')).to_have_count(1)
        expect(p.locator(".cm-output")).to_have_count(0)
        expect(p.get_by_text("🎙️ 旁白声线", exact=True)).to_be_visible()
        expect(p.get_by_role("button", name="打开视频导演台", exact=True)).to_be_disabled()
    p.evaluate("finishImages()")
    expect(p.get_by_role("button", name="合成视频", exact=True)).to_be_enabled()
    expect(p.get_by_role("button", name="打开视频导演台", exact=True)).to_be_enabled()
    p.evaluate("""async () => {
      const {openComicSound}=await import('/js/views/comic-sound.js');
      openComicSound({batchId:'batch',topicId:'ep',kitId:'kit1'});
    }""")
    expect(dlg.get_by_text("合成视频", exact=True)).to_be_disabled()
    assert p.evaluate("requested.kitId==='kit1' && requested.topicId==='ep'")
    dlg.get_by_text("上次生成的配音与视频").click()
    expect(dlg.get_by_label("上次生成的 MP3")).to_be_visible()
    expect(dlg.get_by_label("上次生成的 MP4")).to_be_visible()
    expect(dlg.get_by_text("合成音频", exact=True)).to_be_enabled()
    dlg.get_by_text("上次生成的配音与视频").click()
    dlg.get_by_label("旁白音色").select_option("custom")
    expect(dlg.get_by_text("保存旁白")).to_be_disabled()
    dlg.get_by_label("旁白声音描述").fill("轻柔低沉，讲述往事")
    dlg.get_by_text("试听旁白").click()
    p.wait_for_function("window.sample.voicePrompt==='轻柔低沉，讲述往事'")
    assert p.evaluate("sample.role==='narrator' && sample.audioEngine==='seed_audio_1_5'")
    dlg.get_by_text("保存旁白").click()
    p.wait_for_function("requested.action==='configure' && requested.options.narrator==='custom'")
    expect(dlg.get_by_text("保存旁白")).to_be_hidden()
    dlg.get_by_label("旁白音色").select_option("character:a")
    p.wait_for_function("requested.options.narrator==='character:a'")
    expect(dlg.get_by_label("旁白声音描述")).to_be_hidden()
    dlg.get_by_label("语速").select_option("1.2")
    p.wait_for_function("requested.action==='configure' && requested.options.speed===1.2")
    dlg.get_by_text("合成音频", exact=True).click()
    expect(dlg.locator(".cs-working")).to_be_visible()
    assert p.evaluate("requested.options.speed===1.2")
    p.wait_for_function("window.finish !== undefined")
    p.evaluate("stateTest.ready=2;finish();delete window.finish")
    expect(dlg.get_by_text("定位 MP3")).to_be_visible()

    dlg.get_by_text("合成视频", exact=True).click()
    p.wait_for_function("window.finish !== undefined")
    p.evaluate("finish()")
    expect(dlg.locator("video")).to_be_visible()
    dlg.get_by_role("button", name="1.25×", exact=True).click()
    expect(dlg.get_by_text("1:40 → 1:20")).to_be_visible()
    assert dlg.locator(".cs-result audio,.cs-result video").evaluate_all("list=>list.length===2 && list.every(m=>m.playbackRate===1.25 && m.preservesPitch)")
    dlg.get_by_text("导出 1.25× 音视频").click()
    p.wait_for_function("window.finish !== undefined")
    assert p.evaluate("requested.action==='retime' && requested.mediaKey==='key' && requested.rate===1.25 && requested.options.speed===1.2")
    p.evaluate("finish();delete window.finish")
    expect(dlg.get_by_text("1.25× MP4")).to_be_visible()
    expect(dlg.get_by_text("1.25× MP3")).to_be_visible()
    p.set_viewport_size({"width": 390, "height": 670})
    assert dlg.evaluate("node=>node.scrollWidth<=node.clientWidth+1")
    dlg.locator(".modal-close").click()
    p.set_viewport_size({"width": 1320, "height": 820})
    p.evaluate("""async () => {
      const { createXhsBatchController } = await import('/js/views/canvas-xhs-batch.js');
      const old = window.fetch;
      const items=['ep','ep2'].map(id=>({id,topic:'渡船',status:'plan_ready',planSlides:[{index:0,role:'body',theme:'雨夜码头'}]}));
      window.fetch=(path,opts)=>path.startsWith('/api/canvas/batch/')
        ? Promise.resolve(new Response(JSON.stringify({
          batch:{id:'batch',title:'渡船',workflowKind:'novel_promo',status:'paused_plan_review',items},
          stats:{enabled:2,partial:0,done:0,totalImages:2,doneImages:0},images:{}
        }),{headers:{'Content-Type':'application/json'}})) : old(path,opts);
      const review=createXhsBatchController({state:testState,catalog:{styles:[],layouts:[]},
        ctx:{},modRes:{},recordEdit(){},renderWorkspace(){}});
      await review.openReviewStudio('batch','ep2',testState.graph.nodes[0]);
    }""")
    expect(p.locator(".xhs-studio-head-right .cs-launch")).to_have_count(0)
    expect(p.get_by_text("配音与视频", exact=True)).to_have_count(0)
    assert not errors, errors
    print("comic sound UI passed")
