package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/providers"
)

type scannedAssetLook struct {
	Label        string `json:"label"`
	Appearance   string `json:"appearance"`
	FirstChapter string `json:"firstChapter,omitempty"`
}

type scannedAssetCharacter struct {
	ID           string             `json:"id"`
	Name         string             `json:"name"`
	Aliases      []string           `json:"aliases,omitempty"`
	Scope        string             `json:"scope"` // core | arc | ephemeral
	RoleTag      string             `json:"roleTag,omitempty"`
	Appearance   string             `json:"appearance"`
	FirstChapter string             `json:"firstChapter,omitempty"`
	AppearCount  int                `json:"appearCount"`
	Looks        []scannedAssetLook `json:"looks,omitempty"`
	MatchedKitID string             `json:"matchedKitId,omitempty"`
	Selected     bool               `json:"selected"`
}

type scannedAssetSimple struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Scope        string `json:"scope"` // core | arc | ephemeral
	Description  string `json:"description"`
	FirstChapter string `json:"firstChapter,omitempty"`
	AppearCount  int    `json:"appearCount"`
	MatchedKitID string `json:"matchedKitId,omitempty"`
	Selected     bool   `json:"selected"`
}

type novelAssetScanReport struct {
	ProjectDir string                  `json:"projectDir"`
	ScopeLabel string                  `json:"scopeLabel"`
	TextSource string                  `json:"textSource"`
	Scanned    int                     `json:"scanned"`
	Total      int                     `json:"total"`
	Characters []scannedAssetCharacter `json:"characters"`
	Props      []scannedAssetSimple    `json:"props"`
	Scenes     []scannedAssetSimple    `json:"scenes"`
	UpdatedAt  string                  `json:"updatedAt"`
}

