import { api, getCachedApi } from "../api.js";

const BUILTIN_EXT_IGNORE = new Set([
  "styles",
  "layouts",
  "colors",
  "tones",
  "assets",
  "characters",
  "props",
  "scenes",
]);

/**
 * Single source of truth for Asset Library sections (#840).
 * Imported by both the Asset Library page (asset-galleries.js) and
 * the Reference Picker modal (ref-picker.js) so their navigation never drifts.
 */
export const ASSET_LIBRARY_SECTIONS = [
  { id: "mine", label: "我的资产库", icon: "folder", emoji: "📁" },
  { id: "official", label: "官方图库", icon: "star", emoji: "⭐" },
  { id: "extensions", label: "扩展图库", icon: "photos", emoji: "🖼️" },
];

export const ASSET_KIT_IMAGE_KINDS = [
  { key: "character", label: "角色" },
  { key: "prop", label: "道具" },
  { key: "scene", label: "场景" },
  { key: "ref", label: "参考图" },
];

export const ASSET_KIT_KIND_LABELS = {
  character: "角色",
  prop: "道具",
  scene: "场景",
  ref: "参考图",
};

export const OFFICIAL_GALLERY_KINDS = {
  character: "角色",
  prop: "道具",
  scene: "场景",
};

export const OFFICIAL_GALLERY_CHOICES = [
  ["", "全部"],
  ["brand", "品牌合作"],
  ...Object.entries(OFFICIAL_GALLERY_KINDS),
];

export function matchesOfficialChoice(item, key) {
  if (!key) return true;
  return key === "brand" ? Boolean(item?.brand) : item?.kind === key;
}

export function isPersonalKitSummary(k) {
  return Boolean(k && k.id && !k.isOfficial && !k.isExtension && !k.isBuiltin);
}

/**
 * Extract all visual reference items from a full AssetKit document:
 * characters (all looks), props, scenes (all variants), and standalone refs.
 */
export function extractKitVisualItems(kit) {
  if (!kit || !kit.id) return [];
  const kitId = kit.id;
  const kitName = kit.name || kitId;
  const out = [];
  const seen = new Set();

  const pushUnique = (entry) => {
    if (!entry?.image) return;
    const dedup = `${entry.kind}:${entry.id}:${entry.image}`;
    if (seen.has(dedup)) return;
    seen.add(dedup);
    out.push(entry);
  };

  for (const ch of (Array.isArray(kit.characters) ? kit.characters : [])) {
    const looks = Array.isArray(ch.looks) && ch.looks.length
      ? ch.looks
      : [{ id: "look_1", label: "默认常态", refSpecs: ch.refSpecs }];
    const withImgLooks = looks.filter((lk) => lk?.refSpecs?.[0]?.path || lk?.refSpecs?.[0]?.localPath);
    for (const lk of withImgLooks) {
      const img = String(lk.refSpecs?.[0]?.path || lk.refSpecs?.[0]?.localPath || "").trim();
      if (!img) continue;
      const lookLabel = String(lk.label || "").trim();
      pushUnique({
        id: `${kitId}:${ch.id}:${lk.id || "look"}`,
        rawId: ch.id,
        kind: "character",
        kindLabel: ASSET_KIT_KIND_LABELS.character,
        kitId,
        kitName,
        name: withImgLooks.length > 1 && lookLabel ? `${ch.name || ch.id} · ${lookLabel}` : (ch.name || ch.id),
        image: img,
        tags: [kitName, ch.roleTag, lk.styleId].filter(Boolean),
        source: "asset",
        sourceLabel: `${kitName} · 角色`,
      });
    }
  }

  for (const pr of (Array.isArray(kit.props) ? kit.props : [])) {
    const img = String(pr?.refSpecs?.[0]?.path || pr?.refSpecs?.[0]?.localPath || "").trim();
    if (!img) continue;
    pushUnique({
      id: `${kitId}:${pr.id}`,
      rawId: pr.id,
      kind: "prop",
      kindLabel: ASSET_KIT_KIND_LABELS.prop,
      kitId,
      kitName,
      name: pr.name || pr.id,
      image: img,
      tags: [kitName].filter(Boolean),
      source: "asset",
      sourceLabel: `${kitName} · 道具`,
    });
  }

  for (const sc of (Array.isArray(kit.scenes) ? kit.scenes : [])) {
    const variants = Array.isArray(sc.variants) && sc.variants.length
      ? sc.variants
      : [{ id: "var_1", label: "", refSpecs: sc.refSpecs }];
    const withImgVars = variants.filter((v) => v?.refSpecs?.[0]?.path || v?.refSpecs?.[0]?.localPath);
    if (withImgVars.length) {
      for (const v of withImgVars) {
        const img = String(v.refSpecs?.[0]?.path || v.refSpecs?.[0]?.localPath || "").trim();
        if (!img) continue;
        const varLabel = String(v.label || "").trim();
        pushUnique({
          id: `${kitId}:${sc.id}:${v.id || "var"}`,
          rawId: sc.id,
          kind: "scene",
          kindLabel: ASSET_KIT_KIND_LABELS.scene,
          kitId,
          kitName,
          name: withImgVars.length > 1 && varLabel ? `${sc.name || sc.id} · ${varLabel}` : (sc.name || sc.id),
          image: img,
          tags: [kitName, v.styleId].filter(Boolean),
          source: "asset",
          sourceLabel: `${kitName} · 场景`,
        });
      }
    } else {
      const img = String(sc?.refSpecs?.[0]?.path || sc?.refSpecs?.[0]?.localPath || "").trim();
      if (img) {
        pushUnique({
          id: `${kitId}:${sc.id}`,
          rawId: sc.id,
          kind: "scene",
          kindLabel: ASSET_KIT_KIND_LABELS.scene,
          kitId,
          kitName,
          name: sc.name || sc.id,
          image: img,
          tags: [kitName].filter(Boolean),
          source: "asset",
          sourceLabel: `${kitName} · 场景`,
        });
      }
    }
  }

  for (const rf of (Array.isArray(kit.refs) ? kit.refs : [])) {
    const img = String(rf?.image || "").trim();
    if (!img) continue;
    pushUnique({
      id: `${kitId}:${rf.id || img}`,
      rawId: rf.id || "",
      kind: "ref",
      kindLabel: ASSET_KIT_KIND_LABELS.ref,
      kitId,
      kitName,
      name: rf.name || rf.id || "参考图",
      nameEn: rf.nameEn || "",
      image: img,
      tags: [kitName, ...(Array.isArray(rf.tags) ? rf.tags : [])].filter(Boolean),
      source: "asset",
      sourceLabel: `${kitName} · 参考图`,
    });
  }

  return out;
}

