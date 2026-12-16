const PLATFORM_LABELS = {
  weixin: { name: "微信公众号", loginUrl: "https://mp.weixin.qq.com/" },
  xiaohongshu: { name: "小红书", loginUrl: "https://creator.xiaohongshu.com/login" },
  x: { name: "X (Twitter)", loginUrl: "https://x.com/i/flow/login" },
  x_article: { name: "X 长文", loginUrl: "https://x.com/compose/articles" },
  x_post: { name: "X 推文", loginUrl: "https://x.com/compose/post" },
  toutiao: { name: "今日头条", loginUrl: "https://mp.toutiao.com/auth/page/login" },
  zhihu: { name: "知乎专栏", loginUrl: "https://www.zhihu.com/signin" },
  baijiahao: { name: "百家号", loginUrl: "https://baijiahao.baidu.com/builder/theme/bjh/login" },
};

const connBadge = document.getElementById("connBadge");
const connHint = document.getElementById("connHint");
const platformList = document.getElementById("platformList");
const historyList = document.getElementById("historyList");
const clientUrlIn = document.getElementById("clientUrlIn");
const tokenIn = document.getElementById("tokenIn");

function renderState(res) {
  if (!res?.ok) return;
  const st = res.status || {};
  connBadge.textContent = st.connected ? "已连接" : "未连接";
  connBadge.className = "badge " + (st.connected ? "is-on" : "is-off");
  connHint.textContent = st.connected
    ? `已连接到本机手绘风客户端（v${st.version || "1.0.0"}），可直接从客户端点击「🚀 发布」写入各平台草稿箱。`
    : (st.lastError || "未检测到运行中的手绘风客户端，请先启动手绘风客户端后点击「重新连接」。");

  if (res.config?.clientUrl && !clientUrlIn.value) {
    clientUrlIn.value = res.config.clientUrl;
  }

  const plats = res.platforms || {};
  platformList.innerHTML = "";
  for (const key of ["weixin", "xiaohongshu", "x", "toutiao", "zhihu", "baijiahao"]) {
    const meta = PLATFORM_LABELS[key];
    const info = plats[key] || {};
    const row = document.createElement("div");
    row.className = "plat-row";

    const left = document.createElement("div");
    const nameEl = document.createElement("div");
    nameEl.className = "plat-name";
    nameEl.textContent = meta.name;
    const subEl = document.createElement("div");
    subEl.className = "plat-user";
    subEl.textContent = info.isAuthenticated ? (info.username || "已登录") : "未检测到登录态";
    left.append(nameEl, subEl);

    const right = document.createElement("div");
    if (info.isAuthenticated) {
      const ok = document.createElement("span");
      ok.className = "plat-ok";
      ok.textContent = "已登录";
      right.appendChild(ok);
    } else {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "btn-link";
      btn.textContent = "去登录 ↗";
      btn.onclick = () => chrome.tabs.create({ url: info.loginUrl || meta.loginUrl });
      right.appendChild(btn);
    }

    row.append(left, right);
    platformList.appendChild(row);
  }

  const hist = Array.isArray(res.recentPublishes) ? res.recentPublishes : [];
  historyList.innerHTML = "";
  if (hist.length === 0) {
    const empty = document.createElement("div");
    empty.className = "hint";
    empty.textContent = "暂无同步记录，请在手绘风客户端点击「🚀 发布」";
    historyList.appendChild(empty);
  } else {
    for (const item of hist.slice(0, 8)) {
      const div = document.createElement("div");
      div.className = "hist-item";
      const top = document.createElement("div");
      top.className = "hist-top";
      const pName = PLATFORM_LABELS[item.platform]?.name || item.platform;
      const tSpan = document.createElement("span");
      tSpan.textContent = `${item.ok ? "✅" : "❌"} ${pName} · ${(item.title || "").slice(0, 14)}`;
      top.appendChild(tSpan);
      div.appendChild(top);

      if (item.ok && item.draftUrl) {
        const a = document.createElement("a");
        a.className = "hist-link";
        a.href = item.draftUrl;
        a.target = "_blank";
        a.textContent = "打开草稿箱 ↗";
        div.appendChild(a);
      } else if (item.error) {
        const err = document.createElement("div");
        err.className = "plat-user";
        err.textContent = item.error;
        div.appendChild(err);
      }
      historyList.appendChild(div);
    }
  }
}

async function load() {
  const res = await chrome.runtime.sendMessage({ type: "GET_STATE" });
  renderState(res);
}

document.getElementById("reconnectBtn").onclick = async () => {
  await chrome.runtime.sendMessage({ type: "RECONNECT" });
  setTimeout(load, 400);
};

document.getElementById("refreshAuthBtn").onclick = async () => {
  const btn = document.getElementById("refreshAuthBtn");
  btn.textContent = "检测中…";
  await chrome.runtime.sendMessage({ type: "REFRESH_AUTH" });
  btn.textContent = "刷新状态";
  await load();
};

document.getElementById("saveCfgBtn").onclick = async () => {
  const patch = { clientUrl: clientUrlIn.value.trim() || "http://127.0.0.1:18520" };
  if (tokenIn.value.trim()) patch.publishToken = tokenIn.value.trim();
  await chrome.runtime.sendMessage({ type: "SAVE_CONFIG", ...patch });
  tokenIn.value = "";
  setTimeout(load, 400);
};

load();
