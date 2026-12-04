// Auto-pairing config loader + loopback WebSocket client + scoped media fetcher.

const DEFAULT_CONFIG = {
  clientUrl: "http://127.0.0.1:18520",
  publishToken: "",
  siteBase: "https://handraw-style.com",
};

export function normalizeBase(url) {
  return String(url || "").trim().replace(/\/+$/, "");
}

async function loadBundledDefaults() {
  try {
    const resp = await fetch(chrome.runtime.getURL("defaults.json"), { cache: "no-store" });
    if (!resp.ok) return {};
    const data = await resp.json();
    return data && typeof data === "object" ? data : {};
  } catch {
    return {};
  }
}

export async function loadConfig() {
  const [stored, bundled] = await Promise.all([
    chrome.storage.local.get(["config", "lastBundledToken"]),
    loadBundledDefaults(),
  ]);
  const saved = stored.config || {};
  const bundledToken = String(bundled.publishToken || "").trim();
  const bundledUrl = normalizeBase(bundled.clientUrl || "");
  const bundledSite = normalizeBase(bundled.siteBase || "");

  const merged = {
    ...DEFAULT_CONFIG,
    ...(bundledUrl ? { clientUrl: bundledUrl } : {}),
    ...(bundledSite ? { siteBase: bundledSite } : {}),
    ...(bundledToken ? { publishToken: bundledToken } : {}),
    ...saved,
  };

  // Auto-adopt pre-paired token on fresh install or when rotated by local client.
  const savedToken = String(saved.publishToken || "").trim();
  const lastBundled = String(stored.lastBundledToken || "").trim();
  if (bundledToken && (!savedToken || (lastBundled && savedToken === lastBundled && bundledToken !== lastBundled))) {
    merged.publishToken = bundledToken;
    if (bundledUrl) merged.clientUrl = bundledUrl;
    if (bundledSite && !saved.siteBase) merged.siteBase = bundledSite;
    await chrome.storage.local.set({ config: merged, lastBundledToken: bundledToken });
  }
  return merged;
}

export async function saveConfig(patch) {
  const next = { ...(await loadConfig()), ...patch };
  await chrome.storage.local.set({ config: next });
  return next;
}

export async function fetchJobMedia(jobId, idx, filenameHint = "", mimeHint = "image/png") {
  const cfg = await loadConfig();
  const base = normalizeBase(cfg.clientUrl);
  const url = `${base}/api/publisher/jobs/${encodeURIComponent(jobId)}/media/${encodeURIComponent(String(idx))}`;
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), 30000);
  let resp;
  try {
    resp = await fetch(url, {
      method: "GET",
      headers: {
        "X-Handraw-Publish-Token": cfg.publishToken,
      },
      signal: ctrl.signal,
    });
  } catch (err) {
    if (err?.name === "AbortError") {
      throw new Error(`拉取本地图片 #${idx} 超时`);
    }
    throw err;
  } finally {
    clearTimeout(timer);
  }
  if (!resp.ok) {
    throw new Error(`拉取本地图片 #${idx} 失败（HTTP ${resp.status}）`);
  }
  const blob = await resp.blob();
  const mime = blob.type || mimeHint || "image/png";
  const ext = mime.includes("jpeg") ? "jpg" : (mime.includes("webp") ? "webp" : (mime.includes("gif") ? "gif" : "png"));
  const filename = filenameHint || `image_${idx}.${ext}`;
  return { blob, filename, mime };
}

export async function blobToDataUrl(blob) {
  const buf = await blob.arrayBuffer();
  const bytes = new Uint8Array(buf);
  let binary = "";
  const chunk = 0x8000;
  for (let i = 0; i < bytes.length; i += chunk) {
    binary += String.fromCharCode(...bytes.subarray(i, i + chunk));
  }
  return `data:${blob.type || "image/png"};base64,${btoa(binary)}`;
}

async function getOrCreateClientId() {
  try {
    const { clientId } = await chrome.storage.local.get("clientId");
    if (clientId && typeof clientId === "string") return clientId;
    const next = (typeof crypto?.randomUUID === "function"
      ? crypto.randomUUID()
      : `pub_${Date.now()}_${Math.random().toString(36).slice(2, 10)}`);
    await chrome.storage.local.set({ clientId: next });
    return next;
  } catch {
    return `pub_${Date.now()}`;
  }
}

export class PublisherBridge {
  constructor(onMessage, onStatusChange) {
    this.onMessage = onMessage;
    this.onStatusChange = onStatusChange;
    this.ws = null;
    this.connected = false;
    this.lastError = "";
    this.reconnectTimer = null;
    this.heartbeatTimer = null;
    this.reconnectAttempts = 0;
    this.lastConnectedAt = 0;
    this.lastActivityAt = 0;
    this.superseded = false;
    this.version = chrome.runtime.getManifest().version || "1.0.0";
  }

  isHealthy() {
    if (!this.connected || !this.ws || this.ws.readyState !== WebSocket.OPEN) return false;
    if (this.lastActivityAt > 0 && Date.now() - this.lastActivityAt > 45000) return false;
    return true;
  }

