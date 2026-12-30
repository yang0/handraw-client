package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yang0/handraw-client/internal/settings"
)

const (
	novelStudioManifestFile      = "novel.json"
	novelStudioOriginalsDir      = "01-原作"
	novelStudioAdaptationsDir    = "02-改写稿"
	novelStudioPlanningDir       = "03-策划与梗概"
	novelStudioOutlineFile       = "outline.json"
	novelStudioLastScanFile      = "last_scan.json"
	novelStudioVolumeMetaFile    = "_volume.json"
	novelStudioRecipeMetaFile    = "_recipe.json"
	novelStudioDefaultAdaptation = "漫剧主线版"
	novelStudioDefaultVolumeDir  = "01-正文"
)

type NovelReadingPrefs struct {
	FontSize   int    `json:"fontSize,omitempty"`   // 14..24
	LineHeight string `json:"lineHeight,omitempty"` // e.g. "1.85"
	Width      string `json:"width,omitempty"`      // narrow | medium | wide
	Theme      string `json:"theme,omitempty"`      // paper | green | dark
}

type NovelLastRead struct {
	VolumeDir    string `json:"volumeDir,omitempty"`
	ChapterKey   string `json:"chapterKey,omitempty"` // relPath under 01-原作 or "seg:<idx>"
	SegmentIndex int    `json:"segmentIndex,omitempty"`
	Mode         string `json:"mode,omitempty"` // original | adaptation | split
}

type NovelStudioManifest struct {
	ArticleBookPath  string            `json:"articleBookPath,omitempty"`
	SchemaVersion    int               `json:"schemaVersion"`
	Title            string            `json:"title"`
	Summary          string            `json:"summary,omitempty"`
	Genre            string            `json:"genre,omitempty"`
	EraSpec          string            `json:"eraSpec,omitempty"`
	WorldSetting     string            `json:"worldSetting,omitempty"`
	AssetKitID       string            `json:"assetKitId,omitempty"`
	DefaultStyleID   string            `json:"defaultStyleId,omitempty"`
	NarrativePOV     string            `json:"narrativePov,omitempty"`
	ActiveAdaptation string            `json:"activeAdaptation,omitempty"`
	LegacyProjectID  string            `json:"legacyProjectId,omitempty"`
	LastRead         *NovelLastRead    `json:"lastRead,omitempty"`
	ReadingPrefs     NovelReadingPrefs `json:"readingPrefs,omitempty"`
	CreatedAt        string            `json:"createdAt,omitempty"`
	UpdatedAt        string            `json:"updatedAt,omitempty"`
}

type NovelStudioVolumeMeta struct {
	Title      string `json:"title"`
	Seq        int    `json:"seq"`
	Summary    string `json:"summary,omitempty"`
	Mode       string `json:"mode,omitempty"` // materialized | indexed
	SourceFile string `json:"sourceFile,omitempty"`
}

type NovelAdaptationRecipe struct {
	Name          string   `json:"name"`
	Preset        string   `json:"preset"`                 // comic_drama | short_drama_adapt | first_person_hook | human_fiction | faithful_compact | suspense_fast | custom
	Format        string   `json:"format,omitempty"`       // "" (auto by skill) | prose | script_md | script_triangle | promo_script
	FormatManual  bool     `json:"formatManual,omitempty"` // true only when user explicitly overrides the preset default format
	NarrativePOV  string   `json:"narrativePov,omitempty"`
	TargetRunes   int      `json:"targetRunes,omitempty"`
	TargetMode    string   `json:"targetMode,omitempty"`
	SkillIDs      []string `json:"skillIds,omitempty"`
	StylePrompt   string   `json:"stylePrompt,omitempty"`
	KeepDialogues bool     `json:"keepDialogues,omitempty"`
	DeAI          bool     `json:"deAI,omitempty"`
	UpdatedAt     string   `json:"updatedAt,omitempty"`
}

type NovelOutlineEntry struct {
	ChapterKey string   `json:"chapterKey"`
	Title      string   `json:"title,omitempty"`
	Summary    string   `json:"summary,omitempty"`
	Mood       string   `json:"mood,omitempty"`
	HookScore  int      `json:"hookScore,omitempty"` // 1..5
	Characters []string `json:"characters,omitempty"`
	UpdatedAt  string   `json:"updatedAt,omitempty"`
}

type NovelStudioChapterNode struct {
	Key            string   `json:"key"` // rel path inside 01-原作 (e.g. "01-人界篇/001-xxx.md") or "01-人界篇::seg:0"
	VolumeDir      string   `json:"volumeDir"`
	Seq            int      `json:"seq"`
	SegmentIndex   int      `json:"segmentIndex"`
	Title          string   `json:"title"`
	OriginalPath   string   `json:"originalPath,omitempty"` // rel path inside 01-原作 if materialized
	Materialized   bool     `json:"materialized"`
	RuneCount      int      `json:"runeCount"`
	Preview        string   `json:"preview,omitempty"`
	HasAdaptation  bool     `json:"hasAdaptation"`
	AdaptationPath string   `json:"adaptationPath,omitempty"` // rel path inside 02-改写稿/<adaptation>
	AdaptationTitle string  `json:"adaptationTitle,omitempty"`
	SourceChapters  []string `json:"sourceChapters,omitempty"` // non-empty for N:1 bundled adaptations
	Status          string   `json:"status"`                   // draft | rewritten | planned | running | done
	BatchID         string   `json:"batchId,omitempty"`
	TopicID         string   `json:"topicId,omitempty"`
	VideoPath       string   `json:"videoPath,omitempty"`
	CanvasID        string   `json:"canvasId,omitempty"`
	DoneImages      int      `json:"doneImages,omitempty"`
	HandoffSummary string   `json:"handoffSummary,omitempty"`
	Summary        string   `json:"summary,omitempty"`
	HookScore      int      `json:"hookScore,omitempty"`
}

type NovelStudioVolumeNode struct {
	Dir               string                   `json:"dir"`
	Title             string                   `json:"title"`
	Seq               int                      `json:"seq"`
	Summary           string                   `json:"summary,omitempty"`
	Mode              string                   `json:"mode"`
	HasSourceIndex    bool                     `json:"hasSourceIndex,omitempty"`
	TotalChapters     int                      `json:"totalChapters"`
	RewrittenChapters int                      `json:"rewrittenChapters"`
	DoneChapters      int                      `json:"doneChapters"`
	Chapters          []NovelStudioChapterNode `json:"chapters"`
}

func defaultNovelStudioRecipe(name string) NovelAdaptationRecipe {
	return NovelAdaptationRecipe{
		Name:          firstStr(strings.TrimSpace(name), novelStudioDefaultAdaptation),
		Preset:        "comic_drama",
		NarrativePOV:  "third_limited",
		TargetMode:    "half",
		KeepDialogues: true,
		UpdatedAt:     time.Now().UTC().Format(time.RFC3339),
	}
}

func defaultReadingPrefs() NovelReadingPrefs {
	return NovelReadingPrefs{
		FontSize:   17,
		LineHeight: "1.9",
		Width:      "medium",
		Theme:      "paper",
	}
}

func (s *Server) activeNovelProjectDir(requested string) (string, error) {
	dir := strings.TrimSpace(requested)
	if dir == "" {
		dir = strings.TrimSpace(settings.Get().NovelProjectDir)
	}
	if dir == "" {
		return "", bad("尚未选择小说项目目录，请先新建或打开一个本地小说项目")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", bad("小说项目目录无效：" + err.Error())
	}
	if !statIsDir(abs) {
		return "", notFound("小说项目目录不存在：" + abs)
	}
	return abs, nil
}

func registerNovelProjectDir(absDir string) {
	_, _ = settings.Update(func(st *settings.Settings) error {
		st.NovelProjectDirs = dedupeVaultDirs(append([]string{absDir}, st.NovelProjectDirs...))
		st.NovelProjectDir = absDir
		return nil
	})
}

var novelStudioMetaMu sync.RWMutex

func loadNovelStudioManifest(projectAbs string) (*NovelStudioManifest, error) {
	novelStudioMetaMu.RLock()
	raw, err := os.ReadFile(filepath.Join(projectAbs, novelStudioManifestFile))
	novelStudioMetaMu.RUnlock()
	if err != nil {
		return nil, err
	}
	var m NovelStudioManifest
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, fmt.Errorf("小说项目配置 novel.json 解析失败：%w", err)
		}
	} else {
		m.SchemaVersion = 1
	}
	if m.ActiveAdaptation == "" {
		m.ActiveAdaptation = novelStudioDefaultAdaptation
	}
	if m.ReadingPrefs.FontSize == 0 {
		m.ReadingPrefs = defaultReadingPrefs()
	}
	if m.Title == "" {
		m.Title = filepath.Base(projectAbs)
	}
	return &m, nil
}

