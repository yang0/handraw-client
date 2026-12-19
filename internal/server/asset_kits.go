package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/store"
)

const (
	assetKitsMigratedKVKey = "asset_kits_migrated_v1"
	defaultAssetKitName    = "默认资料库"
)

// AssetRefItem represents a standalone reference image (logo, watermark, packaging,
// brand element, or migrated legacy "自建图库" image) inside an AssetKit (#649).
type AssetRefItem struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	NameEn    string   `json:"nameEn,omitempty"`
	Category  string   `json:"category,omitempty"` // other | character | prop | scene | cat_*
	Image     string   `json:"image"`
	Note      string   `json:"note,omitempty"`
	Tags      []string `json:"tags,omitempty"`
	Source    string   `json:"source,omitempty"` // local | skill | official
	CreatedAt string   `json:"createdAt,omitempty"`
	UpdatedAt string   `json:"updatedAt,omitempty"`
}

// AssetPrompt stores a reusable plain-text prompt snippet/template inside an AssetKit (#649).
// Full image+prompt recipes stay in "灵感库" (inspirations); AssetKit only holds text snippets
// and optional ID references to inspiration items.
type AssetPrompt struct {
	ID        string   `json:"id"`
	Category  string   `json:"category"` // world | style_note | negative | storyboard | copy
	Title     string   `json:"title"`
	Content   string   `json:"content"`
	Tags      []string `json:"tags,omitempty"`
	CreatedAt string   `json:"createdAt,omitempty"`
	UpdatedAt string   `json:"updatedAt,omitempty"`
}

// AssetKitTombstones records deleted entity names/IDs so AI chapter re-analysis
// never resurrects deleted characters, props, or scenes (#649).
type AssetKitTombstones struct {
	Characters []string `json:"characters,omitempty"`
	Props      []string `json:"props,omitempty"`
	Scenes     []string `json:"scenes,omitempty"`
}

// AssetTrashItem holds a soft-deleted asset so historical canvases referencing its
// image files never break until the user explicitly empties the trash (#649).
type AssetTrashItem struct {
	ID        string          `json:"id"`
	Kind      string          `json:"kind"` // character | prop | scene | ref | prompt
	ItemID    string          `json:"itemId"`
	Name      string          `json:"name"`
	DeletedAt string          `json:"deletedAt"`
	Character *NovelCharacter `json:"character,omitempty"`
	Prop      *NovelProp      `json:"prop,omitempty"`
	Scene     *NovelScene     `json:"scene,omitempty"`
	Ref       *AssetRefItem   `json:"ref,omitempty"`
	Prompt    *AssetPrompt    `json:"prompt,omitempty"`
}

// AssetKit is the single unified asset container across the entire product (#649).
// It replaces NovelProject.Vault, standalone NovelBible docs, PersonaProfile docs,
// and legacy "画廊 -> 自建图库" (asset / asset_category) docs.
type AssetKit struct {
	ID                   string             `json:"id"`
	Name                 string             `json:"name"`
	IsDefaultInbox       bool               `json:"isDefaultInbox,omitempty"`
	Pinned               bool               `json:"pinned,omitempty"`
	CoverImage           string             `json:"coverImage,omitempty"`
	Summary              string             `json:"summary,omitempty"`
	Genre                string             `json:"genre,omitempty"`
	EraSpec              string             `json:"eraSpec,omitempty"`
	DefaultStyleID       string             `json:"defaultStyleId,omitempty"`
	NarrativePOV         string             `json:"narrativePov,omitempty"`
	NarratorMode         string             `json:"narratorMode,omitempty"`
	NarratorCharacterID  string             `json:"narratorCharacterId,omitempty"`
	NarratorVoiceID      string             `json:"narratorVoiceId,omitempty"`
	NarratorVoicePrompt  string             `json:"narratorVoicePrompt,omitempty"`
	NarratorAuditionLine string             `json:"narratorAuditionLine,omitempty"`
	StyleRefs            []string           `json:"styleRefs,omitempty"`
	LayoutRefs           []string           `json:"layoutRefs,omitempty"`
	RecipeRefs           []string           `json:"recipeRefs,omitempty"`
	InspirationRefs      []string           `json:"inspirationRefs,omitempty"`
	RefCategories        []AssetCategory    `json:"refCategories,omitempty"`
	Persona              *PersonaProfile    `json:"persona,omitempty"`
	Characters           []NovelCharacter   `json:"characters"`
	Props                []NovelProp        `json:"props"`
	Scenes               []NovelScene       `json:"scenes"`
	Refs                 []AssetRefItem     `json:"refs"`
	Prompts              []AssetPrompt      `json:"prompts"`
	Tombstones           AssetKitTombstones `json:"tombstones"`
	Trash                []AssetTrashItem   `json:"trash"`
	CreatedAt            string             `json:"createdAt,omitempty"`
	UpdatedAt            string             `json:"updatedAt,omitempty"`

	// Transient linked-novel info populated on API list/get responses (never persisted).
	LinkedNovelProjectID   string `json:"linkedNovelProjectId,omitempty"`
	LinkedNovelTitle       string `json:"linkedNovelTitle,omitempty"`
	LinkedArticleBookDir   string `json:"linkedArticleBookDir,omitempty"`
	LinkedArticleBookTitle string `json:"linkedArticleBookTitle,omitempty"`
	LinkedArticleIndexPath string `json:"linkedArticleIndexPath,omitempty"`
	LinkedNovelStudioDir   string `json:"linkedNovelStudioDir,omitempty"`
	LinkedNovelStudioTitle string `json:"linkedNovelStudioTitle,omitempty"`
}

// NormalizeAssetPromptCategory validates and normalizes a prompt snippet category.
func NormalizeAssetPromptCategory(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "world", "世界观":
		return "world"
	case "style_note", "style", "画风补充":
		return "style_note"
	case "negative", "neg", "负向约束":
		return "negative"
	case "storyboard", "分镜":
		return "storyboard"
	case "copy", "文案":
		return "copy"
	default:
		return "world"
	}
}

func normalizeAssetKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "character", "characters", "char":
		return "character"
	case "prop", "props":
		return "prop"
	case "scene", "scenes":
		return "scene"
	case "ref", "refs", "reference", "asset", "other":
		return "ref"
	case "prompt", "prompts":
		return "prompt"
	default:
		return ""
	}
}

// NormalizeAssetKit returns a sanitized, consistent copy of an AssetKit.
func NormalizeAssetKit(in *AssetKit) *AssetKit {
	if in == nil {
		return nil
	}
	cp := *in
	cp.ID = strings.TrimSpace(cp.ID)
	cp.Name = strings.TrimSpace(cp.Name)
	if cp.ID == defaultAssetKitID {
		cp.IsDefaultInbox = true
		cp.Pinned = true
		if cp.Name == "" || cp.Name == "通用素材库" {
			cp.Name = defaultAssetKitName
		}
	} else if cp.Name == "" {
		cp.Name = "未命名资产库"
	}
	cp.CoverImage = strings.TrimSpace(cp.CoverImage)
	cp.Summary = strings.TrimSpace(cp.Summary)
	if cp.IsDefaultInbox && cp.Summary == "默认收件箱：承接零散参考图、品牌元素与通用提示词片段" {
		cp.Summary = "收纳参考图、品牌元素和常用提示词"
	}
	cp.Genre = strings.TrimSpace(cp.Genre)
	cp.EraSpec = strings.TrimSpace(cp.EraSpec)
	cp.DefaultStyleID = strings.TrimSpace(cp.DefaultStyleID)
	if strings.TrimSpace(cp.NarrativePOV) != "" {
		cp.NarrativePOV = NormalizeNovelPOV(cp.NarrativePOV)
	}
	cp.NarratorMode = strings.TrimSpace(cp.NarratorMode)
	cp.NarratorCharacterID = strings.TrimSpace(cp.NarratorCharacterID)
	cp.NarratorVoiceID = strings.TrimSpace(cp.NarratorVoiceID)
	cp.NarratorVoicePrompt = strings.TrimSpace(cp.NarratorVoicePrompt)
	cp.NarratorAuditionLine = strings.TrimSpace(cp.NarratorAuditionLine)
	cp.StyleRefs = cleanStringList(cp.StyleRefs, 64)
	cp.LayoutRefs = cleanStringList(cp.LayoutRefs, 64)
	cp.RecipeRefs = cleanStringList(cp.RecipeRefs, 64)
	cp.InspirationRefs = cleanStringList(cp.InspirationRefs, 128)
	cp.LinkedNovelProjectID = ""
	cp.LinkedNovelTitle = ""
	cp.LinkedArticleBookDir = ""
	cp.LinkedArticleBookTitle = ""
	cp.LinkedArticleIndexPath = ""
	cp.LinkedNovelStudioDir = ""
	cp.LinkedNovelStudioTitle = ""

	// Reuse the mature NovelVaultBible normalization for characters, props, and scenes.
	nb := NovelBible{
		ID:                   cp.ID,
		Title:                cp.Name,
		Genre:                cp.Genre,
		EraSpec:              cp.EraSpec,
		WorldSummary:         cp.Summary,
		Style:                cp.DefaultStyleID,
		NarrativePOV:         cp.NarrativePOV,
		NarratorMode:         cp.NarratorMode,
		NarratorCharacterID:  cp.NarratorCharacterID,
		NarratorVoiceID:      cp.NarratorVoiceID,
		NarratorVoicePrompt:  cp.NarratorVoicePrompt,
		NarratorAuditionLine: cp.NarratorAuditionLine,
		Characters:           cp.Characters,
		Props:                cp.Props,
		Scenes:               cp.Scenes,
	}
	normNB := NormalizeNovelBibleWithCaps(&nb, 0, 0, 0)
	if normNB == nil {
		normNB = &NovelBible{}
	}
	cp.Characters = normNB.Characters
	if cp.Characters == nil {
		cp.Characters = []NovelCharacter{}
	}
	cp.Props = normNB.Props
	if cp.Props == nil {
		cp.Props = []NovelProp{}
	}
	cp.Scenes = normNB.Scenes
	if cp.Scenes == nil {
		cp.Scenes = []NovelScene{}
	}

	// Normalize custom ref categories (deduped by key, excluding builtins).
	seenCat := map[string]bool{}
	var cats []AssetCategory
	for _, c := range cp.RefCategories {
		k := strings.TrimSpace(c.Key)
		l := strings.TrimSpace(c.Label)
		if k == "" || l == "" || isBuiltinAssetCategory(k) || seenCat[k] {
			continue
		}
		seenCat[k] = true
		cats = append(cats, AssetCategory{Key: k, Label: l, Builtin: false})
	}
	cp.RefCategories = cats

	// Normalize standalone ref images.
	refs := make([]AssetRefItem, 0, len(cp.Refs))
	seenRef := map[string]bool{}
	for _, r := range cp.Refs {
		img := strings.TrimSpace(r.Image)
		name := strings.TrimSpace(r.Name)
		if img == "" && name == "" {
			continue
		}
		id := strings.TrimSpace(r.ID)
		if id == "" {
			id = "ref_" + newShortID()
		}
		if seenRef[id] {
			continue
		}
		seenRef[id] = true
		if name == "" {
			name = "未命名参考图"
		}
		cat := strings.TrimSpace(r.Category)
		if cat == "" {
			cat = "other"
		}
		src := strings.TrimSpace(r.Source)
		if src == "" {
			src = "local"
		}
		refs = append(refs, AssetRefItem{
			ID:        id,
			Name:      name,
			NameEn:    strings.TrimSpace(r.NameEn),
			Category:  cat,
			Image:     img,
			Note:      strings.TrimSpace(r.Note),
			Tags:      cleanStringList(r.Tags, 24),
			Source:    src,
			CreatedAt: strings.TrimSpace(r.CreatedAt),
			UpdatedAt: strings.TrimSpace(r.UpdatedAt),
		})
	}
	cp.Refs = refs

	// Normalize plain-text prompt snippets.
	prompts := make([]AssetPrompt, 0, len(cp.Prompts))
	seenPrompt := map[string]bool{}
	for _, p := range cp.Prompts {
		title := strings.TrimSpace(p.Title)
		content := strings.TrimSpace(p.Content)
		if title == "" && content == "" {
			continue
		}
		id := strings.TrimSpace(p.ID)
		if id == "" {
			id = "prm_" + newShortID()
		}
		if seenPrompt[id] {
			continue
		}
		seenPrompt[id] = true
		if title == "" {
			title = firstNRunes(content, 24)
		}
		prompts = append(prompts, AssetPrompt{
			ID:        id,
			Category:  NormalizeAssetPromptCategory(p.Category),
			Title:     title,
			Content:   content,
			Tags:      cleanStringList(p.Tags, 24),
			CreatedAt: strings.TrimSpace(p.CreatedAt),
			UpdatedAt: strings.TrimSpace(p.UpdatedAt),
		})
	}
	cp.Prompts = prompts

	if cp.Persona != nil {
		p := *cp.Persona
		p.Name = strings.TrimSpace(p.Name)
		p.Niche = strings.TrimSpace(p.Niche)
		p.Builtin = false
		if p.Name == "" && p.Niche == "" && strings.TrimSpace(p.Tone) == "" && strings.TrimSpace(p.IPDescription) == "" {
			cp.Persona = nil
		} else {
			if p.Name == "" {
				p.Name = cp.Name
			}
			p.IPRefMode = NormalizeIPRefMode(p.IPRefMode)
			p.StylePool = cleanStylePool(p.StylePool)
			cp.Persona = &p
		}
	}

	cp.Tombstones = AssetKitTombstones{
		Characters: cleanStringList(cp.Tombstones.Characters, 0),
		Props:      cleanStringList(cp.Tombstones.Props, 0),
		Scenes:     cleanStringList(cp.Tombstones.Scenes, 0),
	}

	trash := make([]AssetTrashItem, 0, len(cp.Trash))
	seenTrash := map[string]bool{}
	for _, tr := range cp.Trash {
		tr.Kind = normalizeAssetKind(tr.Kind)
		if tr.Kind == "" || strings.TrimSpace(tr.ItemID) == "" {
			continue
		}
		if strings.TrimSpace(tr.ID) == "" {
			tr.ID = "tr_" + newShortID()
		}
		if seenTrash[tr.ID] {
			continue
		}
		seenTrash[tr.ID] = true
		trash = append(trash, tr)
	}
	cp.Trash = trash

	if cp.CoverImage == "" {
		cp.CoverImage = inferAssetKitCover(&cp)
	}
	return &cp
}

