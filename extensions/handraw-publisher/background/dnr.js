// Scoped declarativeNetRequest dynamic header helper.
// Rules ONLY affect requests initiated by this extension itself, never user tabs.

let ruleCounter = 1;

export async function withHeaderRules(rules, fn) {
  const addedIds = [];
  const base = 50000 + (Date.now() % 40000);
  const addRules = (rules || []).map((rule) => {
    const id = base + (ruleCounter++ % 9000);
    addedIds.push(id);
    return {
      id,
      priority: 1,
      action: {
        type: "modifyHeaders",
        requestHeaders: Object.entries(rule.headers || {}).map(([header, value]) => ({
          header,
          operation: "set",
          value: String(value),
        })),
      },
      condition: {
        urlFilter: rule.urlFilter,
        initiatorDomains: [chrome.runtime.id],
        resourceTypes: rule.resourceTypes || ["xmlhttprequest", "other"],
      },
    };
  });

  if (addRules.length > 0) {
    await chrome.declarativeNetRequest.updateDynamicRules({ addRules });
  }
  try {
    return await fn();
  } finally {
    if (addedIds.length > 0) {
      await chrome.declarativeNetRequest.updateDynamicRules({ removeRuleIds: addedIds }).catch(() => {});
    }
  }
}

export async function fetchWithTimeout(url, options = {}, timeoutMs = 30000) {
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), timeoutMs);
  try {
    return await fetch(url, {
      ...options,
      credentials: options.credentials || "include",
      signal: ctrl.signal,
    });
  } catch (err) {
    if (err?.name === "AbortError") {
      throw new Error(`请求超时（${Math.round(timeoutMs / 1000)}s）：${url}`);
    }
    throw err;
  } finally {
    clearTimeout(timer);
  }
}

export async function getCookieValue(url, name) {
  try {
    const c = await chrome.cookies.get({ url, name });
    return c?.value || "";
  } catch {
    return "";
  }
}

export async function hasCookies(domain, names) {
  try {
    const all = await chrome.cookies.getAll({ domain });
    const set = new Set(all.map((c) => c.name));
    return names.some((n) => set.has(n));
  } catch {
    return false;
  }
}