export function getCachedPersonalAssetLibrary() {
  const listRes = getCachedApi("/api/asset-kits");
  if (!listRes || !Array.isArray(listRes.items)) return null;
  const summaries = listRes.items.filter(isPersonalKitSummary);
  const items = [];
  const kits = summaries.map((k) => {
    const detail = getCachedApi(`/api/asset-kits/${encodeURIComponent(k.id)}`);
    const extracted = detail?.kit ? extractKitVisualItems(detail.kit) : [];
    items.push(...extracted);
    return {
      ...k,
      imageCount: detail?.kit ? extracted.length : (
        Number(k.characterCount || 0) + Number(k.propCount || 0) + Number(k.sceneCount || 0) + Number(k.refCount || 0)
      ),
    };
  });
  return {
    kits,
    defaultKitId: listRes.defaultKitId || kits.find((k) => k.isDefaultInbox)?.id || kits[0]?.id || "kit_default",
    items,
  };
}

export async function fetchPersonalAssetLibrary() {
  const listRes = await api("GET", "/api/asset-kits").catch(() => ({ items: [], defaultKitId: "kit_default" }));
  const summaries = (Array.isArray(listRes?.items) ? listRes.items : []).filter(isPersonalKitSummary);
  const details = await Promise.all(
    summaries.map((k) => api("GET", `/api/asset-kits/${encodeURIComponent(k.id)}`).catch(() => null))
  );
  const items = [];
  const kits = summaries.map((summary, idx) => {
    const kit = details[idx]?.kit || null;
    const extracted = kit ? extractKitVisualItems(kit) : [];
    items.push(...extracted);
    return {
      ...summary,
      name: kit?.name || summary.name || summary.id,
      imageCount: extracted.length,
    };
  });
  const defaultKitId = listRes?.defaultKitId
    || kits.find((k) => k.isDefaultInbox)?.id
    || kits[0]?.id
    || "kit_default";
  return { kits, defaultKitId, items };
}