func saveNovelStudioManifest(projectAbs string, m *NovelStudioManifest) error {
	if m.SchemaVersion == 0 {
		m.SchemaVersion = 1
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if m.CreatedAt == "" {
		m.CreatedAt = now
	}
	m.UpdatedAt = now
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	novelStudioMetaMu.Lock()
	defer novelStudioMetaMu.Unlock()
	return writeJSONFileAtomic(filepath.Join(projectAbs, novelStudioManifestFile), raw)
}

func safeNovelSubPath(rootAbs, rel string) (string, string, error) {
	clean := strings.TrimSpace(strings.ReplaceAll(rel, "\\", "/"))
	clean = strings.TrimLeft(clean, "/")
	if clean == "" || clean == "." {
		return rootAbs, "", nil
	}
	parts := strings.Split(clean, "/")
	for _, p := range parts {
		if p == ".." || p == "." || p == "" {
			return "", "", bad("路径包含非法片段：" + rel)
		}
	}
	joined := filepath.Join(rootAbs, filepath.FromSlash(clean))
	rootClean := filepath.Clean(rootAbs)
	joinedClean := filepath.Clean(joined)
	if !sameVaultPath(rootClean, joinedClean) && !strings.HasPrefix(strings.ToLower(joinedClean), strings.ToLower(rootClean+string(filepath.Separator))) {
		return "", "", bad("路径越界：" + rel)
	}
	return joinedClean, clean, nil
}

func listNovelStudioAdaptations(projectAbs string) []string {
	adaptRoot := filepath.Join(projectAbs, novelStudioAdaptationsDir)
	entries, err := os.ReadDir(adaptRoot)
	var out []string
	if err == nil {
		for _, e := range entries {
			if e.IsDir() && !strings.HasPrefix(e.Name(), ".") && !strings.HasPrefix(e.Name(), "_") {
				out = append(out, e.Name())
			}
		}
	}
	if len(out) == 0 {
		out = append(out, novelStudioDefaultAdaptation)
	}
	sort.Slice(out, func(i, j int) bool { return naturalLess(out[i], out[j]) })
	return out
}

func loadAdaptationRecipe(projectAbs, adaptation string) NovelAdaptationRecipe {
	adaptation = firstStr(strings.TrimSpace(adaptation), novelStudioDefaultAdaptation)
	p := filepath.Join(projectAbs, novelStudioAdaptationsDir, adaptation, novelStudioRecipeMetaFile)
	novelStudioMetaMu.RLock()
	raw, err := os.ReadFile(p)
	novelStudioMetaMu.RUnlock()
	if err != nil {
		return defaultNovelStudioRecipe(adaptation)
	}
	var rec NovelAdaptationRecipe
	if json.Unmarshal(raw, &rec) != nil {
		return defaultNovelStudioRecipe(adaptation)
	}
	if rec.Name == "" {
		rec.Name = adaptation
	}
	if rec.Preset == "" {
		rec.Preset = "comic_drama"
	}
	return rec
}

func saveAdaptationRecipe(projectAbs, adaptation string, rec NovelAdaptationRecipe) error {
	adaptation = sanitizeNovelName(adaptation, novelStudioDefaultAdaptation)
	dir := filepath.Join(projectAbs, novelStudioAdaptationsDir, adaptation)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	rec.Name = adaptation
	rec.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	novelStudioMetaMu.Lock()
	defer novelStudioMetaMu.Unlock()
	return writeJSONFileAtomic(filepath.Join(dir, novelStudioRecipeMetaFile), raw)
}

func loadNovelOutline(projectAbs string) map[string]NovelOutlineEntry {
	out := map[string]NovelOutlineEntry{}
	novelStudioMetaMu.RLock()
	raw, err := os.ReadFile(filepath.Join(projectAbs, novelStudioPlanningDir, novelStudioOutlineFile))
	novelStudioMetaMu.RUnlock()
	if err != nil {
		return out
	}
	var list []NovelOutlineEntry
	if json.Unmarshal(raw, &list) == nil {
		for _, it := range list {
			if it.ChapterKey != "" {
				out[it.ChapterKey] = it
			}
		}
		return out
	}
	_ = json.Unmarshal(raw, &out)
	return out
}

func saveNovelOutline(projectAbs string, entries map[string]NovelOutlineEntry) error {
	dir := filepath.Join(projectAbs, novelStudioPlanningDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	novelStudioMetaMu.Lock()
	defer novelStudioMetaMu.Unlock()
	return writeJSONFileAtomic(filepath.Join(dir, novelStudioOutlineFile), raw)
}

type adaptationIndexItem struct {
	relPath        string
	title          string
	sourceChapters []string
	status         string
	batchID        string
	topicID        string
	videoPath      string
	canvasID       string
	doneImages     int
	handoffSummary string
}

func scanAdaptationMap(projectAbs, adaptation string) (map[string]adaptationIndexItem, []adaptationIndexItem) {
	bySource := map[string]adaptationIndexItem{}
	var bundles []adaptationIndexItem
	adaptRoot := filepath.Join(projectAbs, novelStudioAdaptationsDir, adaptation)
	if !statIsDir(adaptRoot) {
		return bySource, bundles
	}
	_ = filepath.WalkDir(adaptRoot, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || !strings.EqualFold(filepath.Ext(name), ".md") {
			return nil
		}
		rel, rErr := filepath.Rel(adaptRoot, p)
		if rErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		raw, _ := os.ReadFile(p)
		meta, _, body := parseSimpleYAMLFrontmatter(string(raw))
		doneImgs, _ := strconv.Atoi(meta["doneImages"])
		var srcs []string
		if rawSrc := strings.TrimSpace(meta["sourceChapters"]); rawSrc != "" {
			if strings.HasPrefix(rawSrc, "[") {
				_ = json.Unmarshal([]byte(rawSrc), &srcs)
			} else {
				for _, part := range strings.Split(rawSrc, "|") {
					if sp := strings.TrimSpace(part); sp != "" {
						srcs = append(srcs, sp)
					}
				}
			}
		}
		if len(srcs) == 0 && meta["sourceKey"] != "" {
			srcs = []string{strings.TrimSpace(meta["sourceKey"])}
		}
		item := adaptationIndexItem{
			relPath:        rel,
			title:          firstStr(meta["title"], extractMarkdownTitle(body, name)),
			sourceChapters: srcs,
			status:         firstStr(meta["status"], "rewritten"),
			batchID:        strings.TrimSpace(meta["batchId"]),
			topicID:        strings.TrimSpace(meta["topicId"]),
			videoPath:      strings.TrimSpace(meta["videoPath"]),
			canvasID:       strings.TrimSpace(meta["canvasId"]),
			doneImages:     doneImgs,
			handoffSummary: strings.TrimSpace(meta["handoffSummary"]),
		}
		if len(srcs) == 0 {
			bySource[rel] = item
		} else {
			for _, sk := range srcs {
				bySource[sk] = item
			}
			if len(srcs) > 1 {
				bundles = append(bundles, item)
			}
		}
		return nil
	})
	sort.Slice(bundles, func(i, j int) bool { return naturalLess(bundles[i].relPath, bundles[j].relPath) })
	return bySource, bundles
}

func buildNovelStudioTree(projectAbs, adaptation string) ([]NovelStudioVolumeNode, []adaptationIndexItem, error) {
	origRoot := filepath.Join(projectAbs, novelStudioOriginalsDir)
	_ = os.MkdirAll(origRoot, 0o755)
	adaptMap, bundles := scanAdaptationMap(projectAbs, adaptation)
	outline := loadNovelOutline(projectAbs)

	readVolume := func(volAbs, volRel string, fallbackSeq int) NovelStudioVolumeNode {
		vMeta := NovelStudioVolumeMeta{
			Title: volRel,
			Seq:   fallbackSeq,
			Mode:  "materialized",
		}
		if raw, err := os.ReadFile(filepath.Join(volAbs, novelStudioVolumeMetaFile)); err == nil {
			_ = json.Unmarshal(raw, &vMeta)
		}
		if vMeta.Title == "" {
			vMeta.Title = firstStr(strings.TrimSpace(reChapterSeqPrefix.ReplaceAllString(volRel, "")), "正文")
		}
		if vMeta.Seq <= 0 {
			if m := reChapterSeqPrefix.FindStringSubmatch(volRel); len(m) >= 2 {
				vMeta.Seq, _ = strconv.Atoi(m[1])
			} else {
				vMeta.Seq = fallbackSeq
			}
		}

		entries, _ := os.ReadDir(volAbs)
		var mat []NovelStudioChapterNode
		matBySeg := map[int]NovelStudioChapterNode{}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			n := e.Name()
			if strings.HasPrefix(n, ".") || strings.HasPrefix(n, "_") || !strings.EqualFold(filepath.Ext(n), ".md") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(volAbs, n))
			if err != nil {
				continue
			}
			cm, _, body := parseSimpleYAMLFrontmatter(string(raw))
			seq, _ := strconv.Atoi(cm["seq"])
			if seq <= 0 {
				if m := reChapterSeqPrefix.FindStringSubmatch(n); len(m) >= 2 {
					seq, _ = strconv.Atoi(m[1])
				}
			}
			segIdx := -1
			if sv := strings.TrimSpace(cm["segmentIndex"]); sv != "" {
				if v, err := strconv.Atoi(sv); err == nil {
					segIdx = v
				}
			}
			relPath := n
			if volRel != "" {
				relPath = path.Join(volRel, n)
			}
			doneImgs, _ := strconv.Atoi(cm["doneImages"])
			ch := NovelStudioChapterNode{
				Key:            relPath,
				VolumeDir:      volRel,
				Seq:            seq,
				SegmentIndex:   segIdx,
				Title:          firstStr(cm["title"], extractMarkdownTitle(body, n)),
				OriginalPath:   relPath,
				Materialized:   true,
				RuneCount:      utf8.RuneCountInString(strings.TrimSpace(body)),
				Preview:        makeSnippetLead(body, 80),
				Status:         firstStr(cm["status"], "draft"),
				BatchID:        strings.TrimSpace(cm["batchId"]),
				TopicID:        strings.TrimSpace(cm["topicId"]),
				VideoPath:      strings.TrimSpace(cm["videoPath"]),
				CanvasID:       strings.TrimSpace(cm["canvasId"]),
				DoneImages:     doneImgs,
				HandoffSummary: strings.TrimSpace(cm["handoffSummary"]),
			}
			mat = append(mat, ch)
			if segIdx >= 0 {
				matBySeg[segIdx] = ch
			}
		}

		var chapters []NovelStudioChapterNode
		hasSource := false
		srcIdxPath := filepath.Join(volAbs, articleNovelSourceDirName, articleNovelSourceIndexFile)
		if rawSrc, err := os.ReadFile(srcIdxPath); err == nil {
			var srcEntries []articleNovelSourceEntry
			if json.Unmarshal(rawSrc, &srcEntries) == nil && len(srcEntries) > 0 {
				hasSource = true
				vMeta.Mode = "indexed"
				used := map[string]bool{}
				for _, se := range srcEntries {
					if ex, ok := matBySeg[se.Index]; ok {
						ex.Seq = se.Index + 1
						chapters = append(chapters, ex)
						used[ex.Key] = true
					} else {
						segKey := fmt.Sprintf("%s::seg:%d", volRel, se.Index)
						chapters = append(chapters, NovelStudioChapterNode{
							Key:          segKey,
							VolumeDir:    volRel,
							Seq:          se.Index + 1,
							SegmentIndex: se.Index,
							Title:        se.Title,
							Materialized: false,
							RuneCount:    se.RuneCount,
							Preview:      se.Preview,
							Status:       "draft",
						})
					}
				}
				for _, m := range mat {
					if !used[m.Key] {
						chapters = append(chapters, m)
					}
				}
			}
		}
		if !hasSource {
			sort.Slice(mat, func(i, j int) bool {
				if mat[i].Seq != mat[j].Seq {
					if mat[i].Seq == 0 {
						return false
					}
					if mat[j].Seq == 0 {
						return true
					}
					return mat[i].Seq < mat[j].Seq
				}
				return naturalLess(mat[i].Key, mat[j].Key)
			})
			chapters = mat
		}

		rewrittenCnt, doneCnt := 0, 0
		for i := range chapters {
			c := &chapters[i]
			if ad, ok := adaptMap[c.Key]; ok {
				c.HasAdaptation = true
				c.AdaptationPath = ad.relPath
				c.AdaptationTitle = ad.title
				c.SourceChapters = ad.sourceChapters
				if ad.batchID != "" {
					c.BatchID = ad.batchID
				}
				if ad.topicID != "" {
					c.TopicID = ad.topicID
				}
				if ad.videoPath != "" {
					c.VideoPath = ad.videoPath
				}
				if ad.canvasID != "" {
					c.CanvasID = ad.canvasID
				}
				if ad.doneImages > c.DoneImages {
					c.DoneImages = ad.doneImages
				}
				if ad.handoffSummary != "" {
					c.HandoffSummary = ad.handoffSummary
				}
				if ad.status != "" && ad.status != "draft" {
					c.Status = ad.status
				} else if c.Status == "draft" {
					c.Status = "rewritten"
				}
			}
			if ol, ok := outline[c.Key]; ok {
				c.Summary = ol.Summary
				c.HookScore = ol.HookScore
			}
			if c.HasAdaptation {
				rewrittenCnt++
			}
			if c.Status == "done" {
				doneCnt++
			}
		}

		return NovelStudioVolumeNode{
			Dir:               volRel,
			Title:             vMeta.Title,
			Seq:               vMeta.Seq,
			Summary:           vMeta.Summary,
			Mode:              firstStr(vMeta.Mode, "materialized"),
			HasSourceIndex:    hasSource,
			TotalChapters:     len(chapters),
			RewrittenChapters: rewrittenCnt,
			DoneChapters:      doneCnt,
			Chapters:          chapters,
		}
	}

	topEntries, _ := os.ReadDir(origRoot)
	var volumes []NovelStudioVolumeNode
	hasRootMD := false
	for _, e := range topEntries {
		n := e.Name()
		if strings.HasPrefix(n, ".") || strings.HasPrefix(n, "_") {
			continue
		}
		if e.IsDir() {
			volumes = append(volumes, readVolume(filepath.Join(origRoot, n), n, len(volumes)+1))
		} else if strings.EqualFold(filepath.Ext(n), ".md") {
			hasRootMD = true
		}
	}
	if hasRootMD || statIsDir(filepath.Join(origRoot, articleNovelSourceDirName)) {
		volumes = append([]NovelStudioVolumeNode{readVolume(origRoot, "", 0)}, volumes...)
	}
	sort.Slice(volumes, func(i, j int) bool {
		if volumes[i].Seq != volumes[j].Seq {
			return volumes[i].Seq < volumes[j].Seq
		}
		return naturalLess(volumes[i].Dir, volumes[j].Dir)
	})
	return volumes, bundles, nil
}

