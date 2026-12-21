"""Run with Python, Playwright and Microsoft Edge. All network calls are mocked."""

from pathlib import Path
from urllib.parse import parse_qs, urlsplit

from playwright.sync_api import expect, sync_playwright


WEB = Path(__file__).resolve().parents[1] / "web"


def test_radar_search():
    queries = []
    account = dict(id="demo", name="测试号", platform="wechat_article", engine="cloud", status="ok")

    def serve(route):
        url = urlsplit(route.request.url)
        if url.path == "/":
            return route.fulfill(content_type="text/html", body='<main id="main"><div id="root"></div></main>')
        if url.path.startswith("/js/"):
            script = (WEB / url.path.lstrip("/")).resolve()
            if script.is_relative_to(WEB / "js") and script.suffix == ".js":
                return route.fulfill(path=script, content_type="text/javascript")
        if url.path == "/api/viral/radar/overview":
            return route.fulfill(json={"accounts": [account]})
        if url.path == "/api/viral/radar/posts":
            queries.append(parse_qs(url.query).get("q", [""])[0])
            return route.fulfill(json={"posts": [], "unreadTotal": len(queries)})
        return route.fulfill(json={"items": []})

    with sync_playwright() as pw:
        browser = pw.chromium.launch(channel="msedge")
        page = browser.new_page()
        page.route("**/*", serve)
        page.goto("http://localhost/")
        page.evaluate("""async () => {
            sessionStorage.setItem("handraw_viral_view_state", JSON.stringify({
                radarPlatform: "wechat_article", radarAccountId: "demo"
            }));
            window.EventSource = class { constructor() { window.events = this; } };
            const api = await import("/js/api.js");
            api.setAuthState({ loggedIn: true });
            api.connectEvents();
            const { renderViral } = await import("/js/views/viral.js");
            await renderViral(document.querySelector("#root"), {});
        }""")
        search = page.locator(".pp-search-input")
        unread = page.locator(".pp-filter-chip").filter(has_text="未读")
        search.fill("t")
        expect(unread).to_have_text("未读 2")
        expect(search).to_be_focused()
        search.clear()
        expect(unread).to_have_text("未读 3")
        expect(search).to_be_focused()

        # Let the search debounce expire while there is an uncommitted candidate.
        cdp = page.context.new_cdp_session(page)
        cdp.send("Input.imeSetComposition", {"text": "gong", "selectionStart": 4, "selectionEnd": 4})
        page.wait_for_timeout(350)
        assert queries == ["", "t", ""]
        account.update(status="error", lastError="该公众号暂未被收录")
        page.evaluate("""account => events.onmessage({ data: JSON.stringify({
            type: "viral_radar", data: { action: "sync_error", accountId: account.id, error: account.lastError }
        }) })""", account)
        expect(unread).to_have_text("未读 4")
        expect(page.locator(".vr-active-creator-bar")).to_contain_text(account["lastError"])
        expect(search).to_be_focused()
        expect(search).to_have_value("gong")
        assert search.evaluate("el => el.selectionStart") == 4
        cdp.send("Input.insertText", {"text": "公众号"})
        page.keyboard.press("ArrowLeft")
        expect(unread).to_have_text("未读 5")
        expect(search).to_be_focused()
        expect(search).to_have_value("公众号")
        assert search.evaluate("el => el.selectionStart") == 2
        assert queries == ["", "t", "", "", "公众号"]
        browser.close()


if __name__ == "__main__":
    test_radar_search()