export function normalizeOfficialItems(rawList) {
  const seen = new Set();
  const out = [];
  for (const a of (Array.isArray(rawList) ? rawList : [])) {
    if (!a?.id && !a?.image) continue;
    const key = a.id || a.image;
    if (seen.has(key)) continue;
    seen.add(key);
    out.push({
      ...a,
      id: a.id || key,
      name: a.name || a.id || "官方素材",
      kind: a.kind || "other",
      source: "official",
      sourceLabel: a.brand ? `官方图库 · ${a.brand}` : "官方图库",
      officialImage: a.image || "",
      // Official items resolve to a local cached file on demand via ?official=1&id=...
      localPath: "",
    });
  }
  return out;
}

export async function fetchOfficialGalleryItems() {
  const res = await api("GET", "/api/resources/assets?official=1").catch(() => ({ items: [] }));
  return normalizeOfficialItems(res?.items || []);
}

export async function resolveOfficialOriginalImage(id) {
  const res = await api("GET", `/api/resources/assets?official=1&id=${encodeURIComponent(id)}`);
  if (!res?.path) throw new Error("原图暂不可用");
  return res.path;
}

export function mergeExtensionGalleries(galList, packList) {
  const byId = new Map();
  for (const g of (galList || [])) {
    if (!g || !g.id || BUILTIN_EXT_IGNORE.has(g.id)) continue;
    if (!g.supportsRefImage) continue;
    byId.set(g.id, {
      ...g,
      installed: true,
      count: Number(g.count || 0),
    });
  }
  for (const p of (packList || [])) {
    if (!p || !p.id) continue;
    const existing = byId.get(p.id);
    if (existing) {
      existing.badge = p.badge || existing.badge;
      existing.description = p.description || existing.description;
      existing.attribution = existing.attribution || String(p.attribution || "").trim();
      existing.multiVariant = Boolean(existing.multiVariant || p.multiVariant);
      existing.localOnly = true;
    } else {
      byId.set(p.id, {
        id: p.id,
        name: p.name || p.id,
        nameEn: p.nameEn || "",
        description: p.description || "",
        attribution: String(p.attribution || "").trim(),
        badge: p.badge || "",
        multiVariant: Boolean(p.multiVariant),
        localOnly: true,
        supportsRefImage: true,
        installed: Boolean(p.installed),
        count: Number(p.itemCount || 0),
      });
    }
  }
  const order = ["ruic-poses", "ruic-costumes", "ruic-faces"];
  return Array.from(byId.values()).sort((a, b) => {
    const ia = order.indexOf(a.id);
    const ib = order.indexOf(b.id);
    if (ia !== -1 || ib !== -1) return (ia === -1 ? 99 : ia) - (ib === -1 ? 99 : ib);
    return String(a.name || a.id).localeCompare(String(b.name || b.id), "zh-CN");
  });
}

export async function fetchExtensionGalleries() {
  const [galRes, packsRes] = await Promise.all([
    api("GET", "/api/galleries").catch(() => ({ galleries: [] })),
    api("GET", "/api/galleries/packs").catch(() => ({ packs: [] })),
  ]);
  return mergeExtensionGalleries(galRes?.galleries || [], packsRes?.packs || []);
}

export async function saveImageDataUrlToAssetKit({ kitId = "kit_default", kind = "ref", name = "", dataUrl = "" }) {
  const targetKitId = String(kitId || "kit_default").trim() || "kit_default";
  const cleanKind = ["character", "prop", "scene", "ref"].includes(kind) ? kind : "ref";
  const cleanName = String(name || "").trim() || "参考图";
  if (!dataUrl) throw new Error("图片数据为空");

  const payload = { kind: cleanKind, dataUrl };
  if (cleanKind === "character") payload.character = { name: cleanName };
  else if (cleanKind === "prop") payload.prop = { name: cleanName };
  else if (cleanKind === "scene") payload.scene = { name: cleanName };
  else payload.ref = { name: cleanName };

  const res = await api("POST", `/api/asset-kits/${encodeURIComponent(targetKitId)}/items`, payload);
  const savedKit = res?.kit;
  const savedId = res?.itemId || "";
  if (!savedKit) throw new Error("保存到资产库失败");

  const extracted = extractKitVisualItems(savedKit);
  const match = extracted.find((it) => it.rawId === savedId)
    || extracted.find((it) => it.kind === cleanKind && it.name === cleanName)
    || extracted[extracted.length - 1];
  if (!match?.image) throw new Error("保存到资产库后未找到图片路径");
  return { item: match, kit: savedKit };
}
