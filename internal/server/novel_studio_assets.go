package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

type scannedAssetLook struct {
	ChapterKeys  []string `json:"chapterKeys,omitempty"`
	Label        string   `json:"label"`
	PeriodTag    string   `json:"periodTag,omitempty"`
	Appearance   string   `json:"appearance"`
	LockBaseRef  *bool    `json:"lockBaseRef,omitempty"` // default true for extra looks
	FirstChapter string   `json:"firstChapter,omitempty"`
}

func effectiveLookLockBase(lk scannedAssetLook) bool {
	if lk.LockBaseRef == nil {
		return true
	}
	return *lk.LockBaseRef
}

type scannedAssetCharacter struct {
	ID           string             `json:"id"`
	Name         string             `json:"name"`
	EntityKind   string             `json:"entityKind,omitempty"` // character (default) | creature (妖兽/灵兽/坐骑/怪物)
	Aliases      []string           `json:"aliases,omitempty"`
	Scope        string             `json:"scope"` // core | arc | ephemeral
	RoleTag      string             `json:"roleTag,omitempty"`
	BaseFeatures string             `json:"baseFeatures,omitempty"` // 跨造型恒定骨相五官与辨识印记
	Appearance   string             `json:"appearance"`
	FirstChapter string             `json:"firstChapter,omitempty"`
	ChapterKeys  []string           `json:"chapterKeys,omitempty"`
	AppearCount  int                `json:"appearCount"`
	Looks        []scannedAssetLook `json:"looks,omitempty"`
	MatchedKitID string             `json:"matchedKitId,omitempty"`
	Selected     bool               `json:"selected"`
}

type scannedAssetSimple struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Scope        string   `json:"scope"` // core | arc | ephemeral
	Description  string   `json:"description"`
	FirstChapter string   `json:"firstChapter,omitempty"`
	ChapterKeys  []string `json:"chapterKeys,omitempty"`
	AppearCount  int      `json:"appearCount"`
	MatchedKitID string   `json:"matchedKitId,omitempty"`
	Selected     bool     `json:"selected"`
}

type novelAssetScanReport struct {
	ImportedKitID    string                  `json:"importedKitId,omitempty"`
	ProjectDir       string                  `json:"projectDir"`
	ScopeLabel       string                  `json:"scopeLabel"`
	TextSource       string                  `json:"textSource"`
	Genre            string                  `json:"genre,omitempty"`
	EraSpec          string                  `json:"eraSpec,omitempty"`
	WorldSetting     string                  `json:"worldSetting,omitempty"`
	Scanned          int                     `json:"scanned"`
	Total            int                     `json:"total"`
	Characters       []scannedAssetCharacter `json:"characters"`
	Props            []scannedAssetSimple    `json:"props"`
	Scenes           []scannedAssetSimple    `json:"scenes"`
	UndesignedCount  int                     `json:"undesignedCount,omitempty"`
	DurationMs       int64                   `json:"durationMs,omitempty"`
	ExtractMs        int64                   `json:"extractMs,omitempty"`
	DesignMs         int64                   `json:"designMs,omitempty"`
	TotalRunes       int                     `json:"totalRunes,omitempty"`
	WindowTotal      int                     `json:"windowTotal,omitempty"`
	CacheHits        int                     `json:"cacheHits,omitempty"`
	DesignCount      int                     `json:"designCount,omitempty"`
	SkippedEphemeral int                     `json:"skippedEphemeral,omitempty"`
	UpdatedAt        string                  `json:"updatedAt"`
}

type novelAssetScanJob struct {
	ID           string                `json:"id"`
	ProjectDir   string                `json:"projectDir"`
	Status       string                `json:"status"`          // running | done | stopped | error
	Phase        string                `json:"phase,omitempty"` // extract | design
	Total        int                   `json:"total"`
	Scanned      int                   `json:"scanned"`
	WindowIdx    int                   `json:"windowIdx"`
	WindowTotal  int                   `json:"windowTotal"`
	CacheHits    int                   `json:"cacheHits,omitempty"`
	DesignDone   int                   `json:"designDone,omitempty"`
	DesignTotal  int                   `json:"designTotal,omitempty"`
	CurrentLabel string                `json:"currentLabel,omitempty"`
	FoundChars   int                   `json:"foundChars"`
	LastError    string                `json:"lastError,omitempty"`
	StartedAt    string                `json:"startedAt"`
	UpdatedAt    string                `json:"updatedAt"`
	Report       *novelAssetScanReport `json:"report,omitempty"`
	cancel       context.CancelFunc    `json:"-"`
}

