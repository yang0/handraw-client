package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yang0/handraw-client/internal/providers"
)

const (
	novelStudioScanCacheFile = "scan_cache.json"
	scanConcurrency          = 4
	scanMaxChaptersPerRun    = 200
	scanMaxWindowChapters    = 4
	scanMaxWindowRunes       = 18000
	scanCacheMaxEntries      = 400
)

type scanExtractLookClue struct {
	Label     string `json:"label"`
	PeriodTag string `json:"periodTag,omitempty"`
	Clues     string `json:"clues"`
}

type scanExtractEntity struct {
	Name      string                `json:"name"`
	Aliases   []string              `json:"aliases,omitempty"`
	Scope     string                `json:"scope"`
	RoleTag   string                `json:"roleTag,omitempty"`
	Clues     string                `json:"clues,omitempty"`
	LookClues []scanExtractLookClue `json:"lookClues,omitempty"`
}

type scanExtractSimple struct {
	Name  string `json:"name"`
	Scope string `json:"scope"`
	Clues string `json:"clues,omitempty"`
}

type scanExtractChapter struct {
	Title      string   `json:"title"`
	Summary    string   `json:"summary"`
	Mood       string   `json:"mood,omitempty"`
	HookScore  int      `json:"hookScore,omitempty"`
	Characters []string `json:"characters,omitempty"`
}

type scanExtractWorld struct {
	Genre        string `json:"genre,omitempty"`
	EraSpec      string `json:"eraSpec,omitempty"`
	WorldSetting string `json:"worldSetting,omitempty"`
}

type scanExtractWindowResult struct {
	World      *scanExtractWorld    `json:"world,omitempty"`
	Characters []scanExtractEntity  `json:"characters,omitempty"`
	Creatures  []scanExtractEntity  `json:"creatures,omitempty"`
	Props      []scanExtractSimple  `json:"props,omitempty"`
	Scenes     []scanExtractSimple  `json:"scenes,omitempty"`
	Chapters   []scanExtractChapter `json:"chapters,omitempty"`
	CachedAt   string               `json:"cachedAt,omitempty"`
}