func readOriginalChapterText(projectAbs, chapterKey string) (title string, body string, materialized bool, origPath string, meta map[string]string, err error) {
	origRoot := filepath.Join(projectAbs, novelStudioOriginalsDir)
	if strings.Contains(chapterKey, "::seg:") {
		parts := strings.SplitN(chapterKey, "::seg:", 2)
		volRel := parts[0]
		segIdx, pErr := strconv.Atoi(parts[1])
		if pErr != nil || segIdx < 0 {
			return "", "", false, "", nil, bad("无效的章节索引：" + chapterKey)
		}
		volAbs, _, sErr := safeNovelSubPath(origRoot, volRel)
		if sErr != nil {
			return "", "", false, "", nil, sErr
		}
		rawIdx, iErr := os.ReadFile(filepath.Join(volAbs, articleNovelSourceDirName, articleNovelSourceIndexFile))
		if iErr != nil {
			return "", "", false, "", nil, notFound("找不到原书索引")
		}
		var entries []articleNovelSourceEntry
		if json.Unmarshal(rawIdx, &entries) != nil || segIdx >= len(entries) {
			return "", "", false, "", nil, notFound("章节索引超出范围")
		}
		se := entries[segIdx]
		f, fErr := os.Open(filepath.Join(volAbs, articleNovelSourceDirName, articleNovelSourceTextFile))
		if fErr != nil {
			return "", "", false, "", nil, notFound("找不到原书文本")
		}
		defer f.Close()
		length := se.ByteEnd - se.ByteStart
		if se.ByteStart < 0 || length <= 0 || length > 5<<20 {
			return "", "", false, "", nil, bad("章节字节范围无效")
		}
		buf := make([]byte, length)
		if _, rErr := f.ReadAt(buf, int64(se.ByteStart)); rErr != nil && rErr.Error() != "EOF" {
			return "", "", false, "", nil, rErr
		}
		return se.Title, strings.TrimSpace(string(buf)), false, "", map[string]string{"segmentIndex": strconv.Itoa(segIdx), "title": se.Title}, nil
	}

	abs, norm, sErr := safeNovelSubPath(origRoot, chapterKey)
	if sErr != nil {
		return "", "", false, "", nil, sErr
	}
	raw, rErr := os.ReadFile(abs)
	if rErr != nil {
		return "", "", false, "", nil, notFound("找不到原作章节：" + norm)
	}
	m, _, b := parseSimpleYAMLFrontmatter(string(raw))
	return firstStr(m["title"], extractMarkdownTitle(b, filepath.Base(abs))), b, true, norm, m, nil
}

// --- HTTP Handlers (Phase 1, 2, 5) ---

func (s *Server) listAllNovelStudioProjectSummaries() []map[string]any {
	st := settings.Get()
	rawDirs := append([]string{st.NovelProjectDir}, st.NovelProjectDirs...)
	// Also auto-discover valid novel projects stored under <worksDir>/小说项目/*/novel.json
	// so existing projects remain visible after worksDir migration or settings reset (#984).
	if worksDir := strings.TrimSpace(st.WorksDir); worksDir != "" {
		defaultRoot := filepath.Join(worksDir, "小说项目")
		if entries, err := os.ReadDir(defaultRoot); err == nil {
			for _, ent := range entries {
				if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
					continue
				}
				cand := filepath.Join(defaultRoot, ent.Name())
				if stInfo, sErr := os.Stat(filepath.Join(cand, novelStudioManifestFile)); sErr == nil && !stInfo.IsDir() {
					rawDirs = append(rawDirs, cand)
				}
			}
		}
	}
	dirs := dedupeVaultDirs(rawDirs)
	out := make([]map[string]any, 0, len(dirs))
	for _, d := range dirs {
		if d == "" {
			continue
		}
		exists := statIsDir(d)
		m, err := loadNovelStudioManifest(d)
		if err != nil {
			if !exists {
				continue
			}
			m = &NovelStudioManifest{Title: filepath.Base(d), ActiveAdaptation: novelStudioDefaultAdaptation}
		}
		out = append(out, map[string]any{
			"dir":              d,
			"title":            m.Title,
			"assetKitId":       m.AssetKitID,
			"defaultStyleId":   m.DefaultStyleID,
			"activeAdaptation": m.ActiveAdaptation,
			"active":           sameVaultPath(d, st.NovelProjectDir),
			"exists":           exists,
			"updatedAt":        m.UpdatedAt,
		})
	}
	return out
}

func (s *Server) novelStudioListProjects(_ http.ResponseWriter, _ *http.Request) (any, error) {
	items := s.listAllNovelStudioProjectSummaries()
	activeDir := strings.TrimSpace(settings.Get().NovelProjectDir)
	return map[string]any{
		"activeDir": activeDir,
		"items":     items,
	}, nil
}