var (
	novelScanMu   sync.Mutex
	novelScanJobs = map[string]*novelAssetScanJob{}
)

func normEntityKey(s string) string {
	return strings.ToLower(strings.TrimSpace(strings.ReplaceAll(s, " ", "")))
}

func saveNovelLastScan(projectAbs string, rep *novelAssetScanReport) {
	dir := filepath.Join(projectAbs, novelStudioPlanningDir)
	_ = os.MkdirAll(dir, 0o755)
	if raw, err := json.MarshalIndent(rep, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(dir, novelStudioLastScanFile), raw, 0o644)
	}
}

func loadNovelLastScan(projectAbs string) *novelAssetScanReport {
	raw, err := os.ReadFile(filepath.Join(projectAbs, novelStudioPlanningDir, novelStudioLastScanFile))
	if err != nil {
		return nil
	}
	var rep novelAssetScanReport
	if json.Unmarshal(raw, &rep) != nil {
		return nil
	}
	return &rep
}

type scanChapterInput struct {
	Key   string
	Title string
	Text  string
}

func scopeRank(sc string) int {
	switch sc {
	case "core":
		return 3
	case "arc":
		return 2
	default:
		return 1
	}
}

func (s *Server) novelStudioAssetScanStart(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir             string   `json:"dir"`
		Scope           string   `json:"scope"` // book | volume | range
		VolumeDir       string   `json:"volumeDir"`
		ChapterKeys     []string `json:"chapterKeys"`
		TextSource      string   `json:"textSource"` // adaptation_first | original_only
		UserPrompt      string   `json:"userPrompt"`
		Genre           string   `json:"genre"`
		EraSpec         string   `json:"eraSpec"`
		WorldSetting    string   `json:"worldSetting"`
		ModelRef        string   `json:"modelRef"`
		FastModelRef    string   `json:"fastModelRef"`
		DesignEphemeral bool     `json:"designEphemeral"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	projAbs, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
	}
	if s.DB != nil {
		if _, err := s.importScan(projAbs, scanImport{}, nil, true); err != nil {
			return nil, err
		}
	}

	m, _ := loadNovelStudioManifest(projAbs)
	adaptation := firstStr(m.ActiveAdaptation, novelStudioDefaultAdaptation)
	volumes, _, err := buildNovelStudioTree(projAbs, adaptation)
	if err != nil {
		return nil, err
	}
	textSource := firstStr(strings.TrimSpace(body.TextSource), "adaptation_first")
	scopeLabel := "整本书"
	var chosen []NovelStudioChapterNode
	switch strings.ToLower(strings.TrimSpace(body.Scope)) {
	case "volume":
		for _, v := range volumes {
			if v.Dir == body.VolumeDir {
				chosen = append(chosen, v.Chapters...)
				scopeLabel = "分卷：" + v.Title
				break
			}
		}
	case "range":
		want := map[string]bool{}
		for _, k := range body.ChapterKeys {
			want[k] = true
		}
		for _, v := range volumes {
			for _, c := range v.Chapters {
				if want[c.Key] {
					chosen = append(chosen, c)
				}
			}
		}
		scopeLabel = fmt.Sprintf("选定 %d 章", len(chosen))
	default:
		for _, v := range volumes {
			chosen = append(chosen, v.Chapters...)
		}
	}
	if len(chosen) == 0 {
		return nil, bad("所选范围内没有可扫描的章节")
	}
	// Safety cap: max 200 chapters per single scan run (two-phase concurrent Map-Reduce).
	if len(chosen) > scanMaxChaptersPerRun {
		chosen = chosen[:scanMaxChaptersPerRun]
		scopeLabel += fmt.Sprintf("（前 %d 章）", scanMaxChaptersPerRun)
	}

	// Load existing AssetKit for tombstone filtering & alias matching.
	var existingKit *AssetKit
	tombChars, tombProps, tombScenes := map[string]bool{}, map[string]bool{}, map[string]bool{}
	if m.AssetKitID != "" && s.DB != nil {
		s.assetKitMu.Lock()
		existingKit, _ = s.loadAssetKitDocUnlocked(m.AssetKitID)
		s.assetKitMu.Unlock()
		if existingKit != nil {
			for _, t := range existingKit.Tombstones.Characters {
				tombChars[normEntityKey(t)] = true
			}
			for _, t := range existingKit.Tombstones.Props {
				tombProps[normEntityKey(t)] = true
			}
			for _, t := range existingKit.Tombstones.Scenes {
				tombScenes[normEntityKey(t)] = true
			}
		}
	}

	windows := computeScanWindows(chosen)

	curGenre := firstStr(strings.TrimSpace(body.Genre), m.Genre)
	curEra := firstStr(strings.TrimSpace(body.EraSpec), m.EraSpec)
	if curEra == "" && existingKit != nil {
		curEra = strings.TrimSpace(existingKit.EraSpec)
	}
	if curGenre == "" && existingKit != nil {
		curGenre = strings.TrimSpace(existingKit.Genre)
	}
	curWorld := firstStr(strings.TrimSpace(body.WorldSetting), m.WorldSetting)
	if (strings.TrimSpace(body.Genre) != "" || strings.TrimSpace(body.EraSpec) != "" || strings.TrimSpace(body.WorldSetting) != "") && m != nil {
		if strings.TrimSpace(body.Genre) != "" {
			m.Genre = curGenre
		}
		if strings.TrimSpace(body.EraSpec) != "" {
			m.EraSpec = curEra
		}
		if strings.TrimSpace(body.WorldSetting) != "" {
			m.WorldSetting = curWorld
		}
		_ = saveNovelStudioManifest(projAbs, m)
	}

	ctx, cancel := context.WithCancel(context.Background())
	now := time.Now().UTC().Format(time.RFC3339)
	job := &novelAssetScanJob{
		ID:          "nsc_" + newShortID(),
		ProjectDir:  projAbs,
		Status:      "running",
		Phase:       "extract",
		Total:       len(chosen),
		WindowTotal: len(windows),
		StartedAt:   now,
		UpdatedAt:   now,
		cancel:      cancel,
	}
	novelScanMu.Lock()
	novelScanJobs[job.ID] = job
	novelScanMu.Unlock()

	bookTitle := ""
	if m != nil {
		bookTitle = m.Title
	}
	go func() {
		defer cancel()
		s.runTwoPhaseAssetScan(ctx, twoPhaseScanParams{
			projAbs:         projAbs,
			adaptation:      adaptation,
			scopeLabel:      scopeLabel,
			textSource:      textSource,
			userPrompt:      body.UserPrompt,
			designModel:     body.ModelRef,
			fastModel:       body.FastModelRef,
			designEphemeral: body.DesignEphemeral,
			bookTitle:       bookTitle,
			initGenre:       curGenre,
			initEra:         curEra,
			initWorld:       curWorld,
			manifest:        m,
			existingKit:     existingKit,
			tombChars:       tombChars,
			tombProps:       tombProps,
			tombScenes:      tombScenes,
			windows:         windows,
			totalChs:        len(chosen),
			job:             job,
		})
	}()

	return map[string]any{"ok": true, "job": job}, nil
}

func (s *Server) novelStudioAssetScanStatus(_ http.ResponseWriter, r *http.Request) (any, error) {
	id := strings.TrimSpace(r.URL.Query().Get("jobId"))
	novelScanMu.Lock()
	defer novelScanMu.Unlock()
	if id != "" {
		if j, ok := novelScanJobs[id]; ok {
			cp := *j
			return map[string]any{"job": cp}, nil
		}
		return map[string]any{"job": nil}, nil
	}
	dir := strings.TrimSpace(r.URL.Query().Get("dir"))
	var latest *novelAssetScanJob
	for _, j := range novelScanJobs {
		if dir != "" && !sameVaultPath(j.ProjectDir, dir) {
			continue
		}
		if latest == nil || j.StartedAt > latest.StartedAt {
			latest = j
		}
	}
	if latest == nil {
		return map[string]any{"job": nil}, nil
	}
	cp := *latest
	return map[string]any{"job": cp}, nil
}

func (s *Server) novelStudioAssetScanStop(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		JobID string `json:"jobId"`
		Dir   string `json:"dir"`
	}
	_ = decode(r, &body)
	jobID := strings.TrimSpace(body.JobID)
	projAbs := ""
	if strings.TrimSpace(body.Dir) != "" {
		if abs, err := s.activeNovelProjectDir(body.Dir); err == nil {
			projAbs = abs
		}
	}
	novelScanMu.Lock()
	defer novelScanMu.Unlock()
	stopped := false
	now := time.Now().UTC().Format(time.RFC3339)
	if jobID != "" {
		if j, ok := novelScanJobs[jobID]; ok && j.cancel != nil {
			j.cancel()
			j.Status = "stopped"
			j.UpdatedAt = now
			stopped = true
		}
	}
	if !stopped && projAbs != "" {
		for _, j := range novelScanJobs {
			if j.ProjectDir == projAbs && j.Status == "running" && j.cancel != nil {
				j.cancel()
				j.Status = "stopped"
				j.UpdatedAt = now
				stopped = true
			}
		}
	}
	return map[string]any{"ok": stopped}, nil
}

func (s *Server) loadNovelScanTombstones(projAbs string) AssetKitTombstones {
	out := AssetKitTombstones{}
	if s.DB == nil {
		return out
	}
	m, _ := loadNovelStudioManifest(projAbs)
	if m == nil || m.AssetKitID == "" {
		return out
	}
	s.assetKitMu.Lock()
	kit, err := s.loadAssetKitDocUnlocked(m.AssetKitID)
	s.assetKitMu.Unlock()
	if err != nil || kit == nil {
		return out
	}
	return kit.Tombstones
}

func (s *Server) novelStudioSyncAssets(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir string `json:"dir"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	dir, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
	}
	return s.importScan(dir, scanImport{}, nil, true)
}

