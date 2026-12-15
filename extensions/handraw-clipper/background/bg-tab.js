// Safe background tab helper for MV3 Service Workers (#535).
// Avoids Chrome's "No current window" error when Chrome is running in the
// background/tray or has no currently focused normal browser window.

export async function openBackgroundTab(url) {
  let targetWindowId = null;
  try {
    const wins = await chrome.windows.getAll({ windowTypes: ["normal"] });
    if (Array.isArray(wins) && wins.length > 0) {
      const preferred =
        wins.find((w) => w.focused) ||
        wins.find((w) => w.state !== "minimized") ||
        wins[0];
      if (preferred && typeof preferred.id === "number") {
        targetWindowId = preferred.id;
      }
    }
  } catch {
    // Fall through to fallback window creation below.
  }

  if (targetWindowId !== null) {
    try {
      const tab = await chrome.tabs.create({ windowId: targetWindowId, url, active: false });
      return {
        tab,
        cleanup: async () => {
          if (tab?.id != null) await chrome.tabs.remove(tab.id).catch(() => {});
        },
      };
    } catch {
      // Fall through to explicit user-actionable error below.
    }
  }

  // Never spawn a fresh blank/unlogged-in Chrome window that traps the user on a
  // login wall (#557). Surface a clear prompt so the user reuses their logged-in Chrome.
  throw new Error("未检测到已打开的 Chrome 窗口，请先打开你已登录目标平台的 Chrome 浏览器后重试");
}
