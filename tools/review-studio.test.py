"""Edge / Playwright regression test for the full-screen storyboard review studio.
Run with python tools/review-studio.test.py. No live models, files or accounts.
"""
from pathlib import Path
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright


WEB = Path(__file__).resolve().parents[1] / "web"


def serve(route):
    path = urlsplit(route.request.url).path
    if path == "/":
        return route.fulfill(content_type="text/html", body="""
          <meta charset="utf-8"><link rel="stylesheet" href="/css/app.css">
          <link rel="stylesheet" href="/css/studio.css">
          <dialog id="app-dialog"><div class="modal-head"><span id="app-dialog-title"></span></div>
          <div id="app-dialog-body"></div><div id="app-dialog-foot"></div></dialog>""")
    if path.startswith("/files/"):
        return route.fulfill(content_type="image/svg+xml", body="""
          <svg xmlns="http://www.w3.org/2000/svg" width="600" height="800">
          <circle cx="300" cy="300" r="200" fill="#bf573d"/></svg>""")
    file = (WEB / path.lstrip("/")).resolve()
    if file.is_relative_to(WEB) and file.suffix in (".js", ".css") and file.is_file():
        return route.fulfill(path=file, content_type="text/javascript" if file.suffix == ".js" else "text/css")
    return route.fulfill(json={"items": []})