func (s *Server) novelStudioAssetScanLast(_ http.ResponseWriter, r *http.Request) (any, error) {
	projAbs, err := s.activeNovelProjectDir(r.URL.Query().Get("dir"))
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"report":     loadNovelLastScan(projAbs),
		"tombstones": s.loadNovelScanTombstones(projAbs),
	}, nil
}

type scanImport struct {
	Dir          string                  `json:"dir"`
	AssetKitID   string                  `json:"assetKitId"`
	Genre        string                  `json:"genre"`
	EraSpec      string                  `json:"eraSpec"`
	WorldSetting string                  `json:"worldSetting"`
	Characters   []scannedAssetCharacter `json:"characters"`
	Props        []scannedAssetSimple    `json:"props"`
	Scenes       []scannedAssetSimple    `json:"scenes"`
}

func (s *Server) novelStudioAssetScanApply(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body scanImport
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	projAbs, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
	}
	return s.importScan(projAbs, body, nil, false)
}

func (s *Server) importScan(projAbs string, body scanImport, report *novelAssetScanReport, migrate bool) (any, error) {
	if s.DB == nil {
		return nil, bad("数据库未就绪")
	}
	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	m, err := loadNovelStudioManifest(projAbs)
	if err != nil {
		return nil, err
	}
	oldManifest := *m
	kitID := firstStr(strings.TrimSpace(body.AssetKitID), m.AssetKitID)
	if migrate {
		raw, readErr := os.ReadFile(filepath.Join(projAbs, novelStudioPlanningDir, novelStudioLastScanFile))
		if readErr != nil && !os.IsNotExist(readErr) {
			return nil, readErr
		}
		if readErr == nil {
			if err := json.Unmarshal(raw, &report); err != nil {
				return nil, fmt.Errorf("旧盘点记录无法解析，已保留原文件：%w", err)
			}
		}
		if report == nil || report.ImportedKitID != "" {
			return map[string]any{"assetKitId": kitID}, nil
		}
	}
	var kit *AssetKit
	if kitID != "" {
		kit, err = s.loadAssetKitDocUnlocked(kitID)
		if err != nil {
			return nil, err
		}
	}
	var before []byte
	if report != nil {
		if kit != nil {
			before, err = json.Marshal(kit)
			if err != nil {
				return nil, err
			}
		}
		if migrate {
			if err := backupScan(projAbs, kitID, s); err != nil {
				return nil, err
			}
		}
		body = scanImport{Characters: report.Characters, Props: report.Props, Scenes: report.Scenes, Genre: firstStr(m.Genre, report.Genre), EraSpec: firstStr(m.EraSpec, report.EraSpec), WorldSetting: firstStr(m.WorldSetting, report.WorldSetting)}
	}
	if kit == nil {
		kit = &AssetKit{
			Name:           firstStr(m.Title, "小说资产库"),
			Summary:        fmt.Sprintf("小说项目《%s》专属资产库", m.Title),
			DefaultStyleID: m.DefaultStyleID,
		}
	}
	if g := firstStr(strings.TrimSpace(body.Genre), m.Genre); g != "" {
		kit.Genre = g
		if m != nil {
			m.Genre = g
		}
	}
	if es := firstStr(strings.TrimSpace(body.EraSpec), m.EraSpec); es != "" {
		kit.EraSpec = es
		if m != nil {
			m.EraSpec = es
		}
	}
	if ws := firstStr(strings.TrimSpace(body.WorldSetting), m.WorldSetting); ws != "" {
		if m != nil {
			m.WorldSetting = ws
		}
		if strings.TrimSpace(kit.Summary) == "" || strings.HasPrefix(strings.TrimSpace(kit.Summary), "小说项目《") {
			kit.Summary = ws
		}
	}

	addedChars, mergedChars, addedProps, addedScenes := mergeScanAssets(kit, body, report != nil)
	saved, err := s.saveAssetKitDocUnlocked(kit)
	if err != nil {
		return nil, err
	}
	m.AssetKitID = saved.ID
	err = saveNovelStudioManifest(projAbs, m)
	if err == nil && report != nil {
		report.ImportedKitID = saved.ID
		var data []byte
		data, err = json.MarshalIndent(report, "", "  ")
		if err == nil {
			err = writeJSONFileAtomic(filepath.Join(projAbs, novelStudioPlanningDir, novelStudioLastScanFile), data)
		}
		if err != nil {
			report.ImportedKitID = ""
			err = errors.Join(err, saveNovelStudioManifest(projAbs, &oldManifest))
		}
	}
	if err != nil {
		if kitID == "" {
			err = errors.Join(err, s.DB.DeleteDocHard(assetKitDocKind, saved.ID))
		} else if before != nil {
			var prev AssetKit
			if json.Unmarshal(before, &prev) == nil {
				_, rollback := s.saveAssetKitDocUnlocked(&prev)
				err = errors.Join(err, rollback)
			}
		}
		return nil, err
	}
	return map[string]any{
		"ok":          true,
		"assetKitId":  saved.ID,
		"addedChars":  addedChars,
		"mergedChars": mergedChars,
		"addedProps":  addedProps,
		"addedScenes": addedScenes,
	}, nil
}