func inferAssetKitCover(kit *AssetKit) string {
	if kit == nil {
		return ""
	}
	for _, ch := range kit.Characters {
		if lk := ch.ActiveLook(); lk != nil && len(lk.RefSpecs) > 0 {
			if p := firstStr(lk.RefSpecs[0].Path, lk.RefSpecs[0].LocalPath); p != "" {
				return p
			}
		}
		if len(ch.RefSpecs) > 0 {
			if p := firstStr(ch.RefSpecs[0].Path, ch.RefSpecs[0].LocalPath); p != "" {
				return p
			}
		}
	}
	for _, sc := range kit.Scenes {
		if len(sc.RefSpecs) > 0 {
			if p := firstStr(sc.RefSpecs[0].Path, sc.RefSpecs[0].LocalPath); p != "" {
				return p
			}
		}
	}
	for _, pr := range kit.Props {
		if len(pr.RefSpecs) > 0 {
			if p := firstStr(pr.RefSpecs[0].Path, pr.RefSpecs[0].LocalPath); p != "" {
				return p
			}
		}
	}
	for _, r := range kit.Refs {
		if strings.TrimSpace(r.Image) != "" {
			return strings.TrimSpace(r.Image)
		}
	}
	return ""
}

// ToNovelBible builds a NovelBible view from an AssetKit.
func (k *AssetKit) ToNovelBible(projectID string) NovelBible {
	if k == nil {
		return NovelBible{ProjectID: projectID}
	}
	return NovelBible{
		ID:                   k.ID,
		ProjectID:            firstStr(projectID),
		Title:                k.Name,
		Genre:                k.Genre,
		EraSpec:              k.EraSpec,
		WorldSummary:         k.Summary,
		Style:                k.DefaultStyleID,
		NarrativePOV:         k.NarrativePOV,
		NarratorMode:         k.NarratorMode,
		NarratorCharacterID:  k.NarratorCharacterID,
		NarratorVoiceID:      k.NarratorVoiceID,
		NarratorVoicePrompt:  k.NarratorVoicePrompt,
		NarratorAuditionLine: k.NarratorAuditionLine,
		Characters:           append([]NovelCharacter(nil), k.Characters...),
		Props:                append([]NovelProp(nil), k.Props...),
		Scenes:               append([]NovelScene(nil), k.Scenes...),
		Builtin:              false,
	}
}

// ApplyNovelBible writes NovelBible fields and tombstones back into this AssetKit
// while preserving AssetKit-only fields (Refs, Prompts, Persona, Trash, StyleRefs, etc.).
func (k *AssetKit) ApplyNovelBible(nb *NovelBible, tombstones AssetKitTombstones) {
	if k == nil || nb == nil {
		return
	}
	if !k.IsDefaultInbox && strings.TrimSpace(nb.Title) != "" {
		k.Name = strings.TrimSpace(nb.Title)
	}
	if strings.TrimSpace(nb.Genre) != "" {
		k.Genre = strings.TrimSpace(nb.Genre)
	}
	if strings.TrimSpace(nb.EraSpec) != "" {
		k.EraSpec = strings.TrimSpace(nb.EraSpec)
	}
	if strings.TrimSpace(nb.WorldSummary) != "" {
		k.Summary = strings.TrimSpace(nb.WorldSummary)
	}
	if strings.TrimSpace(nb.Style) != "" {
		k.DefaultStyleID = strings.TrimSpace(nb.Style)
	}
	if strings.TrimSpace(nb.NarrativePOV) != "" {
		k.NarrativePOV = NormalizeNovelPOV(nb.NarrativePOV)
	}
	k.NarratorMode = strings.TrimSpace(nb.NarratorMode)
	k.NarratorCharacterID = strings.TrimSpace(nb.NarratorCharacterID)
	k.NarratorVoiceID = strings.TrimSpace(nb.NarratorVoiceID)
	k.NarratorVoicePrompt = strings.TrimSpace(nb.NarratorVoicePrompt)
	k.NarratorAuditionLine = strings.TrimSpace(nb.NarratorAuditionLine)
	k.Characters = append([]NovelCharacter(nil), nb.Characters...)
	k.Props = append([]NovelProp(nil), nb.Props...)
	k.Scenes = append([]NovelScene(nil), nb.Scenes...)
	k.Tombstones = AssetKitTombstones{
		Characters: cleanStringList(tombstones.Characters, 200),
		Props:      cleanStringList(tombstones.Props, 200),
		Scenes:     cleanStringList(tombstones.Scenes, 200),
	}
}

// ---------- Image Staging & Trash Cleanup ----------

func assetKitDir(kitID string) string {
	safe := sanitizePathSegment(kitID)
	if safe == "" {
		safe = "kit_misc"
	}
	return filepath.Join(appdir.AssetKits(), safe)
}

