// Serialize writes so each edit uses the revision returned by its predecessor.
export function assetAutosave(report) {
  const pending = new Map();
  let running, timer;
  async function drain() {
    while (pending.size) {
      const [status, write] = pending.entries().next().value;
      status.textContent = "保存中…";
      try {
        await write();
      } catch (error) {
        if (pending.get(status) !== write) continue;
        status.textContent = "";
        const retry = document.createElement("button");
        retry.type = "button";
        retry.className = "btn btn-sm";
        retry.textContent = "保存失败 · 重试";
        retry.onclick = flush;
        status.append(retry);
        report(error?.message || "自动保存失败，请重试");
        return false;
      }
      if (pending.get(status) === write) {
        pending.delete(status);
        status.textContent = "已自动保存";
      }
    }
    return true;
  }
  function flush() {
    clearTimeout(timer);
    if (!running) running = drain().finally(() => { running = null; });
    return running;
  }
  function bind(container, save) {
    const status = document.createElement("span");
    status.className = "muted";
    status.style.fontSize = "12px";
    status.setAttribute("role", "status");
    function schedule() {
      pending.set(status, () => save());
      status.textContent = "待保存";
      clearTimeout(timer);
      timer = setTimeout(flush, 550);
    }
    container.addEventListener("input", e => {
      if (e.isComposing) { clearTimeout(timer); return; }
      if (e.target.matches('textarea,input:not([type=file]):not([type=search])')) schedule();
    });
    container.addEventListener("compositionend", schedule);
    container.addEventListener("change", e => {
      if (e.target.matches("select")) schedule();
    });
    container.addEventListener("focusout", () => { if (pending.has(status)) void flush(); });
    return { schedule, status };
  }
  function guard(e) {
    if (!pending.size) return;
    const button = e.target.closest("button");
    if (!button || pending.has(button.parentElement)) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    flush().then(ok => { if (ok && button.isConnected) button.click(); });
  }
  return { bind, flush, guard, busy: () => pending.size > 0 };
}