type scanDeleteTarget struct {
	Kind string `json:"kind"` // character | creature | prop | scene
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s *Server) novelStudioAssetScanDelete(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir   string             `json:"dir"`
		Kind  string             `json:"kind"` // character | creature | prop | scene (single)
		ID    string             `json:"id"`
		Name  string             `json:"name"`
		Items []scanDeleteTarget `json:"items"` // optional batch targets
		Block bool               `json:"block"` // also append to linked AssetKit tombstones
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	projAbs, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
	}
	targets := body.Items
	if len(targets) == 0 && (strings.TrimSpace(body.ID) != "" || strings.TrimSpace(body.Name) != "") {
		targets = []scanDeleteTarget{{Kind: body.Kind, ID: body.ID, Name: body.Name}}
	}
	if len(targets) == 0 {
		return nil, bad("缺少要删除的条目 ID 或名称")
	}

	charIDs, charNames := map[string]bool{}, map[string]bool{}
	propIDs, propNames := map[string]bool{}, map[string]bool{}
	sceneIDs, sceneNames := map[string]bool{}, map[string]bool{}
	var blockChars, blockProps, blockScenes []string

	for _, t := range targets {
		k := strings.ToLower(strings.TrimSpace(t.Kind))
		id := strings.TrimSpace(t.ID)
		name := strings.TrimSpace(t.Name)
		if id == "" && name == "" {
			continue
		}
		nk := normEntityKey(name)
		switch k {
		case "character", "creature", "":
			if id != "" {
				charIDs[id] = true
			}
			if nk != "" {
				charNames[nk] = true
				blockChars = append(blockChars, name)
			}
		case "prop":
			if id != "" {
				propIDs[id] = true
			}
			if nk != "" {
				propNames[nk] = true
				blockProps = append(blockProps, name)
			}
		case "scene":
			if id != "" {
				sceneIDs[id] = true
			}
			if nk != "" {
				sceneNames[nk] = true
				blockScenes = append(blockScenes, name)
			}
		default:
			return nil, bad("不支持的资产类型：" + k)
		}
	}

	removedCount := 0
	if rep := loadNovelLastScan(projAbs); rep != nil {
		if len(charIDs) > 0 || len(charNames) > 0 {
			kept := make([]scannedAssetCharacter, 0, len(rep.Characters))
			for _, c := range rep.Characters {
				if (c.ID != "" && charIDs[c.ID]) || (c.Name != "" && charNames[normEntityKey(c.Name)]) {
					removedCount++
					if c.Name != "" {
						blockChars = append(blockChars, c.Name)
					}
					blockChars = append(blockChars, c.Aliases...)
					continue
				}
				kept = append(kept, c)
			}
			rep.Characters = kept
		}
		if len(propIDs) > 0 || len(propNames) > 0 {
			kept := make([]scannedAssetSimple, 0, len(rep.Props))
			for _, pr := range rep.Props {
				if (pr.ID != "" && propIDs[pr.ID]) || (pr.Name != "" && propNames[normEntityKey(pr.Name)]) {
					removedCount++
					if pr.Name != "" {
						blockProps = append(blockProps, pr.Name)
					}
					continue
				}
				kept = append(kept, pr)
			}
			rep.Props = kept
		}
		if len(sceneIDs) > 0 || len(sceneNames) > 0 {
			kept := make([]scannedAssetSimple, 0, len(rep.Scenes))
			for _, sc := range rep.Scenes {
				if (sc.ID != "" && sceneIDs[sc.ID]) || (sc.Name != "" && sceneNames[normEntityKey(sc.Name)]) {
					removedCount++
					if sc.Name != "" {
						blockScenes = append(blockScenes, sc.Name)
					}
					continue
				}
				kept = append(kept, sc)
			}
			rep.Scenes = kept
		}
		if removedCount > 0 {
			saveNovelLastScan(projAbs, rep)
		}
	}

	blocked := false
	if body.Block && (len(blockChars) > 0 || len(blockProps) > 0 || len(blockScenes) > 0) && s.DB != nil {
		if m, _ := loadNovelStudioManifest(projAbs); m != nil && m.AssetKitID != "" {
			s.assetKitMu.Lock()
			kit, kErr := s.loadAssetKitDocUnlocked(m.AssetKitID)
			if kErr == nil && kit != nil {
				if len(blockChars) > 0 {
					kit.Tombstones.Characters = appendTombstone(kit.Tombstones.Characters, blockChars...)
				}
				if len(blockProps) > 0 {
					kit.Tombstones.Props = appendTombstone(kit.Tombstones.Props, blockProps...)
				}
				if len(blockScenes) > 0 {
					kit.Tombstones.Scenes = appendTombstone(kit.Tombstones.Scenes, blockScenes...)
				}
				if _, sErr := s.saveAssetKitDocUnlocked(kit); sErr == nil {
					blocked = true
				}
			}
			s.assetKitMu.Unlock()
		}
	}

	return map[string]any{
		"ok":           true,
		"removed":      removedCount > 0,
		"removedCount": removedCount,
		"blocked":      blocked,
		"tombstones":   s.loadNovelScanTombstones(projAbs),
	}, nil
}