def test_review_studio():
    with sync_playwright() as pw:
        browser = pw.chromium.launch(channel="msedge")
        page = browser.new_page(viewport={"width": 1440, "height": 870})
        page.route("**/*", serve)
        errors = []
        page.on("pageerror", lambda err: errors.append(str(err)))
        page.goto("http://localhost/")
        page.evaluate("""async () => {
          const { createXhsBatchController } = await import('/js/views/canvas-xhs-batch.js');
          const { setAuthState } = await import('/js/api.js');
          setAuthState({loggedIn:true});
          const slides = Array.from({length:20}, (_,i) => ({
            index:i, role:'body', imageId:'im'+i, theme:'雨夜的码头上，江面泛起涟漪。'.repeat(i%3 ? 1 : 22)
          }));
          const items = Array.from({length:22}, (_,index) => ({
            id:'ep'+index, index, topic:'测试篇目'+index, status:'plan_ready', planSlides:structuredClone(slides)
          }));
          const images = Object.fromEntries(slides.map(({imageId:id}) => [id,{id,status:'done',path:'/files/'+id}]));
          window.detail = {batch:{id:'test', workflowKind:'novel_promo', status:'paused_plan_review', items},
            stats:{enabled:22, partial:0, done:1, totalImages:440, doneImages:20}, images};
          window.pending = [];
          window.reply = (body, status=200) => new Response(JSON.stringify(body), {
            status, headers:{'Content-Type':'application/json'}
          });
          window.fetch = async (path, opts={}) => {
            if (opts.method==='GET') return reply(detail);
            if (opts.method==='PATCH') {
              detail.batch.items = JSON.parse(opts.body).items;
              return reply({batch:detail.batch});
            }
            if (path === '/api/prompt') {
              const body = JSON.parse(opts.body);
              if (body.novelPage.slide.themeEdited) {
                return reply({editablePrompt:'主题：'+body.theme});
              }
              return reply({editablePrompt:"画面以远处的船为主，人物立在岸边。",result:{primary:"自动预览"}});
            }
            window.lastPath = path;
            window.lastBody = JSON.parse(opts.body || '{}');
            return new Promise(resolve => pending.push(resolve));
          };
          const ctrl = createXhsBatchController({ state:{graph:{nodes:[],edges:[]}}, catalog:{styles:[],layouts:[]},
            ctx:{}, modRes:{}, recordEdit(){}, renderWorkspace(){} });
          window.ctrl = ctrl;
          await ctrl.openReviewStudio('test','ep14');
          window.sc = document.querySelector('.xhs-studio-main-scroll');
          window.rail = document.querySelector('.xhs-studio-rail-list');
          window.card = () => document.querySelectorAll('.xhs-studio-slide-card')[13];
          window.position = () => [sc.scrollTop,rail.scrollTop,card().getBoundingClientRect().top];
          rail.scrollTop = 550;
          sc.scrollTop += card().getBoundingClientRect().top - 180;
        }""")
        expect(page.locator(".pc-xhs-style-chip.is-clickable")).to_have_count(0)
        cards = page.locator(".xhs-studio-slide-card")
        current = cards.nth(13)
        busy = current.locator(".review-ink")
        start = page.evaluate("position()")
        assert min(start[:2]) > 0
        current.get_by_text("重出这张").click()
        expect(busy).to_be_visible()
        assert busy.evaluate("node => node.getAnimations({subtree:true}).length") > 0
        assert page.evaluate("position()") == start
        cards.nth(14).get_by_text("重出这张").click()
        page.evaluate("""() => {
          detail.images.im14.status = 'queued';
          pending.pop()(reply({batch:detail.batch,image:detail.images.im14}));
        }""")
        # The first POST is still pending while polling the second image.
        expect(cards.nth(14).get_by_text("排队等待绘制")).to_be_visible()
        page.wait_for_timeout(1700)
        expect(busy).to_be_visible()
        assert page.evaluate("position()") == start
        page.evaluate("""() => {
          detail.images.im13.status = 'running';
          pending.shift()(reply({batch:detail.batch,image:detail.images.im13}));
          sc.scrollTop += 560;
        }""")
        moved = page.evaluate("position()")
        page.evaluate("() => {detail.images.im13.status='done';detail.images.im14.status='failed'}")
        expect(cards.nth(14).locator(".is-failed")).to_be_visible()
        expect(busy).to_have_count(0)
        assert page.evaluate("position()") == moved
        page.get_by_text("宽栏长文审").click()
        page.evaluate("sc.scrollTop += card().getBoundingClientRect().top - 180")
        start = page.evaluate("position()")
        page.emulate_media(reduced_motion="reduce")
        current.get_by_text("重规划").click()
        page.get_by_text("仅重规划此镜").click()
        expect(busy).to_be_visible()
        assert not busy.evaluate("node => node.getAnimations({subtree:true}).length")
        assert page.evaluate("position()") == start
        page.evaluate("pending.shift()(reply({error:'测试失败'},500))")
        expect(busy).to_have_count(0)
        assert page.evaluate("position()") == start
        # Editing opens the spacious dual-pane stacked editor without overwriting the script (#823).
        original = current.locator("textarea").input_value()
        current.get_by_text("编辑提示词").click()
        editor_modal = page.locator("dialog.xhs-prompt-editor-modal[open]")
        expect(editor_modal).to_be_visible()
        field = editor_modal.get_by_label("P14 出图提示词")
        expect(field).to_be_focused(timeout=4000)
        expect(field).to_have_value("画面以远处的船为主，人物立在岸边。")
        edited = "清晨码头，近景是打在船舷上的浪花。"
        field.fill(edited)
        editor_modal.get_by_role("button", name="保存并出图").click()
        expect(busy).to_be_visible()
        page.wait_for_function("lastPath.endsWith('/ep14/slides/13/generate')", timeout=4000)
        assert page.evaluate("detail.batch.items[14].planSlides[13].promptOverride") == edited
        assert page.evaluate("detail.batch.items[14].planSlides[13].theme") == original
        assert page.evaluate("detail.batch.items[14].planSlides.filter(sl=>sl.promptOverride).length") == 1
        page.evaluate("pending.shift()(reply({error:'模拟出图失败'},500))")
        expect(busy).to_have_count(0)
        expect(current.locator(".xhs-studio-override-snippet")).to_contain_text(edited)
        current.get_by_text("编辑提示词").click()
        expect(editor_modal).to_be_visible()
        expect(field).to_have_value(edited)
        field.press("Control+Enter")
        expect(busy).to_be_visible()
        page.wait_for_function("pending.length > 0", timeout=4000)
        page.evaluate("pending.shift()(reply({batch:detail.batch,image:detail.images.im13}))")
        expect(busy).to_have_count(0)
        expect(current.locator(".xhs-studio-override-snippet")).to_contain_text(edited)
        assert page.evaluate("position()") == start
        current.get_by_role("button", name="恢复自动").click()
        expect(current.locator("textarea")).to_have_value(original)
        page.keyboard.press("Control+s")
        page.wait_for_function("!detail.batch.items[14].planSlides[13].promptOverride", timeout=4000)
        revised = "夜风吹散了雾，渡船靠岸了。"
        current.locator("textarea").fill(revised)
        current.get_by_text("编辑提示词").click()
        expect(field).to_have_value("主题：" + revised)
        editor_modal.get_by_role("button", name="保存并出图").click()
        expect(busy).to_be_visible()
        page.wait_for_function("detail.batch.items[14].planSlides[13].themeEdited && pending.length")
        assert page.evaluate("detail.batch.items[14].planSlides[13].theme") == revised
        assert page.evaluate("detail.batch.items[14].planSlides.filter(sl=>sl.themeEdited).length") == 1
        assert not page.evaluate("detail.batch.items[14].planSlides[13].promptOverride")
        page.evaluate("pending.shift()(reply({batch:detail.batch,image:detail.images.im13}))")
        expect(busy).to_have_count(0)
        expect(current.locator("textarea")).to_have_value(revised)
        page.get_by_text("重出本篇全图").click()
        page.evaluate("""() => {
          detail.batch.status = 'running';
          pending.shift()(reply({batch:detail.batch}));
        }""")
        status = page.locator(".xhs-studio-overlay > .review-ink")
        expect(status).to_have_text("正在批量制作")
        assert page.evaluate("position()") == start
        page.evaluate("detail.batch.status = 'paused'")
        expect(status).to_have_count(0)
        assert page.evaluate("position()") == start
        # Whole-workflow replanning protects the current draft until all episodes succeed.
        action = page.get_by_role("button", name="↻ 重新规划全部分镜")
        modal = page.locator("dialog.modal-replan-all[open]")
        current.locator("textarea").fill("手改草稿")
        action.click()
        expect(modal).to_contain_text("22 篇 · 440 镜")
        expect(modal).to_contain_text("未保存")
        page.keyboard.press("Escape")
        expect(modal).to_have_count(0)
        expect(current.locator("textarea")).to_have_value("手改草稿")
        action.click()
        modal.get_by_label("调整要求").fill("突出动作")
        modal.get_by_text("开始规划").click()
        expect(modal.locator(".review-ink")).to_be_visible()
        assert page.evaluate("lastPath.endsWith('/test/replan') && lastBody.direction === '突出动作' && pending.length === 1")
        page.evaluate("""() => ctrl.handleBatchSSE({replan:{
          id:'test',current:2,total:22,requestId:lastBody.requestId
        }})""")
        expect(modal.locator(".review-ink")).to_contain_text("第 2 篇")
        modal.get_by_text("停止规划").click()
        page.evaluate("""() => {
          if (!lastBody.stop) throw Error("missing stop");
          pending.pop()(reply({stopped:true}));
          pending.shift()(reply({stopped:true}));
        }""")
        expect(modal).to_have_count(0)
        expect(current.locator("textarea")).to_have_value("手改草稿")
        action.click()
        modal.get_by_text("开始规划").click()
        page.evaluate("pending.shift()(reply({error:'模拟规划失败'},400))")
        expect(modal.get_by_role("alert")).to_contain_text("模拟规划失败")
        expect(modal.get_by_role("alert")).to_contain_text("原分镜已保留")
        expect(modal.get_by_text("返回审片台")).to_be_visible()
        expect(current.locator("textarea")).to_have_value("手改草稿")
        modal.get_by_text("重试规划").click()
        page.evaluate("""() => {
          detail.batch.status = 'paused_plan_review';
          detail.batch.items.forEach(it => {
            it.planSlides = it.planSlides.map((sl,index) => ({index,theme:it.id+' 新分镜 '+index}));
          });
          pending.shift()(reply({batch:detail.batch,stats:detail.stats}));
        }""")
        expect(modal).to_have_count(0)
        expect(current.locator("textarea")).to_have_value("ep14 新分镜 13")
        assert page.evaluate("pending.length === 0")

        # Progressive Storyboard Controls & Slide Lock Partial Replan (#835)
        current.locator(".xhs-slide-lock-btn").click()
        expect(current).to_have_class("xhs-studio-slide-card is-locked")
        expect(current.locator(".xhs-slide-locked-pill")).to_be_visible()
        action.click()
        expect(modal).to_contain_text("保留已锁定的 1 镜")
        modal.get_by_text("纯漫画分镜").click()
        modal.locator(".sb-adv-toggle").click()
        expect(modal.locator(".sb-adv-body")).to_be_visible()
        modal.locator(".sb-adv-body").get_by_text("少一点").click()
        modal.locator(".sb-adv-body").get_by_text("少字气泡").click()
        modal.get_by_label("调整要求").fill("冷青雨夜电影打光")
        modal.get_by_text("开始规划").click()
        assert page.evaluate("""
          lastPath.endsWith('/test/replan')
          && lastBody.preserveLocked === true
          && Array.isArray(lastBody.lockedSlides?.ep14) && lastBody.lockedSlides.ep14.includes(13)
          && lastBody.formatStrategy === 'comic_storyboard'
          && lastBody.episodeCounts?.ep14 === 14
          && lastBody.storyboardStrategy?.textDensity === 'minimal'
          && lastBody.direction === '冷青雨夜电影打光'
          && pending.length === 1
        """)
        page.evaluate("pending.shift()(reply({stopped:true}))")
        expect(modal).to_have_count(0)

        # Batch prompt patch modal sends slideIndices + skipLocked=true (#835)
        page.get_by_role("button", name="✨ 批量改提示词").click()
        patch_modal = page.locator("dialog.modal-replan-all[open]")
        expect(patch_modal).to_be_visible()
        patch_modal.locator("textarea").fill("统一改为黄昏逆光")
        patch_modal.get_by_role("button", name="✨ 开始批量微调").click()
        page.wait_for_function("lastPath.endsWith('/ep14/slides/batch-patch') && pending.length === 1", timeout=4000)
        assert page.evaluate("lastBody.skipLocked === true && lastBody.instruction === '统一改为黄昏逆光' && !lastBody.slideIndices.includes(13)")
        page.evaluate("pending.shift()(reply({batch:detail.batch,stats:detail.stats,updatedCount:19}))")
        expect(patch_modal).to_have_count(0)
        current.locator(".xhs-slide-lock-btn").click()

        # The director has one entry. It fills gaps unless the user explicitly selects overwrite.
        page.get_by_role("button", name="← 返回画布").click()
        page.evaluate("""async () => {
          detail.batch.items[1].planSlides = [];
          detail.batch.items[1].imageCount = 3;
          detail.batch.items[2].enabled = false;
          await ctrl.planDirectorScripts({id:"director",batchId:"test"});
        }""")
        checkbox = modal.get_by_label("覆盖已有分镜")
        expect(checkbox).not_to_be_checked()
        expect(modal).to_contain_text("1 篇 · 3 镜")
        expect(modal).to_contain_text("保留已规划的 20 篇")
        checkbox.check()
        expect(modal).to_contain_text("21 篇 · 403 镜")
        expect(modal.get_by_text("覆盖并规划")).to_be_visible()
        checkbox.uncheck()
        modal.get_by_text("补齐分镜").click()
        assert page.evaluate("lastBody.onlyMissing && pending.length === 1")
        page.evaluate("pending.shift()(reply({stopped:true}))")
        expect(modal).to_have_count(0)
        page.evaluate("""async () => {
          ctrl.closeReviewStudio();
          detail.batch.workflowKind = "xhs_batch";
          await ctrl.openReviewStudio("test", "ep14");
        }""")
        expect(page.locator(".pc-xhs-style-chip.is-clickable")).to_be_visible()
        assert not errors, errors
        browser.close()


if __name__ == "__main__":
    test_review_studio()