func computeScanWindows(chosen []NovelStudioChapterNode) [][]NovelStudioChapterNode {
	var windows [][]NovelStudioChapterNode
	var cur []NovelStudioChapterNode
	curRunes := 0
	for _, ch := range chosen {
		est := ch.RuneCount
		if est <= 0 {
			est = 2500
		}
		if len(cur) > 0 && (len(cur) >= scanMaxWindowChapters || curRunes+est > scanMaxWindowRunes) {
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
	return windows
}

func buildScanWindowCacheKey(textSource, userPrompt string, inputs []scanChapterInput) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "v2|%s|%s|", strings.TrimSpace(textSource), strings.TrimSpace(userPrompt))
	for _, in := range inputs {
		sum := sha256.Sum256([]byte(in.Text))
		_, _ = fmt.Fprintf(h, "%s:%x;", in.Key, sum[:8])
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

func loadNovelScanCache(projectAbs string) map[string]scanExtractWindowResult {
	out := map[string]scanExtractWindowResult{}
	raw, err := os.ReadFile(filepath.Join(projectAbs, novelStudioPlanningDir, novelStudioScanCacheFile))
	if err != nil {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	return out
}

func saveNovelScanCache(projectAbs string, cache map[string]scanExtractWindowResult) {
	if len(cache) > scanCacheMaxEntries {
		// Evict oldest arbitrary excess to keep cache compact.
		for k := range cache {
			delete(cache, k)
			if len(cache) <= scanCacheMaxEntries-40 {
				break
			}
		}
	}
	dir := filepath.Join(projectAbs, novelStudioPlanningDir)
	_ = os.MkdirAll(dir, 0o755)
	if raw, err := json.Marshal(cache); err == nil {
		_ = os.WriteFile(filepath.Join(dir, novelStudioScanCacheFile), raw, 0o644)
	}
}

func extractJSONObject(raw string) string {
	s := strings.TrimSpace(raw)
	if i := strings.IndexByte(s, '{'); i >= 0 {
		if j := strings.LastIndexByte(s, '}'); j > i {
			return s[i : j+1]
		}
	}
	return s
}

func appendUniqueClue(dst *[]string, clue string, maxItems int) {
	c := strings.TrimSpace(clue)
	if c == "" || len(*dst) >= maxItems {
		return
	}
	nk := normEntityKey(c)
	for _, ex := range *dst {
		if normEntityKey(ex) == nk || strings.Contains(normEntityKey(ex), nk) {
			return
		}
	}
	*dst = append(*dst, c)
}

func joinClues(clues []string, maxRunes int) string {
	s := strings.Join(clues, "；")
	if maxRunes > 0 && utf8.RuneCountInString(s) > maxRunes {
		return string([]rune(s)[:maxRunes])
	}
	return s
}

// Phase 1 (Map): fast lightweight extraction of names + ultra-short raw clues (no long concept-art prose).
func (s *Server) scanNovelAssetExtractWindow(ctx context.Context, modelRef, bookTitle, eraSpec, worldSetting, userPrompt string, needWorld bool, batch []scanChapterInput) (*scanExtractWindowResult, error) {
	var userBuf strings.Builder
	if strings.TrimSpace(bookTitle) != "" {
		fmt.Fprintf(&userBuf, "【作品名】《%s》\n", strings.TrimSpace(bookTitle))
	}
	if strings.TrimSpace(eraSpec) != "" {
		fmt.Fprintf(&userBuf, "【时代基准】%s\n", strings.TrimSpace(eraSpec))
	}
	if strings.TrimSpace(worldSetting) != "" {
		fmt.Fprintf(&userBuf, "【世界观】%s\n", strings.TrimSpace(worldSetting))
	}
	userBuf.WriteString("\n")
	for _, ch := range batch {
		txt := strings.TrimSpace(ch.Text)
		r := []rune(txt)
		if len(r) > 5000 {
			txt = string(r[:5000])
		}
		fmt.Fprintf(&userBuf, "=== %s ===\n%s\n\n", ch.Title, txt)
	}
	worldField := ""
	if needWorld {
		worldField = `  "world": {"genre":"题材如古代修仙/现代都市","eraSpec":"35-70字具象时代与服制建筑材质基准","worldSetting":"50-100字世界观基调、地理氛围与视觉禁忌"},` + "\n"
	}
	sys := `你是高效的小说资产索引员。请快速通读章节，**只提取实体名单与极简原文线索**（不要写长篇美术扩写，扩写留给下一阶段），并为每章写 1 句梗概。
要求：
1. 绝不遗漏非人生物（战斗妖兽、灵兽、坐骑、拉车巨兽、怪物、灵虫、傀儡等，如沙虫兽、狻狼兽、巨龟），全部放入 ` + "`creatures`" + `，不要漏掉或塞进 ` + "`props`" + `。
2. 同一角色/妖兽有跨时期、明显换装或变身时，放进 ` + "`lookClues`" + `；沾灰、血迹、手持武器、流泪等临时微状态不要建造型。
3. 每条 ` + "`clues`" + ` 保持极短（≤ 40 字），只摘原文出现的外貌/服饰/体型/颜色/材质关键词，没有就留空。
4. 分级：` + "`core`" + `（主角/核心）、` + "`arc`" + `（本篇重要人物/主要妖兽/关键坐骑/重要法宝场景）、` + "`ephemeral`" + `（过场龙套/一次性杂物）。
5. 严格一角一卡、一兽一卡；不要输出 Markdown 代码块，只输出严格 JSON：
{
` + worldField + `  "characters": [{"name":"主名","aliases":["别名"],"scope":"core|arc|ephemeral","roleTag":"定位","clues":"≤40字原文线索","lookClues":[{"label":"造型名","periodTag":"时期","clues":"≤35字线索"}]}],
  "creatures": [{"name":"主名","aliases":[],"scope":"core|arc|ephemeral","roleTag":"妖兽|灵兽|坐骑|怪物|灵虫|傀儡","clues":"≤40字原文线索","lookClues":[]}],
  "props": [{"name":"道具名","scope":"core|arc|ephemeral","clues":"≤30字原文线索"}],
  "scenes": [{"name":"场景名","scope":"core|arc|ephemeral","clues":"≤35字原文线索"}],
  "chapters": [{"title":"原章名","summary":"≤40字梗概","mood":"氛围","hookScore":3,"characters":["出场主名"]}]
}`
	if strings.TrimSpace(userPrompt) != "" {
		sys += "\n【用户额外要求】" + strings.TrimSpace(userPrompt)
	}

	callCtx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	res, err := s.executeHostChatWithJSONFallback(callCtx, hostChatRequest{
		ModelRef:   strings.TrimSpace(modelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sys,
		Messages:   []providers.ChatMessage{{Role: "user", Content: userBuf.String()}},
		JSONMode:   true,
		MaxTokens:  2800,
	})
	if err != nil {
		return nil, err
	}
	var parsed scanExtractWindowResult
	if err := json.Unmarshal([]byte(extractJSONObject(asString(res["text"]))), &parsed); err != nil {
		return nil, err
	}
	parsed.CachedAt = time.Now().UTC().Format(time.RFC3339)
	return &parsed, nil
}

type designCharInput struct {
	ID         string                `json:"id"`
	Name       string                `json:"name"`
	EntityKind string                `json:"entityKind"` // character | creature
	RoleTag    string                `json:"roleTag,omitempty"`
	Aliases    []string              `json:"aliases,omitempty"`
	Clues      string                `json:"clues,omitempty"`
	Looks      []scanExtractLookClue `json:"looks,omitempty"`
}

type designSimpleInput struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Clues string `json:"clues,omitempty"`
}

type designBatchOutput struct {
	Characters []struct {
		ID           string `json:"id"`
		BaseFeatures string `json:"baseFeatures"`
		Appearance   string `json:"appearance"`
		Looks        []struct {
			Label      string `json:"label"`
			PeriodTag  string `json:"periodTag,omitempty"`
			Appearance string `json:"appearance"`
		} `json:"looks,omitempty"`
	} `json:"characters,omitempty"`
	Props []struct {
		ID          string `json:"id"`
		Description string `json:"description"`
	} `json:"props,omitempty"`
	Scenes []struct {
		ID          string `json:"id"`
		Description string `json:"description"`
	} `json:"scenes,omitempty"`
}

// Phase 2 (Reduce/Design): synthesize full concept-art descriptions once per deduplicated core/arc entity.
func (s *Server) synthesizeAssetCharBatch(ctx context.Context, modelRef, bookTitle, eraSpec, worldSetting, userPrompt string, items []designCharInput) (*designBatchOutput, error) {
	payload, _ := json.Marshal(items)
	var userBuf strings.Builder
	if strings.TrimSpace(bookTitle) != "" {
		fmt.Fprintf(&userBuf, "【作品名】《%s》\n", strings.TrimSpace(bookTitle))
	}
	if strings.TrimSpace(eraSpec) != "" {
		fmt.Fprintf(&userBuf, "【全局时代与服制建筑基准（必须严格遵守，严禁古今串台）】%s\n", strings.TrimSpace(eraSpec))
	}
	if strings.TrimSpace(worldSetting) != "" {
		fmt.Fprintf(&userBuf, "【全局世界观与视觉氛围】%s\n", strings.TrimSpace(worldSetting))
	}
	fmt.Fprintf(&userBuf, "\n请为以下 %d 个角色/生物生成完整可绘概念美术设计（严格保留原 id）：\n%s", len(items), string(payload))

	sys := `你是资深漫剧概念美术总监。根据给定【全局时代与服制建筑基准】和每个实体的跨章原文线索，输出可直接交给 AI 绘图模型使用的完整视觉定妆描述。
原则：
1. 原著 clues 中写明的特征必须严格保留；线索缺失的部分必须结合时代背景、身份、年龄/阶层与性格**主动补全**，绝不敷衍。
2. **每条描述必须自带明确时代/题材归属**（如「中国古代修仙界」「现代都市」），确保单看描述绝不会分不清古今；严禁违背时代的现代元素（如古风禁西装/拉链/牛仔/运动鞋）。
3. 人物（entityKind=character）：` + "`baseFeatures`" + ` 25–45 字（跨造型恒定骨相五官/肤色/疤痕）；` + "`appearance`" + ` 70–130 字（时代归属 + 年龄五官神态 + 发型发饰冠帽 + 完整服饰层次/面料/主辅配色/鞋履 + 体型气质）。
4. 生物（entityKind=creature）：` + "`baseFeatures`" + ` 20–40 字（恒定核心生物特征）；` + "`appearance`" + ` 70–120 字（时代题材风格 + 与成人对比的体型比例 + 物种轮廓 + 头/口器/眼/角/獠牙 + 表皮甲壳鳞片配色 + 肢节/鞍具/灵纹光效）。
5. 若输入包含 ` + "`looks`" + `，逐一保留 ` + "`label`" + `/` + "`periodTag`" + ` 并补全 70–130 字完整 ` + "`appearance`" + `。
只输出严格 JSON（不要 Markdown 代码块）：
{"characters":[{"id":"...","baseFeatures":"...","appearance":"...","looks":[{"label":"...","periodTag":"...","appearance":"..."}]}]}`
	if strings.TrimSpace(userPrompt) != "" {
		sys += "\n【用户额外要求】" + strings.TrimSpace(userPrompt)
	}

	callCtx, cancel := context.WithTimeout(ctx, 95*time.Second)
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
	var out designBatchOutput
	if err := json.Unmarshal([]byte(extractJSONObject(asString(res["text"]))), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *Server) synthesizeAssetSimpleBatch(ctx context.Context, modelRef, bookTitle, eraSpec, worldSetting, userPrompt string, props, scenes []designSimpleInput) (*designBatchOutput, error) {
	payload, _ := json.Marshal(map[string]any{"props": props, "scenes": scenes})
	var userBuf strings.Builder
	if strings.TrimSpace(bookTitle) != "" {
		fmt.Fprintf(&userBuf, "【作品名】《%s》\n", strings.TrimSpace(bookTitle))
	}
	if strings.TrimSpace(eraSpec) != "" {
		fmt.Fprintf(&userBuf, "【全局时代与服制建筑基准（必须严格遵守，严禁古今串台）】%s\n", strings.TrimSpace(eraSpec))
	}
	if strings.TrimSpace(worldSetting) != "" {
		fmt.Fprintf(&userBuf, "【全局世界观与视觉氛围】%s\n", strings.TrimSpace(worldSetting))
	}
	fmt.Fprintf(&userBuf, "\n请为以下道具与场景生成完整可绘设计（严格保留原 id）：\n%s", string(payload))

	sys := `你是资深漫剧概念美术总监。根据【全局时代与服制建筑基准】和原文线索，为每个道具和场景补全完整可绘的视觉描述。
1. 原著线索严格保留，缺失部分按时代背景合理补全；每条描述必须自带明确时代/材质归属，严禁古今串台。
2. 道具（props）：45–90 字（时代材质归属 + 尺寸形态与结构部件 + 材质肌理光泽/做旧 + 配色与符文雕花细节）。
3. 场景（scenes）：60–110 字**无人空镜**（时代地域建筑风格 + 前中远景空间格局与标志物 + 材质纹理与陈设细节 + 天气/光线方向/主色调与氛围）。
只输出严格 JSON（不要 Markdown 代码块）：
{"props":[{"id":"...","description":"..."}],"scenes":[{"id":"...","description":"..."}]}`
	if strings.TrimSpace(userPrompt) != "" {
		sys += "\n【用户额外要求】" + strings.TrimSpace(userPrompt)
	}

	callCtx, cancel := context.WithTimeout(ctx, 85*time.Second)
	defer cancel()
	res, err := s.executeHostChatWithJSONFallback(callCtx, hostChatRequest{
		ModelRef:   strings.TrimSpace(modelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sys,
		Messages:   []providers.ChatMessage{{Role: "user", Content: userBuf.String()}},
		JSONMode:   true,
		MaxTokens:  3200,
	})
	if err != nil {
		return nil, err
	}
	var out designBatchOutput
	if err := json.Unmarshal([]byte(extractJSONObject(asString(res["text"]))), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

type twoPhaseScanParams struct {
	projAbs      string
	adaptation   string
	scopeLabel   string
	textSource   string
	userPrompt   string
	designModel  string
	fastModel    string
	bookTitle    string
	initGenre    string
	initEra      string
	initWorld    string
	manifest     *NovelStudioManifest
	existingKit  *AssetKit
	tombChars    map[string]bool
	tombProps    map[string]bool
	tombScenes   map[string]bool
	windows      [][]NovelStudioChapterNode
	totalChs     int
	job          *novelAssetScanJob
}

func (s *Server) runTwoPhaseAssetScan(ctx context.Context, p twoPhaseScanParams) {
	adaptRoot := filepath.Join(p.projAbs, novelStudioAdaptationsDir, p.adaptation)
	readWindowInputs := func(win []NovelStudioChapterNode) []scanChapterInput {
		inputs := make([]scanChapterInput, 0, len(win))
		for _, ch := range win {
			var txt string
			if p.textSource == "adaptation_first" && ch.HasAdaptation && ch.AdaptationPath != "" {
				if abs, _, sErr := safeNovelSubPath(adaptRoot, ch.AdaptationPath); sErr == nil {
					if raw, rErr := os.ReadFile(abs); rErr == nil {
						_, _, txt = parseSimpleYAMLFrontmatter(string(raw))
					}
				}
			}
			if strings.TrimSpace(txt) == "" {
				_, origBody, _, _, _, rErr := readOriginalChapterText(p.projAbs, ch.Key)
				if rErr == nil {
					txt = origBody
				}
			}
			inputs = append(inputs, scanChapterInput{Key: ch.Key, Title: ch.Title, Text: txt})
		}
		return inputs
	}

	curGenre := p.initGenre
	curEra := p.initEra
	curWorld := p.initWorld
	var worldMu sync.Mutex

	cache := loadNovelScanCache(p.projAbs)
	var cacheMu sync.Mutex
	cacheDirty := false

	type winOutcome struct {
		inputs  []scanChapterInput
		results []*scanExtractWindowResult
		err     error
	}
	outcomes := make([]winOutcome, len(p.windows))

	fastModel := firstStr(strings.TrimSpace(p.fastModel), strings.TrimSpace(p.designModel))

	var extractWithBisect func(inputs []scanChapterInput, needWorld bool) ([]*scanExtractWindowResult, error)
	extractWithBisect = func(inputs []scanChapterInput, needWorld bool) ([]*scanExtractWindowResult, error) {
		worldMu.Lock()
		es, ws := curEra, curWorld
		worldMu.Unlock()
		res, wErr := s.scanNovelAssetExtractWindow(ctx, fastModel, p.bookTitle, es, ws, p.userPrompt, needWorld, inputs)
		if wErr == nil {
			return []*scanExtractWindowResult{res}, nil
		}
		if len(inputs) <= 1 || ctx.Err() != nil {
			return nil, wErr
		}
		mid := len(inputs) / 2
		r1, e1 := extractWithBisect(inputs[:mid], needWorld)
		r2, e2 := extractWithBisect(inputs[mid:], false)
		out := append(r1, r2...)
		if e1 != nil {
			return out, e1
		}
		return out, e2
	}

	applyInferredWorld := func(resList []*scanExtractWindowResult) {
		worldMu.Lock()
		defer worldMu.Unlock()
		changed := false
		for _, r := range resList {
			if r == nil || r.World == nil {
				continue
			}
			if curGenre == "" && strings.TrimSpace(r.World.Genre) != "" {
				curGenre = strings.TrimSpace(r.World.Genre)
				changed = true
			}
			if curEra == "" && strings.TrimSpace(r.World.EraSpec) != "" {
				curEra = strings.TrimSpace(r.World.EraSpec)
				changed = true
			}
			if curWorld == "" && strings.TrimSpace(r.World.WorldSetting) != "" {
				curWorld = strings.TrimSpace(r.World.WorldSetting)
				changed = true
			}
		}
		if changed && p.manifest != nil {
			p.manifest.Genre = curGenre
			p.manifest.EraSpec = curEra
			p.manifest.WorldSetting = curWorld
			_ = saveNovelStudioManifest(p.projAbs, p.manifest)
		}
	}

	processWindow := func(wi int, needWorld bool) {
		if ctx.Err() != nil {
			return
		}
		win := p.windows[wi]
		inputs := readWindowInputs(win)
		lbl := win[0].Title
		if len(win) > 1 {
			lbl = fmt.Sprintf("%s ~ %s", win[0].Title, win[len(win)-1].Title)
		}
		novelScanMu.Lock()
		p.job.CurrentLabel = lbl
		p.job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		novelScanMu.Unlock()

		ck := buildScanWindowCacheKey(p.textSource, p.userPrompt, inputs)
		if !needWorld {
			cacheMu.Lock()
			cached, ok := cache[ck]
			cacheMu.Unlock()
			if ok {
				cp := cached
				outcomes[wi] = winOutcome{inputs: inputs, results: []*scanExtractWindowResult{&cp}}
				novelScanMu.Lock()
				p.job.WindowIdx++
				p.job.CacheHits++
				p.job.Scanned += len(win)
				p.job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
				novelScanMu.Unlock()
				return
			}
		}

		resList, wErr := extractWithBisect(inputs, needWorld)
		if needWorld {
			applyInferredWorld(resList)
		}
		if wErr == nil && len(resList) == 1 && resList[0] != nil {
			cacheMu.Lock()
			cache[ck] = *resList[0]
			cacheDirty = true
			cacheMu.Unlock()
		}
		outcomes[wi] = winOutcome{inputs: inputs, results: resList, err: wErr}
		novelScanMu.Lock()
		p.job.WindowIdx++
		p.job.Scanned += len(win)
		if wErr != nil {
			p.job.LastError = wErr.Error()
		}
		p.job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		novelScanMu.Unlock()
	}

	// Phase 1: If era/world is empty, run window 0 first to lock global world bible before fanning out.
	startIdx := 0
	if len(p.windows) > 0 && (curEra == "" || curWorld == "") {
		processWindow(0, true)
		startIdx = 1
	}

	if ctx.Err() == nil && startIdx < len(p.windows) {
		sem := make(chan struct{}, scanConcurrency)
		var wg sync.WaitGroup
		for wi := startIdx; wi < len(p.windows); wi++ {
			if ctx.Err() != nil {
				break
			}
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}
				processWindow(idx, false)
			}(wi)
		}
		wg.Wait()
	}
	if cacheDirty {
		saveNovelScanCache(p.projAbs, cache)
	}

	// Reduce: deterministically merge all window extraction results in chapter order.
	charList := []*scannedAssetCharacter{}
	charByKey := map[string]*scannedAssetCharacter{}
	charClues := map[string]*[]string{}
	charLookClues := map[string]map[string]*struct {
		label, period, firstCh string
		clues                  []string
	}{}
	propMap := map[string]*scannedAssetSimple{}
	propClues := map[string]*[]string{}
	sceneMap := map[string]*scannedAssetSimple{}
	sceneClues := map[string]*[]string{}
	outline := loadNovelOutline(p.projAbs)

	mergeExtractChars := func(entries []scanExtractEntity, kind, firstChTitle string) {
		for _, rc := range entries {
			name := strings.TrimSpace(rc.Name)
			if name == "" || p.tombChars[normEntityKey(name)] {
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
			roleTag := strings.TrimSpace(rc.RoleTag)
			if kind == "creature" && roleTag == "" {
				roleTag = "妖兽"
			}
			if target == nil {
				target = &scannedAssetCharacter{
					ID:           "sc_" + newShortID(),
					Name:         name,
					EntityKind:   kind,
					Scope:        sc,
					RoleTag:      roleTag,
					FirstChapter: firstChTitle,
					AppearCount:  1,
					Selected:     sc == "core" || sc == "arc",
				}
				if p.existingKit != nil {
					for _, kc := range p.existingKit.Characters {
						if normEntityKey(kc.Name) == normEntityKey(name) {
							target.MatchedKitID = kc.ID
							break
						}
						for _, kal := range kc.Aliases {
							if normEntityKey(kal) == normEntityKey(name) {
								target.MatchedKitID = kc.ID
								break
							}
						}
						if target.MatchedKitID != "" {
							break
						}
					}
				}
				charList = append(charList, target)
				charByKey[normEntityKey(name)] = target
				cl := []string{}
				charClues[target.ID] = &cl
			} else {
				target.AppearCount++
				if kind == "creature" && target.EntityKind == "" {
					target.EntityKind = "creature"
				}
				if scopeRank(sc) > scopeRank(target.Scope) {
					target.Scope = sc
				}
				if target.AppearCount >= 3 && target.Scope == "ephemeral" {
					target.Scope = "arc"
				}
				target.Selected = target.Scope == "core" || target.Scope == "arc"
				if normEntityKey(name) != normEntityKey(target.Name) {
					rc.Aliases = append(rc.Aliases, name)
				}
			}
			appendUniqueClue(charClues[target.ID], rc.Clues, 6)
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
			for _, lc := range rc.LookClues {
				lbl := strings.TrimSpace(lc.Label)
				if lbl == "" || normEntityKey(lbl) == normEntityKey("默认常态") {
					continue
				}
				lk := normEntityKey(lbl)
				if charLookClues[target.ID] == nil {
					charLookClues[target.ID] = map[string]*struct {
						label, period, firstCh string
						clues                  []string
					}{}
				}
				bucket := charLookClues[target.ID][lk]
				if bucket == nil {
					bucket = &struct {
						label, period, firstCh string
						clues                  []string
					}{label: lbl, period: strings.TrimSpace(lc.PeriodTag), firstCh: firstChTitle}
					charLookClues[target.ID][lk] = bucket
				}
				if bucket.period == "" && strings.TrimSpace(lc.PeriodTag) != "" {
					bucket.period = strings.TrimSpace(lc.PeriodTag)
				}
				appendUniqueClue(&bucket.clues, lc.Clues, 4)
			}
		}
	}

	for _, oc := range outcomes {
		firstCh := ""
		if len(oc.inputs) > 0 {
			firstCh = oc.inputs[0].Title
		}
		for _, res := range oc.results {
			if res == nil {
				continue
			}
			mergeExtractChars(res.Characters, "character", firstCh)
			mergeExtractChars(res.Creatures, "creature", firstCh)
			for _, rp := range res.Props {
				name := strings.TrimSpace(rp.Name)
				nk := normEntityKey(name)
				if name == "" || p.tombProps[nk] {
					continue
				}
				sc := normalizeBatchAssetScope(rp.Scope, "arc")
				ex := propMap[nk]
				if ex == nil {
					ex = &scannedAssetSimple{ID: "sp_" + newShortID(), Name: name, Scope: sc, FirstChapter: firstCh, AppearCount: 1, Selected: sc == "core" || sc == "arc"}
					propMap[nk] = ex
					cl := []string{}
					propClues[ex.ID] = &cl
				} else {
					ex.AppearCount++
					if scopeRank(sc) > scopeRank(ex.Scope) {
						ex.Scope = sc
					}
					if ex.AppearCount >= 3 && ex.Scope == "ephemeral" {
						ex.Scope = "arc"
					}
					ex.Selected = ex.Scope == "core" || ex.Scope == "arc"
				}
				appendUniqueClue(propClues[ex.ID], rp.Clues, 5)
			}
			for _, rs := range res.Scenes {
				name := strings.TrimSpace(rs.Name)
				nk := normEntityKey(name)
				if name == "" || p.tombScenes[nk] {
					continue
				}
				sc := normalizeBatchAssetScope(rs.Scope, "arc")
				ex := sceneMap[nk]
				if ex == nil {
					ex = &scannedAssetSimple{ID: "ss_" + newShortID(), Name: name, Scope: sc, FirstChapter: firstCh, AppearCount: 1, Selected: sc == "core" || sc == "arc"}
					sceneMap[nk] = ex
					cl := []string{}
					sceneClues[ex.ID] = &cl
				} else {
					ex.AppearCount++
					if scopeRank(sc) > scopeRank(ex.Scope) {
						ex.Scope = sc
					}
					if ex.AppearCount >= 3 && ex.Scope == "ephemeral" {
						ex.Scope = "arc"
					}
					ex.Selected = ex.Scope == "core" || ex.Scope == "arc"
				}
				appendUniqueClue(sceneClues[ex.ID], rs.Clues, 5)
			}
			for i, chOut := range res.Chapters {
				var matchedKey string
				if i < len(oc.inputs) {
					matchedKey = oc.inputs[i].Key
				}
				for _, in := range oc.inputs {
					if normEntityKey(in.Title) == normEntityKey(chOut.Title) {
						matchedKey = in.Key
						break
					}
				}
				if matchedKey != "" && strings.TrimSpace(chOut.Summary) != "" {
					hs := chOut.HookScore
					if hs < 1 {
						hs = 1
					}
					if hs > 5 {
						hs = 5
					}
					outline[matchedKey] = NovelOutlineEntry{
						ChapterKey: matchedKey,
						Title:      firstStr(chOut.Title, matchedKey),
						Summary:    strings.TrimSpace(chOut.Summary),
						Mood:       strings.TrimSpace(chOut.Mood),
						HookScore:  hs,
						Characters: chOut.Characters,
						UpdatedAt:  time.Now().UTC().Format(time.RFC3339),
					}
				}
			}
		}
	}

	// Populate fallback raw-clue descriptions & assemble look stubs.
	existingCharByID := map[string]NovelCharacter{}
	if p.existingKit != nil {
		for _, kc := range p.existingKit.Characters {
			existingCharByID[kc.ID] = kc
		}
	}
	var charToDesign []designCharInput
	charByID := map[string]*scannedAssetCharacter{}
	for _, c := range charList {
		charByID[c.ID] = c
		c.Appearance = joinClues(*charClues[c.ID], 220)
		var lookInputs []scanExtractLookClue
		if lm := charLookClues[c.ID]; lm != nil {
			for _, b := range lm {
				desc := joinClues(b.clues, 180)
				c.Looks = append(c.Looks, scannedAssetLook{
					Label:        b.label,
					PeriodTag:    b.period,
					Appearance:   desc,
					LockBaseRef:  boolPtr(true),
					FirstChapter: b.firstCh,
				})
				lookInputs = append(lookInputs, scanExtractLookClue{Label: b.label, PeriodTag: b.period, Clues: desc})
			}
		}
		if c.MatchedKitID != "" {
			if kc, ok := existingCharByID[c.MatchedKitID]; ok && utf8.RuneCountInString(kc.Appearance) >= 60 {
				c.Appearance = kc.Appearance
				if kc.BaseFeatures != "" {
					c.BaseFeatures = kc.BaseFeatures
				}
				if len(lookInputs) == 0 {
					continue // already richly designed in AssetKit
				}
			}
		}
		if c.Scope == "core" || c.Scope == "arc" {
			charToDesign = append(charToDesign, designCharInput{
				ID:         c.ID,
				Name:       c.Name,
				EntityKind: c.EntityKind,
				RoleTag:    c.RoleTag,
				Aliases:    c.Aliases,
				Clues:      joinClues(*charClues[c.ID], 260),
				Looks:      lookInputs,
			})
		}
	}

	propByID := map[string]*scannedAssetSimple{}
	var propToDesign []designSimpleInput
	for _, pr := range propMap {
		propByID[pr.ID] = pr
		pr.Description = joinClues(*propClues[pr.ID], 180)
		if pr.Scope == "core" || pr.Scope == "arc" {
			propToDesign = append(propToDesign, designSimpleInput{ID: pr.ID, Name: pr.Name, Clues: pr.Description})
		}
	}
	sceneByID := map[string]*scannedAssetSimple{}
	var sceneToDesign []designSimpleInput
	for _, sc := range sceneMap {
		sceneByID[sc.ID] = sc
		sc.Description = joinClues(*sceneClues[sc.ID], 200)
		if sc.Scope == "core" || sc.Scope == "arc" {
			sceneToDesign = append(sceneToDesign, designSimpleInput{ID: sc.ID, Name: sc.Name, Clues: sc.Description})
		}
	}

	designTotal := len(charToDesign) + len(propToDesign) + len(sceneToDesign)
	novelScanMu.Lock()
	p.job.Phase = "design"
	p.job.FoundChars = len(charList)
	p.job.DesignTotal = designTotal
	p.job.DesignDone = 0
	p.job.CurrentLabel = fmt.Sprintf("概念美术补全（共 %d 项，龙套已跳过）", designTotal)
	p.job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	novelScanMu.Unlock()

	// Phase 2: Concurrent batched concept-art synthesis for deduplicated core/arc entities only.
	if ctx.Err() == nil && designTotal > 0 {
		type designTask struct {
			chars  []designCharInput
			props  []designSimpleInput
			scenes []designSimpleInput
		}
		var tasks []designTask
		for i := 0; i < len(charToDesign); i += 6 {
			end := i + 6
			if end > len(charToDesign) {
				end = len(charToDesign)
			}
			tasks = append(tasks, designTask{chars: charToDesign[i:end]})
		}
		for i := 0; i < len(propToDesign) || i < len(sceneToDesign); i += 4 {
			var pb, sb []designSimpleInput
			if i < len(propToDesign) {
				end := i + 4
				if end > len(propToDesign) {
					end = len(propToDesign)
				}
				pb = propToDesign[i:end]
			}
			if i < len(sceneToDesign) {
				end := i + 4
				if end > len(sceneToDesign) {
					end = len(sceneToDesign)
				}
				sb = sceneToDesign[i:end]
			}
			tasks = append(tasks, designTask{props: pb, scenes: sb})
		}

		sem := make(chan struct{}, scanConcurrency)
		var wg sync.WaitGroup
		var applyMu sync.Mutex
		for _, tk := range tasks {
			if ctx.Err() != nil {
				break
			}
			wg.Add(1)
			go func(t designTask) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}
				var out *designBatchOutput
				var dErr error
				if len(t.chars) > 0 {
					out, dErr = s.synthesizeAssetCharBatch(ctx, p.designModel, p.bookTitle, curEra, curWorld, p.userPrompt, t.chars)
				} else {
					out, dErr = s.synthesizeAssetSimpleBatch(ctx, p.designModel, p.bookTitle, curEra, curWorld, p.userPrompt, t.props, t.scenes)
				}
				applyMu.Lock()
				if dErr == nil && out != nil {
					for _, dc := range out.Characters {
						if target := charByID[dc.ID]; target != nil {
							if strings.TrimSpace(dc.BaseFeatures) != "" {
								target.BaseFeatures = strings.TrimSpace(dc.BaseFeatures)
							}
							if strings.TrimSpace(dc.Appearance) != "" {
								target.Appearance = strings.TrimSpace(dc.Appearance)
							}
							for _, dl := range dc.Looks {
								if strings.TrimSpace(dl.Appearance) == "" {
									continue
								}
								for li := range target.Looks {
									if normEntityKey(target.Looks[li].Label) == normEntityKey(dl.Label) {
										target.Looks[li].Appearance = strings.TrimSpace(dl.Appearance)
										if strings.TrimSpace(dl.PeriodTag) != "" {
											target.Looks[li].PeriodTag = strings.TrimSpace(dl.PeriodTag)
										}
										break
									}
								}
							}
						}
					}
					for _, dp := range out.Props {
						if target := propByID[dp.ID]; target != nil && strings.TrimSpace(dp.Description) != "" {
							target.Description = strings.TrimSpace(dp.Description)
						}
					}
					for _, ds := range out.Scenes {
						if target := sceneByID[ds.ID]; target != nil && strings.TrimSpace(ds.Description) != "" {
							target.Description = strings.TrimSpace(ds.Description)
						}
					}
				}
				applyMu.Unlock()

				batchCnt := len(t.chars) + len(t.props) + len(t.scenes)
				novelScanMu.Lock()
				p.job.DesignDone += batchCnt
				if dErr != nil {
					p.job.LastError = dErr.Error()
				}
				p.job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
				novelScanMu.Unlock()
			}(tk)
		}
		wg.Wait()
	}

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
	for _, pr := range propMap {
		props = append(props, *pr)
	}
	sort.Slice(props, func(i, j int) bool { return props[i].AppearCount > props[j].AppearCount })
	scenes := make([]scannedAssetSimple, 0, len(sceneMap))
	for _, sc := range sceneMap {
		scenes = append(scenes, *sc)
	}
	sort.Slice(scenes, func(i, j int) bool { return scenes[i].AppearCount > scenes[j].AppearCount })

	novelScanMu.Lock()
	scanned := p.job.Scanned
	novelScanMu.Unlock()
	finalRep := &novelAssetScanReport{
		ProjectDir:   p.projAbs,
		ScopeLabel:   p.scopeLabel,
		TextSource:   p.textSource,
		Genre:        curGenre,
		EraSpec:      curEra,
		WorldSetting: curWorld,
		Scanned:      scanned,
		Total:        p.totalChs,
		Characters:   chars,
		Props:        props,
		Scenes:       scenes,
		UpdatedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	saveNovelLastScan(p.projAbs, finalRep)
	_ = saveNovelOutline(p.projAbs, outline)

	novelScanMu.Lock()
	if ctx.Err() != nil {
		p.job.Status = "stopped"
	} else if p.job.Status == "running" {
		p.job.Status = "done"
	}
	p.job.FoundChars = len(chars)
	p.job.CurrentLabel = ""
	p.job.Report = finalRep
	p.job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	novelScanMu.Unlock()
}