func sanitizePathSegment(raw string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isPathUnderDir(path, dir string) bool {
	absP, errP := filepath.Abs(path)
	absD, errD := filepath.Abs(dir)
	if errP != nil || errD != nil {
		return false
	}
	rel, err := filepath.Rel(absD, absP)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func writeAssetKitImageBytes(kitID, assetID string, raw []byte) (string, error) {
	if len(raw) == 0 {
		return "", bad("图片内容为空")
	}
	ext := sniffImageExt(raw)
	sum := sha256.Sum256(raw)
	hash8 := hex.EncodeToString(sum[:])[:12]
	dir := assetKitDir(kitID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	prefix := sanitizePathSegment(assetID)
	if prefix == "" {
		prefix = "img"
	}
	dst := filepath.Join(dir, fmt.Sprintf("%s_%s%s", prefix, hash8, ext))
	if _, err := os.Stat(dst); err != nil {
		if err := os.WriteFile(dst, raw, 0o644); err != nil {
			return "", err
		}
	}
	return dst, nil
}

// stageAssetKitImage ensures an image (data URL or existing local file) is copied
// into the kit's managed directory. Non-existent paths (e.g. remote URLs or mock
// paths in tests) are returned unchanged.
func stageAssetKitImage(kitID, assetID, src string) (string, error) {
	trimmed := strings.TrimSpace(src)
	if trimmed == "" {
		return "", nil
	}
	if strings.HasPrefix(trimmed, "data:") {
		raw, err := decodeDataURL(trimmed)
		if err != nil {
			return "", err
		}
		return writeAssetKitImageBytes(kitID, assetID, raw)
	}
	local := normalizeLocalRef(trimmed)
	if local == "" {
		local = trimmed
	}
	if isPathUnderDir(local, assetKitDir(kitID)) {
		return local, nil
	}
	raw, err := os.ReadFile(local)
	if err != nil || len(raw) == 0 {
		return trimmed, nil
	}
	return writeAssetKitImageBytes(kitID, assetID, raw)
}

func stageRefSpecsForKit(kitID, prefix string, specs []generateItemRef) {
	for i := range specs {
		p := firstStr(specs[i].Path, specs[i].LocalPath)
		if p == "" {
			continue
		}
		if staged, err := stageAssetKitImage(kitID, fmt.Sprintf("%s_%d", prefix, i+1), p); err == nil && staged != "" && staged != p {
			specs[i].Path = staged
			if specs[i].LocalPath != "" {
				specs[i].LocalPath = staged
			}
		}
	}
}

func stageAllAssetKitImages(kit *AssetKit) {
	if kit == nil || strings.TrimSpace(kit.ID) == "" {
		return
	}
	if kit.CoverImage != "" {
		if staged, err := stageAssetKitImage(kit.ID, "cover", kit.CoverImage); err == nil && staged != "" {
			kit.CoverImage = staged
		}
	}
	for i := range kit.Characters {
		ch := &kit.Characters[i]
		stageRefSpecsForKit(kit.ID, ch.ID, ch.RefSpecs)
		for j := range ch.Looks {
			stageRefSpecsForKit(kit.ID, ch.ID+"_"+ch.Looks[j].ID, ch.Looks[j].RefSpecs)
		}
	}
	for i := range kit.Props {
		stageRefSpecsForKit(kit.ID, kit.Props[i].ID, kit.Props[i].RefSpecs)
	}
	for i := range kit.Scenes {
		sc := &kit.Scenes[i]
		stageRefSpecsForKit(kit.ID, sc.ID, sc.RefSpecs)
		for j := range sc.Variants {
			stageRefSpecsForKit(kit.ID, sc.ID+"_"+sc.Variants[j].ID, sc.Variants[j].RefSpecs)
		}
	}
	for i := range kit.Refs {
		if staged, err := stageAssetKitImage(kit.ID, kit.Refs[i].ID, kit.Refs[i].Image); err == nil && staged != "" {
			kit.Refs[i].Image = staged
		}
	}
}

func collectActiveKitImagePaths(kit *AssetKit) map[string]bool {
	out := map[string]bool{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		if abs, err := filepath.Abs(p); err == nil {
			out[strings.ToLower(abs)] = true
		}
	}
	if kit == nil {
		return out
	}
	add(kit.CoverImage)
	for _, ch := range kit.Characters {
		for _, rs := range ch.RefSpecs {
			add(firstStr(rs.Path, rs.LocalPath))
		}
		for _, lk := range ch.Looks {
			for _, rs := range lk.RefSpecs {
				add(firstStr(rs.Path, rs.LocalPath))
			}
		}
	}
	for _, pr := range kit.Props {
		for _, rs := range pr.RefSpecs {
			add(firstStr(rs.Path, rs.LocalPath))
		}
	}
	for _, sc := range kit.Scenes {
		for _, rs := range sc.RefSpecs {
			add(firstStr(rs.Path, rs.LocalPath))
		}
		for _, sv := range sc.Variants {
			for _, rs := range sv.RefSpecs {
				add(firstStr(rs.Path, rs.LocalPath))
			}
		}
	}
	for _, r := range kit.Refs {
		add(r.Image)
	}
	return out
}

func collectTrashItemImagePaths(tr *AssetTrashItem) []string {
	var paths []string
	add := func(p string) {
		if strings.TrimSpace(p) != "" {
			paths = append(paths, strings.TrimSpace(p))
		}
	}
	if tr == nil {
		return nil
	}
	if tr.Character != nil {
		for _, rs := range tr.Character.RefSpecs {
			add(firstStr(rs.Path, rs.LocalPath))
		}
		for _, lk := range tr.Character.Looks {
			for _, rs := range lk.RefSpecs {
				add(firstStr(rs.Path, rs.LocalPath))
			}
		}
	}
	if tr.Prop != nil {
		for _, rs := range tr.Prop.RefSpecs {
			add(firstStr(rs.Path, rs.LocalPath))
		}
	}
	if tr.Scene != nil {
		for _, rs := range tr.Scene.RefSpecs {
			add(firstStr(rs.Path, rs.LocalPath))
		}
		for _, sv := range tr.Scene.Variants {
			for _, rs := range sv.RefSpecs {
				add(firstStr(rs.Path, rs.LocalPath))
			}
		}
	}
	if tr.Ref != nil {
		add(tr.Ref.Image)
	}
	return paths
}

// ---------- Persistence & Migration ----------

func (s *Server) ensureDefaultAssetKitUnlocked() *AssetKit {
	if s.DB == nil {
		return NormalizeAssetKit(&AssetKit{ID: defaultAssetKitID, Name: defaultAssetKitName, IsDefaultInbox: true, Pinned: true})
	}
	if doc, err := s.DB.GetDoc(assetKitDocKind, defaultAssetKitID); err == nil {
		var k AssetKit
		if json.Unmarshal(doc.Data, &k) == nil {
			k.ID = defaultAssetKitID
			k.IsDefaultInbox = true
			k.Pinned = true
			if k.CreatedAt == "" {
				k.CreatedAt = doc.CreatedAt
			}
			k.UpdatedAt = firstStr(k.UpdatedAt, doc.UpdatedAt)
			return NormalizeAssetKit(&k)
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	def := NormalizeAssetKit(&AssetKit{
		ID:             defaultAssetKitID,
		Name:           defaultAssetKitName,
		IsDefaultInbox: true,
		Pinned:         true,
		Summary:        "收纳参考图、品牌元素和常用提示词",
		CreatedAt:      now,
		UpdatedAt:      now,
	})
	_, _ = s.saveAssetKitDocUnlocked(def)
	return def
}

func (s *Server) saveAssetKitDocUnlocked(kit *AssetKit) (*AssetKit, error) {
	if s.DB == nil {
		return nil, bad("数据库未就绪")
	}
	norm := NormalizeAssetKit(kit)
	if norm == nil {
		return nil, bad("无效的资产库数据")
	}
	if norm.ID == "" {
		norm.ID = "kit_" + newShortID()
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if norm.CreatedAt == "" {
		norm.CreatedAt = now
	}
	norm.UpdatedAt = now
	raw, err := json.Marshal(norm)
	if err != nil {
		return nil, err
	}
	doc := store.Doc{
		ID:    norm.ID,
		Kind:  assetKitDocKind,
		Name:  norm.Name,
		Data:  raw,
		Dirty: false,
	}
	if err := s.DB.PutDoc(&doc); err != nil {
		return nil, err
	}
	return norm, nil
}

func (s *Server) loadAssetKitDocUnlocked(id string) (*AssetKit, error) {
	id = strings.TrimSpace(id)
	if id == "" || s.DB == nil {
		return nil, store.ErrNotFound
	}
	doc, err := s.DB.GetDoc(assetKitDocKind, id)
	if err != nil {
		if id == defaultAssetKitID && errors.Is(err, store.ErrNotFound) {
			return s.ensureDefaultAssetKitUnlocked(), nil
		}
		return nil, err
	}
	var kit AssetKit
	if err := json.Unmarshal(doc.Data, &kit); err != nil {
		return nil, err
	}
	kit.ID = doc.ID
	if kit.CreatedAt == "" {
		kit.CreatedAt = doc.CreatedAt
	}
	kit.UpdatedAt = firstStr(kit.UpdatedAt, doc.UpdatedAt)
	return NormalizeAssetKit(&kit), nil
}

// EnsureAssetKitsMigrated runs an idempotent one-time migration from legacy
// NovelProject.Vault, standalone novel_bible docs, persona docs, and
// gallery asset/asset_category docs into the unified asset_kit table (#649).
func (s *Server) EnsureAssetKitsMigrated() {
	if s == nil || s.DB == nil {
		return
	}
	if s.assetKitMigrated.Load() {
		return
	}
	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	if s.assetKitMigrated.Load() {
		return
	}
	var done bool
	if err := s.DB.GetKV(assetKitsMigratedKVKey, &done); err == nil && done {
		s.ensureDefaultAssetKitUnlocked()
		s.assetKitMigrated.Store(true)
		return
	}
	s.migrateLegacyAssetsToKitsUnlocked()
	_ = s.DB.SetKV(assetKitsMigratedKVKey, true)
	s.assetKitMigrated.Store(true)
}

func (s *Server) migrateLegacyAssetsToKitsUnlocked() {
	defKit := s.ensureDefaultAssetKitUnlocked()
	defChanged := false
	now := time.Now().UTC().Format(time.RFC3339)

	// 1. Migrate custom asset_category docs into kit_default.RefCategories.
	if catDocs, err := s.DB.ListDocs("asset_category", false); err == nil && len(catDocs) > 0 {
		existing := map[string]bool{}
		for _, c := range defKit.RefCategories {
			existing[c.Key] = true
		}
		for _, d := range catDocs {
			var c AssetCategory
			if json.Unmarshal(d.Data, &c) != nil {
				c = AssetCategory{Key: d.ID, Label: d.Name}
			}
			c.Key = firstStr(strings.TrimSpace(c.Key), strings.TrimSpace(d.ID))
			c.Label = firstStr(strings.TrimSpace(c.Label), strings.TrimSpace(d.Name))
			c.Builtin = false
			if c.Key != "" && c.Label != "" && !isBuiltinAssetCategory(c.Key) && !existing[c.Key] {
				defKit.RefCategories = append(defKit.RefCategories, c)
				existing[c.Key] = true
				defChanged = true
			}
			_ = s.DB.DeleteDocHard("asset_category", d.ID)
		}
	}

	// 2. Migrate legacy "asset" ("自建图库") docs into kit_default.Refs.
	if assetDocs, err := s.DB.ListDocs("asset", false); err == nil && len(assetDocs) > 0 {
		existing := map[string]bool{}
		for _, r := range defKit.Refs {
			existing[r.ID] = true
		}
		for _, d := range assetDocs {
			var a resources.Asset
			if json.Unmarshal(d.Data, &a) != nil {
				_ = s.DB.DeleteDocHard("asset", d.ID)
				continue
			}
			var raw map[string]any
			src := "local"
			if json.Unmarshal(d.Data, &raw) == nil {
				if v, ok := raw["source"].(string); ok && strings.TrimSpace(v) != "" {
					src = strings.TrimSpace(v)
				}
			}
			id := firstStr(strings.TrimSpace(a.ID), strings.TrimSpace(d.ID))
			if id == "" || existing[id] {
				_ = s.DB.DeleteDocHard("asset", d.ID)
				continue
			}
			img := strings.TrimSpace(a.Image)
			if img != "" {
				if staged, sErr := stageAssetKitImage(defKit.ID, id, img); sErr == nil && staged != "" {
					img = staged
				}
			}
			defKit.Refs = append(defKit.Refs, AssetRefItem{
				ID:        id,
				Name:      firstStr(strings.TrimSpace(a.Name), strings.TrimSpace(d.Name), "未命名参考图"),
				NameEn:    strings.TrimSpace(a.NameEn),
				Category:  firstStr(strings.TrimSpace(a.Kind), "other"),
				Image:     img,
				Tags:      a.Tags,
				Source:    src,
				CreatedAt: firstStr(d.CreatedAt, now),
				UpdatedAt: firstStr(d.UpdatedAt, now),
			})
			existing[id] = true
			defChanged = true
			_ = s.DB.DeleteDocHard("asset", d.ID)
		}
	}
	if defChanged {
		_, _ = s.saveAssetKitDocUnlocked(defKit)
	}

	// 3. Migrate NovelProject.Vault inline blobs into standalone AssetKit docs.
	if projDocs, err := s.DB.ListDocs(novelProjectDocKind, false); err == nil {
		for _, d := range projDocs {
			var p NovelProject
			if json.Unmarshal(d.Data, &p) != nil {
				continue
			}
			p.ID = d.ID
			hasInline := len(p.Vault.Characters) > 0 || len(p.Vault.Props) > 0 || len(p.Vault.Scenes) > 0 ||
				len(p.DeletedCharacters) > 0 || len(p.DeletedProps) > 0 || len(p.DeletedScenes) > 0 ||
				strings.TrimSpace(p.Vault.NarratorMode) != ""
			if strings.TrimSpace(p.AssetKitID) != "" && !hasInline {
				continue
			}
			kitID := strings.TrimSpace(p.AssetKitID)
			if kitID == "" {
				kitID = "kit_" + sanitizePathSegment(p.ID)
				if kitID == "kit_" {
					kitID = "kit_" + newShortID()
				}
			}
			kit, err := s.loadAssetKitDocUnlocked(kitID)
			if err != nil {
				kit = &AssetKit{
					ID:        kitID,
					Name:      firstStr(strings.TrimSpace(p.Title), strings.TrimSpace(p.Vault.Title), "未命名连载小说"),
					CreatedAt: firstStr(p.CreatedAt, d.CreatedAt, now),
				}
			}
			if hasInline || kit.DefaultStyleID == "" {
				norm := NormalizeNovelProject(&p)
				kit.ApplyNovelBible(&norm.Vault, AssetKitTombstones{
					Characters: norm.DeletedCharacters,
					Props:      norm.DeletedProps,
					Scenes:     norm.DeletedScenes,
				})
				if savedKit, sErr := s.saveAssetKitDocUnlocked(kit); sErr == nil && savedKit != nil {
					kitID = savedKit.ID
				}
			}
			p.AssetKitID = kitID
			if raw, mErr := marshalPersistedNovelProject(&p); mErr == nil {
				_ = s.DB.PutDoc(&store.Doc{
					ID:    p.ID,
					Kind:  novelProjectDocKind,
					Name:  firstStr(strings.TrimSpace(p.Title), d.Name),
					Data:  raw,
					Dirty: false,
				})
			}
		}
	}

	// 4. Migrate standalone novel_bible docs into AssetKit docs.
	if bibleDocs, err := s.DB.ListDocs(novelBibleDocKind, false); err == nil {
		for _, d := range bibleDocs {
			if strings.HasPrefix(d.ID, "preset_") {
				continue
			}
			var nb NovelBible
			if json.Unmarshal(d.Data, &nb) != nil {
				_ = s.DB.DeleteDocHard(novelBibleDocKind, d.ID)
				continue
			}
			kitID := "kit_nb_" + sanitizePathSegment(d.ID)
			if _, err := s.DB.GetDoc(assetKitDocKind, kitID); errors.Is(err, store.ErrNotFound) {
				kit := &AssetKit{
					ID:        kitID,
					Name:      firstStr(strings.TrimSpace(nb.Title), strings.TrimSpace(d.Name), "未命名设定集"),
					CreatedAt: firstStr(d.CreatedAt, now),
				}
				kit.ApplyNovelBible(&nb, AssetKitTombstones{})
				_, _ = s.saveAssetKitDocUnlocked(kit)
			}
			_ = s.DB.DeleteDocHard(novelBibleDocKind, d.ID)
		}
	}

	// 5. Migrate custom persona docs into AssetKit docs.
	if persDocs, err := s.DB.ListDocs(personaDocKind, false); err == nil {
		for _, d := range persDocs {
			if strings.HasPrefix(d.ID, "preset_") {
				continue
			}
			var p PersonaProfile
			if json.Unmarshal(d.Data, &p) != nil {
				_ = s.DB.DeleteDocHard(personaDocKind, d.ID)
				continue
			}
			p.ID = d.ID
			p.Builtin = false
			kitID := "kit_pers_" + sanitizePathSegment(d.ID)
			if _, err := s.DB.GetDoc(assetKitDocKind, kitID); errors.Is(err, store.ErrNotFound) {
				kit := &AssetKit{
					ID:             kitID,
					Name:           firstStr(strings.TrimSpace(p.Name), strings.TrimSpace(d.Name), "未命名博主库"),
					Summary:        strings.TrimSpace(p.Niche),
					DefaultStyleID: strings.TrimSpace(p.DefaultStyle),
					Persona:        &p,
					CreatedAt:      firstStr(d.CreatedAt, now),
				}
				if p.DefaultLayout != "" {
					kit.LayoutRefs = []string{strings.TrimSpace(p.DefaultLayout)}
				}
				_, _ = s.saveAssetKitDocUnlocked(kit)
			}
			_ = s.DB.DeleteDocHard(personaDocKind, d.ID)
		}
	}
}

func (s *Server) listAssetKitsUnlocked() []*AssetKit {
	if s.DB == nil {
		return []*AssetKit{}
	}
	s.ensureDefaultAssetKitUnlocked()
	docs, err := s.DB.ListDocs(assetKitDocKind, false)
	if err != nil {
		return []*AssetKit{}
	}
	out := make([]*AssetKit, 0, len(docs))
	for _, d := range docs {
		var k AssetKit
		if json.Unmarshal(d.Data, &k) != nil {
			continue
		}
		k.ID = d.ID
		if k.CreatedAt == "" {
			k.CreatedAt = d.CreatedAt
		}
		k.UpdatedAt = firstStr(k.UpdatedAt, d.UpdatedAt)
		if norm := NormalizeAssetKit(&k); norm != nil {
			out = append(out, norm)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDefaultInbox != out[j].IsDefaultInbox {
			return out[i].IsDefaultInbox
		}
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		if out[i].UpdatedAt != out[j].UpdatedAt {
			return out[i].UpdatedAt > out[j].UpdatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (s *Server) linkedNovelProjectsByKitID() map[string]struct{ id, title string } {
	out := map[string]struct{ id, title string }{}
	if s.DB == nil {
		return out
	}
	docs, err := s.DB.ListDocs(novelProjectDocKind, false)
	if err != nil {
		return out
	}
	for _, d := range docs {
		var p struct {
			Title      string `json:"title"`
			AssetKitID string `json:"assetKitId"`
		}
		if json.Unmarshal(d.Data, &p) != nil {
			continue
		}
		kid := strings.TrimSpace(p.AssetKitID)
		if kid != "" {
			out[kid] = struct{ id, title string }{id: d.ID, title: firstStr(strings.TrimSpace(p.Title), d.Name)}
		}
	}
	return out
}

// hydrateNovelProjectFromAssetKit loads the linked AssetKit into proj.Vault and
// proj.Deleted* (transient view). Must not hold s.assetKitMu.
func (s *Server) hydrateNovelProjectFromAssetKit(proj *NovelProject) {
	if s == nil || s.DB == nil || proj == nil {
		return
	}
	s.EnsureAssetKitsMigrated()
	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()

	kid := strings.TrimSpace(proj.AssetKitID)
	hasInline := len(proj.Vault.Characters) > 0 || len(proj.Vault.Props) > 0 || len(proj.Vault.Scenes) > 0 ||
		len(proj.DeletedCharacters) > 0 || len(proj.DeletedProps) > 0 || len(proj.DeletedScenes) > 0 ||
		strings.TrimSpace(proj.Vault.NarratorMode) != ""
	if kid == "" {
		if !hasInline {
			return
		}
		// Late-seeded legacy novel_project doc: migrate lazily.
		kid = "kit_" + sanitizePathSegment(proj.ID)
		if kid == "kit_" {
			kid = "kit_" + newShortID()
		}
		kit := &AssetKit{
			ID:        kid,
			Name:      firstStr(strings.TrimSpace(proj.Title), strings.TrimSpace(proj.Vault.Title), "未命名连载小说"),
			CreatedAt: proj.CreatedAt,
		}
		kit.ApplyNovelBible(&proj.Vault, AssetKitTombstones{
			Characters: proj.DeletedCharacters,
			Props:      proj.DeletedProps,
			Scenes:     proj.DeletedScenes,
		})
		if saved, err := s.saveAssetKitDocUnlocked(kit); err == nil && saved != nil {
			proj.AssetKitID = saved.ID
			if raw, mErr := marshalPersistedNovelProject(proj); mErr == nil {
				_ = s.DB.PutDoc(&store.Doc{ID: proj.ID, Kind: novelProjectDocKind, Name: proj.Title, Data: raw})
			}
		}
		return
	}
	kit, err := s.loadAssetKitDocUnlocked(kid)
	if err != nil || kit == nil {
		return
	}
	proj.Vault = kit.ToNovelBible(proj.ID)
	proj.DeletedCharacters = append([]string(nil), kit.Tombstones.Characters...)
	proj.DeletedProps = append([]string(nil), kit.Tombstones.Props...)
	proj.DeletedScenes = append([]string(nil), kit.Tombstones.Scenes...)
	if strings.TrimSpace(kit.DefaultStyleID) != "" {
		proj.Style = strings.TrimSpace(kit.DefaultStyleID)
	}
	if strings.TrimSpace(kit.EraSpec) != "" {
		proj.EraSpec = strings.TrimSpace(kit.EraSpec)
	}
	if strings.TrimSpace(kit.Summary) != "" {
		proj.WorldSummary = strings.TrimSpace(kit.Summary)
	}
	if strings.TrimSpace(kit.Genre) != "" {
		proj.Genre = strings.TrimSpace(kit.Genre)
	}
}

// syncNovelProjectToAssetKit persists proj.Vault and proj.Deleted* into the linked
// AssetKit (creating one if needed) and assigns proj.AssetKitID.
func (s *Server) syncNovelProjectToAssetKit(proj *NovelProject) error {
	if s == nil || s.DB == nil || proj == nil {
		return nil
	}
	s.EnsureAssetKitsMigrated()
	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()

	kid := strings.TrimSpace(proj.AssetKitID)
	if kid == "" {
		kid = "kit_" + sanitizePathSegment(proj.ID)
		if kid == "kit_" {
			kid = "kit_" + newShortID()
		}
		// Avoid colliding with an unrelated existing kit.
		if _, err := s.DB.GetDoc(assetKitDocKind, kid); err == nil {
			kid = "kit_" + newShortID()
		}
		proj.AssetKitID = kid
	}
	kit, err := s.loadAssetKitDocUnlocked(kid)
	if err != nil || kit == nil {
		kit = &AssetKit{
			ID:        kid,
			Name:      firstStr(strings.TrimSpace(proj.Title), "未命名连载小说"),
			CreatedAt: proj.CreatedAt,
		}
	}
	nb := proj.Vault
	nb.Title = firstStr(strings.TrimSpace(proj.Title), nb.Title)
	nb.Genre = firstStr(strings.TrimSpace(proj.Genre), nb.Genre)
	nb.EraSpec = firstStr(strings.TrimSpace(proj.EraSpec), nb.EraSpec)
	nb.WorldSummary = firstStr(strings.TrimSpace(proj.WorldSummary), nb.WorldSummary)
	nb.Style = firstStr(strings.TrimSpace(proj.Style), nb.Style)
	nb.NarrativePOV = firstStr(strings.TrimSpace(proj.NarrativePOV), nb.NarrativePOV)
	kit.ApplyNovelBible(&nb, AssetKitTombstones{
		Characters: proj.DeletedCharacters,
		Props:      proj.DeletedProps,
		Scenes:     proj.DeletedScenes,
	})
	saved, err := s.saveAssetKitDocUnlocked(kit)
	if err != nil {
		return err
	}
	proj.AssetKitID = saved.ID
	return nil
}

// ---------- AssetKit HTTP Handlers ----------

func assetKitSummary(k *AssetKit, link *struct{ id, title string }) map[string]any {
	m := map[string]any{
		"id":             k.ID,
		"name":           k.Name,
		"isDefaultInbox": k.IsDefaultInbox,
		"pinned":         k.Pinned,
		"coverImage":     k.CoverImage,
		"summary":        k.Summary,
		"genre":          k.Genre,
		"eraSpec":        k.EraSpec,
		"defaultStyleId": k.DefaultStyleID,
		"hasPersona":     k.Persona != nil,
		"characterCount": len(k.Characters),
		"propCount":      len(k.Props),
		"sceneCount":     len(k.Scenes),
		"refCount":       len(k.Refs),
		"promptCount":    len(k.Prompts),
		"trashCount":     len(k.Trash),
		"totalCount":     len(k.Characters) + len(k.Props) + len(k.Scenes) + len(k.Refs) + len(k.Prompts),
		"createdAt":      k.CreatedAt,
		"updatedAt":      k.UpdatedAt,
	}
	if link != nil && link.id != "" {
		m["linkedNovelProjectId"] = link.id
		m["linkedNovelTitle"] = link.title
	}
	return m
}

func (s *Server) assetKitList(w http.ResponseWriter, r *http.Request) (any, error) {
	s.EnsureAssetKitsMigrated()
	s.assetKitMu.Lock()
	kits := s.listAssetKitsUnlocked()
	s.assetKitMu.Unlock()

	links := s.linkedNovelProjectsByKitID()
	items := make([]map[string]any, 0, len(kits))
	for _, k := range kits {
		var lk *struct{ id, title string }
		if v, ok := links[k.ID]; ok {
			vv := v
			lk = &vv
		}
		items = append(items, assetKitSummary(k, lk))
	}
	return map[string]any{"items": items, "total": len(items), "defaultKitId": defaultAssetKitID}, nil
}

func (s *Server) assetKitGet(w http.ResponseWriter, r *http.Request) (any, error) {
	s.EnsureAssetKitsMigrated()
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		id = defaultAssetKitID
	}
	s.assetKitMu.Lock()
	kit, err := s.loadAssetKitDocUnlocked(id)
	s.assetKitMu.Unlock()
	if err != nil {
		return nil, notFound("未找到指定的资产库")
	}
	links := s.linkedNovelProjectsByKitID()
	if v, ok := links[kit.ID]; ok {
		kit.LinkedNovelProjectID = v.id
		kit.LinkedNovelTitle = v.title
	}
	for _, np := range s.listAllNovelStudioProjectSummaries() {
		if asString(np["assetKitId"]) == kit.ID {
			kit.LinkedNovelStudioDir = asString(np["dir"])
			kit.LinkedNovelStudioTitle = asString(np["title"])
			break
		}
	}
	if kit.LinkedNovelStudioDir == "" {
		if vaultRoot, vErr := s.activeArticleVaultDir(); vErr == nil && vaultRoot != "" {
			for _, bk := range s.listArticleNovelBooksInVault(vaultRoot) {
				if asString(bk["assetKitId"]) == kit.ID {
					kit.LinkedArticleBookDir = asString(bk["bookDir"])
					kit.LinkedArticleBookTitle = asString(bk["title"])
					kit.LinkedArticleIndexPath = asString(bk["indexPath"])
					break
				}
			}
		}
	}
	return map[string]any{"kit": kit}, nil
}

func (s *Server) assetKitSave(w http.ResponseWriter, r *http.Request) (any, error) {
	s.EnsureAssetKitsMigrated()
	var req struct {
		ID                   string           `json:"id"`
		Name                 *string          `json:"name"`
		Pinned               *bool            `json:"pinned"`
		CoverImage           *string          `json:"coverImage"`
		Summary              *string          `json:"summary"`
		Genre                *string          `json:"genre"`
		EraSpec              *string          `json:"eraSpec"`
		DefaultStyleID       *string          `json:"defaultStyleId"`
		NarrativePOV         *string          `json:"narrativePov"`
		NarratorMode         *string          `json:"narratorMode"`
		NarratorCharacterID  *string          `json:"narratorCharacterId"`
		NarratorVoiceID      *string          `json:"narratorVoiceId"`
		NarratorVoicePrompt  *string          `json:"narratorVoicePrompt"`
		NarratorAuditionLine *string          `json:"narratorAuditionLine"`
		StyleRefs            []string         `json:"styleRefs"`
		LayoutRefs           []string         `json:"layoutRefs"`
		RecipeRefs           []string         `json:"recipeRefs"`
		InspirationRefs      []string         `json:"inspirationRefs"`
		Persona              *PersonaProfile  `json:"persona"`
		ClearPersona         bool             `json:"clearPersona"`
		Characters           []NovelCharacter `json:"characters"`
		Props                []NovelProp      `json:"props"`
		Scenes               []NovelScene     `json:"scenes"`
		Refs                 []AssetRefItem   `json:"refs"`
		Prompts              []AssetPrompt    `json:"prompts"`
		StageImages          *bool            `json:"stageImages"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()

	var kit *AssetKit
	id := strings.TrimSpace(req.ID)
	if id != "" {
		if existing, err := s.loadAssetKitDocUnlocked(id); err == nil && existing != nil {
			kit = existing
		}
	}
	if kit == nil {
		if id == "" || strings.HasPrefix(id, "preset_") {
			id = "kit_" + newShortID()
		}
		kit = &AssetKit{ID: id}
	}
	if req.Name != nil && (!kit.IsDefaultInbox || strings.TrimSpace(*req.Name) != "") {
		kit.Name = strings.TrimSpace(*req.Name)
	}
	if req.Pinned != nil && !kit.IsDefaultInbox {
		kit.Pinned = *req.Pinned
	}
	if req.CoverImage != nil {
		kit.CoverImage = strings.TrimSpace(*req.CoverImage)
	}
	if req.Summary != nil {
		kit.Summary = strings.TrimSpace(*req.Summary)
	}
	if req.Genre != nil {
		kit.Genre = strings.TrimSpace(*req.Genre)
	}
	if req.EraSpec != nil {
		kit.EraSpec = strings.TrimSpace(*req.EraSpec)
	}
	if req.DefaultStyleID != nil {
		kit.DefaultStyleID = strings.TrimSpace(*req.DefaultStyleID)
	}
	if req.NarrativePOV != nil {
		kit.NarrativePOV = strings.TrimSpace(*req.NarrativePOV)
	}
	if req.NarratorMode != nil {
		kit.NarratorMode = strings.TrimSpace(*req.NarratorMode)
	}
	if req.NarratorCharacterID != nil {
		kit.NarratorCharacterID = strings.TrimSpace(*req.NarratorCharacterID)
	}
	if req.NarratorVoiceID != nil {
		kit.NarratorVoiceID = strings.TrimSpace(*req.NarratorVoiceID)
	}
	if req.NarratorVoicePrompt != nil {
		kit.NarratorVoicePrompt = strings.TrimSpace(*req.NarratorVoicePrompt)
	}
	if req.NarratorAuditionLine != nil {
		kit.NarratorAuditionLine = strings.TrimSpace(*req.NarratorAuditionLine)
	}
	if req.StyleRefs != nil {
		kit.StyleRefs = req.StyleRefs
	}
	if req.LayoutRefs != nil {
		kit.LayoutRefs = req.LayoutRefs
	}
	if req.RecipeRefs != nil {
		kit.RecipeRefs = req.RecipeRefs
	}
	if req.InspirationRefs != nil {
		kit.InspirationRefs = req.InspirationRefs
	}
	if req.ClearPersona {
		kit.Persona = nil
	} else if req.Persona != nil {
		p := *req.Persona
		kit.Persona = &p
	}
	if req.Characters != nil {
		kit.Characters = req.Characters
	}
	if req.Props != nil {
		kit.Props = req.Props
	}
	if req.Scenes != nil {
		kit.Scenes = req.Scenes
	}
	if req.Refs != nil {
		kit.Refs = req.Refs
	}
	if req.Prompts != nil {
		kit.Prompts = req.Prompts
	}
	shouldStage := true
	if req.StageImages != nil {
		shouldStage = *req.StageImages
	}
	kit = NormalizeAssetKit(kit)
	if shouldStage {
		stageAllAssetKitImages(kit)
	}
	saved, err := s.saveAssetKitDocUnlocked(kit)
	if err != nil {
		return nil, err
	}
	return map[string]any{"kit": saved}, nil
}

func (s *Server) assetKitDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	s.EnsureAssetKitsMigrated()
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" || id == defaultAssetKitID {
		return nil, bad("默认资料库不可删除")
	}
	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	if err := s.DB.DeleteDocHard(assetKitDocKind, id); err != nil {
		return nil, err
	}
	// Detach from any NovelProject pointing to this kit so it won't dangle.
	if docs, err := s.DB.ListDocs(novelProjectDocKind, false); err == nil {
		for _, d := range docs {
			var m map[string]any
			if json.Unmarshal(d.Data, &m) != nil {
				continue
			}
			if kid, _ := m["assetKitId"].(string); strings.TrimSpace(kid) == id {
				delete(m, "assetKitId")
				if raw, mErr := json.Marshal(m); mErr == nil {
					_ = s.DB.PutDoc(&store.Doc{ID: d.ID, Kind: novelProjectDocKind, Name: d.Name, Data: raw})
				}
			}
		}
	}
	// Keep physical managed files intact so historical canvases do not break on delete.
	return okv, nil
}

func (s *Server) assetKitDuplicate(w http.ResponseWriter, r *http.Request) (any, error) {
	s.EnsureAssetKitsMigrated()
	id := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		Name string `json:"name"`
	}
	_ = decode(r, &req)
	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	src, err := s.loadAssetKitDocUnlocked(id)
	if err != nil {
		return nil, notFound("未找到源资产库")
	}
	cp := *src
	cp.ID = "kit_" + newShortID()
	cp.IsDefaultInbox = false
	cp.Pinned = false
	cp.Name = firstStr(strings.TrimSpace(req.Name), src.Name+"（副本）")
	cp.Trash = nil
	cp.CreatedAt = ""
	cp.UpdatedAt = ""
	// Deep copy via JSON to avoid slice aliasing.
	raw, _ := json.Marshal(cp)
	var dup AssetKit
	_ = json.Unmarshal(raw, &dup)
	stageAllAssetKitImages(&dup)
	saved, err := s.saveAssetKitDocUnlocked(&dup)
	if err != nil {
		return nil, err
	}
	return map[string]any{"kit": saved}, nil
}

func (s *Server) assetKitSwitchStyle(w http.ResponseWriter, r *http.Request) (any, error) {
	s.EnsureAssetKitsMigrated()
	id := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		StyleID   string `json:"styleId"`
		ClearRefs bool   `json:"clearRefs"` // default false: keep old looks/variants tagged with their previous styleId
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	newStyle := strings.TrimSpace(req.StyleID)
	if newStyle == "" {
		return nil, bad("请选择目标画风")
	}
	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	kit, err := s.loadAssetKitDocUnlocked(id)
	if err != nil {
		return nil, notFound("未找到指定的资产库")
	}
	prevStyle := strings.TrimSpace(kit.DefaultStyleID)
	kit.DefaultStyleID = newStyle
	clearedCount := 0

	if req.ClearRefs {
		for i := range kit.Characters {
			if len(kit.Characters[i].RefSpecs) > 0 {
				kit.Characters[i].RefSpecs = nil
				clearedCount++
			}
			for j := range kit.Characters[i].Looks {
				if len(kit.Characters[i].Looks[j].RefSpecs) > 0 {
					kit.Characters[i].Looks[j].RefSpecs = nil
				}
			}
		}
		for i := range kit.Props {
			if len(kit.Props[i].RefSpecs) > 0 {
				kit.Props[i].RefSpecs = nil
				clearedCount++
			}
		}
		for i := range kit.Scenes {
			if len(kit.Scenes[i].RefSpecs) > 0 {
				kit.Scenes[i].RefSpecs = nil
				clearedCount++
			}
			for j := range kit.Scenes[i].Variants {
				if len(kit.Scenes[i].Variants[j].RefSpecs) > 0 {
					kit.Scenes[i].Variants[j].RefSpecs = nil
				}
			}
		}
	} else if prevStyle != "" && prevStyle != newStyle {
		// Tag existing untagged looks/variants with the previous styleId so they remain clearly distinguishable.
		for i := range kit.Characters {
			for j := range kit.Characters[i].Looks {
				if strings.TrimSpace(kit.Characters[i].Looks[j].StyleID) == "" && len(kit.Characters[i].Looks[j].RefSpecs) > 0 {
					kit.Characters[i].Looks[j].StyleID = prevStyle
				}
			}
		}
		for i := range kit.Props {
			if strings.TrimSpace(kit.Props[i].StyleID) == "" && len(kit.Props[i].RefSpecs) > 0 {
				kit.Props[i].StyleID = prevStyle
			}
		}
		for i := range kit.Scenes {
			for j := range kit.Scenes[i].Variants {
				if strings.TrimSpace(kit.Scenes[i].Variants[j].StyleID) == "" && len(kit.Scenes[i].Variants[j].RefSpecs) > 0 {
					kit.Scenes[i].Variants[j].StyleID = prevStyle
				}
			}
		}
	}

	saved, err := s.saveAssetKitDocUnlocked(kit)
	if err != nil {
		return nil, err
	}
	return map[string]any{"kit": saved, "clearedCount": clearedCount}, nil
}

func (s *Server) assetKitUpsertItem(w http.ResponseWriter, r *http.Request) (any, error) {
	s.EnsureAssetKitsMigrated()
	kitID := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		Kind      string          `json:"kind"`      // character | prop | scene | ref | prompt
		LookMode  string          `json:"lookMode"`  // update (default) | new_look
		LookLabel string          `json:"lookLabel"` // used when lookMode == new_look
		StyleID   string          `json:"styleId"`
		DataURL   string          `json:"dataUrl"`
		ImagePath string          `json:"imagePath"`
		Character *NovelCharacter `json:"character"`
		Prop      *NovelProp      `json:"prop"`
		Scene     *NovelScene     `json:"scene"`
		Ref       *AssetRefItem   `json:"ref"`
		Prompt    *AssetPrompt    `json:"prompt"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	kind := normalizeAssetKind(req.Kind)
	if kind == "" {
		return nil, bad("无效的资产类型")
	}

	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	kit, err := s.loadAssetKitDocUnlocked(kitID)
	if err != nil {
		return nil, notFound("未找到指定的资产库")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	stageSrc := firstStr(strings.TrimSpace(req.DataURL), strings.TrimSpace(req.ImagePath))
	var savedItemID string

	switch kind {
	case "character":
		if req.Character == nil {
			return nil, bad("缺少角色数据")
		}
		ch := *req.Character
		if strings.TrimSpace(ch.ID) == "" {
			ch.ID = "char_" + newShortID()
		}
		if stageSrc != "" {
			staged, sErr := stageAssetKitImage(kit.ID, ch.ID, stageSrc)
			if sErr != nil {
				return nil, sErr
			}
			if staged != "" {
				rs := generateItemRef{Path: staged, Role: "角色长相", Label: ch.Name, Note: ch.Appearance}
				if len(ch.Looks) == 0 {
					ch.RefSpecs = []generateItemRef{rs}
				} else {
					ch.Looks[0].RefSpecs = []generateItemRef{rs}
				}
			}
		}
		stageRefSpecsForKit(kit.ID, ch.ID, ch.RefSpecs)
		for j := range ch.Looks {
			if strings.TrimSpace(ch.Looks[j].StyleID) == "" && strings.TrimSpace(req.StyleID) != "" {
				ch.Looks[j].StyleID = strings.TrimSpace(req.StyleID)
			}
			stageRefSpecsForKit(kit.ID, ch.ID+"_"+ch.Looks[j].ID, ch.Looks[j].RefSpecs)
		}
		idx := -1
		for i := range kit.Characters {
			if kit.Characters[i].ID == ch.ID {
				idx = i
				break
			}
		}
		if idx >= 0 && strings.EqualFold(strings.TrimSpace(req.LookMode), "new_look") {
			existing := &kit.Characters[idx]
			newLookID := fmt.Sprintf("look_%d_%s", len(existing.Looks)+1, newShortID()[:4])
			newLabel := firstStr(strings.TrimSpace(req.LookLabel), fmt.Sprintf("造型%d", len(existing.Looks)+1))
			newApp := firstStr(strings.TrimSpace(ch.Appearance), existing.Appearance)
			var newSpecs []generateItemRef
			if len(ch.RefSpecs) > 0 {
				newSpecs = ch.RefSpecs
			} else if len(ch.Looks) > 0 {
				newSpecs = ch.Looks[0].RefSpecs
			}
			existing.Looks = append(existing.Looks, NovelCharacterLook{
				ID:          newLookID,
				Label:       newLabel,
				StyleID:     firstStr(strings.TrimSpace(req.StyleID), kit.DefaultStyleID),
				Appearance:  newApp,
				LockBaseRef: true,
				RefSpecs:    newSpecs,
			})
			existing.ActiveLookID = newLookID
			existing.Appearance = newApp
			existing.RefSpecs = newSpecs
			savedItemID = existing.ID
		} else if idx >= 0 {
			if err := reviewCharacterEdits(kit.Characters[idx], &ch); err != nil {
				return nil, err
			}
			kit.Characters[idx] = ch
			savedItemID = ch.ID
		} else {
			kit.Characters = append(kit.Characters, ch)
			savedItemID = ch.ID
		}
		kit.Tombstones.Characters = removeFromTombstone(kit.Tombstones.Characters, ch.ID, ch.Name)

	case "prop":
		if req.Prop == nil {
			return nil, bad("缺少道具数据")
		}
		pr := *req.Prop
		if strings.TrimSpace(pr.ID) == "" {
			pr.ID = "prop_" + newShortID()
		}
		if strings.TrimSpace(pr.StyleID) == "" && strings.TrimSpace(req.StyleID) != "" {
			pr.StyleID = strings.TrimSpace(req.StyleID)
		}
		if stageSrc != "" {
			if staged, sErr := stageAssetKitImage(kit.ID, pr.ID, stageSrc); sErr != nil {
				return nil, sErr
			} else if staged != "" {
				pr.RefSpecs = []generateItemRef{{Path: staged, Role: "服装道具", Label: pr.Name, Note: pr.Description}}
			}
		}
		stageRefSpecsForKit(kit.ID, pr.ID, pr.RefSpecs)
		idx := -1
		for i := range kit.Props {
			if kit.Props[i].ID == pr.ID {
				idx = i
				break
			}
		}
		if idx >= 0 {
			old := kit.Props[idx]
			if old.Description != pr.Description {
				pr.markEdit("description")
			}
			if err := pr.edited(old.AssetReview, old.RefSpecs, pr.RefSpecs, old.Name != pr.Name || old.Description != pr.Description || old.Inscription != pr.Inscription || old.StyleID != pr.StyleID); err != nil {
				return nil, err
			}
			kit.Props[idx] = pr
		} else {
			kit.Props = append(kit.Props, pr)
		}
		savedItemID = pr.ID
		kit.Tombstones.Props = removeFromTombstone(kit.Tombstones.Props, pr.ID, pr.Name)

	case "scene":
		if req.Scene == nil {
			return nil, bad("缺少场景数据")
		}
		sc := *req.Scene
		if strings.TrimSpace(sc.ID) == "" {
			sc.ID = "scene_" + newShortID()
		}
		if stageSrc != "" {
			if staged, sErr := stageAssetKitImage(kit.ID, sc.ID, stageSrc); sErr != nil {
				return nil, sErr
			} else if staged != "" {
				sc.RefSpecs = []generateItemRef{{Path: staged, Role: "场景氛围", Label: sc.Name, Note: sc.Description}}
			}
		}
		stageRefSpecsForKit(kit.ID, sc.ID, sc.RefSpecs)
		for j := range sc.Variants {
			if strings.TrimSpace(sc.Variants[j].StyleID) == "" && strings.TrimSpace(req.StyleID) != "" {
				sc.Variants[j].StyleID = strings.TrimSpace(req.StyleID)
			}
			stageRefSpecsForKit(kit.ID, sc.ID+"_"+sc.Variants[j].ID, sc.Variants[j].RefSpecs)
		}
		idx := -1
		for i := range kit.Scenes {
			if kit.Scenes[i].ID == sc.ID {
				idx = i
				break
			}
		}
		if len(sc.Variants) > 0 {
			v := &sc.Variants[sceneVariantIndex(sc)]
			if idx >= 0 && sc.Description != kit.Scenes[idx].Description {
				v.Description = sc.Description
			}
			if stageSrc != "" {
				v.RefSpecs = sc.RefSpecs
			}
		}
		if idx >= 0 {
			old := kit.Scenes[idx]
			if old.Description != sc.Description {
				sc.markEdit("description")
			}
			if err := sc.edited(old.AssetReview, old.RefSpecs, sc.RefSpecs, old.Name != sc.Name || old.Description != sc.Description || old.ActiveVariantID != sc.ActiveVariantID); err != nil {
				return nil, err
			}
			kit.Scenes[idx] = sc
		} else {
			kit.Scenes = append(kit.Scenes, sc)
		}
		savedItemID = sc.ID
		kit.Tombstones.Scenes = removeFromTombstone(kit.Tombstones.Scenes, sc.ID, sc.Name)

	case "ref":
		if req.Ref == nil {
			return nil, bad("缺少参考图数据")
		}
		rf := *req.Ref
		if strings.TrimSpace(rf.ID) == "" {
			rf.ID = "ref_" + newShortID()
		}
		imgInput := firstStr(stageSrc, strings.TrimSpace(rf.Image))
		if imgInput != "" {
			staged, sErr := stageAssetKitImage(kit.ID, rf.ID, imgInput)
			if sErr != nil {
				return nil, sErr
			}
			rf.Image = staged
		}
		if rf.CreatedAt == "" {
			rf.CreatedAt = now
		}
		rf.UpdatedAt = now
		idx := -1
		for i := range kit.Refs {
			if kit.Refs[i].ID == rf.ID {
				idx = i
				break
			}
		}
		if idx >= 0 {
			if rf.Image == "" {
				rf.Image = kit.Refs[idx].Image
			}
			kit.Refs[idx] = rf
		} else {
			if rf.Image == "" {
				return nil, bad("请先选择或上传参考图片")
			}
			kit.Refs = append(kit.Refs, rf)
		}
		savedItemID = rf.ID

	case "prompt":
		if req.Prompt == nil {
			return nil, bad("缺少提示词数据")
		}
		pm := *req.Prompt
		if strings.TrimSpace(pm.ID) == "" {
			pm.ID = "prm_" + newShortID()
		}
		if strings.TrimSpace(pm.Content) == "" {
			return nil, bad("提示词内容不能为空")
		}
		pm.Category = NormalizeAssetPromptCategory(pm.Category)
		if pm.CreatedAt == "" {
			pm.CreatedAt = now
		}
		pm.UpdatedAt = now
		idx := -1
		for i := range kit.Prompts {
			if kit.Prompts[i].ID == pm.ID {
				idx = i
				break
			}
		}
		if idx >= 0 {
			kit.Prompts[idx] = pm
		} else {
			kit.Prompts = append(kit.Prompts, pm)
		}
		savedItemID = pm.ID
	}

	saved, err := s.saveAssetKitDocUnlocked(kit)
	if err != nil {
		return nil, err
	}
	return map[string]any{"kit": saved, "itemId": savedItemID, "kind": kind}, nil
}

func appendTombstone(list []string, vals ...string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(list)+len(vals))
	for _, v := range list {
		t := strings.TrimSpace(v)
		if t != "" && !seen[strings.ToLower(t)] {
			seen[strings.ToLower(t)] = true
			out = append(out, t)
		}
	}
	for _, v := range vals {
		t := strings.TrimSpace(v)
		if t != "" && !seen[strings.ToLower(t)] {
			seen[strings.ToLower(t)] = true
			out = append(out, t)
		}
	}
	return out
}

func removeFromTombstone(list []string, vals ...string) []string {
	drop := map[string]bool{}
	for _, v := range vals {
		if t := strings.ToLower(strings.TrimSpace(v)); t != "" {
			drop[t] = true
		}
	}
	var out []string
	for _, v := range list {
		if !drop[strings.ToLower(strings.TrimSpace(v))] {
			out = append(out, v)
		}
	}
	return out
}

func (s *Server) assetKitSoftDeleteItem(w http.ResponseWriter, r *http.Request) (any, error) {
	s.EnsureAssetKitsMigrated()
	kitID := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		Kind         string `json:"kind"`
		ItemID       string `json:"itemId"`
		LookID       string `json:"lookId"` // optional: remove single look instead of entire character
		AddTombstone *bool  `json:"addTombstone"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	kind := normalizeAssetKind(req.Kind)
	itemID := strings.TrimSpace(req.ItemID)
	if kind == "" || itemID == "" {
		return nil, bad("缺少要删除的资产类型或 ID")
	}
	addTomb := true
	if req.AddTombstone != nil {
		addTomb = *req.AddTombstone
	}

	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	kit, err := s.loadAssetKitDocUnlocked(kitID)
	if err != nil {
		return nil, notFound("未找到指定的资产库")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	found := false

	switch kind {
	case "character":
		for i := range kit.Characters {
			if kit.Characters[i].ID != itemID {
				continue
			}
			if lookID := strings.TrimSpace(req.LookID); lookID != "" {
				var kept []NovelCharacterLook
				for _, lk := range kit.Characters[i].Looks {
					if lk.ID != lookID {
						kept = append(kept, lk)
					} else {
						found = true
					}
				}
				if found {
					kit.Characters[i].Looks = kept
					if kit.Characters[i].ActiveLookID == lookID {
						kit.Characters[i].ActiveLookID = ""
					}
				}
				break
			}
			cp := kit.Characters[i]
			kit.Characters = append(kit.Characters[:i], kit.Characters[i+1:]...)
			kit.Trash = append(kit.Trash, AssetTrashItem{
				ID:        "tr_" + newShortID(),
				Kind:      "character",
				ItemID:    cp.ID,
				Name:      cp.Name,
				DeletedAt: now,
				Character: &cp,
			})
			if addTomb {
				kit.Tombstones.Characters = appendTombstone(kit.Tombstones.Characters, cp.ID, cp.Name)
			}
			if kit.NarratorCharacterID == cp.ID {
				kit.NarratorCharacterID = ""
				if kit.NarratorMode == "character" {
					kit.NarratorMode = "custom"
				}
			}
			found = true
			break
		}
	case "prop":
		for i := range kit.Props {
			if kit.Props[i].ID == itemID {
				cp := kit.Props[i]
				kit.Props = append(kit.Props[:i], kit.Props[i+1:]...)
				kit.Trash = append(kit.Trash, AssetTrashItem{
					ID:        "tr_" + newShortID(),
					Kind:      "prop",
					ItemID:    cp.ID,
					Name:      cp.Name,
					DeletedAt: now,
					Prop:      &cp,
				})
				if addTomb {
					kit.Tombstones.Props = appendTombstone(kit.Tombstones.Props, cp.ID, cp.Name)
				}
				found = true
				break
			}
		}
	case "scene":
		for i := range kit.Scenes {
			if kit.Scenes[i].ID == itemID {
				cp := kit.Scenes[i]
				kit.Scenes = append(kit.Scenes[:i], kit.Scenes[i+1:]...)
				kit.Trash = append(kit.Trash, AssetTrashItem{
					ID:        "tr_" + newShortID(),
					Kind:      "scene",
					ItemID:    cp.ID,
					Name:      cp.Name,
					DeletedAt: now,
					Scene:     &cp,
				})
				if addTomb {
					kit.Tombstones.Scenes = appendTombstone(kit.Tombstones.Scenes, cp.ID, cp.Name)
				}
				found = true
				break
			}
		}
	case "ref":
		for i := range kit.Refs {
			if kit.Refs[i].ID == itemID {
				if kit.Refs[i].Source == "skill" || kit.Refs[i].Source == "official" {
					return nil, bad("无法删除内置/技能参考图")
				}
				cp := kit.Refs[i]
				kit.Refs = append(kit.Refs[:i], kit.Refs[i+1:]...)
				kit.Trash = append(kit.Trash, AssetTrashItem{
					ID:        "tr_" + newShortID(),
					Kind:      "ref",
					ItemID:    cp.ID,
					Name:      cp.Name,
					DeletedAt: now,
					Ref:       &cp,
				})
				found = true
				break
			}
		}
	case "prompt":
		for i := range kit.Prompts {
			if kit.Prompts[i].ID == itemID {
				cp := kit.Prompts[i]
				kit.Prompts = append(kit.Prompts[:i], kit.Prompts[i+1:]...)
				kit.Trash = append(kit.Trash, AssetTrashItem{
					ID:        "tr_" + newShortID(),
					Kind:      "prompt",
					ItemID:    cp.ID,
					Name:      cp.Title,
					DeletedAt: now,
					Prompt:    &cp,
				})
				found = true
				break
			}
		}
	}
	if !found {
		return nil, notFound("未找到指定的资产条目")
	}
	saved, err := s.saveAssetKitDocUnlocked(kit)
	if err != nil {
		return nil, err
	}
	return map[string]any{"kit": saved, "ok": true}, nil
}

func (s *Server) assetKitTransferItem(w http.ResponseWriter, r *http.Request) (any, error) {
	s.EnsureAssetKitsMigrated()
	srcID := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		Mode        string `json:"mode"` // copy | move
		TargetKitID string `json:"targetKitId"`
		Kind        string `json:"kind"`
		ItemID      string `json:"itemId"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode != "move" {
		mode = "copy"
	}
	targetID := strings.TrimSpace(req.TargetKitID)
	kind := normalizeAssetKind(req.Kind)
	itemID := strings.TrimSpace(req.ItemID)
	if targetID == "" || kind == "" || itemID == "" {
		return nil, bad("缺少目标资产库、类型或条目 ID")
	}
	if srcID == targetID && mode == "move" {
		return nil, bad("源库与目标库相同")
	}

	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	srcKit, err := s.loadAssetKitDocUnlocked(srcID)
	if err != nil {
		return nil, notFound("未找到源资产库")
	}
	var dstKit *AssetKit
	if srcID == targetID {
		dstKit = srcKit
	} else {
		dstKit, err = s.loadAssetKitDocUnlocked(targetID)
		if err != nil {
			return nil, notFound("未找到目标资产库")
		}
	}

	var newItemID string
	found := false
	switch kind {
	case "character":
		for i := range srcKit.Characters {
			if srcKit.Characters[i].ID == itemID {
				cp := srcKit.Characters[i]
				if mode == "copy" {
					cp.ID = "char_" + newShortID()
				}
				stageRefSpecsForKit(dstKit.ID, cp.ID, cp.RefSpecs)
				for j := range cp.Looks {
					stageRefSpecsForKit(dstKit.ID, cp.ID+"_"+cp.Looks[j].ID, cp.Looks[j].RefSpecs)
				}
				dstKit.Characters = append(dstKit.Characters, cp)
				newItemID = cp.ID
				if mode == "move" {
					srcKit.Characters = append(srcKit.Characters[:i], srcKit.Characters[i+1:]...)
				}
				found = true
				break
			}
		}
	case "prop":
		for i := range srcKit.Props {
			if srcKit.Props[i].ID == itemID {
				cp := srcKit.Props[i]
				if mode == "copy" {
					cp.ID = "prop_" + newShortID()
				}
				stageRefSpecsForKit(dstKit.ID, cp.ID, cp.RefSpecs)
				dstKit.Props = append(dstKit.Props, cp)
				newItemID = cp.ID
				if mode == "move" {
					srcKit.Props = append(srcKit.Props[:i], srcKit.Props[i+1:]...)
				}
				found = true
				break
			}
		}
	case "scene":
		for i := range srcKit.Scenes {
			if srcKit.Scenes[i].ID == itemID {
				cp := srcKit.Scenes[i]
				if mode == "copy" {
					cp.ID = "scene_" + newShortID()
				}
				stageRefSpecsForKit(dstKit.ID, cp.ID, cp.RefSpecs)
				for j := range cp.Variants {
					stageRefSpecsForKit(dstKit.ID, cp.ID+"_"+cp.Variants[j].ID, cp.Variants[j].RefSpecs)
				}
				dstKit.Scenes = append(dstKit.Scenes, cp)
				newItemID = cp.ID
				if mode == "move" {
					srcKit.Scenes = append(srcKit.Scenes[:i], srcKit.Scenes[i+1:]...)
				}
				found = true
				break
			}
		}
	case "ref":
		for i := range srcKit.Refs {
			if srcKit.Refs[i].ID == itemID {
				cp := srcKit.Refs[i]
				if mode == "copy" {
					cp.ID = "ref_" + newShortID()
				}
				if staged, sErr := stageAssetKitImage(dstKit.ID, cp.ID, cp.Image); sErr == nil && staged != "" {
					cp.Image = staged
				}
				dstKit.Refs = append(dstKit.Refs, cp)
				newItemID = cp.ID
				if mode == "move" {
					srcKit.Refs = append(srcKit.Refs[:i], srcKit.Refs[i+1:]...)
				}
				found = true
				break
			}
		}
	case "prompt":
		for i := range srcKit.Prompts {
			if srcKit.Prompts[i].ID == itemID {
				cp := srcKit.Prompts[i]
				if mode == "copy" {
					cp.ID = "prm_" + newShortID()
				}
				dstKit.Prompts = append(dstKit.Prompts, cp)
				newItemID = cp.ID
				if mode == "move" {
					srcKit.Prompts = append(srcKit.Prompts[:i], srcKit.Prompts[i+1:]...)
				}
				found = true
				break
			}
		}
	}
	if !found {
		return nil, notFound("未找到指定的资产条目")
	}
	savedDst, err := s.saveAssetKitDocUnlocked(dstKit)
	if err != nil {
		return nil, err
	}
	savedSrc := savedDst
	if srcID != targetID && mode == "move" {
		savedSrc, err = s.saveAssetKitDocUnlocked(srcKit)
		if err != nil {
			return nil, err
		}
	}
	return map[string]any{"sourceKit": savedSrc, "targetKit": savedDst, "itemId": newItemID}, nil
}

func (s *Server) assetKitTrashRestore(w http.ResponseWriter, r *http.Request) (any, error) {
	s.EnsureAssetKitsMigrated()
	kitID := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		TrashID string `json:"trashId"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	trashID := strings.TrimSpace(req.TrashID)
	if trashID == "" {
		return nil, bad("缺少回收站条目 ID")
	}
	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	kit, err := s.loadAssetKitDocUnlocked(kitID)
	if err != nil {
		return nil, notFound("未找到指定的资产库")
	}
	idx := -1
	for i := range kit.Trash {
		if kit.Trash[i].ID == trashID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, notFound("未找到指定的回收站条目")
	}
	tr := kit.Trash[idx]
	kit.Trash = append(kit.Trash[:idx], kit.Trash[idx+1:]...)
	switch tr.Kind {
	case "character":
		if tr.Character != nil {
			kit.Characters = append(kit.Characters, *tr.Character)
			kit.Tombstones.Characters = removeFromTombstone(kit.Tombstones.Characters, tr.Character.ID, tr.Character.Name)
		}
	case "prop":
		if tr.Prop != nil {
			kit.Props = append(kit.Props, *tr.Prop)
			kit.Tombstones.Props = removeFromTombstone(kit.Tombstones.Props, tr.Prop.ID, tr.Prop.Name)
		}
	case "scene":
		if tr.Scene != nil {
			kit.Scenes = append(kit.Scenes, *tr.Scene)
			kit.Tombstones.Scenes = removeFromTombstone(kit.Tombstones.Scenes, tr.Scene.ID, tr.Scene.Name)
		}
	case "ref":
		if tr.Ref != nil {
			kit.Refs = append(kit.Refs, *tr.Ref)
		}
	case "prompt":
		if tr.Prompt != nil {
			kit.Prompts = append(kit.Prompts, *tr.Prompt)
		}
	}
	saved, err := s.saveAssetKitDocUnlocked(kit)
	if err != nil {
		return nil, err
	}
	return map[string]any{"kit": saved, "ok": true}, nil
}

func (s *Server) assetKitTrashEmpty(w http.ResponseWriter, r *http.Request) (any, error) {
	s.EnsureAssetKitsMigrated()
	kitID := strings.TrimSpace(r.PathValue("id"))
	var req struct {
		TrashID string `json:"trashId"` // empty = purge all
	}
	_ = decode(r, &req)
	trashID := strings.TrimSpace(req.TrashID)

	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	kit, err := s.loadAssetKitDocUnlocked(kitID)
	if err != nil {
		return nil, notFound("未找到指定的资产库")
	}
	var removed []AssetTrashItem
	if trashID == "" {
		removed = kit.Trash
		kit.Trash = nil
	} else {
		var kept []AssetTrashItem
		for _, tr := range kit.Trash {
			if tr.ID == trashID {
				removed = append(removed, tr)
			} else {
				kept = append(kept, tr)
			}
		}
		kit.Trash = kept
	}
	saved, err := s.saveAssetKitDocUnlocked(kit)
	if err != nil {
		return nil, err
	}

	// Remove physical files only if they live under this kit's managed directory
	// and are no longer referenced by any active item or remaining trash entry.
	active := collectActiveKitImagePaths(saved)
	for i := range saved.Trash {
		for _, p := range collectTrashItemImagePaths(&saved.Trash[i]) {
			if abs, aErr := filepath.Abs(p); aErr == nil {
				active[strings.ToLower(abs)] = true
			}
		}
	}
	kitManagedDir := assetKitDir(saved.ID)
	removedFiles := 0
	for i := range removed {
		for _, p := range collectTrashItemImagePaths(&removed[i]) {
			abs, aErr := filepath.Abs(p)
			if aErr != nil {
				continue
			}
			if !isPathUnderDir(abs, kitManagedDir) || active[strings.ToLower(abs)] {
				continue
			}
			if os.Remove(abs) == nil {
				removedFiles++
			}
		}
	}
	return map[string]any{"kit": saved, "purged": len(removed), "removedFiles": removedFiles}, nil
}

// ---------- Default-Kit Ref Compatibility Helpers ----------

func (s *Server) listDefaultKitRefs() []AssetRefItem {
	s.EnsureAssetKitsMigrated()
	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	kit := s.ensureDefaultAssetKitUnlocked()
	return append([]AssetRefItem(nil), kit.Refs...)
}