type novelAssetScanJob struct {
	ID           string                `json:"id"`
	ProjectDir   string                `json:"projectDir"`
	Status       string                `json:"status"` // running | done | stopped | error
	Total        int                   `json:"total"`
	Scanned      int                   `json:"scanned"`
	WindowIdx    int                   `json:"windowIdx"`
	WindowTotal  int                   `json:"windowTotal"`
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

type scanWindowLLMResult struct {
	Characters []struct {
		Name       string   `json:"name"`
		Aliases    []string `json:"aliases"`
		Scope      string   `json:"scope"`
		RoleTag    string   `json:"roleTag"`
		Appearance string   `json:"appearance"`
		LookLabel  string   `json:"lookLabel"`
		LookDesc   string   `json:"lookDesc"`
	} `json:"characters"`
	Props []struct {
		Name        string `json:"name"`
		Scope       string `json:"scope"`
		Description string `json:"description"`
	} `json:"props"`
	Scenes []struct {
		Name        string `json:"name"`
		Scope       string `json:"scope"`
		Description string `json:"description"`
	} `json:"scenes"`
	Chapters []struct {
		Title      string   `json:"title"`
		Summary    string   `json:"summary"`
		Mood       string   `json:"mood"`
		HookScore  int      `json:"hookScore"`
		Characters []string `json:"characters"`
	} `json:"chapters"`
}

func (s *Server) scanNovelAssetWindow(ctx context.Context, modelRef, userPrompt, knownSummary string, batch []scanChapterInput) (*scanWindowLLMResult, error) {
	var userBuf strings.Builder
	if knownSummary != "" {
		userBuf.WriteString("【已识别角色与资产（若出现相同实体请复用原名，别名放到 aliases；如有明显新造型/换装请填 lookLabel 与 lookDesc）】\n")
		userBuf.WriteString(knownSummary + "\n\n")
	}
	for _, ch := range batch {
		txt := strings.TrimSpace(ch.Text)
		r := []rune(txt)
		if len(r) > 5500 {
			txt = string(r[:5500])
		}
		fmt.Fprintf(&userBuf, "=== 章节：%s ===\n%s\n\n", ch.Title, txt)
	}
	sys := `你是资深漫剧资产统筹与总编剧。请通读给定连续章节，提取用于跨章漫画定妆的角色、关键道具和核心场景，并为每章写 1 句梗概。
只输出严格 JSON（不要 Markdown 代码块，字符串内对话用中文「」）：
{
  "characters": [{"name":"主名","aliases":["别名"],"scope":"core|arc|ephemeral","roleTag":"定位如主角/师父/反派","appearance":"40-80字外貌年龄发型穿搭气质","lookLabel":"可选新造型名","lookDesc":"可选新造型穿搭"}],
  "props": [{"name":"道具名","scope":"core|arc|ephemeral","description":"30-60字材质外观特征"}],
  "scenes": [{"name":"场景名","scope":"core|arc|ephemeral","description":"40-70字无人空镜环境光照建筑"}],
  "chapters": [{"title":"原章名","summary":"1句话≤45字梗概","mood":"氛围词","hookScore":3,"characters":["出场主名"]}]
}
分级标准：
- core：主角或贯穿全书的核心配角/道具/场景
- arc：本卷/本篇重要人物（如阶段性导师、对手）
- ephemeral：仅过场露面的龙套路人/一次性杂物
严格一角一卡，不要把多人合并到一个角色；场景必须是无人空镜描述。`
	if strings.TrimSpace(userPrompt) != "" {
		sys += "\n【用户额外要求】" + strings.TrimSpace(userPrompt)
	}

	callCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	res, err := s.executeHostChatWithJSONFallback(callCtx, hostChatRequest{
		ModelRef:   strings.TrimSpace(modelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sys,
		Messages:   []providers.ChatMessage{{Role: "user", Content: userBuf.String()}},
		JSONMode:   true,
		MaxTokens:  4096,
	})
	if err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(asString(res["text"]))
	if i := strings.IndexByte(raw, '{'); i >= 0 {
		if j := strings.LastIndexByte(raw, '}'); j > i {
			raw = raw[i : j+1]
		}
	}
	var parsed scanWindowLLMResult
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, err
	}
	return &parsed, nil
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
		Dir         string   `json:"dir"`
		Scope       string   `json:"scope"` // book | volume | range
		VolumeDir   string   `json:"volumeDir"`
		ChapterKeys []string `json:"chapterKeys"`
		TextSource  string   `json:"textSource"` // adaptation_first | original_only
		UserPrompt  string   `json:"userPrompt"`
		ModelRef    string   `json:"modelRef"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	projAbs, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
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
	// Safety cap: max 120 chapters per single scan run.
	if len(chosen) > 120 {
		chosen = chosen[:120]
		scopeLabel += "（前 120 章）"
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

	// Group chapters into rolling windows (~2-3 chapters or <= 11,000 runes).
	var windows [][]NovelStudioChapterNode
	var cur []NovelStudioChapterNode
	curRunes := 0
	for _, ch := range chosen {
		est := ch.RuneCount
		if est <= 0 {
			est = 2500
		}
		if len(cur) > 0 && (len(cur) >= 3 || curRunes+est > 11000) {
			windows = append(windows, cur)
			cur = nil
			curRunes = 0
		}
		cur = append(cur, ch)
		curRunes += est
	}
	if len(cur) > 0 {
		windows = append(windows, cur)
	}

	ctx, cancel := context.WithCancel(context.Background())
	now := time.Now().UTC().Format(time.RFC3339)
	job := &novelAssetScanJob{
		ID:          "nsc_" + newShortID(),
		ProjectDir:  projAbs,
		Status:      "running",
		Total:       len(chosen),
		WindowTotal: len(windows),
		StartedAt:   now,
		UpdatedAt:   now,
		cancel:      cancel,
	}
	novelScanMu.Lock()
	novelScanJobs[job.ID] = job
	novelScanMu.Unlock()

	go func() {
		defer cancel()
		charList := []*scannedAssetCharacter{}
		charByKey := map[string]*scannedAssetCharacter{}
		propMap := map[string]*scannedAssetSimple{}
		sceneMap := map[string]*scannedAssetSimple{}
		outline := loadNovelOutline(projAbs)
		adaptRoot := filepath.Join(projAbs, novelStudioAdaptationsDir, adaptation)

		buildKnownSummary := func() string {
			var lines []string
			for i, c := range charList {
				if i >= 28 {
					break
				}
				lines = append(lines, fmt.Sprintf("角色:%s(%s) 别名:%s", c.Name, c.Scope, strings.Join(c.Aliases, "/")))
			}
			return strings.Join(lines, "；")
		}

		mergeResult := func(res *scanWindowLLMResult, inputs []scanChapterInput) {
			if res == nil {
				return
			}
			firstChTitle := ""
			if len(inputs) > 0 {
				firstChTitle = inputs[0].Title
			}
			for _, rc := range res.Characters {
				name := strings.TrimSpace(rc.Name)
				if name == "" || tombChars[normEntityKey(name)] {
					continue
				}
				sc := normalizeBatchAssetScope(rc.Scope, "arc")
				var target *scannedAssetCharacter
				if ex, ok := charByKey[normEntityKey(name)]; ok {
					target = ex
				} else {
					for _, al := range rc.Aliases {
						if ex, ok := charByKey[normEntityKey(al)]; ok {
							target = ex
							break
						}
					}
				}
				if target == nil {
					target = &scannedAssetCharacter{
						ID:           "sc_" + newShortID(),
						Name:         name,
						Scope:        sc,
						RoleTag:      strings.TrimSpace(rc.RoleTag),
						Appearance:   strings.TrimSpace(rc.Appearance),
						FirstChapter: firstChTitle,
						AppearCount:  1,
						Selected:     sc == "core" || sc == "arc",
					}
					if existingKit != nil {
						for _, kc := range existingKit.Characters {
							if normEntityKey(kc.Name) == normEntityKey(name) {
								target.MatchedKitID = kc.ID
								break
							}
						}
					}
					charList = append(charList, target)
					charByKey[normEntityKey(name)] = target
				} else {
					target.AppearCount++
					if scopeRank(sc) > scopeRank(target.Scope) {
						target.Scope = sc
						target.Selected = sc == "core" || sc == "arc"
					}
					if len(strings.TrimSpace(rc.Appearance)) > len(target.Appearance) {
						target.Appearance = strings.TrimSpace(rc.Appearance)
					}
					if normEntityKey(name) != normEntityKey(target.Name) {
						rc.Aliases = append(rc.Aliases, name)
					}
				}
				for _, al := range rc.Aliases {
					al = strings.TrimSpace(al)
					ak := normEntityKey(al)
					if al == "" || ak == normEntityKey(target.Name) {
						continue
					}
					charByKey[ak] = target
					dup := false
					for _, e := range target.Aliases {
						if normEntityKey(e) == ak {
							dup = true
							break
						}
					}
					if !dup {
						target.Aliases = append(target.Aliases, al)
					}
				}
				if ll := strings.TrimSpace(rc.LookLabel); ll != "" && strings.TrimSpace(rc.LookDesc) != "" {
					dup := false
					for _, lk := range target.Looks {
						if normEntityKey(lk.Label) == normEntityKey(ll) {
							dup = true
							break
						}
					}
					if !dup {
						target.Looks = append(target.Looks, scannedAssetLook{Label: ll, Appearance: strings.TrimSpace(rc.LookDesc), FirstChapter: firstChTitle})
					}
				}
			}
			for _, rp := range res.Props {
				name := strings.TrimSpace(rp.Name)
				nk := normEntityKey(name)
				if name == "" || tombProps[nk] {
					continue
				}
				sc := normalizeBatchAssetScope(rp.Scope, "arc")
				if ex, ok := propMap[nk]; ok {
					ex.AppearCount++
					if scopeRank(sc) > scopeRank(ex.Scope) {
						ex.Scope = sc
						ex.Selected = sc == "core" || sc == "arc"
					}
					if len(rp.Description) > len(ex.Description) {
						ex.Description = strings.TrimSpace(rp.Description)
					}
				} else {
					propMap[nk] = &scannedAssetSimple{
						ID:           "sp_" + newShortID(),
						Name:         name,
						Scope:        sc,
						Description:  strings.TrimSpace(rp.Description),
						FirstChapter: firstChTitle,
						AppearCount:  1,
						Selected:     sc == "core" || sc == "arc",
					}
				}
			}
			for _, rs := range res.Scenes {
				name := strings.TrimSpace(rs.Name)
				nk := normEntityKey(name)
				if name == "" || tombScenes[nk] {
					continue
				}
				sc := normalizeBatchAssetScope(rs.Scope, "arc")
				if ex, ok := sceneMap[nk]; ok {
					ex.AppearCount++
					if scopeRank(sc) > scopeRank(ex.Scope) {
						ex.Scope = sc
						ex.Selected = sc == "core" || sc == "arc"
					}
					if len(rs.Description) > len(ex.Description) {
						ex.Description = strings.TrimSpace(rs.Description)
					}
				} else {
					sceneMap[nk] = &scannedAssetSimple{
						ID:           "ss_" + newShortID(),
						Name:         name,
						Scope:        sc,
						Description:  strings.TrimSpace(rs.Description),
						FirstChapter: firstChTitle,
						AppearCount:  1,
						Selected:     sc == "core" || sc == "arc",
					}
				}
			}
			for i, oc := range res.Chapters {
				var matchedKey string
				if i < len(inputs) {
					matchedKey = inputs[i].Key
				}
				for _, in := range inputs {
					if normEntityKey(in.Title) == normEntityKey(oc.Title) {
						matchedKey = in.Key
						break
					}
				}
				if matchedKey != "" && strings.TrimSpace(oc.Summary) != "" {
					hs := oc.HookScore
					if hs < 1 {
						hs = 1
					}
					if hs > 5 {
						hs = 5
					}
					outline[matchedKey] = NovelOutlineEntry{
						ChapterKey: matchedKey,
						Title:      firstStr(oc.Title, matchedKey),
						Summary:    strings.TrimSpace(oc.Summary),
						Mood:       strings.TrimSpace(oc.Mood),
						HookScore:  hs,
						Characters: oc.Characters,
						UpdatedAt:  time.Now().UTC().Format(time.RFC3339),
					}
				}
			}
		}

		snapshotReport := func(scanned int) *novelAssetScanReport {
			chars := make([]scannedAssetCharacter, 0, len(charList))
			for _, c := range charList {
				chars = append(chars, *c)
			}
			sort.Slice(chars, func(i, j int) bool {
				if scopeRank(chars[i].Scope) != scopeRank(chars[j].Scope) {
					return scopeRank(chars[i].Scope) > scopeRank(chars[j].Scope)
				}
				return chars[i].AppearCount > chars[j].AppearCount
			})
			props := make([]scannedAssetSimple, 0, len(propMap))
			for _, p := range propMap {
				props = append(props, *p)
			}
			sort.Slice(props, func(i, j int) bool { return props[i].AppearCount > props[j].AppearCount })
			scenes := make([]scannedAssetSimple, 0, len(sceneMap))
			for _, sc := range sceneMap {
				scenes = append(scenes, *sc)
			}
			sort.Slice(scenes, func(i, j int) bool { return scenes[i].AppearCount > scenes[j].AppearCount })
			return &novelAssetScanReport{
				ProjectDir: projAbs,
				ScopeLabel: scopeLabel,
				TextSource: textSource,
				Scanned:    scanned,
				Total:      len(chosen),
				Characters: chars,
				Props:      props,
				Scenes:     scenes,
				UpdatedAt:  time.Now().UTC().Format(time.RFC3339),
			}
		}

		var runWithBisect func(inputs []scanChapterInput) error
		runWithBisect = func(inputs []scanChapterInput) error {
			res, wErr := s.scanNovelAssetWindow(ctx, body.ModelRef, body.UserPrompt, buildKnownSummary(), inputs)
			if wErr == nil {
				mergeResult(res, inputs)
				return nil
			}
			if len(inputs) <= 1 || ctx.Err() != nil {
				return wErr
			}
			mid := len(inputs) / 2
			err1 := runWithBisect(inputs[:mid])
			err2 := runWithBisect(inputs[mid:])
			if err1 != nil {
				return err1
			}
			return err2
		}

		scanned := 0
		for wi, win := range windows {
			if ctx.Err() != nil {
				rep := snapshotReport(scanned)
				saveNovelLastScan(projAbs, rep)
				_ = saveNovelOutline(projAbs, outline)
				novelScanMu.Lock()
				job.Status = "stopped"
				job.Report = rep
				job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
				novelScanMu.Unlock()
				return
			}
			var inputs []scanChapterInput
			for _, ch := range win {
				var txt string
				if textSource == "adaptation_first" && ch.HasAdaptation && ch.AdaptationPath != "" {
					if abs, _, sErr := safeNovelSubPath(adaptRoot, ch.AdaptationPath); sErr == nil {
						if raw, rErr := os.ReadFile(abs); rErr == nil {
							_, _, txt = parseSimpleYAMLFrontmatter(string(raw))
						}
					}
				}
				if strings.TrimSpace(txt) == "" {
					_, origBody, _, _, _, rErr := readOriginalChapterText(projAbs, ch.Key)
					if rErr == nil {
						txt = origBody
					}
				}
				inputs = append(inputs, scanChapterInput{Key: ch.Key, Title: ch.Title, Text: txt})
			}

			lbl := win[0].Title
			if len(win) > 1 {
				lbl = fmt.Sprintf("%s ~ %s", win[0].Title, win[len(win)-1].Title)
			}
			novelScanMu.Lock()
			job.WindowIdx = wi + 1
			job.CurrentLabel = lbl
			job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			novelScanMu.Unlock()

			wErr := runWithBisect(inputs)
			scanned += len(win)
			rep := snapshotReport(scanned)
			saveNovelLastScan(projAbs, rep)
			_ = saveNovelOutline(projAbs, outline)

			novelScanMu.Lock()
			job.Scanned = scanned
			job.FoundChars = len(charList)
			job.Report = rep
			if wErr != nil {
				job.LastError = wErr.Error()
			}
			job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			novelScanMu.Unlock()
		}

		finalRep := snapshotReport(scanned)
		saveNovelLastScan(projAbs, finalRep)
		_ = saveNovelOutline(projAbs, outline)
		novelScanMu.Lock()
		if job.Status == "running" {
			job.Status = "done"
			job.CurrentLabel = ""
			job.Report = finalRep
			job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		}
		novelScanMu.Unlock()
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
	}
	_ = decode(r, &body)
	novelScanMu.Lock()
	defer novelScanMu.Unlock()
	if j, ok := novelScanJobs[strings.TrimSpace(body.JobID)]; ok && j.cancel != nil {
		j.cancel()
		j.Status = "stopped"
		j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		return map[string]any{"ok": true}, nil
	}
	return map[string]any{"ok": false}, nil
}

func (s *Server) novelStudioAssetScanLast(_ http.ResponseWriter, r *http.Request) (any, error) {
	projAbs, err := s.activeNovelProjectDir(r.URL.Query().Get("dir"))
	if err != nil {
		return nil, err
	}
	return map[string]any{"report": loadNovelLastScan(projAbs)}, nil
}

func (s *Server) novelStudioAssetScanApply(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir        string                  `json:"dir"`
		AssetKitID string                  `json:"assetKitId"`
		Characters []scannedAssetCharacter `json:"characters"`
		Props      []scannedAssetSimple    `json:"props"`
		Scenes     []scannedAssetSimple    `json:"scenes"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	projAbs, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
	}
	m, _ := loadNovelStudioManifest(projAbs)
	kitID := firstStr(strings.TrimSpace(body.AssetKitID), m.AssetKitID)
	if s.DB == nil {
		return nil, bad("数据库未就绪")
	}

	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	var kit *AssetKit
	if kitID != "" {
		kit, _ = s.loadAssetKitDocUnlocked(kitID)
	}
	if kit == nil {
		kit = &AssetKit{
			Name:           firstStr(m.Title, "小说资产库"),
			Summary:        fmt.Sprintf("小说项目《%s》专属资产库", m.Title),
			DefaultStyleID: m.DefaultStyleID,
		}
	}

	addedChars, mergedChars, addedProps, addedScenes := 0, 0, 0, 0
	for _, sc := range body.Characters {
		if !sc.Selected || strings.TrimSpace(sc.Name) == "" {
			continue
		}
		nk := normEntityKey(sc.Name)
		var existing *NovelCharacter
		for i := range kit.Characters {
			c := &kit.Characters[i]
			if (sc.MatchedKitID != "" && c.ID == sc.MatchedKitID) || normEntityKey(c.Name) == nk {
				existing = c
				break
			}
			for _, al := range c.Aliases {
				if normEntityKey(al) == nk {
					existing = c
					break
				}
			}
			if existing != nil {
				break
			}
		}
		if existing != nil {
			mergedChars++
			for _, al := range sc.Aliases {
				al = strings.TrimSpace(al)
				if al == "" || normEntityKey(al) == normEntityKey(existing.Name) {
					continue
				}
				dup := false
				for _, e := range existing.Aliases {
					if normEntityKey(e) == normEntityKey(al) {
						dup = true
						break
					}
				}
				if !dup {
					existing.Aliases = append(existing.Aliases, al)
				}
			}
			if len(sc.Appearance) > len(existing.Appearance) {
				existing.Appearance = sc.Appearance
			}
			for _, lk := range sc.Looks {
				dup := false
				for _, el := range existing.Looks {
					if normEntityKey(el.Label) == normEntityKey(lk.Label) {
						dup = true
						break
					}
				}
				if !dup {
					existing.Looks = append(existing.Looks, NovelCharacterLook{
						ID:         "look_" + newShortID(),
						Label:      lk.Label,
						Appearance: lk.Appearance,
						StyleID:    kit.DefaultStyleID,
					})
				}
			}
		} else {
			addedChars++
			defLookID := "look_" + newShortID()
			looks := []NovelCharacterLook{{
				ID:         defLookID,
				Label:      "默认常态",
				Appearance: sc.Appearance,
				StyleID:    kit.DefaultStyleID,
			}}
			for _, lk := range sc.Looks {
				looks = append(looks, NovelCharacterLook{
					ID:         "look_" + newShortID(),
					Label:      lk.Label,
					Appearance: lk.Appearance,
					StyleID:    kit.DefaultStyleID,
				})
			}
			kit.Characters = append(kit.Characters, NovelCharacter{
				ID:           "char_" + newShortID(),
				Name:         strings.TrimSpace(sc.Name),
				Aliases:      sc.Aliases,
				RoleTag:      sc.RoleTag,
				Appearance:   sc.Appearance,
				ActiveLookID: defLookID,
				Looks:        looks,
			})
		}
	}

	for _, sp := range body.Props {
		if !sp.Selected || strings.TrimSpace(sp.Name) == "" {
			continue
		}
		dup := false
		for _, ep := range kit.Props {
			if normEntityKey(ep.Name) == normEntityKey(sp.Name) {
				dup = true
				break
			}
		}
		if !dup {
			addedProps++
			kit.Props = append(kit.Props, NovelProp{
				ID:          "prop_" + newShortID(),
				Name:        strings.TrimSpace(sp.Name),
				Description: sp.Description,
				StyleID:     kit.DefaultStyleID,
			})
		}
	}

	for _, ss := range body.Scenes {
		if !ss.Selected || strings.TrimSpace(ss.Name) == "" {
			continue
		}
		dup := false
		for _, es := range kit.Scenes {
			if normEntityKey(es.Name) == normEntityKey(ss.Name) {
				dup = true
				break
			}
		}
		if !dup {
			addedScenes++
			kit.Scenes = append(kit.Scenes, NovelScene{
				ID:          "scene_" + newShortID(),
				Name:        strings.TrimSpace(ss.Name),
				Description: ss.Description,
			})
		}
	}

	saved, err := s.saveAssetKitDocUnlocked(kit)
	if err != nil {
		return nil, err
	}
	if m != nil && m.AssetKitID != saved.ID {
		m.AssetKitID = saved.ID
		_ = saveNovelStudioManifest(projAbs, m)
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
