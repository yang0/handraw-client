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
      // Target window may have just closed; fall through to creating a minimized window.
    }
  }

  // No normal window exists: open a minimized temporary window so silent
  // scraping still succeeds instead of throwing "No current window".
  const win = await chrome.windows.create({ url, focused: false, state: "minimized" });
  const tab = Array.isArray(win?.tabs) ? win.tabs[0] : null;
  if (!tab?.id) {
    if (win?.id != null) await chrome.windows.remove(win.id).catch(() => {});
    throw new Error("无法在 Chrome 中创建后台巡检标签页，请打开一个 Chrome 窗口后重试");
  }
  return {
    tab,
    cleanup: async () => {
      if (win?.id != null) {
        await chrome.windows.remove(win.id).catch(async () => {
          if (tab?.id != null) await chrome.tabs.remove(tab.id).catch(() => {});
        });
      } else if (tab?.id != null) {
        await chrome.tabs.remove(tab.id).catch(() => {});
      }
    },
  };
}