  reconnect(force = false) {
    this.superseded = false;
    this._cleanupSocket();
    this.connected = false;
    this.connect(force);
  }

  async connect(force = false) {
    if (!force && this.ws && (this.ws.readyState === WebSocket.OPEN || this.ws.readyState === WebSocket.CONNECTING)) {
      return;
    }
    const [cfg, clientId] = await Promise.all([loadConfig(), getOrCreateClientId()]);
    const base = normalizeBase(cfg.clientUrl);
    if (!base || !cfg.publishToken) {
      this.lastError = "未配置本机客户端地址或配对 Token";
      this._notify();
      return;
    }
    const wsBase = base.replace(/^http:\/\//i, "ws://").replace(/^https:\/\//i, "wss://");
    const wsUrl =
      `${wsBase}/api/publisher/ws?token=${encodeURIComponent(cfg.publishToken)}` +
      `&v=${encodeURIComponent(this.version)}&cid=${encodeURIComponent(clientId)}` +
      (force ? "&force=1" : "");

    this._cleanupSocket();
    try {
      const ws = new WebSocket(wsUrl);
      this.ws = ws;

      ws.onopen = () => {
        this.connected = true;
        this.superseded = false;
        this.lastError = "";
        this.reconnectAttempts = 0;
        this.lastConnectedAt = Date.now();
        this.lastActivityAt = Date.now();
        if (this.reconnectTimer) {
          clearTimeout(this.reconnectTimer);
          this.reconnectTimer = null;
        }
        this.send({ type: "hello", version: this.version, clientId, force: Boolean(force) });
        this._startHeartbeat();
        this._notify();
      };

      ws.onmessage = (ev) => {
        this.lastActivityAt = Date.now();
        try {
          const msg = JSON.parse(String(ev.data || "{}"));
          if (msg.type === "pong" || msg.type === "welcome") return;
          this.onMessage(msg);
        } catch {
          // ignore malformed frames
        }
      };

      ws.onclose = (ev) => {
        this.connected = false;
        this._stopHeartbeat();
        this.ws = null;
        if (ev?.code === 4009) {
          // Superseded by a newer extension version or another active browser profile (#302).
          // Back off to 60s standby instead of 1s ping-pong reconnects.
          this.superseded = true;
          this.lastError = ev.reason || "已由更高版本或其他浏览器窗口接管（点「重连」可切换至此窗口）";
          this._notify();
          this._scheduleReconnect(60000);
          return;
        }
        this._notify();
        this._scheduleReconnect();
      };

      ws.onerror = () => {
        this.lastError = "未检测到运行中的手绘风客户端（127.0.0.1:18520）";
        this._notify();
      };
    } catch (err) {
      this.lastError = err?.message || "WebSocket 连接失败";
      this.connected = false;
      this._notify();
      this._scheduleReconnect();
    }
  }

  send(obj) {
    if (!this.ws || this.ws.readyState !== WebSocket.OPEN) return false;
    try {
      this.ws.send(JSON.stringify(obj));
      return true;
    } catch {
      return false;
    }
  }

  _startHeartbeat() {
    this._stopHeartbeat();
    // 15s ping keeps MV3 Service Worker active and detects silent half-open sockets (#300).
    this.heartbeatTimer = setInterval(() => {
      if (this.lastActivityAt > 0 && Date.now() - this.lastActivityAt > 40000) {
        this.reconnect();
        return;
      }
      if (!this.send({ type: "ping", ts: Date.now() })) {
        this._stopHeartbeat();
        this._scheduleReconnect();
      }
    }, 15000);
  }

  _stopHeartbeat() {
    if (this.heartbeatTimer) {
      clearInterval(this.heartbeatTimer);
      this.heartbeatTimer = null;
    }
  }

  _cleanupSocket() {
    this._stopHeartbeat();
    if (this.ws) {
      this.ws.onopen = null;
      this.ws.onmessage = null;
      this.ws.onclose = null;
      this.ws.onerror = null;
      try { this.ws.close(); } catch {}
      this.ws = null;
    }
  }

  _scheduleReconnect(fixedDelayMs = 0) {
    if (this.reconnectTimer) return;
    let delay = fixedDelayMs;
    if (!delay) {
      const warm = this.lastConnectedAt > 0 && Date.now() - this.lastConnectedAt < 5 * 60 * 1000;
      const baseDelay = warm ? 1000 : 8000;
      const maxDelay = warm ? 6000 : 30000;
      delay = Math.min(baseDelay * Math.pow(1.6, Math.min(this.reconnectAttempts, 6)), maxDelay);
      this.reconnectAttempts++;
    }
    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null;
      this.connect(false);
    }, delay);
  }

  _notify() {
    if (typeof this.onStatusChange === "function") {
      this.onStatusChange({
        connected: this.connected,
        lastError: this.lastError,
        version: this.version,
      });
    }
  }
}
