// Package promptpacks provides an extensible, local-only Prompt Pack Registry
// and Market for Handraw (#480). It lets users install open-source and
// community prompt libraries (such as awesome-gpt-image-2) in seconds without
// downloading hundreds of megabytes of images upfront, with fast in-memory
// search, server-side pagination, automatic variable slot detection, and
// resilient multi-mirror thumbnail caching.
package promptpacks

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var (
	validPackIDRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,60}$`)
	bracketSlotRe  = regexp.MustCompile(`\[([A-Z][A-Z0-9_ -]{1,28})\]`)
	braceSlotRe    = regexp.MustCompile(`\{\{([^{}\n]{1,32})\}\}`)
	angleZhSlotRe  = regexp.MustCompile(`<([\p{Han}A-Za-z0-9_ -]{1,24})>`)
	argumentSlotRe = regexp.MustCompile(`\{argument\s+name="([^"]{1,40})"\s+default="([^"]*)"\}`)
)

const (
	ItemTypeCase     = "case"
	ItemTypeTemplate = "template"
)

// Category summarizes one category inside a prompt pack.
type Category struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	NameEn      string `json:"nameEn,omitempty"`
	Description string `json:"description,omitempty"`
	Count       int    `json:"count"`
}

// FacetCount summarizes one filterable facet value (such as model or tag) and its hit count.
type FacetCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type facetToken struct {
	key  string
	name string
}

// Slot describes one replaceable placeholder variable inside a prompt.
type Slot struct {
	Key          string `json:"key"`
	Label        string `json:"label"`
	DefaultValue string `json:"defaultValue"`
	Token        string `json:"token,omitempty"` // exact placeholder token, e.g. "[HUMAN]" or "{{subject}}"
}

// TemplateMeta holds structured guidance for methodology / template items.
type TemplateMeta struct {
	Description string   `json:"description,omitempty"`
	UseWhen     string   `json:"useWhen,omitempty"`
	Guidance    []string `json:"guidance,omitempty"`
	Pitfalls    []string `json:"pitfalls,omitempty"`
	Anchor      string   `json:"anchor,omitempty"`
}

// PackMeta describes an installed prompt pack returned to the UI.
type PackMeta struct {
	ID                   string     `json:"id"`
	Version              string     `json:"version,omitempty"`
	Name                 string     `json:"name"`
	NameEn               string     `json:"nameEn,omitempty"`
	Description          string     `json:"description,omitempty"`
	Badge                string     `json:"badge,omitempty"`
	Author               string     `json:"author,omitempty"`
	License              string     `json:"license,omitempty"`
	Attribution          string     `json:"attribution,omitempty"`
	Homepage             string     `json:"homepage,omitempty"`
	UpstreamURL          string     `json:"upstreamUrl,omitempty"`
	Mirror               string     `json:"mirror,omitempty"`
	LocalOnly            bool       `json:"localOnly"`
	ModelTags            []string   `json:"modelTags,omitempty"`
	Count                int        `json:"count"`
	CaseCount            int        `json:"caseCount"`
	TemplateCount        int        `json:"templateCount"`
	HiddenSensitiveCount int        `json:"hiddenSensitiveCount,omitempty"`
	Categories           []Category `json:"categories,omitempty"`
	CachedFiles          int        `json:"cachedFiles"`
	CachedBytes          int64      `json:"cachedBytes"`
	InstalledAt          string     `json:"installedAt,omitempty"`
}

// Item is one prompt case or structured template inside a prompt pack.
type Item struct {
	ID            string        `json:"id"`
	PackID        string        `json:"packId,omitempty"`
	PackName      string        `json:"packName,omitempty"`
	Type          string        `json:"type,omitempty"` // case | template
	Title         string        `json:"title"`
	TitleEn       string        `json:"titleEn,omitempty"`
	Category      string        `json:"category,omitempty"`
	CategoryName  string        `json:"categoryName,omitempty"`
	Tags          []string      `json:"tags,omitempty"`
	Styles        []string      `json:"styles,omitempty"`
	Scenes        []string      `json:"scenes,omitempty"`
	Prompt        string        `json:"prompt,omitempty"`
	PromptZh      string        `json:"promptZh,omitempty"`
	PromptPreview string        `json:"promptPreview,omitempty"`
	Slots         []Slot        `json:"slots,omitempty"`
	SlotCount     int           `json:"slotCount,omitempty"`
	Image         string        `json:"image,omitempty"`
	Thumb         string        `json:"thumb,omitempty"`
	RemoteImage   string        `json:"remoteImage,omitempty"`
	RemoteThumb   string        `json:"remoteThumb,omitempty"`
	ImageURL      string        `json:"imageUrl,omitempty"`
	ThumbURL      string        `json:"thumbUrl,omitempty"`
	Width         int           `json:"width,omitempty"`
	Height        int           `json:"height,omitempty"`
	Author        string        `json:"author,omitempty"`
	SourceURL     string        `json:"sourceUrl,omitempty"`
	GithubURL     string        `json:"githubUrl,omitempty"`
	Featured      bool          `json:"featured,omitempty"`
	Favorited     bool          `json:"favorited,omitempty"`
	Sensitive     bool          `json:"sensitive,omitempty"`
	ModelHint     string        `json:"modelHint,omitempty"`
	Meta          *TemplateMeta `json:"meta,omitempty"`
	ImagePath     string        `json:"-"`
	ThumbPath     string        `json:"-"`
	searchHay     string        `json:"-"`
	modelName     string        `json:"-"`
	modelKey      string        `json:"-"`
	facetTags     []facetToken  `json:"-"`
}

// Registration is the Handraw Prompt Pack Format 1 manifest file (<id>.json).
type Registration struct {
	Format       int               `json:"format,omitempty"`
	Kind         string            `json:"kind,omitempty"` // "prompt-pack"
	ID           string            `json:"id"`
	Version      string            `json:"version,omitempty"`
	Name         string            `json:"name"`
	NameEn       string            `json:"nameEn,omitempty"`
	Description  string            `json:"description,omitempty"`
	Badge        string            `json:"badge,omitempty"`
	Author       string            `json:"author,omitempty"`
	License      string            `json:"license,omitempty"`
	Attribution  string            `json:"attribution,omitempty"`
	Homepage     string            `json:"homepage,omitempty"`
	UpstreamURL  string            `json:"upstreamUrl,omitempty"`
	Mirror       string            `json:"mirror,omitempty"`
	LocalOnly    bool              `json:"localOnly,omitempty"`
	ModelTags    []string          `json:"modelTags,omitempty"`
	ImageBaseURL string            `json:"imageBaseUrl,omitempty"`
	ImageMirrors map[string]string `json:"imageMirrors,omitempty"`
	ThumbMirrors map[string]string `json:"thumbMirrors,omitempty"`
	ThumbsZipURL string            `json:"thumbsZipUrl,omitempty"`
	Categories   []Category        `json:"categories,omitempty"`
	Items        []Item            `json:"items"`
}

// Query filters and paginates prompt pack items.
type Query struct {
	PackID        string
	Type          string // "" | "case" | "template"
	Category      string
	Model         string
	Tag           string
	Q             string
	Sort          string // "" | "random"
	Seed          int64
	OnlyFavorited    bool
	IncludeSensitive bool
	Favorites        map[string]bool // key: "<packId>:<itemId>"
	Limit            int
	Offset           int
}

type packEntry struct {
	meta         PackMeta
	fullMeta     PackMeta
	imageBaseURL string
	imageMirrors map[string]string
	thumbMirrors map[string]string
	packDir      string
	items        []Item
	byID         map[string]int
}

type cachedFileEntry struct {
	modTime time.Time
	size    int64
	entry   packEntry
}

// Registry indexes installed prompt pack JSON manifests with mtime/size caching.
type Registry struct {
	mu        sync.RWMutex
	fileCache map[string]cachedFileEntry
	OnChange  func()
}

func New() *Registry {
	return &Registry{
		fileCache: map[string]cachedFileEntry{},
	}
}

func ValidPackID(id string) bool {
	return validPackIDRe.MatchString(strings.ToLower(strings.TrimSpace(id)))
}

// FavoriteKey builds a stable composite bookmark key for a prompt pack item.
func FavoriteKey(packID, itemID string) string {
	return strings.ToLower(strings.TrimSpace(packID)) + ":" + strings.TrimSpace(itemID)
}

// ItemImageURL builds the local API URL for a prompt pack item's image or thumb.
func ItemImageURL(packID, itemID string, thumb bool) string {
	base := "/api/prompt-packs/" + url.PathEscape(packID) + "/items/" + url.PathEscape(itemID) + "/image"
	if thumb {
		return base + "?size=thumb"
	}
	return base
}

// ExtractSlots automatically detects placeholder variables such as [HUMAN],
// {{subject}}, or <主题> from a prompt string.
func ExtractSlots(prompt string) []Slot {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return nil
	}
	seen := map[string]bool{}
	var out []Slot
	add := func(rawKey, token string) {
		key := strings.TrimSpace(rawKey)
		if key == "" {
			return
		}
		norm := strings.ToUpper(key)
		if seen[norm] {
			return
		}
		// Skip common non-placeholder tokens like [1], [OK], [JSON], [PNG], [JPG], [RGB].
		switch norm {
		case "OK", "JSON", "PNG", "JPG", "JPEG", "WEBP", "SVG", "RGB", "CMYK", "HD", "4K", "8K", "HDR", "NOTE", "TIP", "WARNING":
			return
		}
		seen[norm] = true
		out = append(out, Slot{
			Key:          key,
			Label:        humanizeSlotLabel(key),
			DefaultValue: token,
			Token:        token,
		})
	}
	for _, m := range argumentSlotRe.FindAllStringSubmatch(prompt, -1) {
		if len(m) >= 3 && len(out) < 12 {
			key := strings.TrimSpace(m[1])
			norm := strings.ToUpper(key)
			if key == "" || seen[norm] {
				continue
			}
			seen[norm] = true
			out = append(out, Slot{
				Key:          key,
				Label:        humanizeSlotLabel(key),
				DefaultValue: strings.TrimSpace(m[2]),
				Token:        m[0],
			})
		}
	}
	for _, m := range bracketSlotRe.FindAllStringSubmatch(prompt, -1) {
		if len(m) >= 2 && len(out) < 12 {
			add(m[1], m[0])
		}
	}
	for _, m := range braceSlotRe.FindAllStringSubmatch(prompt, -1) {
		if len(m) >= 2 && len(out) < 12 {
			add(m[1], m[0])
		}
	}
	for _, m := range angleZhSlotRe.FindAllStringSubmatch(prompt, -1) {
		if len(m) >= 2 && len(out) < 12 {
			// Skip HTML-like tags such as <br>, <div>, <span>, <img>, <svg>, <p>, <a>.
			low := strings.ToLower(strings.TrimSpace(m[1]))
			switch low {
			case "br", "div", "span", "img", "svg", "p", "a", "b", "i", "ul", "ol", "li", "h1", "h2", "h3", "code", "pre", "table", "tr", "td":
				continue
			}
			add(m[1], m[0])
		}
	}
	return out
}

var slotLabelDict = map[string]string{
	"HUMAN":      "人物主体",
	"SUBJECT":    "画面主体",
	"CHARACTER":  "角色设定",
	"ACTION":     "动作姿态",
	"POSE":       "姿势动作",
	"EXPRESSION": "神态表情",
	"LIGHTING":   "光影氛围",
	"CAMERA":     "镜头景别",
	"PERSON":     "人物",
	"CLOTHING":   "服饰穿搭",
	"OUTFIT":     "穿搭服饰",
	"ANIMAL":     "动物/伙伴",
	"SCENERY":    "场景背景",
	"BACKGROUND": "背景环境",
	"SCENE":      "场景",
	"COLORS":     "配色方案",
	"COLOR":      "色彩",
	"PALETTE":    "色板",
	"TITLE":      "主标题",
	"SUBTITLE":   "副标题",
	"TEXT":       "画面文字",
	"BRAND":      "品牌名",
	"PRODUCT":    "产品主体",
	"CITY":       "城市",
	"LOCATION":   "地点",
	"STYLE":      "视觉风格",
	"MOOD":       "氛围情绪",
	"TIME":       "时间/时段",
	"WEATHER":    "天气",
	"TOPIC":      "主题内容",
	"LANGUAGE":   "文字语言",
	"ASPECT":     "画幅比例",
	"OBJECT":     "核心物件",
	"FOOD":       "食物",
	"DISH":       "菜品",
	"SEASON":     "季节",
	"ERA":        "时代",
}

func humanizeSlotLabel(key string) string {
	norm := strings.ToUpper(strings.TrimSpace(key))
	if zh, ok := slotLabelDict[norm]; ok {
		return zh
	}
	clean := strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(key), "_", " "), "-", " ")
	if clean == "" {
		return key
	}
	return clean
}

// Invalidate clears the in-memory file cache (e.g. after install/uninstall).
func (r *Registry) Invalidate() {
	r.mu.Lock()
	r.fileCache = map[string]cachedFileEntry{}
	cb := r.OnChange
	r.mu.Unlock()
	if cb != nil {
		cb()
	}
}

func (r *Registry) loadDir(packsDir string) []packEntry {
	packsDir = strings.TrimSpace(packsDir)
	if packsDir == "" {
		return nil
	}
	des, err := os.ReadDir(packsDir)
	if err != nil {
		return nil
	}
	installMetas := loadInstallMetaMap(packsDir)
	var out []packEntry
	livePaths := map[string]bool{}
	for _, de := range des {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(strings.ToLower(name), ".json") {
			continue
		}
		full := filepath.Join(packsDir, name)
		fi, err := de.Info()
		if err != nil || fi.Size() <= 0 || fi.Size() > maxPackJSONBytes {
			continue
		}
		livePaths[full] = true

		r.mu.RLock()
		cached, ok := r.fileCache[full]
		r.mu.RUnlock()
		if ok && cached.modTime.Equal(fi.ModTime()) && cached.size == fi.Size() {
			ent := cached.entry
			cachedFiles, cachedBytes := PackCacheStats(packsDir, ent.meta.ID)
			ent.meta.CachedFiles, ent.meta.CachedBytes = cachedFiles, cachedBytes
			ent.fullMeta.CachedFiles, ent.fullMeta.CachedBytes = cachedFiles, cachedBytes
			if im, ok := installMetas[ent.meta.ID]; ok {
				if ent.meta.InstalledAt == "" {
					ent.meta.InstalledAt = im.InstalledAt
				}
				if ent.fullMeta.InstalledAt == "" {
					ent.fullMeta.InstalledAt = im.InstalledAt
				}
			}
			out = append(out, ent)
			continue
		}

		raw, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		var reg Registration
		if err := json.Unmarshal(raw, &reg); err != nil {
			continue
		}
		id := strings.ToLower(strings.TrimSpace(firstNonEmpty(reg.ID, strings.TrimSuffix(name, filepath.Ext(name)))))
		if !ValidPackID(id) {
			continue
		}
		ent := buildPackEntry(id, reg, packsDir, installMetas[id])
		r.mu.Lock()
		r.fileCache[full] = cachedFileEntry{
			modTime: fi.ModTime(),
			size:    fi.Size(),
			entry:   ent,
		}
		r.mu.Unlock()
		out = append(out, ent)
	}
	// Prune removed files from cache.
	r.mu.Lock()
	for k := range r.fileCache {
		if !livePaths[k] {
			delete(r.fileCache, k)
		}
	}
	r.mu.Unlock()

	sort.Slice(out, func(i, j int) bool {
		if out[i].meta.InstalledAt != out[j].meta.InstalledAt {
			return out[i].meta.InstalledAt > out[j].meta.InstalledAt
		}
		return out[i].meta.ID < out[j].meta.ID
	})
	return out
}

func buildPackEntry(id string, reg Registration, packsDir string, im installedPackMeta) packEntry {
	catLabels := map[string]Category{}
	for _, c := range reg.Categories {
		cid := strings.TrimSpace(c.ID)
		if cid == "" {
			continue
		}
		catLabels[strings.ToLower(cid)] = c
	}

	packName := firstNonEmpty(strings.TrimSpace(reg.Name), strings.TrimSpace(reg.NameEn), id)
	items := make([]Item, 0, len(reg.Items))
	byID := make(map[string]int, len(reg.Items))
	safeCatCounts := map[string]int{}
	fullCatCounts := map[string]int{}
	catMeta := map[string]Category{}
	safeCaseCount := 0
	safeTplCount := 0
	fullCaseCount := 0
	fullTplCount := 0
	sensitiveCount := 0

	for idx, rawIt := range reg.Items {
		it := rawIt
		it.ID = strings.TrimSpace(it.ID)
		if it.ID == "" {
			it.ID = fmt.Sprintf("item-%d", idx+1)
		}
		if _, dup := byID[it.ID]; dup {
			continue
		}
		it.PackID = id
		it.PackName = packName
		it.Type = strings.ToLower(strings.TrimSpace(it.Type))
		if it.Type != ItemTypeTemplate {
			it.Type = ItemTypeCase
		}
		it.Title = firstNonEmpty(strings.TrimSpace(it.Title), strings.TrimSpace(it.TitleEn), it.ID)
		it.Category = strings.TrimSpace(it.Category)
		if it.Category != "" {
			if cDef, ok := catLabels[strings.ToLower(it.Category)]; ok {
				it.Category = cDef.ID
				it.CategoryName = firstNonEmpty(strings.TrimSpace(it.CategoryName), cDef.Name, cDef.NameEn, cDef.ID)
				catMeta[cDef.ID] = cDef
			} else {
				it.CategoryName = firstNonEmpty(strings.TrimSpace(it.CategoryName), it.Category)
				if _, ok := catMeta[it.Category]; !ok {
					catMeta[it.Category] = Category{ID: it.Category, Name: it.CategoryName}
				}
			}
		}
		if !it.Sensitive && IsSensitiveItem(it) {
			it.Sensitive = true
		}
		if it.Type == ItemTypeTemplate {
			fullTplCount++
			if !it.Sensitive {
				safeTplCount++
			}
		} else {
			fullCaseCount++
			if !it.Sensitive {
				safeCaseCount++
			}
		}
		if it.Sensitive {
			sensitiveCount++
		}
		if it.Category != "" {
			fullCatCounts[it.Category]++
			if !it.Sensitive {
				safeCatCounts[it.Category]++
			}
		}
		if len(it.Slots) == 0 && it.Prompt != "" {
			it.Slots = ExtractSlots(it.Prompt)
		}
		it.SlotCount = len(it.Slots)
		if strings.TrimSpace(it.PromptPreview) == "" {
			srcText := firstNonEmpty(strings.TrimSpace(it.PromptZh), strings.TrimSpace(it.Prompt))
			if srcText == "" && it.Meta != nil {
				srcText = firstNonEmpty(it.Meta.Description, it.Meta.UseWhen)
			}
			it.PromptPreview = truncateRunes(collapseSpaces(srcText), 140)
		}
		// Resolve local/remote image URLs.
		hasImg := strings.TrimSpace(it.Image) != "" || strings.TrimSpace(it.Thumb) != "" ||
			strings.TrimSpace(it.RemoteImage) != "" || strings.TrimSpace(it.RemoteThumb) != ""
		if hasImg {
			if strings.TrimSpace(it.Image) != "" && !isHTTPURL(it.Image) {
				cand := filepath.Join(packsDir, filepath.FromSlash(strings.TrimPrefix(it.Image, "/")))
				if st, err := os.Stat(cand); err == nil && !st.IsDir() {
					it.ImagePath = cand
				}
			}
			if strings.TrimSpace(it.Thumb) != "" && !isHTTPURL(it.Thumb) {
				cand := filepath.Join(packsDir, filepath.FromSlash(strings.TrimPrefix(it.Thumb, "/")))
				if st, err := os.Stat(cand); err == nil && !st.IsDir() {
					it.ThumbPath = cand
				}
			}
			it.ImageURL = ItemImageURL(id, it.ID, false)
			it.ThumbURL = ItemImageURL(id, it.ID, true)
		}
		it.ModelHint = strings.TrimSpace(it.ModelHint)
		if it.ModelHint != "" {
			it.modelName = it.ModelHint
			it.modelKey = strings.ToLower(it.ModelHint)
		}
		it.facetTags = collectItemFacetTags(it)
		it.searchHay = buildSearchHaystack(it)
		byID[it.ID] = len(items)
		items = append(items, it)
	}

	buildCats := func(counts map[string]int) []Category {
		cats := make([]Category, 0, len(counts))
		seenCat := map[string]bool{}
		for _, c := range reg.Categories {
			if cnt := counts[c.ID]; cnt > 0 && !seenCat[c.ID] {
				seenCat[c.ID] = true
				c.Count = cnt
				cats = append(cats, c)
			}
		}
		var extraCats []Category
		for cid, cnt := range counts {
			if seenCat[cid] || cnt <= 0 {
				continue
			}
			c := catMeta[cid]
			c.ID = cid
			c.Name = firstNonEmpty(c.Name, cid)
			c.Count = cnt
			extraCats = append(extraCats, c)
		}
		sort.Slice(extraCats, func(i, j int) bool {
			if extraCats[i].Count != extraCats[j].Count {
				return extraCats[i].Count > extraCats[j].Count
			}
			return extraCats[i].Name < extraCats[j].Name
		})
		return append(cats, extraCats...)
	}

	safeCats := buildCats(safeCatCounts)
	fullCats := buildCats(fullCatCounts)

	cachedFiles, cachedBytes := PackCacheStats(packsDir, id)
	baseMeta := PackMeta{
		ID:          id,
		Version:     firstNonEmpty(strings.TrimSpace(reg.Version), im.Version, "1.0.0"),
		Name:        packName,
		NameEn:      strings.TrimSpace(reg.NameEn),
		Description: strings.TrimSpace(reg.Description),
		Badge:       firstNonEmpty(strings.TrimSpace(reg.Badge), formatDefaultBadge(fullCaseCount, fullTplCount)),
		Author:      strings.TrimSpace(reg.Author),
		License:     strings.TrimSpace(reg.License),
		Attribution: strings.TrimSpace(reg.Attribution),
		Homepage:    strings.TrimSpace(reg.Homepage),
		UpstreamURL: firstNonEmpty(strings.TrimSpace(reg.UpstreamURL), strings.TrimSpace(reg.Homepage)),
		Mirror:      firstNonEmpty(strings.TrimSpace(reg.Mirror), im.Mirror),
		LocalOnly:   true,
		ModelTags:   reg.ModelTags,
		CachedFiles: cachedFiles,
		CachedBytes: cachedBytes,
		InstalledAt: im.InstalledAt,
	}

	safeMeta := baseMeta
	safeMeta.Count = safeCaseCount + safeTplCount
	safeMeta.CaseCount = safeCaseCount
	safeMeta.TemplateCount = safeTplCount
	safeMeta.HiddenSensitiveCount = sensitiveCount
	safeMeta.Categories = safeCats

	fullMeta := baseMeta
	fullMeta.Count = len(items)
	fullMeta.CaseCount = fullCaseCount
	fullMeta.TemplateCount = fullTplCount
	fullMeta.Categories = fullCats

	return packEntry{
		meta:         safeMeta,
		fullMeta:     fullMeta,
		imageBaseURL: strings.TrimSpace(reg.ImageBaseURL),
		imageMirrors: cloneStringMap(reg.ImageMirrors),
		thumbMirrors: cloneStringMap(reg.ThumbMirrors),
		packDir:      packsDir,
		items:        items,
		byID:         byID,
	}
}

func formatDefaultBadge(cases, templates int) string {
	if cases > 0 && templates > 0 {
		return fmt.Sprintf("%d 案例 · %d 模板", cases, templates)
	}
	if cases > 0 {
		return fmt.Sprintf("%d 条提示词", cases)
	}
	if templates > 0 {
		return fmt.Sprintf("%d 套模板", templates)
	}
	return "提示词库"
}

func buildSearchHaystack(it Item) string {
	var b strings.Builder
	write := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		b.WriteString(strings.ToLower(s))
		b.WriteByte(' ')
	}
	write(it.Title)
	write(it.TitleEn)
	write(it.Category)
	write(it.CategoryName)
	write(it.Author)
	write(it.PackName)
	write(it.ModelHint)
	for _, t := range it.Tags {
		write(t)
	}
	for _, st := range it.Styles {
		write(st)
	}
	for _, sc := range it.Scenes {
		write(sc)
	}
	write(it.PromptZh)
	write(it.Prompt)
	if it.Meta != nil {
		write(it.Meta.Description)
		write(it.Meta.UseWhen)
		for _, g := range it.Meta.Guidance {
			write(g)
		}
	}
	return b.String()
}

// ListPacks returns metadata for all installed prompt packs (excluding
// sensitive items and categories by default).
func (r *Registry) ListPacks(packsDir string) []PackMeta {
	return r.ListPacksWithOptions(packsDir, false)
}

// ListPacksWithOptions returns metadata for all installed prompt packs,
// optionally including sensitive items and categories in counts/facets.
func (r *Registry) ListPacksWithOptions(packsDir string, includeSensitive bool) []PackMeta {
	entries := r.loadDir(packsDir)
	out := make([]PackMeta, 0, len(entries))
	for _, e := range entries {
		if includeSensitive {
			out = append(out, e.fullMeta)
		} else {
			out = append(out, e.meta)
		}
	}
	return out
}

const maxTopTags = 16

// QueryResult is the paginated server-side query response for prompt pack items.
type QueryResult struct {
	Items                []Item       `json:"items"`
	Total                int          `json:"total"`
	CaseTotal            int          `json:"caseTotal"`
	TemplateTotal        int          `json:"templateTotal"`
	HiddenSensitiveCount int          `json:"hiddenSensitiveCount,omitempty"`
	Categories           []Category   `json:"categories"`
	Models               []FacetCount `json:"models,omitempty"`
	TopTags              []FacetCount `json:"topTags,omitempty"`
}

// QueryItems searches and paginates across one pack or all installed packs.
// Returned list items omit full multi-KB prompts to keep page responses tiny
// and fast; clients fetch full prompts on demand via GetItem.
func (r *Registry) QueryItems(packsDir string, q Query) QueryResult {
	entries := r.loadDir(packsDir)
	packFilter := strings.ToLower(strings.TrimSpace(q.PackID))
	typeFilter := strings.ToLower(strings.TrimSpace(q.Type))
	catFilter := strings.ToLower(strings.TrimSpace(q.Category))
	modelFilter := strings.ToLower(strings.TrimSpace(q.Model))
	tagFilter := strings.ToLower(strings.TrimSpace(q.Tag))
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(q.Q)))

	catAgg := map[string]Category{}
	catOrder := []string{}
	modelAgg := map[string]FacetCount{}
	tagAgg := map[string]FacetCount{}
	var matched []Item
	caseTotal := 0
	tplTotal := 0
	hiddenSensitiveCount := 0

	for _, e := range entries {
		if packFilter != "" && packFilter != "all" && !strings.EqualFold(e.meta.ID, packFilter) {
			continue
		}
		for _, it := range e.items {
			if !q.IncludeSensitive && it.Sensitive {
				hiddenSensitiveCount++
				continue
			}
			fav := q.Favorites != nil && q.Favorites[FavoriteKey(it.PackID, it.ID)]
			if q.OnlyFavorited && !fav {
				continue
			}
			if len(tokens) > 0 && !matchesAllTokens(it.searchHay, tokens) {
				continue
			}
			matchesType := typeFilter == "" || it.Type == typeFilter
			matchesCat := catFilter == "" || strings.EqualFold(it.Category, catFilter) || strings.EqualFold(it.CategoryName, catFilter)
			matchesModel := modelFilter == "" || it.modelKey == modelFilter
			matchesTag := tagFilter == "" || itemHasTag(it, tagFilter)

			// Aggregate facet counts so sibling choices remain visible for drill-down switching.
			if matchesModel && matchesTag {
				if it.Type == ItemTypeTemplate {
					tplTotal++
				} else {
					caseTotal++
				}
			}
			if matchesType && matchesModel && matchesTag && it.Category != "" {
				ck := strings.ToLower(it.Category)
				c, ok := catAgg[ck]
				if !ok {
					c = Category{ID: it.Category, Name: firstNonEmpty(it.CategoryName, it.Category)}
					catOrder = append(catOrder, ck)
				}
				c.Count++
				catAgg[ck] = c
			}
			if matchesType && matchesCat && matchesTag && it.modelKey != "" {
				mc, ok := modelAgg[it.modelKey]
				if !ok {
					mc = FacetCount{Name: it.modelName}
				}
				mc.Count++
				modelAgg[it.modelKey] = mc
			}
			if matchesType && matchesCat && matchesModel && len(it.facetTags) > 0 {
				for _, ft := range it.facetTags {
					tc, ok := tagAgg[ft.key]
					if !ok {
						tc = FacetCount{Name: ft.name}
					}
					tc.Count++
					tagAgg[ft.key] = tc
				}
			}
			if !matchesType || !matchesCat || !matchesModel || !matchesTag {
				continue
			}
			slim := it
			slim.Favorited = fav
			// Keep prompt for instant hover copy if reasonably short, otherwise
			// truncate to keep list payload lean while keeping full text in GetItem.
			if len(slim.Prompt) > 4096 {
				slim.Prompt = ""
			}
			matched = append(matched, slim)
		}
	}

	cats := make([]Category, 0, len(catOrder))
	for _, ck := range catOrder {
		cats = append(cats, catAgg[ck])
	}
	sort.Slice(cats, func(i, j int) bool {
		if cats[i].Count != cats[j].Count {
			return cats[i].Count > cats[j].Count
		}
		return cats[i].Name < cats[j].Name
	})

	models := sortFacetCounts(modelAgg, 0)
	topTags := sortFacetCounts(tagAgg, maxTopTags)

	if strings.EqualFold(strings.TrimSpace(q.Sort), "random") && len(matched) > 1 {
		seed := q.Seed
		if seed == 0 {
			seed = 1
		}
		rng := rand.New(rand.NewSource(seed))
		rng.Shuffle(len(matched), func(i, j int) {
			matched[i], matched[j] = matched[j], matched[i]
		})
	}

	total := len(matched)
	offset := q.Offset
	if offset < 0 {
		offset = 0
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 24
	}
	if limit > 120 {
		limit = 120
	}
	if offset >= total {
		return QueryResult{
			Items:                []Item{},
			Total:                total,
			CaseTotal:            caseTotal,
			TemplateTotal:        tplTotal,
			HiddenSensitiveCount: hiddenSensitiveCount,
			Categories:           cats,
			Models:               models,
			TopTags:              topTags,
		}
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return QueryResult{
		Items:                matched[offset:end],
		Total:                total,
		CaseTotal:            caseTotal,
		TemplateTotal:        tplTotal,
		HiddenSensitiveCount: hiddenSensitiveCount,
		Categories:           cats,
		Models:               models,
		TopTags:              topTags,
	}
}

func collectItemFacetTags(it Item) []facetToken {
	total := len(it.Tags) + len(it.Styles) + len(it.Scenes)
	if total == 0 {
		return nil
	}
	seen := make(map[string]struct{}, total)
	out := make([]facetToken, 0, total)
	add := func(list []string) {
		for _, raw := range list {
			name := strings.TrimSpace(raw)
			if name == "" {
				continue
			}
			key := strings.ToLower(name)
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, facetToken{key: key, name: name})
		}
	}
	add(it.Tags)
	add(it.Styles)
	add(it.Scenes)
	if len(out) == 0 {
		return nil
	}
	return out
}

func sortFacetCounts(agg map[string]FacetCount, limit int) []FacetCount {
	if len(agg) == 0 {
		return nil
	}
	out := make([]FacetCount, 0, len(agg))
	for _, fc := range agg {
		if fc.Count > 0 && fc.Name != "" {
			out = append(out, fc)
		}
	}
	if len(out) == 0 {
		return nil
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Name < out[j].Name
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// GetItem returns the full item (including complete prompt and slots) and its pack metadata.
func (r *Registry) GetItem(packsDir, packID, itemID string) (Item, PackMeta, bool) {
	entries := r.loadDir(packsDir)
	for _, e := range entries {
		if !strings.EqualFold(e.meta.ID, strings.TrimSpace(packID)) {
			continue
		}
		if idx, ok := e.byID[strings.TrimSpace(itemID)]; ok {
			it := e.items[idx]
			if it.Sensitive {
				return it, e.fullMeta, true
			}
			return it, e.meta, true
		}
		for _, it := range e.items {
			if strings.EqualFold(it.ID, strings.TrimSpace(itemID)) {
				if it.Sensitive {
					return it, e.fullMeta, true
				}
				return it, e.meta, true
			}
		}
		return Item{}, PackMeta{}, false
	}
	return Item{}, PackMeta{}, false
}

var (
	sensitiveStrongZhKeywords = []string{
		"性感写真",
		"私房写真",
		"大尺度",
		"大凶",
		"媚眼诱惑",
		"不漏诱惑",
		"成人向",
		"成人内容",
		"成人写真",
		"成人视频",
		"成人杂志",
		"成人插画",
		"成人漫画",
		"成人限制",
		"成人级",
		"成人版",
		"情色",
		"色情",
		"裸露",
		"全裸",
		"裸体",
		"限制级",
		"露骨",
		"擦边",
		"内衣",
		"吊带袜",
		"丝袜",
		"乳沟",
	}

	sensitiveMildZhKeywords = []string{
		"性感",
		"私房",
		"诱惑",
	}

	sensitiveLabelASCIITokens = map[string]bool{
		"nsfw":      true,
		"sexy":      true,
		"erotic":    true,
		"erotica":   true,
		"adult":     true,
		"hentai":    true,
		"porn":      true,
		"xxx":       true,
		"nudity":    true,
		"lingerie":  true,
		"boudoir":   true,
		"explicit":  true,
		"seductive": true,
		"cleavage":  true,
		"garter":    true,
	}

	// Body scanning excludes placeholder/prose-ambiguous tokens such as "xxx", "adult", and "explicit".
	sensitiveStrongBodyASCIITokens = map[string]bool{
		"nsfw":     true,
		"sexy":     true,
		"erotic":   true,
		"erotica":  true,
		"hentai":   true,
		"porn":     true,
		"nudity":   true,
		"lingerie": true,
		"boudoir":  true,
		"cleavage": true,
		"garter":   true,
	}

	sensitiveCategoryExactASCII = map[string]bool{
		"nude":  true,
		"nudes": true,
	}

	// Only strip unambiguous SFW safety/negation/makeup phrases; never strip
	// clothing negations such as "no lingerie" / "without garter".
	safeEnglishContextRe = regexp.MustCompile(
		`(?:\b(?:no|not|without|never|avoid|avoiding|zero|free\s+of)\s+(?:any\s+|overt\s+|explicit\s+|gratuitous\s+|revealing\s+|suggestive\s+|sexual\s+|straightforward\s+|excessive\s+|unnecessary\s+){0,2}(?:nudity|nude|nsfw|sexy|sexual|erotic|erotica|porn|hentai|explicit|cleavage|seductive|adult)(?:\s+content)?\b)` +
			`|(?:\bnon[-\s](?:sexual|nude|explicit|nsfw|erotic|adult)\b)` +
			`|(?:\b(?:pink|beige|rose|peach|soft|warm|cool|sheer|glossy|matte|velvet|natural)[-\s]nude\b)` +
			`|(?:\bnude\s+(?:lips?|lipstick|makeup|pink|beige|peach|rose|tones?|shades?|nails?|blush|eyeshadow|palette|colou?r|finish|glow)\b)`,
	)

	// Only strip unambiguous SFW safety/negation/sportswear/culinary/mechanical
	// contexts; never strip clothing negations such as "无内衣" / "去掉内衣" / "去除丝袜".
	safeZhContextRe = regexp.MustCompile(
		`(?:不要|避免|禁止|不得|绝不|切勿|不含|没有|排除|杜绝|拒绝|无|非)(?:任何|过度|过于|过分|直白|低俗|露骨|色情化|明显|多余|刻意){0,3}(?:性感|色情|情色|裸露|全裸|裸体|诱惑|大尺度|擦边|露骨|暴露|成人向|成人内容|限制级)(?:化)?` +
			`|(?:运动型?|健身|瑜伽|功能|保暖)内衣` +
			`|私房(?:菜|面|饭|小炒|料理|烘焙|甜品|糕点|咖啡|茶|火锅|卤味|汤|酱|饺)` +
			`|(?:关节处?|机械|装甲|外骨骼|墙[壁面]|混凝土|红砖|砖墙|管线|线路|电缆|钢筋|钢骨|钢架|钢梁|木梁|岩石|树根|地面|土壤|金属|电路|齿轮|活塞|部件|零件|结构|工业|管道|电线|水管|底座|骨架)[^。，；\n]{0,4}裸露(?:着|的|出)?` +
			`|裸露(?:着|的|出)?(?:的)?(?:液压|活塞|机械|管线|线路|电缆|钢筋|钢骨|钢架|钢梁|木梁|岩石|树根|红砖|砖墙|混凝土|金属|电路|齿轮|部件|零件|结构|管道|电线|水管|焊缝|线缆)`,
	)

	// Exact two-character verb prefixes where "成" + "人" is a cross-word boundary
	// (e.g. 生成人物, 生成人教版, 合成人, 组成人群, 完成任务), excluding ambiguous forms
	// such as "做成人玩具" or "男生成人插画".
	safeAdultZhPrefixes = []string{
		"生成", "合成", "组成", "形成", "完成", "达成", "构成", "养成", "促成",
	}

	studentBeforeShengChengRunes = map[rune]bool{
		'男': true, '女': true, '学': true, '考': true,
		'师': true, '毕': true, '新': true, '招': true,
		'研': true, '大': true, '中': true, '小': true, '老': true,
	}
)

func stripSafeSensitiveContext(lower string) string {
	cleaned := safeEnglishContextRe.ReplaceAllString(lower, " ")
	cleaned = safeZhContextRe.ReplaceAllString(cleaned, " ")
	return cleaned
}

func isSafeCrossWordAdultZh(beforePlusCheng string) bool {
	for _, prefix := range safeAdultZhPrefixes {
		if !strings.HasSuffix(beforePlusCheng, prefix) {
			continue
		}
		if prefix == "生成" {
			beforePrefix := beforePlusCheng[:len(beforePlusCheng)-len(prefix)]
			if beforePrefix != "" {
				r, _ := utf8.DecodeLastRuneInString(beforePrefix)
				if studentBeforeShengChengRunes[r] {
					return false
				}
			}
		}
		return true
	}
	return false
}

func containsAdultZh(lower string) bool {
	idx := 0
	for {
		pos := strings.Index(lower[idx:], "成人")
		if pos < 0 {
			return false
		}
		abs := idx + pos
		if !isSafeCrossWordAdultZh(lower[:abs+len("成")]) {
			return true
		}
		idx = abs + len("成人")
	}
}

func contains18PlusMarker(lower string) bool {
	idx := 0
	for {
		pos := strings.Index(lower[idx:], "18+")
		if pos < 0 {
			return false
		}
		abs := idx + pos
		if abs == 0 || lower[abs-1] < '0' || lower[abs-1] > '9' {
			return true
		}
		idx = abs + 3
	}
}

func containsR18Marker(lower string) bool {
	trimmed := strings.TrimPrefix(lower, "cat-")
	if trimmed == "r18" || trimmed == "r-18" || trimmed == "r18+" || trimmed == "r18g" || trimmed == "r-18g" {
		return true
	}
	for _, needle := range []string{"r-18", "r18"} {
		idx := 0
		for {
			pos := strings.Index(lower[idx:], needle)
			if pos < 0 {
				break
			}
			abs := idx + pos
			// Reject hyphen/underscore-joined product or synthetic codes like "tag-r18" or "eos-r18",
			// while allowing standalone "r18", "r-18", "动漫 R18", "R18插画", "R18+".
			leftOK := abs == 0 || (!isASCIIAlnum(lower[abs-1]) && lower[abs-1] != '-' && lower[abs-1] != '_')
			rightPos := abs + len(needle)
			rightOK := rightPos >= len(lower) || !isASCIIAlnum(lower[rightPos]) ||
				(lower[rightPos] == 'g' && (rightPos+1 >= len(lower) || !isASCIIAlnum(lower[rightPos+1])))
			if leftOK && rightOK {
				return true
			}
			idx = abs + len(needle)
		}
	}
	return false
}

func isASCIIAlnum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
}

func hasSensitiveASCIIToken(lower string, tokenSet map[string]bool) bool {
	start := -1
	for i := 0; i <= len(lower); i++ {
		if i < len(lower) && isASCIIAlnum(lower[i]) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			tok := lower[start:i]
			if tokenSet[tok] {
				return true
			}
			start = -1
		}
	}
	return false
}

func countASCIIToken(lower, target string) int {
	count := 0
	start := -1
	for i := 0; i <= len(lower); i++ {
		if i < len(lower) && isASCIIAlnum(lower[i]) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			if lower[start:i] == target {
				count++
			}
			start = -1
		}
	}
	return count
}

func matchesSensitiveLabel(raw string, categoryLevel bool) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	lower := stripSafeSensitiveContext(strings.ToLower(s))
	if contains18PlusMarker(lower) || containsR18Marker(lower) || containsAdultZh(lower) {
		return true
	}
	for _, kw := range sensitiveStrongZhKeywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	for _, kw := range sensitiveMildZhKeywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	if categoryLevel && sensitiveCategoryExactASCII[strings.TrimSpace(strings.ToLower(s))] {
		return true
	}
	return hasSensitiveASCIIToken(lower, sensitiveLabelASCIITokens)
}

func matchesSensitiveBody(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	lower := stripSafeSensitiveContext(strings.ToLower(s))
	if contains18PlusMarker(lower) || containsR18Marker(lower) {
		return true
	}
	for _, kw := range sensitiveStrongZhKeywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	if hasSensitiveASCIIToken(lower, sensitiveStrongBodyASCIITokens) {
		return true
	}
	// Require at least two mild descriptors in body prose so single editorial
	// mentions (e.g. a lipstick brand tone or "subtly seductive expression")
	// do not false-positive while suggestive portraits remain filtered.
	mildHits := countASCIIToken(lower, "seductive")
	for _, kw := range sensitiveMildZhKeywords {
		mildHits += strings.Count(lower, kw)
	}
	return mildHits >= 2
}

// IsSensitiveCategory reports whether a category ID or display name represents
// adult or risqué content that should be hidden from default browsing.
func IsSensitiveCategory(name string) bool {
	return matchesSensitiveLabel(name, true)
}

// IsSensitiveItem reports whether a prompt pack item belongs to an adult or
// risqué category, tag, title, or prompt body and should be excluded unless
// explicitly opted in.
func IsSensitiveItem(it Item) bool {
	if it.Sensitive {
		return true
	}
	if IsSensitiveCategory(it.Category) || IsSensitiveCategory(it.CategoryName) {
		return true
	}
	for _, t := range it.Tags {
		if matchesSensitiveLabel(t, true) {
			return true
		}
	}
	for _, st := range it.Styles {
		if matchesSensitiveLabel(st, false) {
			return true
		}
	}
	for _, sc := range it.Scenes {
		if matchesSensitiveLabel(sc, false) {
			return true
		}
	}
	if matchesSensitiveLabel(it.Title, false) || matchesSensitiveLabel(it.TitleEn, false) {
		return true
	}
	if matchesSensitiveBody(it.Prompt) || matchesSensitiveBody(it.PromptZh) || matchesSensitiveBody(it.PromptPreview) {
		return true
	}
	return false
}

// ResolveImageTarget resolves local paths and ordered remote candidate URLs for an item image.
func (r *Registry) ResolveImageTarget(packsDir, packID, itemID string, wantThumb bool, preferredMirror string) (ImageTarget, bool) {
	entries := r.loadDir(packsDir)
	for _, e := range entries {
		if !strings.EqualFold(e.meta.ID, strings.TrimSpace(packID)) {
			continue
		}
		idx, ok := e.byID[strings.TrimSpace(itemID)]
		if !ok {
			return ImageTarget{}, false
		}
		it := e.items[idx]
		target := ImageTarget{
			PackID:    e.meta.ID,
			ItemID:    it.ID,
			PacksDir:  packsDir,
			WantThumb: wantThumb,
		}
		if wantThumb && it.ThumbPath != "" {
			target.LocalPath = it.ThumbPath
			return target, true
		}
		if !wantThumb && it.ImagePath != "" {
			target.LocalPath = it.ImagePath
			return target, true
		}
		if it.ImagePath != "" && wantThumb {
			// Local full image can be thumbnailed locally without network.
			target.LocalSourcePath = it.ImagePath
			return target, true
		}
		target.URLs = buildCandidateImageURLs(e, it, wantThumb, preferredMirror)
		if len(target.URLs) == 0 {
			return ImageTarget{}, false
		}
		return target, true
	}
	return ImageTarget{}, false
}

func matchesAllTokens(hay string, tokens []string) bool {
	for _, tok := range tokens {
		if !strings.Contains(hay, tok) {
			return false
		}
	}
	return true
}

func itemHasTag(it Item, tag string) bool {
	for _, t := range it.Tags {
		if strings.EqualFold(strings.TrimSpace(t), tag) {
			return true
		}
	}
	for _, t := range it.Styles {
		if strings.EqualFold(strings.TrimSpace(t), tag) {
			return true
		}
	}
	for _, t := range it.Scenes {
		if strings.EqualFold(strings.TrimSpace(t), tag) {
			return true
		}
	}
	return false
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

func truncateRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return strings.TrimSpace(string(runes[:max])) + "…"
}

func isHTTPURL(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

func cloneStringMap(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