func (s *Server) novelStudioAssetScanTombstonesClear(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir      string `json:"dir"`
		ClearAll bool   `json:"clearAll"`
		Kind     string `json:"kind"` // character | prop | scene
		Name     string `json:"name"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	projAbs, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
	}
	if s.DB == nil {
		return map[string]any{"ok": true, "tombstones": AssetKitTombstones{}}, nil
	}
	m, _ := loadNovelStudioManifest(projAbs)
	if m == nil || m.AssetKitID == "" {
		return map[string]any{"ok": true, "tombstones": AssetKitTombstones{}}, nil
	}
	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	kit, kErr := s.loadAssetKitDocUnlocked(m.AssetKitID)
	if kErr != nil || kit == nil {
		return map[string]any{"ok": true, "tombstones": AssetKitTombstones{}}, nil
	}
	if body.ClearAll || (strings.TrimSpace(body.Kind) == "" && strings.TrimSpace(body.Name) == "") {
		kit.Tombstones = AssetKitTombstones{}
	} else {
		name := strings.TrimSpace(body.Name)
		switch strings.ToLower(strings.TrimSpace(body.Kind)) {
		case "character", "creature", "characters":
			kit.Tombstones.Characters = removeFromTombstone(kit.Tombstones.Characters, name)
		case "prop", "props":
			kit.Tombstones.Props = removeFromTombstone(kit.Tombstones.Props, name)
		case "scene", "scenes":
			kit.Tombstones.Scenes = removeFromTombstone(kit.Tombstones.Scenes, name)
		default:
			return nil, bad("不支持的屏蔽类型：" + body.Kind)
		}
	}
	saved, sErr := s.saveAssetKitDocUnlocked(kit)
	if sErr != nil {
		return nil, sErr
	}
	return map[string]any{"ok": true, "tombstones": saved.Tombstones}, nil
}

func appendUniqueStrings(dst []string, vals ...string) []string {
	seen := make(map[string]bool, len(dst)+len(vals))
	out := make([]string, 0, len(dst)+len(vals))
	for _, v := range dst {
		t := strings.TrimSpace(v)
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	for _, v := range vals {
		t := strings.TrimSpace(v)
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

// novelStudioChaptersMatchAssets determines which scan/kit assets appear in a user-selected set of chapters (#682).
// Works deterministically on both newly scanned assets (chapterKeys) and legacy reports/kits via fast text/outline matching.
func (s *Server) novelStudioChaptersMatchAssets(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir         string   `json:"dir"`
		Adaptation  string   `json:"adaptation"`
		AssetKitID  string   `json:"assetKitId"`
		ChapterKeys []string `json:"chapterKeys"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	projAbs, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
	}
	keys := appendUniqueStrings(nil, body.ChapterKeys...)
	if len(keys) == 0 {
		return map[string]any{
			"ok":            true,
			"chapterKeys":   []string{},
			"chapterTitles": []string{},
			"scan":          map[string]any{"charIds": []string{}, "propIds": []string{}, "sceneIds": []string{}},
			"kit":           map[string]any{"charIds": []string{}, "propIds": []string{}, "sceneIds": []string{}},
		}, nil
	}

	m, _ := loadNovelStudioManifest(projAbs)
	adaptation := firstStr(strings.TrimSpace(body.Adaptation), novelStudioDefaultAdaptation)
	if m != nil {
		adaptation = firstStr(strings.TrimSpace(body.Adaptation), m.ActiveAdaptation, novelStudioDefaultAdaptation)
	}
	adaptRoot := filepath.Join(projAbs, novelStudioAdaptationsDir, adaptation)
	adaptMap, _ := scanAdaptationMap(projAbs, adaptation)
	outline := loadNovelOutline(projAbs)

	selectedKeySet := make(map[string]bool, len(keys))
	selectedTitleSet := make(map[string]bool, len(keys))
	outlineNames := map[string]bool{}
	chapterTitles := make([]string, 0, len(keys))
	var combinedTexts []string

	for _, k := range keys {
		selectedKeySet[k] = true
		t, origBody, _, _, _, rErr := readOriginalChapterText(projAbs, k)
		var adaptText string
		if ex, ok := adaptMap[k]; ok && ex.relPath != "" {
			if abs, _, sErr := safeNovelSubPath(adaptRoot, ex.relPath); sErr == nil {
				if raw, aErr := os.ReadFile(abs); aErr == nil {
					_, _, adaptText = parseSimpleYAMLFrontmatter(string(raw))
				}
			}
		}
		if t == "" {
			if ex, ok := adaptMap[k]; ok && ex.title != "" {
				t = ex.title
			} else if oe, ok := outline[k]; ok && oe.Title != "" {
				t = oe.Title
			}
		}
		if t != "" {
			chapterTitles = append(chapterTitles, t)
			selectedTitleSet[normEntityKey(t)] = true
		} else {
			chapterTitles = append(chapterTitles, k)
		}
		if oe, ok := outline[k]; ok {
			for _, cn := range oe.Characters {
				if nk := normEntityKey(cn); nk != "" {
					outlineNames[nk] = true
				}
			}
		}
		var sb strings.Builder
		if t != "" {
			sb.WriteString(t)
			sb.WriteByte('\n')
		}
		if oe, ok := outline[k]; ok && oe.Summary != "" {
			sb.WriteString(oe.Summary)
			sb.WriteByte('\n')
		}
		if adaptText != "" {
			sb.WriteString(adaptText)
			sb.WriteByte('\n')
		}
		if rErr == nil && origBody != "" {
			sb.WriteString(origBody)
		}
		if sb.Len() > 0 {
			combinedTexts = append(combinedTexts, sb.String())
		}
	}

	containsTerm := func(term string) bool {
		t := strings.TrimSpace(term)
		if t == "" {
			return false
		}
		if outlineNames[normEntityKey(t)] {
			return true
		}
		// Require >=2 runes for plain text substring matching to avoid false positives on 1-char names.
		if len([]rune(t)) < 2 {
			return false
		}
		for _, txt := range combinedTexts {
			if strings.Contains(txt, t) {
				return true
			}
		}
		return false
	}

	matchEntity := func(storedKeys []string, firstChapter, name string, aliases []string) bool {
		for _, sk := range storedKeys {
			if selectedKeySet[sk] {
				return true
			}
		}
		if firstChapter != "" && selectedTitleSet[normEntityKey(firstChapter)] {
			return true
		}
		if containsTerm(name) {
			return true
		}
		for _, al := range aliases {
			if containsTerm(al) {
				return true
			}
		}
		return false
	}

	scanChars, scanProps, scanScenes := []string{}, []string{}, []string{}
	if rep := loadNovelLastScan(projAbs); rep != nil {
		for _, c := range rep.Characters {
			if matchEntity(c.ChapterKeys, c.FirstChapter, c.Name, c.Aliases) {
				scanChars = append(scanChars, c.ID)
			}
		}
		for _, pr := range rep.Props {
			if matchEntity(pr.ChapterKeys, pr.FirstChapter, pr.Name, nil) {
				scanProps = append(scanProps, pr.ID)
			}
		}
		for _, sc := range rep.Scenes {
			if matchEntity(sc.ChapterKeys, sc.FirstChapter, sc.Name, nil) {
				scanScenes = append(scanScenes, sc.ID)
			}
		}
	}

	kitChars, kitProps, kitScenes := []string{}, []string{}, []string{}
	kitID := strings.TrimSpace(body.AssetKitID)
	if kitID == "" && m != nil {
		kitID = strings.TrimSpace(m.AssetKitID)
	}
	if kitID != "" && s.DB != nil {
		s.assetKitMu.Lock()
		kit, kErr := s.loadAssetKitDocUnlocked(kitID)
		s.assetKitMu.Unlock()
		if kErr == nil && kit != nil {
			matches := func(review AssetReview, keys []string, name string, aliases []string) bool {
				for _, key := range keys {
					if selectedKeySet[key] {
						return true
					}
				}
				for key := range selectedKeySet {
					if slices.Contains(review.BlockedChapters, key) || slices.Contains(review.DetachedChapters, key) {
						return false
					}
				}
				return matchEntity(keys, "", name, aliases)
			}
			for _, c := range kit.Characters {
				if matches(c.AssetReview, c.ChapterKeys, c.Name, c.Aliases) {
					kitChars = append(kitChars, c.ID)
				}
			}
			for _, pr := range kit.Props {
				if matches(pr.AssetReview, pr.ChapterKeys, pr.Name, pr.Aliases) {
					kitProps = append(kitProps, pr.ID)
				}
			}
			for _, sc := range kit.Scenes {
				if matches(sc.AssetReview, sc.ChapterKeys, sc.Name, nil) {
					kitScenes = append(kitScenes, sc.ID)
				}
			}
		}
	}

	return map[string]any{
		"ok":            true,
		"chapterKeys":   keys,
		"chapterTitles": chapterTitles,
		"scan": map[string]any{
			"charIds":  scanChars,
			"propIds":  scanProps,
			"sceneIds": scanScenes,
		},
		"kit": map[string]any{
			"charIds":  kitChars,
			"propIds":  kitProps,
			"sceneIds": kitScenes,
		},
	}, nil
}