func (s *Server) novelStudioCreateProject(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir            string `json:"dir"` // chosen parent or exact project dir
		CreateSubdir   bool   `json:"createSubdir"`
		Title          string `json:"title"`
		Summary        string `json:"summary"`
		CreateAssetKit bool   `json:"createAssetKit"`
		AssetKitID     string `json:"assetKitId"`
		DefaultStyleID string `json:"defaultStyleId"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	title := firstStr(strings.TrimSpace(body.Title), "未命名小说")
	baseDir := strings.TrimSpace(body.Dir)
	if baseDir == "" {
		baseDir = filepath.Join(settings.Get().WorksDir, "小说项目")
		body.CreateSubdir = true
	}
	baseAbs, err := filepath.Abs(baseDir)
	if err != nil {
		return nil, bad("目录路径无效：" + err.Error())
	}
	if err := os.MkdirAll(baseAbs, 0o755); err != nil {
		return nil, bad("无法创建目录：" + err.Error())
	}
	projAbs := baseAbs
	if body.CreateSubdir {
		projAbs, _ = pickUniqueSubdir(baseAbs, title)
		if err := os.MkdirAll(projAbs, 0o755); err != nil {
			return nil, err
		}
	}
	_ = os.MkdirAll(filepath.Join(projAbs, novelStudioOriginalsDir), 0o755)
	_ = os.MkdirAll(filepath.Join(projAbs, novelStudioAdaptationsDir, novelStudioDefaultAdaptation), 0o755)
	_ = os.MkdirAll(filepath.Join(projAbs, novelStudioPlanningDir), 0o755)

	kitID := strings.TrimSpace(body.AssetKitID)
	if kitID == "" && body.CreateAssetKit && s.DB != nil {
		s.assetKitMu.Lock()
		saved, kErr := s.saveAssetKitDocUnlocked(&AssetKit{
			Name:           title,
			Summary:        fmt.Sprintf("小说项目《%s》专属资产库", title),
			DefaultStyleID: strings.TrimSpace(body.DefaultStyleID),
		})
		s.assetKitMu.Unlock()
		if kErr == nil && saved != nil {
			kitID = saved.ID
		}
	}

	manifest, err := loadNovelStudioManifest(projAbs)
	if err != nil {
		manifest = &NovelStudioManifest{
			SchemaVersion:    1,
			Title:            title,
			Summary:          strings.TrimSpace(body.Summary),
			AssetKitID:       kitID,
			DefaultStyleID:   strings.TrimSpace(body.DefaultStyleID),
			NarrativePOV:     "third_limited",
			ActiveAdaptation: novelStudioDefaultAdaptation,
			ReadingPrefs:     defaultReadingPrefs(),
		}
	}
	if err := saveNovelStudioManifest(projAbs, manifest); err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(projAbs, novelStudioAdaptationsDir, novelStudioDefaultAdaptation, novelStudioRecipeMetaFile)); os.IsNotExist(err) {
		_ = saveAdaptationRecipe(projAbs, novelStudioDefaultAdaptation, defaultNovelStudioRecipe(novelStudioDefaultAdaptation))
	}
	if _, err := os.Stat(filepath.Join(projAbs, "00-总览与设定.md")); os.IsNotExist(err) {
		_ = os.WriteFile(filepath.Join(projAbs, "00-总览与设定.md"), []byte(fmt.Sprintf("# %s\n\n%s\n", title, firstStr(manifest.Summary, "在这里记录作品简介、世界观与改编总纲。"))), 0o644)
	}
	registerNovelProjectDir(projAbs)
	return map[string]any{
		"ok":       true,
		"dir":      projAbs,
		"manifest": manifest,
	}, nil
}

func (s *Server) novelStudioOpenProject(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir string `json:"dir"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	abs, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
	}
	manifest, err := loadNovelStudioManifest(abs)
	if err != nil {
		// Initialize minimal manifest if user opened an existing folder.
		manifest = &NovelStudioManifest{
			SchemaVersion:    1,
			Title:            filepath.Base(abs),
			ActiveAdaptation: novelStudioDefaultAdaptation,
			ReadingPrefs:     defaultReadingPrefs(),
		}
		_ = os.MkdirAll(filepath.Join(abs, novelStudioOriginalsDir), 0o755)
		_ = os.MkdirAll(filepath.Join(abs, novelStudioAdaptationsDir, novelStudioDefaultAdaptation), 0o755)
		_ = os.MkdirAll(filepath.Join(abs, novelStudioPlanningDir), 0o755)
		_ = saveNovelStudioManifest(abs, manifest)
	}
	registerNovelProjectDir(abs)
	return map[string]any{"ok": true, "dir": abs, "manifest": manifest}, nil
}

func (s *Server) novelStudioRemoveProject(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir string `json:"dir"`
	}
	_ = decode(r, &body)
	target := strings.TrimSpace(body.Dir)
	if target == "" {
		target = strings.TrimSpace(r.URL.Query().Get("dir"))
	}
	if target == "" {
		return nil, bad("缺少 dir 参数")
	}
	_, _ = settings.Update(func(st *settings.Settings) error {
		var kept []string
		for _, d := range st.NovelProjectDirs {
			if !sameVaultPath(d, target) {
				kept = append(kept, d)
			}
		}
		st.NovelProjectDirs = kept
		if sameVaultPath(st.NovelProjectDir, target) {
			if len(kept) > 0 {
				st.NovelProjectDir = kept[0]
			} else {
				st.NovelProjectDir = ""
			}
		}
		return nil
	})
	return map[string]any{"ok": true}, nil
}

