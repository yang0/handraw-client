"""Asset inventory and nested style picker regression with simulated responses."""

from pathlib import Path
from playwright.sync_api import sync_playwright, expect
from urllib.parse import urlsplit
import re

WEB = Path(__file__).resolve().parents[1] / "web"


def serve(r):
    path = urlsplit(r.request.url).path
    if path == "/":
        return r.fulfill(
            content_type="text/html",
            body=re.sub(
                r"<script.*?</script>",
                "",
                (WEB / "index.html").read_text(encoding="utf8"),
                flags=re.S,
            ),
        )
    f = (WEB / path.lstrip("/")).resolve()
    if f.is_relative_to(WEB) and f.is_file() and f.suffix in (".js", ".css"):
        return r.fulfill(
            path=f, content_type="text/javascript" if f.suffix == ".js" else "text/css"
        )
    return r.fulfill(json={"items": []})


with sync_playwright() as pw:
    b = pw.chromium.launch(channel="msedge")
    p = b.new_page(viewport={"width": 1320, "height": 860})
    p.set_default_timeout(3600)
    p.route("**/*", serve)
    errors = []
    p.on("pageerror", lambda e: (errors.append(str(e)), print(e.stack)))
    p.goto("http://localhost/")
    p.evaluate("""async () => {
   document.body.innerHTML='<main id="root" style="height:820px;width:100%;overflow:auto"></main>'+document.querySelector('#app-dialog').outerHTML;
   const {setAuthState}=await import('/js/api.js');setAuthState({loggedIn:true});
   const {renderNovelStudio}=await import('/js/views/novel-studio.js');
   const kit=window.kit={id:'kit1',name:'渡船',defaultStyleId:'FA-001',characters:[{id:'a',name:'林遥',roleTag:'女主',looks:[{id:'l1',label:'旧衣',appearance:'白衣'},{id:'l2',label:'新衣',appearance:'蓝衣'}],activeLookId:'l1'}]};
   const manifest=window.m={assetKitId:'kit1'};
   const reply=obj=>new Response(JSON.stringify(obj),{headers:{'content-type':'application/json'}});
   const style=(number,name,color)=>({number,name,image:'data:image/svg+xml,'+encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64"><rect width="64" height="64" fill="'+color+'"/><circle cx="32" cy="32" r="18" fill="ivory"/></svg>')});
   window.fetch=async(path,opts={})=>{
    const body=JSON.parse(opts.body||'{}');
    if(path.startsWith('/api/novel-studio/tree?'))return reply({manifest, volumes:[]});
    if(path==='/api/novel-studio/assets/sync')return reply({assetKitId:'kit1'});
    if(path==='/api/novel-studio/projects/meta'){manifest.defaultStyleId=kit.defaultStyleId=body.defaultStyleId;return reply({ok:true});}
    if(path==='/api/resources/styles')return reply({items:[style('FA-001','暖色水彩','sandybrown'), style('FA-002','青绿山水','teal')]});
    if(path==='/api/asset-kits/kit1/items')kit.characters=[body.character];
    if(path.startsWith('/api/asset-kits'))return reply({kit,items:[kit]});
    return reply({items:[]});
   }
   await renderNovelStudio(root,{initialProjectDir:'test',initialTab:'assets',ctx:{go(){}}});
 }""")
    tabs = p.locator(".ns-tab-group")
    top = tabs.locator(".ns-tab-btn + .ak-style-cover-btn")
    expect(p.locator(".nsas-style-row")).to_have_count(0)
    expect(p.locator(".nsas-scan-row")).to_be_visible()
    overview = tabs.get_by_text("总览", exact=True)
    for width in (1320, 960, 720):
        p.set_viewport_size({"width": width, "height": 820})
        expect(top).to_be_in_viewport(ratio=1)
        assert tabs.evaluate("e => e.scrollWidth === e.clientWidth")
        assert abs(overview.bounding_box()["y"] - top.bounding_box()["y"]) < 10
    p.set_viewport_size({"width": 1320, "height": 820})
    expect(top).to_contain_text("暖色水彩")
    top.click()
    p.locator(".studio-resource-option").filter(has_text="青绿山水").first.click()
    p.wait_for_function("m.defaultStyleId==='FA-002' && kit.defaultStyleId==='FA-002'")
    expect(top).to_contain_text("青绿山水")

    overview.click()
    expect(p.locator(".ns-main .ak-style-cover-btn")).to_have_count(1)
    expect(top).to_contain_text("青绿山水")
    tabs.get_by_text("资产盘点", exact=True).click()

    def enter():
        p.get_by_role("button", name="角色工作台", exact=True).first.click()

    field = p.locator(".ak-look-style-field button")
    enter()
    expect(field).to_contain_text("跟随默认青绿山水")
    assert field.locator("img").evaluate("e=>e.naturalWidth>0")
    field.click()
    dlg = p.locator("dialog.modal-picker[open]")
    expect(dlg).to_be_visible()
    p.keyboard.press("Escape")
    expect(dlg).to_have_count(0)
    expect(field).to_contain_text("跟随默认青绿山水")
    field.click()
    dlg.locator(".studio-resource-option").filter(has_text="暖色水彩").first.click()
    p.wait_for_function(
        "kit.characters[0].looks[0].stylePinned && kit.characters[0].looks[0].styleId==='FA-001'"
    )
    expect(field).to_contain_text("单独设置暖色水彩")
    p.keyboard.press("Escape")
    enter()
    expect(field).to_contain_text("单独设置暖色水彩")
    field.click()
    dlg.get_by_text("跟随默认画风", exact=True).click()
    p.wait_for_function(
        "!kit.characters[0].looks[0].stylePinned && !kit.characters[0].looks[0].styleId"
    )
    expect(field).to_contain_text("跟随默认青绿山水")
    field.click()
    dlg.locator(".studio-resource-option").filter(has_text="青绿山水").first.click()
    p.wait_for_function(
        "kit.characters[0].looks[0].stylePinned && kit.characters[0].looks[0].styleId==='FA-002'"
    )
    expect(field).to_contain_text("单独设置青绿山水")
    p.keyboard.press("Escape")
    top.click()
    p.locator(".studio-resource-option").filter(has_text="暖色水彩").first.click()
    expect(top).to_contain_text("暖色水彩")
    enter()
    expect(field).to_contain_text("单独设置青绿山水")
    assert not errors, errors
    print("PASS style picker")
    b.close()