func (s *Server) novelStudioUpdateMeta(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir              string  `json:"dir"`
		Title            *string `json:"title"`
		Summary          *string `json:"summary"`
		Genre            *string `json:"genre"`
		EraSpec          *string `json:"eraSpec"`
		WorldSetting     *string `json:"worldSetting"`
		AssetKitID       *string `json:"assetKitId"`
		DefaultStyleID   *string `json:"defaultStyleId"`
		NarrativePOV     *string `json:"narrativePov"`
		ActiveAdaptation *string `json:"activeAdaptation"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	abs, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
	}
	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	m, err := loadNovelStudioManifest(abs)
	if err != nil {
		return nil, err
	}
	if body.Title != nil {
		m.Title = strings.TrimSpace(*body.Title)
	}
	if body.Summary != nil {
		m.Summary = strings.TrimSpace(*body.Summary)
	}
	if body.Genre != nil {
		m.Genre = strings.TrimSpace(*body.Genre)
	}
	if body.EraSpec != nil {
		m.EraSpec = strings.TrimSpace(*body.EraSpec)
	}
	if body.WorldSetting != nil {
		m.WorldSetting = strings.TrimSpace(*body.WorldSetting)
	}
	if body.AssetKitID != nil {
		m.AssetKitID = strings.TrimSpace(*body.AssetKitID)
	}
	if body.DefaultStyleID != nil {
		m.DefaultStyleID = strings.TrimSpace(*body.DefaultStyleID)
	}
	if body.NarrativePOV != nil {
		m.NarrativePOV = strings.TrimSpace(*body.NarrativePOV)
	}
	if body.ActiveAdaptation != nil && strings.TrimSpace(*body.ActiveAdaptation) != "" {
		m.ActiveAdaptation = strings.TrimSpace(*body.ActiveAdaptation)
	}
	if body.DefaultStyleID != nil {
		err = s.saveNovelStyleUnlocked(abs, m)
	} else {
		err = saveNovelStudioManifest(abs, m)
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "manifest": m}, nil
}

func (s *Server) novelStudioReveal(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir string `json:"dir"`
	}
	_ = decode(r, &body)
	abs, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
	}
	if s.Host == nil {
		return nil, bad("当前环境不支持打开本地文件夹")
	}
	if err := s.Host.OpenPath(abs); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, nil
}

type resolvedCanvasComicRef struct {
	found     bool
	batchID   string
	topicID   string
	videoPath string
}

type resolvedBatchTopicState struct {
	id        string
	planCount int
	doneCount int
	videoPath string
}

type resolvedBatchComicState struct {
	found bool
	items []resolvedBatchTopicState
}

type chapterComicResolveCache struct {
	canvases  map[string]resolvedCanvasComicRef
	batches   map[string]resolvedBatchComicState
	timelines map[string]string
}

func newChapterComicResolveCache() *chapterComicResolveCache {
	return &chapterComicResolveCache{
		canvases:  map[string]resolvedCanvasComicRef{},
		batches:   map[string]resolvedBatchComicState{},
		timelines: map[string]string{},
	}
}

func unwrapMaybeStringifiedJSON(raw []byte) []byte {
	cur := strings.TrimSpace(string(raw))
	for i := 0; i < 2 && len(cur) >= 2 && cur[0] == '"'; i++ {
		var s string
		if err := json.Unmarshal([]byte(cur), &s); err != nil {
			break
		}
		cur = strings.TrimSpace(s)
	}
	if cur == "" {
		return nil
	}
	return []byte(cur)
}

func parseCanvasNodesForComicState(raw json.RawMessage) resolvedCanvasComicRef {
	var res resolvedCanvasComicRef
	clean := unwrapMaybeStringifiedJSON(raw)
	if len(clean) == 0 {
		return res
	}
	var m map[string]any
	if err := json.Unmarshal(clean, &m); err != nil || m == nil {
		return res
	}
	rawNodes := m["nodes"]
	if rawNodes == nil {
		for _, subKey := range []string{"data", "graph"} {
			switch sub := m[subKey].(type) {
			case map[string]any:
				if sub["nodes"] != nil {
					rawNodes = sub["nodes"]
				}
			case string:
				var subMap map[string]any
				if json.Unmarshal(unwrapMaybeStringifiedJSON([]byte(sub)), &subMap) == nil && subMap["nodes"] != nil {
					rawNodes = subMap["nodes"]
				}
			}
			if rawNodes != nil {
				break
			}
		}
	}
	nodes, ok := rawNodes.([]any)
	if !ok {
		return res
	}
	res.found = true
	nodeField := func(nm map[string]any, key string) string {
		if v := strings.TrimSpace(asString(nm[key])); v != "" {
			return v
		}
		if nd, ok := nm["data"].(map[string]any); ok {
			if v := strings.TrimSpace(asString(nd[key])); v != "" {
				return v
			}
		}
		if np, ok := nm["props"].(map[string]any); ok {
			if v := strings.TrimSpace(asString(np[key])); v != "" {
				return v
			}
		}
		return ""
	}
	for _, item := range nodes {
		nm, ok := item.(map[string]any)
		if !ok || nm == nil {
			continue
		}
		switch strings.TrimSpace(asString(nm["type"])) {
		case "novel_director":
			if bid := nodeField(nm, "batchId"); bid != "" {
				res.batchID = bid
			}
			if tid := firstStr(nodeField(nm, "selectedTopicId"), nodeField(nm, "topicId")); tid != "" && res.topicID == "" {
				res.topicID = tid
			}
		case "novel_video":
			if tid := firstStr(nodeField(nm, "selectedTopicId"), nodeField(nm, "topicId")); tid != "" {
				res.topicID = tid
			}
			if bid := nodeField(nm, "batchId"); bid != "" && res.batchID == "" {
				res.batchID = bid
			}
			if vp := nodeField(nm, "videoPath"); vp != "" && res.videoPath == "" {
				res.videoPath = vp
			}
		}
	}
	return res
}

// resolveChapterComicState resolves native or legacy canvas-backed storyboard batchId,
// topicId, live generated slide count, synthesized videoPath, and upgraded chapter status
// without mutating files on disk (#989).
func (s *Server) resolveChapterComicState(canvasID, batchID, topicID, videoPath, status string, doneImages int) (string, string, string, string, int) {
	return s.resolveChapterComicStateCached(nil, canvasID, batchID, topicID, videoPath, status, doneImages)
}

func (s *Server) resolveChapterComicStateCached(cache *chapterComicResolveCache, canvasID, batchID, topicID, videoPath, status string, doneImages int) (outBatchID, outTopicID, outVideoPath, outStatus string, outDoneImages int) {
	outBatchID = strings.TrimSpace(batchID)
	outTopicID = strings.TrimSpace(topicID)
	outVideoPath = strings.TrimSpace(videoPath)
	outStatus = strings.TrimSpace(status)
	if doneImages > 0 {
		outDoneImages = doneImages
	}
	canvasID = strings.TrimSpace(canvasID)
	if s == nil || s.DB == nil || (canvasID == "" && outBatchID == "") {
		return
	}
	defer func() {
		_ = recover()
	}()

	// 1. Legacy zero-data-loss bridge: extract batchId (+ optional selectedTopicId) from saved canvas doc.
	if outBatchID == "" && canvasID != "" {
		var cv resolvedCanvasComicRef
		var cached bool
		if cache != nil {
			cv, cached = cache.canvases[canvasID]
		}
		if !cached {
			if doc, err := s.DB.GetDoc("canvas", canvasID); err == nil && !doc.Deleted && len(doc.Data) > 0 {
				cv = parseCanvasNodesForComicState(doc.Data)
			}
			if cache != nil {
				cache.canvases[canvasID] = cv
			}
		}
		if cv.batchID != "" {
			outBatchID = cv.batchID
		}
		if outTopicID == "" && cv.topicID != "" {
			outTopicID = cv.topicID
		}
		if outVideoPath == "" && cv.videoPath != "" {
			outVideoPath = cv.videoPath
		}
	}

	// 2. Inspect live storyboard batch doc for topicId, generated slide count, status upgrade, and item videoPath.
	if outBatchID != "" {
		var bi resolvedBatchComicState
		var cached bool
		if cache != nil {
			bi, cached = cache.batches[outBatchID]
		}
		if !cached {
			if doc, err := s.DB.GetDoc(xhsBatchDocKind, outBatchID); err == nil && !doc.Deleted && len(doc.Data) > 0 {
				var parsed struct {
					Items []struct {
						ID         string           `json:"id"`
						Status     string           `json:"status"`
						ImageCount int              `json:"imageCount"`
						DoneCount  int              `json:"doneCount"`
						RunID      string           `json:"runId"`
						VideoPath  string           `json:"videoPath"`
						PlanSlides []BatchSlidePlan `json:"planSlides"`
					} `json:"items"`
				}
				if json.Unmarshal(unwrapMaybeStringifiedJSON(doc.Data), &parsed) == nil {
					bi.found = true
					for _, it := range parsed.Items {
						runDoneIdx := map[int]bool{}
						runDone := 0
						if rid := strings.TrimSpace(it.RunID); rid != "" {
							if imgs, rErr := s.DB.Images(rid); rErr == nil {
								for _, im := range imgs {
									if im.Status == "done" {
										runDone++
										runDoneIdx[im.Idx] = true
									}
								}
							}
						}
						slideDone := 0
						if len(it.PlanSlides) > 0 {
							for sIdx, sl := range it.PlanSlides {
								if imgID := strings.TrimSpace(sl.ImageID); imgID != "" {
									if im, gErr := s.DB.GetImage(imgID); gErr == nil {
										if im.Status == "done" {
											slideDone++
										}
									} else {
										slideDone++
									}
								} else if runDoneIdx[sIdx] {
									slideDone++
								}
							}
						} else if runDone > 0 {
							slideDone = runDone
						}
						if it.DoneCount > slideDone {
							slideDone = it.DoneCount
						}
						if slideDone == 0 && strings.EqualFold(strings.TrimSpace(it.Status), "done") {
							if len(it.PlanSlides) > 0 {
								slideDone = len(it.PlanSlides)
							} else if it.ImageCount > 0 {
								slideDone = it.ImageCount
							}
						}
						bi.items = append(bi.items, resolvedBatchTopicState{
							id:        strings.TrimSpace(it.ID),
							planCount: len(it.PlanSlides),
							doneCount: slideDone,
							videoPath: strings.TrimSpace(it.VideoPath),
						})
					}
				}
			}
			if cache != nil {
				cache.batches[outBatchID] = bi
			}
		}
		if bi.found && len(bi.items) > 0 {
			if outTopicID == "" {
				outTopicID = bi.items[0].id
			}
			matchedIdx := -1
			for idx, it := range bi.items {
				if it.id != "" && it.id == outTopicID {
					matchedIdx = idx
					break
				}
			}
			if matchedIdx < 0 {
				matchedIdx = 0
				if bi.items[0].id != "" {
					outTopicID = bi.items[0].id
				}
			}
			matched := bi.items[matchedIdx]
			if matched.doneCount > outDoneImages {
				outDoneImages = matched.doneCount
			}
			if outDoneImages > 0 && (outStatus == "" || outStatus == "rewritten" || outStatus == "planned" || outStatus == "draft") {
				outStatus = "done"
			} else if matched.planCount > 0 && (outStatus == "" || outStatus == "rewritten" || outStatus == "draft") {
				outStatus = "planned"
			}
			if outVideoPath == "" && matched.videoPath != "" {
				outVideoPath = matched.videoPath
			}
		}
	}

	// 3. Check synthesized novel_video timeline for videoPath if not yet present on frontmatter/batch item.
	if outVideoPath == "" && outBatchID != "" && outTopicID != "" {
		tlKey := outBatchID + "\x00" + outTopicID
		var vp string
		var cached bool
		if cache != nil {
			vp, cached = cache.timelines[tlKey]
		}
		if !cached {
			if tl, err := s.loadNovelVideoTimeline(outBatchID, outTopicID); err == nil && tl != nil {
				vp = strings.TrimSpace(tl.VideoPath)
			}
			if cache != nil {
				cache.timelines[tlKey] = vp
			}
		}
		if vp != "" {
			outVideoPath = vp
		}
	}
	if outVideoPath != "" && (outStatus == "" || outStatus == "rewritten" || outStatus == "planned" || outStatus == "draft") {
		outStatus = "done"
	}
	return
}

func (s *Server) enrichNovelStudioTreeWithBatches(volumes []NovelStudioVolumeNode, bundles []adaptationIndexItem) {
	if s == nil || s.DB == nil {
		return
	}
	cache := newChapterComicResolveCache()
	for vi := range volumes {
		doneCnt := 0
		for ci := range volumes[vi].Chapters {
			c := &volumes[vi].Chapters[ci]
			c.BatchID, c.TopicID, c.VideoPath, c.Status, c.DoneImages = s.resolveChapterComicStateCached(
				cache, c.CanvasID, c.BatchID, c.TopicID, c.VideoPath, c.Status, c.DoneImages,
			)
			if c.Status == "done" {
				doneCnt++
			}
		}
		volumes[vi].DoneChapters = doneCnt
	}
	for bi := range bundles {
		b := &bundles[bi]
		b.batchID, b.topicID, b.videoPath, b.status, b.doneImages = s.resolveChapterComicStateCached(
			cache, b.canvasID, b.batchID, b.topicID, b.videoPath, b.status, b.doneImages,
		)
	}
}

func (s *Server) novelStudioGetTree(_ http.ResponseWriter, r *http.Request) (any, error) {
	abs, err := s.activeNovelProjectDir(r.URL.Query().Get("dir"))
	if err != nil {
		return nil, err
	}
	m, err := loadNovelStudioManifest(abs)
	if err != nil {
		return nil, err
	}
	adaptation := firstStr(strings.TrimSpace(r.URL.Query().Get("adaptation")), m.ActiveAdaptation, novelStudioDefaultAdaptation)
	volumes, bundles, err := buildNovelStudioTree(abs, adaptation)
	if err != nil {
		return nil, err
	}
	s.enrichNovelStudioTreeWithBatches(volumes, bundles)
	adaptations := listNovelStudioAdaptations(abs)
	recipe := loadAdaptationRecipe(abs, adaptation)
	bundleList := make([]map[string]any, 0, len(bundles))
	for _, b := range bundles {
		bundleList = append(bundleList, map[string]any{
			"path":           b.relPath,
			"title":          b.title,
			"sourceChapters": b.sourceChapters,
			"status":         b.status,
			"batchId":        b.batchID,
			"topicId":        b.topicID,
			"videoPath":      b.videoPath,
			"canvasId":       b.canvasID,
			"doneImages":     b.doneImages,
		})
	}
	return map[string]any{
		"dir":         abs,
		"manifest":    m,
		"adaptation":  adaptation,
		"adaptations": adaptations,
		"recipe":      recipe,
		"volumes":     volumes,
		"bundles":     bundleList,
	}, nil
}

func (s *Server) novelStudioCreateVolume(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir     string `json:"dir"`
		Title   string `json:"title"`
		Summary string `json:"summary"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	abs, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
	}
	title := firstStr(strings.TrimSpace(body.Title), "新分卷")
	vols, _, _ := buildNovelStudioTree(abs, novelStudioDefaultAdaptation)
	seq := len(vols) + 1
	folder := fmt.Sprintf("%02d-%s", seq, sanitizeNovelName(title, "分卷"))
	origRoot := filepath.Join(abs, novelStudioOriginalsDir)
	volAbs, folder := pickUniqueSubdir(origRoot, folder)
	if err := os.MkdirAll(volAbs, 0o755); err != nil {
		return nil, err
	}
	raw, _ := json.MarshalIndent(NovelStudioVolumeMeta{Title: title, Seq: seq, Summary: strings.TrimSpace(body.Summary), Mode: "materialized"}, "", "  ")
	_ = writeJSONFileAtomic(filepath.Join(volAbs, novelStudioVolumeMetaFile), raw)
	return map[string]any{"ok": true, "volumeDir": folder, "title": title}, nil
}

func (s *Server) novelStudioRenameVolume(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir       string `json:"dir"`
		VolumeDir string `json:"volumeDir"`
		Title     string `json:"title"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	abs, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
	}
	volAbs, norm, err := safeNovelSubPath(filepath.Join(abs, novelStudioOriginalsDir), body.VolumeDir)
	if err != nil || norm == "" {
		return nil, bad("无效的分卷目录")
	}
	var vMeta NovelStudioVolumeMeta
	if raw, rErr := os.ReadFile(filepath.Join(volAbs, novelStudioVolumeMetaFile)); rErr == nil {
		_ = json.Unmarshal(raw, &vMeta)
	}
	vMeta.Title = firstStr(strings.TrimSpace(body.Title), vMeta.Title, norm)
	raw, _ := json.MarshalIndent(vMeta, "", "  ")
	_ = writeJSONFileAtomic(filepath.Join(volAbs, novelStudioVolumeMetaFile), raw)
	return map[string]any{"ok": true, "title": vMeta.Title}, nil
}

func (s *Server) novelStudioCommitImport(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir              string `json:"dir"`
		PreviewID        string `json:"previewId"`
		Title            string `json:"title"`
		TargetVolumeDir  string `json:"targetVolumeDir"` // optional: put all imported chapters into this volume
		TargetVolumeName string `json:"targetVolumeName"`
		Strategy         string `json:"strategy"`
		CustomRegex      string `json:"customRegex"`
		TargetRunes      int    `json:"targetRunes"`
		CleanNoise       *bool  `json:"cleanNoise"`
		ForceMaterialize bool   `json:"forceMaterialize"`
		Chapters         []struct {
			Title       string `json:"title"`
			VolumeTitle string `json:"volumeTitle"`
			ByteStart   int    `json:"byteStart"`
			ByteEnd     int    `json:"byteEnd"`
			Skip        bool   `json:"skip"`
		} `json:"chapters"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	projAbs, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
	}
	staged := getStagedNovelPreview(body.PreviewID)
	if staged == nil {
		return nil, bad("预览缓存已过期，请重新导入")
	}
	cleanNoise := true
	if body.CleanNoise != nil {
		cleanNoise = *body.CleanNoise
	}
	text := staged.Text
	if text == "" {
		text, _, _ = cleanNovelTextForSplit(staged.RawText, cleanNoise)
		staged.Text = text
	}

	var kept []articleNovelSplitChapter
	if len(body.Chapters) > 0 {
		for _, ch := range body.Chapters {
			if ch.Skip || ch.ByteStart < 0 || ch.ByteEnd > len(text) || ch.ByteEnd <= ch.ByteStart {
				continue
			}
			rc := utf8.RuneCountInString(strings.TrimSpace(text[ch.ByteStart:ch.ByteEnd]))
			if rc == 0 {
				continue
			}
			kept = append(kept, articleNovelSplitChapter{
				Index:       len(kept),
				Title:       firstStr(strings.TrimSpace(ch.Title), fmt.Sprintf("第 %d 章", len(kept)+1)),
				VolumeTitle: strings.TrimSpace(ch.VolumeTitle),
				ByteStart:   ch.ByteStart,
				ByteEnd:     ch.ByteEnd,
				RuneCount:   rc,
			})
		}
	} else {
		_, full := runAdaptiveNovelSplit(text, body.Strategy, body.CustomRegex, body.TargetRunes)
		for _, ch := range full {
			if !ch.SuggestedSkip {
				kept = append(kept, ch)
			}
		}
	}
	if len(kept) == 0 {
		return nil, bad("没有可导入的有效章节")
	}

	// Group chapters into volumes (preserving order).
	type volGroup struct {
		title    string
		dir      string
		chapters []articleNovelSplitChapter
	}
	var groups []*volGroup
	groupMap := map[string]*volGroup{}
	forcedVol := strings.TrimSpace(body.TargetVolumeDir)
	forcedVolName := strings.TrimSpace(body.TargetVolumeName)

	for _, ch := range kept {
		vt := ch.VolumeTitle
		key := vt
		if forcedVol != "" {
			key = "__forced__"
			vt = firstStr(forcedVolName, strings.TrimSpace(reChapterSeqPrefix.ReplaceAllString(forcedVol, "")), "正文")
		} else if forcedVolName != "" {
			key = forcedVolName
			vt = forcedVolName
		} else if vt == "" {
			vt = "正文"
			key = "__default__"
		}
		g, ok := groupMap[key]
		if !ok {
			g = &volGroup{title: vt, dir: forcedVol}
			groupMap[key] = g
			groups = append(groups, g)
		}
		g.chapters = append(g.chapters, ch)
	}

	origRoot := filepath.Join(projAbs, novelStudioOriginalsDir)
	existingVols, _, _ := buildNovelStudioTree(projAbs, novelStudioDefaultAdaptation)
	nextSeq := len(existingVols) + 1
	totalImported := 0
	var createdVols []string

	for _, g := range groups {
		volDir := g.dir
		if volDir == "" {
			volDir = fmt.Sprintf("%02d-%s", nextSeq, sanitizeNovelName(g.title, "正文"))
			nextSeq++
		}
		volAbs, normVol, sErr := safeNovelSubPath(origRoot, volDir)
		if sErr != nil {
			continue
		}
		_ = os.MkdirAll(volAbs, 0o755)
		totalRunes := 0
		for _, ch := range g.chapters {
			totalRunes += ch.RuneCount
		}
		useIndexed := !body.ForceMaterialize && (len(g.chapters) > articleNovelMaterializeMaxChapters || totalRunes > articleNovelMaterializeMaxRunes)
		mode := "materialized"
		if useIndexed {
			mode = "indexed"
			srcDir := filepath.Join(volAbs, articleNovelSourceDirName)
			_ = os.MkdirAll(srcDir, 0o755)
			var volBuf strings.Builder
			entries := make([]articleNovelSourceEntry, 0, len(g.chapters))
			for i, ch := range g.chapters {
				chunk := strings.TrimSpace(text[ch.ByteStart:ch.ByteEnd])
				bStart := volBuf.Len()
				volBuf.WriteString(chunk)
				bEnd := volBuf.Len()
				volBuf.WriteString("\n\n")
				entries = append(entries, articleNovelSourceEntry{
					Index:     i,
					Title:     ch.Title,
					ByteStart: bStart,
					ByteEnd:   bEnd,
					RuneCount: ch.RuneCount,
					Preview:   makeSnippetLead(chunk, 90),
				})
			}
			_ = writeJSONFileAtomic(filepath.Join(srcDir, articleNovelSourceTextFile), []byte(volBuf.String()))
			idxRaw, _ := json.MarshalIndent(entries, "", "  ")
			_ = writeJSONFileAtomic(filepath.Join(srcDir, articleNovelSourceIndexFile), idxRaw)
		} else {
			for i, ch := range g.chapters {
				seq := i + 1
				fname := formatChapterFileName(seq, ch.Title)
				chunk := strings.TrimSpace(text[ch.ByteStart:ch.ByteEnd])
				cm := map[string]string{
					"type":   "novel_original",
					"title":  ch.Title,
					"seq":    strconv.Itoa(seq),
					"volume": g.title,
				}
				if !strings.HasPrefix(chunk, "#") {
					chunk = "# " + ch.Title + "\n\n" + chunk
				}
				_ = os.WriteFile(filepath.Join(volAbs, fname), []byte(renderSimpleYAMLFrontmatter(cm, []string{"type", "title", "seq", "volume"}, chunk+"\n")), 0o644)
			}
		}
		vMetaRaw, _ := json.MarshalIndent(NovelStudioVolumeMeta{
			Title:      g.title,
			Seq:        nextSeq - 1,
			Mode:       mode,
			SourceFile: staged.FileName,
		}, "", "  ")
		_ = writeJSONFileAtomic(filepath.Join(volAbs, novelStudioVolumeMetaFile), vMetaRaw)
		totalImported += len(g.chapters)
		createdVols = append(createdVols, normVol)
	}

	if m, mErr := loadNovelStudioManifest(projAbs); mErr == nil {
		if (m.Title == "" || m.Title == "未命名小说") && strings.TrimSpace(body.Title) != "" {
			m.Title = strings.TrimSpace(body.Title)
			_ = saveNovelStudioManifest(projAbs, m)
		}
	}

	return map[string]any{
		"ok":            true,
		"totalImported": totalImported,
		"volumeCount":   len(createdVols),
		"volumes":       createdVols,
	}, nil
}

func (s *Server) novelStudioReadChapter(_ http.ResponseWriter, r *http.Request) (any, error) {
	projAbs, err := s.activeNovelProjectDir(r.URL.Query().Get("dir"))
	if err != nil {
		return nil, err
	}
	m, _ := loadNovelStudioManifest(projAbs)
	adaptation := firstStr(strings.TrimSpace(r.URL.Query().Get("adaptation")), m.ActiveAdaptation, novelStudioDefaultAdaptation)
	chapterKey := strings.TrimSpace(r.URL.Query().Get("key"))
	adaptPathParam := strings.TrimSpace(r.URL.Query().Get("adaptationPath"))
	if chapterKey == "" && adaptPathParam == "" {
		return nil, bad("缺少 key 或 adaptationPath 参数")
	}

	var (
		title          string
		origBody       string
		materialized   bool
		origPath       string
		origMeta       = map[string]string{}
		adaptBody      string
		adaptPath      string
		adaptTitle     string
		adaptMeta      = map[string]string{}
		sourceChapters []string
	)

	adaptRoot := filepath.Join(projAbs, novelStudioAdaptationsDir, adaptation)
	if adaptPathParam != "" {
		if abs, norm, sErr := safeNovelSubPath(adaptRoot, adaptPathParam); sErr == nil {
			if raw, rErr := os.ReadFile(abs); rErr == nil {
				adaptMeta, _, adaptBody = parseSimpleYAMLFrontmatter(string(raw))
				adaptPath = norm
				adaptTitle = firstStr(adaptMeta["title"], extractMarkdownTitle(adaptBody, filepath.Base(abs)))
				if rawSrc := strings.TrimSpace(adaptMeta["sourceChapters"]); strings.HasPrefix(rawSrc, "[") {
					_ = json.Unmarshal([]byte(rawSrc), &sourceChapters)
				}
				if chapterKey == "" && len(sourceChapters) > 0 {
					chapterKey = sourceChapters[0]
				}
			}
		}
	}

	if chapterKey != "" {
		t, b, mat, op, om, rErr := readOriginalChapterText(projectAbsOrEmpty(projAbs), chapterKey)
		if rErr != nil {
			return nil, rErr
		}
		title, origBody, materialized, origPath = t, b, mat, op
		if om != nil {
			origMeta = om
		}
		if adaptPath == "" {
			adaptMap, _ := scanAdaptationMap(projAbs, adaptation)
			if ad, ok := adaptMap[chapterKey]; ok {
				if abs, norm, sErr := safeNovelSubPath(adaptRoot, ad.relPath); sErr == nil {
					if raw, rErr := os.ReadFile(abs); rErr == nil {
						adaptMeta, _, adaptBody = parseSimpleYAMLFrontmatter(string(raw))
						adaptPath = norm
						adaptTitle = ad.title
						sourceChapters = ad.sourceChapters
					}
				}
			}
		}
	}

	if adaptMeta == nil {
		adaptMeta = map[string]string{}
	}
	canvasID := firstStr(strings.TrimSpace(adaptMeta["canvasId"]), strings.TrimSpace(origMeta["canvasId"]))
	batchID := firstStr(strings.TrimSpace(adaptMeta["batchId"]), strings.TrimSpace(origMeta["batchId"]))
	topicID := firstStr(strings.TrimSpace(adaptMeta["topicId"]), strings.TrimSpace(origMeta["topicId"]))
	videoPath := firstStr(strings.TrimSpace(adaptMeta["videoPath"]), strings.TrimSpace(origMeta["videoPath"]))
	doneImages, _ := strconv.Atoi(firstStr(strings.TrimSpace(adaptMeta["doneImages"]), strings.TrimSpace(origMeta["doneImages"])))
	status := firstStr(strings.TrimSpace(origMeta["status"]), "draft")
	if adaptPath != "" {
		adSt := strings.TrimSpace(adaptMeta["status"])
		if adSt != "" && adSt != "draft" {
			status = adSt
		} else if status == "draft" {
			status = "rewritten"
		}
	}
	batchID, topicID, videoPath, status, doneImages = s.resolveChapterComicState(
		canvasID, batchID, topicID, videoPath, status, doneImages,
	)
	if status != "" {
		adaptMeta["status"] = status
	}
	if batchID != "" {
		adaptMeta["batchId"] = batchID
	}
	if topicID != "" {
		adaptMeta["topicId"] = topicID
	}
	if videoPath != "" {
		adaptMeta["videoPath"] = videoPath
	}
	if canvasID != "" && adaptMeta["canvasId"] == "" {
		adaptMeta["canvasId"] = canvasID
	}
	if doneImages > 0 || adaptMeta["doneImages"] != "" {
		adaptMeta["doneImages"] = strconv.Itoa(doneImages)
	}

	// If this adaptation bundles multiple source chapters (N:1), concatenate all originals for side-by-side reading.
	if len(sourceChapters) > 1 {
		var combined strings.Builder
		for _, sk := range sourceChapters {
			stTitle, stBody, _, _, _, rErr := readOriginalChapterText(projAbs, sk)
			if rErr != nil {
				continue
			}
			if combined.Len() > 0 {
				combined.WriteString("\n\n---\n\n")
			}
			combined.WriteString(fmt.Sprintf("## 【原作】%s\n\n%s", stTitle, strings.TrimSpace(stBody)))
		}
		if combined.Len() > 0 {
			origBody = combined.String()
		}
	}

	edits, editErr := readReaderLooks(projAbs, chapterKey)
	recipe := loadAdaptationRecipe(projAbs, adaptation)
	recipeFormat := resolveEffectiveRewriteFormat(recipe.Format, recipe.FormatManual, getNovelRewriteSkill(recipe.Preset))
	adaptFormat := resolveChapterAdaptationFormat(adaptMeta["format"], adaptBody, recipeFormat)
	recipePOV := firstStr(strings.TrimSpace(adaptMeta["narrativePov"]), strings.TrimSpace(recipe.NarrativePOV))
	if adaptFormat == "promo_script" && recipePOV == "" {
		recipePOV = "first_person"
	}
	if recipePOV == "" && m != nil {
		recipePOV = strings.TrimSpace(m.NarrativePOV)
	}
	script := scanNovelScript(adaptBody)
	return map[string]any{
		"readerLooks":        edits,
		"readerLookError":    editErr != nil,
		"key":                chapterKey,
		"title":              title,
		"original":           origBody,
		"originalPath":       origPath,
		"materialized":       materialized,
		"originalRunes":      utf8.RuneCountInString(strings.TrimSpace(origBody)),
		"adaptation":         adaptation,
		"adaptationPath":     adaptPath,
		"adaptationTitle":    adaptTitle,
		"adaptationText":     adaptBody,
		"adaptationFormat":   adaptFormat,
		"recipeNarrativePov": recipePOV,
		"comicPages":         script.comicPages(),
		"adaptationRunes":    script.draftLength(adaptBody),
		"adaptationMeta":     adaptMeta,
		"sourceChapters":     sourceChapters,
		"status":             status,
		"batchId":            batchID,
		"topicId":            topicID,
		"videoPath":          videoPath,
		"canvasId":           canvasID,
		"doneImages":         doneImages,
	}, nil
}

func projectAbsOrEmpty(p string) string { return p }

func (s *Server) novelStudioSaveOriginal(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir        string `json:"dir"`
		ChapterKey string `json:"key"`
		Title      string `json:"title"`
		Content    string `json:"content"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	projAbs, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
	}
	origRoot := filepath.Join(projAbs, novelStudioOriginalsDir)
	key := strings.TrimSpace(body.ChapterKey)
	var targetAbs, targetRel string
	meta := map[string]string{"type": "novel_original"}
	if strings.Contains(key, "::seg:") {
		parts := strings.SplitN(key, "::seg:", 2)
		volRel := parts[0]
		segIdx, _ := strconv.Atoi(parts[1])
		volAbs, normVol, sErr := safeNovelSubPath(origRoot, volRel)
		if sErr != nil {
			return nil, sErr
		}
		t := firstStr(strings.TrimSpace(body.Title), fmt.Sprintf("第 %d 章", segIdx+1))
		fname := formatChapterFileName(segIdx+1, t)
		targetAbs = filepath.Join(volAbs, fname)
		targetRel = fname
		if normVol != "" {
			targetRel = path.Join(normVol, fname)
		}
		meta["title"] = t
		meta["seq"] = strconv.Itoa(segIdx + 1)
		meta["segmentIndex"] = strconv.Itoa(segIdx)
	} else {
		abs, norm, sErr := safeNovelSubPath(origRoot, key)
		if sErr != nil {
			return nil, sErr
		}
		targetAbs, targetRel = abs, norm
		if raw, rErr := os.ReadFile(abs); rErr == nil {
			meta, _, _ = parseSimpleYAMLFrontmatter(string(raw))
		}
		if strings.TrimSpace(body.Title) != "" {
			meta["title"] = strings.TrimSpace(body.Title)
		}
	}
	if err := os.MkdirAll(filepath.Dir(targetAbs), 0o755); err != nil {
		return nil, err
	}
	out := renderSimpleYAMLFrontmatter(meta, []string{"type", "title", "seq", "segmentIndex", "volume"}, normalizeNovelRawText(body.Content))
	if err := os.WriteFile(targetAbs, []byte(out), 0o644); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "key": targetRel, "originalPath": targetRel}, nil
}

func (s *Server) novelStudioSaveReadingState(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir          string             `json:"dir"`
		LastRead     *NovelLastRead     `json:"lastRead"`
		ReadingPrefs *NovelReadingPrefs `json:"readingPrefs"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	projAbs, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
	}
	m, err := loadNovelStudioManifest(projAbs)
	if err != nil {
		return nil, err
	}
	if body.LastRead != nil {
		m.LastRead = body.LastRead
	}
	if body.ReadingPrefs != nil {
		m.ReadingPrefs = *body.ReadingPrefs
	}
	if err := saveNovelStudioManifest(projAbs, m); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, nil
}

// Serialize manuscript saves with progress updates to the same frontmatter.
var novelStudioWriteMu sync.Mutex

func (s *Server) novelStudioSyncChapterStatus(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir              string  `json:"dir"`
		Adaptation       string  `json:"adaptation"`
		AdaptationPath   string  `json:"adaptationPath"`
		ChapterKey       string  `json:"chapterKey"`
		Status           string  `json:"status"`
		BatchID          string  `json:"batchId"`
		ExpectedBatchID  *string `json:"expectedBatchId"`
		TopicID          string  `json:"topicId"`
		VideoPath        *string `json:"videoPath"`
		CanvasID         string  `json:"canvasId"`
		ExpectedCanvasID *string `json:"expectedCanvasId"`
		DoneImages       *int    `json:"doneImages"`
		HandoffSummary   string  `json:"handoffSummary"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	projAbs, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
	}
	m, _ := loadNovelStudioManifest(projAbs)
	adaptation := firstStr(strings.TrimSpace(body.Adaptation), m.ActiveAdaptation, novelStudioDefaultAdaptation)
	adaptRoot := filepath.Join(projAbs, novelStudioAdaptationsDir, adaptation)
	var targetAbs string
	if ap := strings.TrimSpace(body.AdaptationPath); ap != "" {
		abs, _, sErr := safeNovelSubPath(adaptRoot, ap)
		if sErr == nil && abs != "" {
			targetAbs = abs
		}
	}
	if targetAbs == "" && strings.TrimSpace(body.ChapterKey) != "" {
		ck := strings.TrimSpace(body.ChapterKey)
		adaptMap, _ := scanAdaptationMap(projAbs, adaptation)
		if ad, ok := adaptMap[ck]; ok && ad.relPath != "" {
			if abs, _, sErr := safeNovelSubPath(adaptRoot, ad.relPath); sErr == nil && abs != "" {
				if _, stErr := os.Stat(abs); stErr == nil {
					targetAbs = abs
				}
			}
		}
		if targetAbs == "" && !strings.Contains(ck, "::seg:") {
			abs, _, sErr := safeNovelSubPath(filepath.Join(projAbs, novelStudioOriginalsDir), ck)
			if sErr == nil && abs != "" {
				targetAbs = abs
			}
		}
	}
	if targetAbs == "" {
		return map[string]any{"ok": false, "reason": "no materialized target"}, nil
	}
	novelStudioWriteMu.Lock()
	defer novelStudioWriteMu.Unlock()
	raw, err := os.ReadFile(targetAbs)
	if err != nil {
		return map[string]any{"ok": false, "reason": "file not found"}, nil
	}
	meta, order, mdBody := parseSimpleYAMLFrontmatter(string(raw))
	if body.ExpectedCanvasID != nil && meta["canvasId"] != *body.ExpectedCanvasID {
		return map[string]any{"ok": false, "reason": "本章已关联其他画布"}, nil
	}
	if body.ExpectedBatchID != nil && strings.TrimSpace(meta["batchId"]) != strings.TrimSpace(*body.ExpectedBatchID) {
		return map[string]any{"ok": false, "reason": "本章已关联其他分镜批次"}, nil
	}
	if st := strings.TrimSpace(body.Status); st != "" {
		meta["status"] = st
	}
	if bid := strings.TrimSpace(body.BatchID); bid != "" {
		meta["batchId"] = bid
	}
	if tid := strings.TrimSpace(body.TopicID); tid != "" {
		meta["topicId"] = tid
	}
	if body.VideoPath != nil {
		vp := strings.TrimSpace(*body.VideoPath)
		if vp == "" {
			delete(meta, "videoPath")
		} else {
			meta["videoPath"] = vp
		}
	}
	if cid := strings.TrimSpace(body.CanvasID); cid != "" {
		meta["canvasId"] = cid
	}
	if body.DoneImages != nil && *body.DoneImages >= 0 {
		meta["doneImages"] = strconv.Itoa(*body.DoneImages)
	}
	if hs := strings.TrimSpace(body.HandoffSummary); hs != "" {
		meta["handoffSummary"] = hs
	}
	pref := append([]string{"type", "title", "seq", "sourceKey", "sourceChapters", "format", "narrativePov", "status", "batchId", "topicId", "videoPath", "canvasId", "doneImages", "handoffSummary"}, order...)
	if err := writeFileAtomic(targetAbs, []byte(renderSimpleYAMLFrontmatter(meta, pref, mdBody))); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, nil
}

var articleBookProjectMu sync.Mutex

func articleBookProjects() map[string]string {
	st := settings.Get()
	links := map[string]string{}
	for _, dir := range dedupeVaultDirs(append([]string{st.NovelProjectDir}, st.NovelProjectDirs...)) {
		if dir == "" {
			continue
		}
		if m, err := loadNovelStudioManifest(dir); err == nil && m.ArticleBookPath != "" {
			links[m.ArticleBookPath] = dir
		}
	}
	return links
}

// First opening makes an independent working copy. Reopening never replaces edits.
func (s *Server) novelStudioMigrateFromArticleBook(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		VaultDir       string `json:"vaultDir"`
		ArticleBookDir string `json:"articleBookDir"`
		TargetDir      string `json:"targetDir"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	vaultRoot, err := s.activeArticleVaultDir()
	if err != nil {
		return nil, err
	}
	if body.VaultDir != "" && !sameVaultPath(body.VaultDir, vaultRoot) {
		return nil, bad("文章库已切换，请重新选择小说")
	}
	articleBookProjectMu.Lock()
	defer articleBookProjectMu.Unlock()
	srcAbs, _, err := resolveVaultRelPath(vaultRoot, body.ArticleBookDir, false)
	if err != nil {
		return nil, err
	}
	for source, dir := range articleBookProjects() {
		if sameVaultPath(source, srcAbs) {
			m, err := loadNovelStudioManifest(dir)
			if err != nil {
				return nil, err
			}
			registerNovelProjectDir(dir)
			return map[string]any{"ok": true, "dir": dir, "manifest": m, "existing": true}, nil
		}
	}
	meta, _, hasSrc, err := readNovelBookDirectory(vaultRoot, body.ArticleBookDir)
	if err != nil {
		return nil, err
	}
	title := firstStr(meta["title"], filepath.Base(srcAbs))
	baseDir := strings.TrimSpace(body.TargetDir)
	if baseDir == "" {
		baseDir = filepath.Join(settings.Get().WorksDir, "小说项目")
	}
	if err := os.MkdirAll(baseDir, 0755); err != nil {
		return nil, err
	}
	projAbs, _ := pickUniqueSubdir(baseDir, title)
	if err := os.Mkdir(projAbs, 0755); err != nil {
		return nil, err
	}
	volAbs := filepath.Join(projAbs, novelStudioOriginalsDir, novelStudioDefaultVolumeDir)
	for _, dir := range []string{volAbs, filepath.Join(projAbs, novelStudioAdaptationsDir, novelStudioDefaultAdaptation), filepath.Join(projAbs, novelStudioPlanningDir)} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return nil, err
		}
	}
	copyChapters := func(src, dst string, source bool) error {
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			n := e.Name()
			if !e.Type().IsRegular() || strings.HasPrefix(n, ".") || n == articleNovelIndexFileName {
				continue
			}
			if !source && !strings.EqualFold(filepath.Ext(n), ".md") {
				continue
			}
			b, err := os.ReadFile(filepath.Join(src, n))
			if err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(dst, n), b, 0644); err != nil {
				return err
			}
		}
		return nil
	}
	if err := copyChapters(srcAbs, volAbs, false); err != nil {
		return nil, err
	}
	if hasSrc {
		dst := filepath.Join(volAbs, articleNovelSourceDirName)
		if err := os.MkdirAll(dst, 0755); err != nil {
			return nil, err
		}
		if err := copyChapters(filepath.Join(srcAbs, articleNovelSourceDirName), dst, true); err != nil {
			return nil, err
		}
	}
	mode := "materialized"
	if hasSrc {
		mode = "indexed"
	}
	vmRaw, _ := json.MarshalIndent(NovelStudioVolumeMeta{Title: "正文", Seq: 1, Mode: mode, SourceFile: meta["sourceFile"]}, "", "  ")
	if err := writeJSONFileAtomic(filepath.Join(volAbs, novelStudioVolumeMetaFile), vmRaw); err != nil {
		return nil, err
	}
	if err := saveAdaptationRecipe(projAbs, novelStudioDefaultAdaptation, defaultNovelStudioRecipe(novelStudioDefaultAdaptation)); err != nil {
		return nil, err
	}
	manifest := &NovelStudioManifest{
		ArticleBookPath:  srcAbs,
		SchemaVersion:    1,
		Title:            title,
		AssetKitID:       meta["assetKitId"],
		DefaultStyleID:   meta["defaultStyleId"],
		NarrativePOV:     firstStr(meta["narrativePov"], "third_limited"),
		ActiveAdaptation: novelStudioDefaultAdaptation,
		LegacyProjectID:  meta["legacyProjectId"],
		ReadingPrefs:     defaultReadingPrefs(),
	}
	if err := saveNovelStudioManifest(projAbs, manifest); err != nil {
		return nil, err
	}
	registerNovelProjectDir(projAbs)
	return map[string]any{"ok": true, "dir": projAbs, "manifest": manifest}, nil
}
