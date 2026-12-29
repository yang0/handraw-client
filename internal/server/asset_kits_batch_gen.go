package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
)

type assetKitBatchGenTarget struct {
	LookID string `json:"lookId,omitempty"`
	Kind   string `json:"kind"` // character | prop | scene
	ItemID string `json:"itemId"`
}

type assetKitBatchGenReq struct {
	Items             []assetKitBatchGenTarget `json:"items"`
	StyleID           string                   `json:"styleId"`
	ProjectStyleID    string                   `json:"projectStyleId"`
	ModelRef          string                   `json:"modelRef"`
	Resolution        string                   `json:"resolution"`        // 1k | 2k
	Concurrency       int                      `json:"concurrency"`       // default 3, clamp [1, 15]
	SkipExisting      *bool                    `json:"skipExisting"`      // default true
	IncludeExtraLooks bool                     `json:"includeExtraLooks"` // default false
}

// Submissions for a running kit share the same concurrency limit and cancellation.
// All mutable fields except the semaphore are guarded by assetKitBatchGenMu.
type assetKitBatchRun struct {
	ctx         context.Context
	started     time.Time
	sem         chan struct{}
	submissions int
	active      map[string]int
	looks       map[string]int
	labels      map[string]string
}

type assetKitBatchGenJob struct {
	run            *assetKitBatchRun
	PendingKeys    map[string]bool    `json:"pendingKeys,omitempty"` // queued or running, by exact target
	ID             string             `json:"id"`
	KitID          string             `json:"kitId"`
	Status         string             `json:"status"` // running | done | stopped | error
	Total          int                `json:"total"`
	Completed      int                `json:"completed"`
	Failed         int                `json:"failed"`
	Skipped        int                `json:"skipped"`
	Active         int                `json:"active,omitempty"`
	ActiveKeys     []string           `json:"activeKeys,omitempty"`     // ["character:id", "prop:id", ...]
	ActiveLookKeys []string           `json:"activeLookKeys,omitempty"` // ["character:id:lookId", ...]
	FailedKeys     map[string]string  `json:"failedKeys,omitempty"`
	Concurrency    int                `json:"concurrency,omitempty"`
	CurrentLabel   string             `json:"currentLabel,omitempty"`
	LastError      string             `json:"lastError,omitempty"`
	LastErrorCode  string             `json:"lastErrorCode,omitempty"`
	LastErrorExtra map[string]any     `json:"lastErrorExtra,omitempty"`
	DurationMs     int64              `json:"durationMs,omitempty"`
	StartedAt      string             `json:"startedAt"`
	UpdatedAt      string             `json:"updatedAt"`
	cancel         context.CancelFunc `json:"-"`
}

func cloneAssetKitBatchGenJob(j *assetKitBatchGenJob) assetKitBatchGenJob {
	cp := *j
	cp.run = nil
	cp.PendingKeys = make(map[string]bool, len(j.PendingKeys))
	for k := range j.PendingKeys {
		cp.PendingKeys[k] = true
	}
	if len(j.ActiveKeys) > 0 {
		cp.ActiveKeys = append([]string(nil), j.ActiveKeys...)
	}
	if len(j.ActiveLookKeys) > 0 {
		cp.ActiveLookKeys = append([]string(nil), j.ActiveLookKeys...)
	}
	if j.FailedKeys != nil {
		cp.FailedKeys = make(map[string]string, len(j.FailedKeys))
		for k, v := range j.FailedKeys {
			cp.FailedKeys[k] = v
		}
	}
	cp.LastErrorExtra = cloneExtraMap(j.LastErrorExtra)
	return cp
}

func isBaseModelLabel(label string) bool {
	s := strings.TrimSpace(label)
	return s == "素模基准" || s == "基准素模" || s == "素模" || s == "白模" || s == "锁头素模" || s == "年龄素模" ||
		strings.HasPrefix(s, "素模基准 ·") || strings.HasPrefix(s, "年龄素模 ·")
}

func isBaseModelLook(lk NovelCharacterLook) bool {
	return lk.IsBaseModel || isBaseModelLabel(lk.Label)
}

func effectiveBaseRole(lk NovelCharacterLook) string {
	r := strings.ToLower(strings.TrimSpace(lk.BaseRole))
	if r == "master" || r == "age" {
		return r
	}
	if strings.TrimSpace(lk.Label) == "基准素模" || strings.Contains(lk.Age, "、") || strings.Contains(lk.BaseAge, "、") {
		return "master"
	}
	return "age"
}

var (
	reExplicitAgeNum = regexp.MustCompile(`(\d{1,3})\s*(余|多|来)?\s*岁\s*(出头|左右|上下)?`)
	reChineseAge     = regexp.MustCompile(`([一二三四五六七八九十百两]{1,4})\s*(余|多|来)?\s*岁\s*(出头|左右|上下)?`)
	reCompareAdult   = regexp.MustCompile(`与成人(?:相比|对比)|成人(?:对比|相比|比例|体型)`)
	ageStageKeywords = []struct {
		kw   string
		rank int
	}{
		{"婴儿", 1}, {"婴孩", 1}, {"幼年", 5}, {"童年", 8}, {"孩童", 8}, {"幼童", 7}, {"女童", 8}, {"男童", 8},
		{"少年", 15}, {"少女", 15}, {"豆蔻", 14}, {"及笄", 15}, {"弱冠", 20},
		{"青年", 25}, {"少妇", 26}, {"壮年", 35}, {"中年", 45}, {"不惑", 40}, {"知天命", 50},
		{"花甲", 60}, {"老年", 70}, {"晚年", 75}, {"暮年", 80}, {"苍老", 75}, {"老者", 70}, {"老妇", 70},
		{"成年", 24},
	}
)

func parseChineseAgeNumber(s string) int {
	digits := map[rune]int{'一': 1, '二': 2, '两': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}
	runes := []rune(s)
	total := 0
	cur := 0
	for _, r := range runes {
		if d, ok := digits[r]; ok {
			cur = d
		} else if r == '十' {
			if cur == 0 {
				cur = 1
			}
			total += cur * 10
			cur = 0
		} else if r == '百' {
			if cur == 0 {
				cur = 1
			}
			total += cur * 100
			cur = 0
		}
	}
	return total + cur
}

// canonicalizeAgeKey normalizes synonymous numeric/Chinese age expressions
// (e.g. "十二岁" -> "12岁", "三十多岁" / "30来岁" -> "30余岁") so same-age looks
// share one age bucket instead of spawning duplicate age base models (#751).
func canonicalizeAgeKey(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	normSuffix := func(suf string) string {
		switch strings.TrimSpace(suf) {
		case "余", "多", "来":
			return "余岁"
		case "出头":
			return "岁出头"
		case "左右", "上下":
			return "岁左右"
		default:
			return "岁"
		}
	}
	if m := reExplicitAgeNum.FindStringSubmatch(s); len(m) >= 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 && n <= 150 {
			suf := ""
			if len(m) >= 4 && strings.TrimSpace(m[3]) != "" {
				suf = m[3]
			} else if len(m) >= 3 {
				suf = m[2]
			}
			return strconv.Itoa(n) + normSuffix(suf)
		}
	}
	if m := reChineseAge.FindStringSubmatch(s); len(m) >= 2 {
		if n := parseChineseAgeNumber(m[1]); n > 0 && n <= 150 {
			suf := ""
			if len(m) >= 4 && strings.TrimSpace(m[3]) != "" {
				suf = m[3]
			} else if len(m) >= 3 {
				suf = m[2]
			}
			return strconv.Itoa(n) + normSuffix(suf)
		}
	}
	for _, st := range ageStageKeywords {
		if strings.Contains(s, st.kw) {
			return st.kw
		}
	}
	return s
}

func inferLookAgeKey(lk NovelCharacterLook) string {
	if a := canonicalizeAgeKey(lk.Age); a != "" {
		return a
	}
	if a := strings.TrimSpace(lk.BaseAge); a != "" && !strings.Contains(a, "、") {
		if c := canonicalizeAgeKey(a); c != "" {
			return c
		}
	}
	// Primary structured fields first.
	for _, src := range []string{lk.Label, lk.PeriodTag, lk.Identity, lk.OutfitScene} {
		s := strings.TrimSpace(src)
		if s == "" {
			continue
		}
		if c := canonicalizeAgeKey(s); c != "" && c != s {
			return c
		}
	}
	// Conservative fallback: scan Appearance for explicit age or stage words
	// while stripping creature scale comparisons like "与成人对比".
	app := strings.TrimSpace(reCompareAdult.ReplaceAllString(lk.Appearance, ""))
	if app != "" {
		if m := reExplicitAgeNum.FindStringSubmatch(app); len(m) >= 2 {
			if c := canonicalizeAgeKey(m[0]); c != "" {
				return c
			}
		}
		if m := reChineseAge.FindStringSubmatch(app); len(m) >= 2 {
			if c := canonicalizeAgeKey(m[0]); c != "" {
				return c
			}
		}
		for _, st := range ageStageKeywords {
			if st.kw == "成年" {
				continue
			}
			if strings.Contains(app, st.kw) {
				return st.kw
			}
		}
	}
	return ""
}

func ageSortRank(age string) int {
	s := strings.TrimSpace(age)
	if s == "" || s == "默认" {
		return 500
	}
	if m := reExplicitAgeNum.FindStringSubmatch(s); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil {
			return n
		}
	}
	if m := reChineseAge.FindStringSubmatch(s); len(m) == 2 {
		if n := parseChineseAgeNumber(m[1]); n > 0 {
			return n
		}
	}
	for _, st := range ageStageKeywords {
		if strings.Contains(s, st.kw) {
			return st.rank
		}
	}
	return 500
}

// ensureCharacterBaseModelLook enforces the 3-tier base-model hierarchy (#747):
//   - 0–1 real outfit looks: NO base model needed (drops empty auto-created base models).
//   - 2+ real looks in 1 age group: 1 single "年龄素模" (front view, no master base model).
//   - 2+ real looks across 2+ age groups:
//     1) 1 "基准素模" (baseRole="master"): 16:9 front-view lineup of ALL ages youngest→oldest (NEVER 3-view).
//     2) 1 "年龄素模 · <age>" (baseRole="age") per age group: references master (age_shift, full lineup).
//     3) Each lock_face / age_shift real outfit look references its matching "年龄素模 · <age>".
//   - ActiveLookID always points to a real outfit look, never a base model.
func ensureCharacterBaseModelLook(ch *NovelCharacter, _ string) bool {
	if ch == nil {
		return false
	}
	realLooks := make([]NovelCharacterLook, 0, len(ch.Looks))
	existingBases := make([]NovelCharacterLook, 0, 4)
	for _, lk := range ch.Looks {
		if isBaseModelLook(lk) {
			existingBases = append(existingBases, lk)
		} else {
			realLooks = append(realLooks, lk)
		}
	}

	// Case A: Single (or zero) real outfit look — NO base model needed.
	// Keep any base model that already has a generated image to avoid deleting user assets.
	if len(realLooks) < 2 {
		changed := false
		var kept []NovelCharacterLook
		for _, b := range existingBases {
			if refSpecsFirstPath(b.RefSpecs) != "" {
				kept = append(kept, b)
			} else {
				changed = true
			}
		}
		if changed {
			ch.Looks = append(kept, realLooks...)
		}
		if len(realLooks) == 1 && ch.ActiveLookID != realLooks[0].ID {
			ch.ActiveLookID = realLooks[0].ID
			changed = true
		}
		return changed
	}

	// Determine age bucket for every real outfit look.
	realAges := make([]string, len(realLooks))
	explicitCounts := map[string]int{}
	firstExplicit := ""
	for i, lk := range realLooks {
		ak := inferLookAgeKey(lk)
		realAges[i] = ak
		if ak != "" {
			explicitCounts[ak]++
			if firstExplicit == "" {
				firstExplicit = ak
			}
		}
	}
	defaultAge := "默认"
	if firstExplicit != "" {
		// Assign un-aged outfits to the most common (or first) explicit age to avoid spurious buckets.
		bestAge := firstExplicit
		bestCnt := -1
		for _, ak := range realAges {
			if ak != "" && explicitCounts[ak] > bestCnt {
				bestCnt = explicitCounts[ak]
				bestAge = ak
			}
		}
		defaultAge = bestAge
	}
	ageSet := map[string]bool{}
	var ageList []string
	for i := range realLooks {
		if realAges[i] == "" {
			realAges[i] = defaultAge
		}
		if !ageSet[realAges[i]] {
			ageSet[realAges[i]] = true
			ageList = append(ageList, realAges[i])
		}
	}
	sort.SliceStable(ageList, func(i, j int) bool {
		return ageSortRank(ageList[i]) < ageSortRank(ageList[j])
	})

	multiAge := len(ageList) >= 2
	baseAppearance := firstStr(strings.TrimSpace(ch.BaseFeatures), "仅保留角色面部五官骨相、发型轮廓、肤色与身高体型比例；穿着极简纯白色素面圆领短袖T恤与浅灰白色平角短裤、赤脚，不暴露、无任何花纹配饰")

	// Index existing base models so we preserve IDs and already-generated images.
	var existingMaster *NovelCharacterLook
	existingAgeByKey := map[string]*NovelCharacterLook{}
	var unmatchedBases []*NovelCharacterLook
	for i := range existingBases {
		b := &existingBases[i]
		role := effectiveBaseRole(*b)
		bAge := strings.TrimSpace(firstStr(b.Age, b.BaseAge))
		if role == "master" && existingMaster == nil && strings.Contains(bAge, "、") {
			existingMaster = b
			continue
		}
		if role == "master" && existingMaster == nil && b.Label == "基准素模" {
			existingMaster = b
			continue
		}
		if bAge != "" && !strings.Contains(bAge, "、") && existingAgeByKey[bAge] == nil {
			existingAgeByKey[bAge] = b
			continue
		}
		unmatchedBases = append(unmatchedBases, b)
	}

	changed := false
	takeReusable := func() *NovelCharacterLook {
		if len(unmatchedBases) == 0 {
			return nil
		}
		b := unmatchedBases[0]
		unmatchedBases = unmatchedBases[1:]
		return b
	}

	var outBases []NovelCharacterLook
	masterID := ""
	if multiAge {
		// Case C: Multi-age — create/update master "基准素模" holding ALL ages as front views.
		ageSummary := strings.Join(ageList, "、")
		var m NovelCharacterLook
		if existingMaster != nil {
			m = *existingMaster
		} else if reused := takeReusable(); reused != nil {
			m = *reused
			changed = true
		} else {
			m = NovelCharacterLook{ID: "look_master_" + newShortID()}
			changed = true
		}
		if m.Label != "基准素模" || m.BaseRole != "master" || m.Age != ageSummary || m.BaseAge != ageSummary || !m.IsBaseModel || m.DeriveMode != "independent" || m.SourceLookID != "" || m.LockBaseRef {
			m.Label = "基准素模"
			m.PeriodTag = "全龄正视图"
			m.Age = ageSummary
			m.BaseAge = ageSummary
			m.IsBaseModel = true
			m.BaseRole = "master"
			m.DeriveMode = "independent"
			m.SourceLookID = ""
			m.LockBaseRef = false
			if strings.TrimSpace(m.Appearance) == "" {
				m.Appearance = baseAppearance
			}
			changed = true
		}
		masterID = m.ID
		outBases = append(outBases, m)
	} else {
		// Case B: Single age — NO master base model needed; reuse it as the single age base if empty or keep only if it already has an image.
		if existingMaster != nil && len(unmatchedBases) == 0 && existingAgeByKey[ageList[0]] == nil {
			unmatchedBases = append(unmatchedBases, existingMaster)
			existingMaster = nil
		} else if existingMaster != nil && refSpecsFirstPath(existingMaster.RefSpecs) != "" {
			outBases = append(outBases, *existingMaster)
		} else if existingMaster != nil {
			changed = true
		}
	}

	// Ensure 1 "年龄素模" per age bucket.
	ageBaseID := map[string]string{}
	for _, age := range ageList {
		lbl := "年龄素模"
		if age != "默认" {
			lbl = "年龄素模 · " + age
		}
		var ab NovelCharacterLook
		if ex := existingAgeByKey[age]; ex != nil {
			ab = *ex
			delete(existingAgeByKey, age)
		} else if reused := takeReusable(); reused != nil {
			ab = *reused
			changed = true
		} else {
			ab = NovelCharacterLook{ID: "look_age_" + newShortID()}
			changed = true
		}
		wantDM := "independent"
		wantSrc := ""
		wantLock := false
		wantPeriod := "锁头素模"
		if multiAge {
			wantDM = "age_shift"
			wantSrc = masterID
			wantLock = true
			wantPeriod = "锁头素模 · 参考基准素模"
		}
		wantAge := age
		if age == "默认" {
			wantAge = ""
		}
		if ab.Label != lbl || ab.BaseRole != "age" || !ab.IsBaseModel || ab.DeriveMode != wantDM || ab.SourceLookID != wantSrc || ab.LockBaseRef != wantLock || ab.Age != wantAge {
			ab.Label = lbl
			ab.PeriodTag = wantPeriod
			ab.Age = wantAge
			ab.BaseAge = wantAge
			ab.IsBaseModel = true
			ab.BaseRole = "age"
			ab.DeriveMode = wantDM
			ab.SourceLookID = wantSrc
			ab.LockBaseRef = wantLock
			if strings.TrimSpace(ab.Appearance) == "" {
				ab.Appearance = baseAppearance
			}
			changed = true
		}
		ageBaseID[age] = ab.ID
		outBases = append(outBases, ab)
	}

	// Keep any remaining unmatched base models ONLY if they already hold a generated image.
	for _, extra := range existingAgeByKey {
		if refSpecsFirstPath(extra.RefSpecs) != "" {
			outBases = append(outBases, *extra)
		} else {
			changed = true
		}
	}
	for _, extra := range unmatchedBases {
		if refSpecsFirstPath(extra.RefSpecs) != "" {
			outBases = append(outBases, *extra)
		} else {
			changed = true
		}
	}

	// Point every lock_face / age_shift real outfit look to its matching "年龄素模".
	for i := range realLooks {
		lk := &realLooks[i]
		dm := normalizeLookDeriveMode(lk.DeriveMode, lk.LockBaseRef)
		if strings.TrimSpace(lk.DeriveMode) == "" {
			dm = inferLookDeriveMode(lk.Label, lk.PeriodTag, lk.Appearance)
		}
		if dm == "lock_face" || dm == "age_shift" {
			targetBaseID := ageBaseID[realAges[i]]
			if targetBaseID != "" && (lk.SourceLookID != targetBaseID || !lk.LockBaseRef || lk.DeriveMode != "lock_face") {
				lk.DeriveMode = "lock_face"
				lk.LockBaseRef = true
				lk.SourceLookID = targetBaseID
				changed = true
			}
		}
	}

	// Check ordering / count change.
	nextLooks := append(outBases, realLooks...)
	if len(nextLooks) != len(ch.Looks) {
		changed = true
	} else {
		for i := range nextLooks {
			if nextLooks[i].ID != ch.Looks[i].ID {
				changed = true
				break
			}
		}
	}
	ch.Looks = nextLooks

	// Ensure ActiveLookID always points to a real outfit look, never a base model.
	validActive := false
	firstRealID := ""
	for i := range ch.Looks {
		if isBaseModelLook(ch.Looks[i]) {
			continue
		}
		if firstRealID == "" {
			firstRealID = ch.Looks[i].ID
		}
		if ch.Looks[i].ID == ch.ActiveLookID {
			validActive = true
		}
	}
	if !validActive && firstRealID != "" {
		ch.ActiveLookID = firstRealID
		changed = true
	}
	return changed
}

func normalizeLookDeriveMode(mode string, lockBaseRef bool) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "lock_face":
		return "lock_face"
	case "lock_outfit":
		return "lock_outfit"
	case "age_shift":
		return "age_shift"
	case "state_variant":
		return "state_variant"
	case "independent":
		return "independent"
	}
	if lockBaseRef {
		return "lock_face"
	}
	return "independent"
}

func inferLookDeriveMode(label, periodTag, appearance string) string {
	txt := strings.TrimSpace(label) + " " + strings.TrimSpace(periodTag)
	if strings.TrimSpace(txt) == "" {
		txt = strings.TrimSpace(appearance)
	}
	for _, kw := range []string{"易容", "化形", "变身", "本体", "魔化", "妖化", "兽形", "分身", "换脸"} {
		if strings.Contains(txt, kw) {
			return "independent"
		}
	}
	for _, kw := range []string{"面具", "蒙面", "面纱", "覆面", "头盔", "遮面", "斗笠遮"} {
		if strings.Contains(txt, kw) {
			return "lock_outfit"
		}
	}
	for _, kw := range []string{"战损", "受伤", "重伤", "血污", "破损", "淋雨", "爆发", "黑化", "燃血", "觉醒", "入魔", "中毒", "狼狈"} {
		if strings.Contains(txt, kw) {
			return "state_variant"
		}
	}
	for _, kw := range []string{"少年", "幼年", "童年", "孩童", "青年", "中年", "老年", "晚年", "苍老", "白发", "暮年", "年后", "成年"} {
		if strings.Contains(txt, kw) {
			return "age_shift"
		}
	}
	return "lock_face"
}

// orderLooksTopologically groups character look indices into dependency waves so every parent look
// (sourceLookId, defaulting to looks[0]) finishes before its derived looks run, while independent
// or sibling looks in the same wave can execute concurrently. Cycles fall back cleanly to order.
func orderLooksTopologically(looks []NovelCharacterLook) [][]int {
	n := len(looks)
	if n == 0 {
		return nil
	}
	idxByID := make(map[string]int, n)
	for i, lk := range looks {
		idxByID[lk.ID] = i
	}
	parentOf := make([]int, n)
	for i := range looks {
		parentOf[i] = -1
		if isBaseModelLook(looks[i]) {
			// Master base model has no parent; age base model depends on master via SourceLookID (#747).
			if effectiveBaseRole(looks[i]) == "master" || strings.TrimSpace(looks[i].SourceLookID) == "" {
				continue
			}
			if pIdx, ok := idxByID[strings.TrimSpace(looks[i].SourceLookID)]; ok && pIdx != i {
				parentOf[i] = pIdx
			}
			continue
		}
		if i == 0 && strings.TrimSpace(looks[i].SourceLookID) == "" {
			continue
		}
		dm := normalizeLookDeriveMode(looks[i].DeriveMode, looks[i].LockBaseRef)
		if dm == "independent" {
			continue
		}
		srcID := strings.TrimSpace(looks[i].SourceLookID)
		if srcID == "" && i > 0 {
			srcID = looks[0].ID
		}
		if pIdx, ok := idxByID[srcID]; ok && pIdx != i {
			parentOf[i] = pIdx
		}
	}

	placed := make([]bool, n)
	var waves [][]int
	for {
		var wave []int
		for i := 0; i < n; i++ {
			if placed[i] {
				continue
			}
			if parentOf[i] < 0 || placed[parentOf[i]] {
				wave = append(wave, i)
			}
		}
		if len(wave) == 0 {
			break
		}
		for _, i := range wave {
			placed[i] = true
		}
		waves = append(waves, wave)
	}
	// Cycle guard: emit any remaining looks in original order.
	var rem []int
	for i := 0; i < n; i++ {
		if !placed[i] {
			rem = append(rem, i)
		}
	}
	if len(rem) > 0 {
		waves = append(waves, rem)
	}
	return waves
}

var (
	assetKitBatchGenMu   sync.Mutex
	assetKitBatchGenJobs = map[string]*assetKitBatchGenJob{} // kitID -> latest job
)

type assetKitBatchStep struct {
	revision     int
	variantID    string
	kind         string // character | prop | scene
	itemID       string
	name         string
	roleTag      string
	baseFeatures string
	lookID       string
	lookLabel    string
	periodTag    string
	age          string
	baseAge      string
	baseRole     string // "" | "master" | "age" (#747)
	identity     string
	outfitScene  string
	deriveMode   string
	isBaseModel  bool
	sourceLookID string
	lockBaseRef  bool
	baseRefPath  string // pre-existing parent look path if any
	inscription  string
	description  string
	lookContrast string // sibling look labels and appearance summaries for contrast
	styleID      string
	layout       string
	ratio        string
	isPrimary    bool
}

// assetKitBatchUnit represents one entity; a character with multiple looks holds topological
// dependency waves so parent looks finish before derived looks, while sibling looks run in parallel.
type assetKitBatchUnit struct {
	kind             string
	itemID           string
	name             string
	initialLookPaths map[string]string
	steps            []assetKitBatchStep   // flat view for callers/tests
	stepWaves        [][]assetKitBatchStep // ordered dependency waves
}

func refSpecsFirstPath(specs []generateItemRef) string {
	for _, rs := range specs {
		if p := firstStr(strings.TrimSpace(rs.Path), strings.TrimSpace(rs.LocalPath)); p != "" {
			return p
		}
	}
	return ""
}

func planAssetKitBatchGen(kit *AssetKit, req assetKitBatchGenReq) ([]assetKitBatchUnit, int, int) {
	if kit == nil {
		return nil, 0, 0
	}
	skipExisting := true
	if req.SkipExisting != nil {
		skipExisting = *req.SkipExisting
	}
	defaultStyle := firstStr(strings.TrimSpace(req.StyleID), strings.TrimSpace(kit.DefaultStyleID))

	// Build requested filter map; empty Items means all characters + props + scenes in kit.
	filterAll := len(req.Items) == 0
	wanted := map[string]bool{}
	selectedLooks := map[string]map[string]bool{}
	for _, t := range req.Items {
		k := normalizeAssetKind(t.Kind)
		id := strings.TrimSpace(t.ItemID)
		if k != "" && id != "" {
			wanted[k+":"+id] = true
			if k == "character" && t.LookID != "" {
				if selectedLooks[id] == nil {
					selectedLooks[id] = map[string]bool{}
				}
				selectedLooks[id][t.LookID] = true
			}
		}
	}

	var units []assetKitBatchUnit
	totalImgs := 0
	skipped := 0

	for _, ch := range kit.Characters {
		if !filterAll && !wanted["character:"+ch.ID] {
			continue
		}
		looks := ch.Looks
		if len(looks) == 0 {
			looks = []NovelCharacterLook{{
				ID:         "look_base",
				Label:      "默认常态",
				Appearance: ch.Appearance,
				RefSpecs:   ch.RefSpecs,
			}}
		}
		// Pick primary look index (ActiveLook or index 0).
		primIdx := 0
		if ch.ActiveLookID != "" {
			for i, lk := range looks {
				if lk.ID == ch.ActiveLookID {
					primIdx = i
					break
				}
			}
		}
		initPaths := map[string]string{}
		for i, lk := range looks {
			p := refSpecsFirstPath(lk.RefSpecs)
			if p == "" && i == primIdx && len(ch.Looks) == 0 {
				p = refSpecsFirstPath(ch.RefSpecs)
			}
			if p != "" {
				initPaths[lk.ID] = p
			}
		}

		var idxWaves [][]int
		if req.IncludeExtraLooks || len(selectedLooks[ch.ID]) > 0 {
			idxWaves = orderLooksTopologically(looks)
		} else {
			idxWaves = [][]int{{primIdx}}
		}

		var stepWaves [][]assetKitBatchStep
		var flatSteps []assetKitBatchStep
		requiredLooks := map[string]bool{}
		if selected := selectedLooks[ch.ID]; len(selected) > 0 {
			byID := map[string]NovelCharacterLook{}
			for _, lk := range looks {
				byID[lk.ID] = lk
			}
			var require func(string)
			require = func(id string) {
				if id == "" || requiredLooks[id] {
					return
				}
				requiredLooks[id] = true
				// If an auto-pulled upstream look already has an image (and was not
				// explicitly selected by the user), reuse it and stop recursing (#747).
				if !selected[id] && initPaths[id] != "" {
					return
				}
				if parent, ok := byID[id]; ok {
					require(strings.TrimSpace(parent.SourceLookID))
				}
			}
			for id := range selected {
				lk, exists := byID[id]
				if !exists {
					continue
				}
				// Do NOT pull parent base models into the queue when the selected child look
				// will itself be skipped because it already has a valid up-to-date image.
				if skipExisting && !lk.NeedsUpdate && initPaths[lk.ID] != "" {
					continue
				}
				require(id)
				for idx, item := range looks {
					if item.ID != id || idx == 0 {
						continue
					}
					dm := normalizeLookDeriveMode(item.DeriveMode, item.LockBaseRef)
					if strings.TrimSpace(item.SourceLookID) == "" && dm != "independent" && !isBaseModelLook(item) {
						require(looks[0].ID)
					}
				}
			}
		}
		for _, idxs := range idxWaves {
			var waveSteps []assetKitBatchStep
			for _, idx := range idxs {
				lk := looks[idx]
				if selected := selectedLooks[ch.ID]; len(selected) > 0 && !selected[lk.ID] && !requiredLooks[lk.ID] {
					continue
				}
				existingPath := initPaths[lk.ID]
				isExplicit := len(selectedLooks[ch.ID]) == 0 || selectedLooks[ch.ID][lk.ID]
				// Never force-redraw an already-existing upstream dependency that the
				// user did not explicitly select (#747).
				if !isExplicit && existingPath != "" {
					skipped++
					continue
				}
				if skipExisting && !lk.NeedsUpdate && existingPath != "" {
					skipped++
					continue
				}
				dm := "independent"
				srcID := ""
				isBase := isBaseModelLook(lk)
				bRole := ""
				if isBase {
					bRole = effectiveBaseRole(lk)
					if bRole == "age" && strings.TrimSpace(lk.SourceLookID) != "" && strings.TrimSpace(lk.SourceLookID) != lk.ID {
						dm = "age_shift"
						srcID = strings.TrimSpace(lk.SourceLookID)
					} else {
						dm = "independent"
						srcID = ""
					}
				} else if idx > 0 || strings.TrimSpace(lk.SourceLookID) != "" {
					dm = normalizeLookDeriveMode(lk.DeriveMode, lk.LockBaseRef)
					if dm != "independent" {
						srcID = strings.TrimSpace(lk.SourceLookID)
						if srcID == "" && idx > 0 {
							srcID = looks[0].ID
						}
						if srcID == lk.ID {
							srcID = ""
							dm = "independent"
						}
					}
				}
				desc := firstStr(strings.TrimSpace(lk.Appearance), strings.TrimSpace(ch.Appearance), ch.Name)
				effStyle := firstStr(strings.TrimSpace(req.StyleID), strings.TrimSpace(lk.StyleID), strings.TrimSpace(req.ProjectStyleID), defaultStyle)
				stepLayout := "IP-002"
				stepRatio := "16:9"
				if bRole == "master" {
					// Only the multi-age frontal lineup omits the casting sheet layout.
					stepLayout = ""
				}
				st := assetKitBatchStep{
					kind:         "character",
					itemID:       ch.ID,
					name:         ch.Name,
					roleTag:      ch.RoleTag,
					baseFeatures: ch.BaseFeatures,
					lookID:       lk.ID, revision: lk.Revision,
					lookLabel:    lk.Label,
					periodTag:    lk.PeriodTag,
					age:          lk.Age,
					baseAge:      lk.BaseAge,
					baseRole:     bRole,
					identity:     lk.Identity,
					outfitScene:  lk.OutfitScene,
					deriveMode:   dm,
					isBaseModel:  isBase,
					sourceLookID: srcID,
					lockBaseRef:  (!isBase || bRole == "age") && dm != "independent" && srcID != "",
					baseRefPath:  initPaths[srcID],
					description:  desc,
					styleID:      effStyle,
					layout:       stepLayout,
					ratio:        stepRatio,
					isPrimary:    idx == 0 || idx == primIdx,
				}
				waveSteps = append(waveSteps, st)
				flatSteps = append(flatSteps, st)
			}
			if len(waveSteps) > 0 {
				stepWaves = append(stepWaves, waveSteps)
			}
		}
		if len(flatSteps) > 0 {
			units = append(units, assetKitBatchUnit{
				kind:             "character",
				itemID:           ch.ID,
				name:             ch.Name,
				initialLookPaths: initPaths,
				steps:            flatSteps,
				stepWaves:        stepWaves,
			})
			totalImgs += len(flatSteps)
		}
	}

	for _, pr := range kit.Props {
		if !filterAll && !wanted["prop:"+pr.ID] {
			continue
		}
		if skipExisting && !pr.NeedsUpdate && refSpecsFirstPath(pr.RefSpecs) != "" {
			skipped++
			continue
		}
		effStyle := firstStr(strings.TrimSpace(req.StyleID), strings.TrimSpace(pr.StyleID), defaultStyle)
		step := assetKitBatchStep{
			kind:        "prop",
			itemID:      pr.ID,
			name:        pr.Name,
			inscription: pr.Inscription, revision: pr.Revision,
			description: firstStr(strings.TrimSpace(pr.Description), pr.Name),
			styleID:     effStyle,
			ratio:       "1:1",
		}
		units = append(units, assetKitBatchUnit{
			kind:      "prop",
			itemID:    pr.ID,
			name:      pr.Name,
			steps:     []assetKitBatchStep{step},
			stepWaves: [][]assetKitBatchStep{{step}},
		})
		totalImgs++
	}

	for _, sc := range kit.Scenes {
		if !filterAll && !wanted["scene:"+sc.ID] {
			continue
		}
		exPath := refSpecsFirstPath(sc.RefSpecs)
		if exPath == "" && len(sc.Variants) > 0 {
			exPath = refSpecsFirstPath(sc.Variants[sceneVariantIndex(sc)].RefSpecs)
		}
		if skipExisting && !sc.NeedsUpdate && exPath != "" {
			skipped++
			continue
		}
		varStyle := ""
		if len(sc.Variants) > 0 {
			varStyle = sc.Variants[sceneVariantIndex(sc)].StyleID
		}
		effStyle := firstStr(strings.TrimSpace(req.StyleID), strings.TrimSpace(varStyle), defaultStyle)
		step := assetKitBatchStep{
			kind:   "scene",
			itemID: sc.ID,
			name:   sc.Name, revision: sc.Revision, variantID: sc.ActiveVariantID,
			description: firstStr(strings.TrimSpace(sc.Description), sc.Name),
			styleID:     effStyle,
			ratio:       "16:9",
		}
		units = append(units, assetKitBatchUnit{
			kind:      "scene",
			itemID:    sc.ID,
			name:      sc.Name,
			steps:     []assetKitBatchStep{step},
			stepWaves: [][]assetKitBatchStep{{step}},
		})
		totalImgs++
	}

	return units, totalImgs, skipped
}

func isAssetBatchGenFatalErr(err error) bool {
	if err == nil {
		return false
	}
	var ae *apiError
	if errors.As(err, &ae) {
		if ae.Status == http.StatusPaymentRequired || ae.Status == http.StatusUnauthorized ||
			ae.Code == "insufficient_cash" || ae.Code == "site_model_required" ||
			ae.Code == "asset_locked" || ae.Code == "resource_locked" || ae.Code == "insufficient_credits" {
			return true
		}
	}
	var se *site.APIError
	if errors.As(err, &se) {
		if se.Status == http.StatusPaymentRequired || se.Status == http.StatusUnauthorized ||
			se.Code == "insufficient_cash" || se.Code == "asset_locked" ||
			se.Code == "resource_locked" || se.Code == "insufficient_credits" {
			return true
		}
	}
	low := strings.ToLower(err.Error())
	for _, kw := range []string{"余额不足", "积分不足", "尚未解锁", "insufficient", "asset_locked", "resource_locked", "未登录", "登录已过期", "not logged in"} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func sceneVariantIndex(sc NovelScene) int {
	for i, v := range sc.Variants {
		if v.ID == sc.ActiveVariantID {
			return i
		}
	}
	return 0
}

func batchReview(k *AssetKit, step assetKitBatchStep) (*AssetReview, string) {
	switch step.kind {
	case "character":
		for i := range k.Characters {
			c := &k.Characters[i]
			if c.ID != step.itemID {
				continue
			}
			for j := range c.Looks {
				l := &c.Looks[j]
				if l.ID == step.lookID {
					return &l.AssetReview, refSpecsFirstPath(l.RefSpecs)
				}
			}
		}
	case "prop":
		for i := range k.Props {
			p := &k.Props[i]
			if p.ID == step.itemID {
				return &p.AssetReview, refSpecsFirstPath(p.RefSpecs)
			}
		}
	case "scene":
		for i := range k.Scenes {
			sc := &k.Scenes[i]
			if sc.ID == step.itemID && sc.ActiveVariantID == step.variantID {
				return &sc.AssetReview, refSpecsFirstPath(sc.RefSpecs)
			}
		}
	}
	return nil, ""
}

func confirmBatchAssets(k *AssetKit, units []assetKitBatchUnit) {
	for _, u := range units {
		for _, st := range u.steps {
			if review, _ := batchReview(k, st); review != nil {
				review.Pending = false
			}
		}
		if u.kind == "character" {
			for i := range k.Characters {
				if k.Characters[i].ID == u.itemID {
					k.Characters[i].Pending = false
				}
			}
		}
	}
}

func (s *Server) persistBatchGenImageToKit(kitID string, st assetKitBatchStep, imgPath string) (string, error) {
	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	kit, err := s.loadAssetKitDocUnlocked(kitID)
	if err != nil || kit == nil {
		return "", fmt.Errorf("未找到资产库")
	}
	prefix := st.itemID
	if st.kind == "character" && st.lookID != "" {
		prefix = st.itemID + "_" + st.lookID
	}
	staged := imgPath
	if sp, sErr := stageAssetKitImage(kit.ID, prefix, imgPath); sErr == nil && sp != "" {
		staged = sp
	}
	review, prev := batchReview(kit, st)
	if review == nil {
		return staged, fmt.Errorf("资产或造型已更改，结果保留在生成记录中")
	}
	if review.Revision != st.revision {
		review.PreviousImages = appendUniqueStrings(review.PreviousImages, staged)
		if _, err := s.saveAssetKitDocUnlocked(kit); err != nil {
			return staged, err
		}
		return staged, fmt.Errorf("生成期间设定已更改，旧结果已保留，未覆盖当前图片")
	}
	if prev != "" && prev != staged {
		review.PreviousImages = appendUniqueStrings(review.PreviousImages, prev)
	}
	review.NeedsUpdate = false
	review.Revision++
	review.ImageVersion = review.Revision
	switch st.kind {
	case "character":
		for i := range kit.Characters {
			if kit.Characters[i].ID != st.itemID {
				continue
			}
			ch := &kit.Characters[i]
			spec := []generateItemRef{{Path: staged, Role: "角色长相", Label: ch.Name, Note: st.description}}
			if len(ch.Looks) == 0 {
				ch.Looks = []NovelCharacterLook{{
					ID:         firstStr(st.lookID, "look_base"),
					Label:      firstStr(st.lookLabel, "默认常态"),
					Appearance: firstStr(ch.Appearance, st.description),
					RefSpecs:   spec,
				}}
				ch.ActiveLookID = ch.Looks[0].ID
				ch.RefSpecs = spec
			} else {
				matched := false
				for j := range ch.Looks {
					if ch.Looks[j].ID == st.lookID {
						ch.Looks[j].RefSpecs = spec
						matched = true
						break
					}
				}
				if !matched {
					ch.Looks[0].RefSpecs = spec
				}
				if st.isPrimary || refSpecsFirstPath(ch.RefSpecs) == "" {
					ch.RefSpecs = spec
				}
			}
			break
		}
	case "prop":
		for i := range kit.Props {
			if kit.Props[i].ID != st.itemID {
				continue
			}
			kit.Props[i].RefSpecs = []generateItemRef{{Path: staged, Role: "服装道具", Label: kit.Props[i].Name, Note: kit.Props[i].Description}}
			if kit.Props[i].StyleID == "" && st.styleID != "" {
				kit.Props[i].StyleID = st.styleID
			}
			break
		}
	case "scene":
		for i := range kit.Scenes {
			if kit.Scenes[i].ID != st.itemID {
				continue
			}
			spec := []generateItemRef{{Path: staged, Role: "场景氛围", Label: kit.Scenes[i].Name, Note: kit.Scenes[i].Description}}
			kit.Scenes[i].RefSpecs = spec
			if len(kit.Scenes[i].Variants) > 0 {
				kit.Scenes[i].Variants[sceneVariantIndex(kit.Scenes[i])].RefSpecs = spec
				if kit.Scenes[i].Variants[sceneVariantIndex(kit.Scenes[i])].StyleID == "" && st.styleID != "" {
					kit.Scenes[i].Variants[sceneVariantIndex(kit.Scenes[i])].StyleID = st.styleID
				}
			}
			break
		}
	}
	if _, err := s.saveAssetKitDocUnlocked(kit); err != nil {
		return staged, err
	}
	return staged, nil
}

func (s *Server) assetKitBatchGenStart(_ http.ResponseWriter, r *http.Request) (any, error) {
	s.EnsureAssetKitsMigrated()
	kitID := strings.TrimSpace(r.PathValue("id"))
	var req assetKitBatchGenReq
	if err := decode(r, &req); err != nil {
		return nil, err
	}

	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	kit, err := s.loadAssetKitDocUnlocked(kitID)
	if err != nil || kit == nil {
		return nil, notFound("未找到指定的资产库")
	}

	targetCharIDs := map[string]bool{}
	for _, t := range req.Items {
		if strings.EqualFold(strings.TrimSpace(t.Kind), "character") {
			targetCharIDs[strings.TrimSpace(t.ItemID)] = true
		}
	}
	baseAdded := false
	for i := range kit.Characters {
		if len(targetCharIDs) == 0 || targetCharIDs[kit.Characters[i].ID] {
			if ensureCharacterBaseModelLook(&kit.Characters[i], kit.DefaultStyleID) {
				baseAdded = true
			}
		}
	}
	if baseAdded {
		if _, err := s.saveAssetKitDocUnlocked(kit); err != nil {
			return nil, err
		}
	}

	units, totalImgs, skipped := planAssetKitBatchGen(kit, req)
	if totalImgs == 0 {
		return nil, bad("所选条目均已有图片（如需重绘请取消勾选「跳过已有图片」）")
	}

	// Collect all effective style/layout IDs and preflight protected resources
	// BEFORE confirming assets or spawning background workers (#982).
	var preflightStyles, preflightLayouts []string
	if st := strings.TrimSpace(req.StyleID); st != "" {
		preflightStyles = append(preflightStyles, st)
	}
	for _, unit := range units {
		for _, step := range unit.steps {
			if st := strings.TrimSpace(step.styleID); st != "" {
				preflightStyles = append(preflightStyles, st)
			}
			if ly := strings.TrimSpace(step.layout); ly != "" {
				preflightLayouts = append(preflightLayouts, ly)
			}
		}
	}
	if len(preflightStyles) == 0 {
		if st := strings.TrimSpace(req.ProjectStyleID); st != "" {
			preflightStyles = append(preflightStyles, st)
		}
		if st := strings.TrimSpace(kit.DefaultStyleID); st != "" {
			preflightStyles = append(preflightStyles, st)
		}
	}
	if lockErr := s.preflightLockedResources(r.Context(), preflightStyles, preflightLayouts); lockErr != nil {
		return nil, lockErr
	}

	// assetKitMu serializes submissions and result writes. Do not hold the
	// global job mutex across disk I/O.
	keys := make([]string, 0, totalImgs)
	for _, unit := range units {
		for _, step := range unit.steps {
			key := step.kind + ":" + step.itemID
			if step.kind == "character" && step.lookID != "" {
				key += ":" + step.lookID
			}
			keys = append(keys, key)
		}
	}
	assetKitBatchGenMu.Lock()
	if cur := assetKitBatchGenJobs[kitID]; cur != nil && cur.Status == "running" {
		for _, key := range keys {
			if cur.PendingKeys[key] {
				assetKitBatchGenMu.Unlock()
				return nil, bad("选中的资产或造型已在生图队列中，请勿重复提交")
			}
		}
	}
	assetKitBatchGenMu.Unlock()

	confirmBatchAssets(kit, units)
	if _, err := s.saveAssetKitDocUnlocked(kit); err != nil {
		return nil, err
	}
	concurrency := req.Concurrency
	if concurrency <= 0 {
		concurrency = 3
	}
	if concurrency > settings.MaxImageConcurrency {
		concurrency = settings.MaxImageConcurrency
	}
	resMode := strings.ToLower(strings.TrimSpace(req.Resolution))
	if resMode != "2k" && resMode != "4k" {
		resMode = "1k"
	}
	eraSpec := strings.TrimSpace(kit.EraSpec)
	worldSummary := strings.TrimSpace(kit.Summary)
	modelRef := strings.TrimSpace(req.ModelRef)

	assetKitBatchGenMu.Lock()
	job := assetKitBatchGenJobs[kitID]
	now := time.Now()
	if job == nil || job.Status != "running" || job.run.ctx.Err() != nil {
		runCtx, cancel := context.WithCancel(context.Background())
		job = &assetKitBatchGenJob{
			ID: "akg_" + newShortID(), KitID: kitID, Status: "running",
			Concurrency: concurrency, StartedAt: now.UTC().Format(time.RFC3339),
			FailedKeys: map[string]string{}, PendingKeys: map[string]bool{}, cancel: cancel,
			run: &assetKitBatchRun{ctx: runCtx, started: now, sem: make(chan struct{}, concurrency),
				active: map[string]int{}, looks: map[string]int{}, labels: map[string]string{}},
		}
		assetKitBatchGenJobs[kitID] = job
	}
	job.Total += totalImgs
	job.Skipped += skipped
	job.UpdatedAt = now.UTC().Format(time.RFC3339)
	for _, key := range keys {
		job.PendingKeys[key] = true
		delete(job.FailedKeys, key)
	}
	job.run.submissions++
	initialJob := cloneAssetKitBatchGenJob(job)
	assetKitBatchGenMu.Unlock()

	go func() {
		ctx, sem := job.run.ctx, job.run.sem
		var wg sync.WaitGroup
		waitTrue := true
		activeSet, activeLookSet := job.run.active, job.run.looks
		syncActiveLocked := func() {
			if job.Status != "running" {
				return
			}
			keys := make([]string, 0, len(activeSet))
			for k, cnt := range activeSet {
				if cnt > 0 {
					keys = append(keys, k)
				}
			}
			job.ActiveKeys = keys
			lKeys := make([]string, 0, len(activeLookSet))
			for k, cnt := range activeLookSet {
				if cnt > 0 {
					lKeys = append(lKeys, k)
				}
			}
			job.ActiveLookKeys = lKeys
			job.CurrentLabel = ""
			if job.Active > 1 {
				job.CurrentLabel = fmt.Sprintf("正在绘制 %d 张", job.Active)
			} else {
				for _, label := range job.run.labels {
					job.CurrentLabel = label
					break
				}
			}
		}

		for _, u := range units {
			if ctx.Err() != nil {
				break
			}
			wg.Add(1)
			go func(unit assetKitBatchUnit) {
				defer wg.Done()
				unitKey := unit.kind + ":" + unit.itemID
				var lookMu sync.Mutex
				lookPaths := map[string]string{}
				for k, v := range unit.initialLookPaths {
					lookPaths[k] = v
				}
				waves := unit.stepWaves
				if len(waves) == 0 && len(unit.steps) > 0 {
					for _, st := range unit.steps {
						waves = append(waves, []assetKitBatchStep{st})
					}
				}

				runStep := func(step assetKitBatchStep) {
					select {
					case sem <- struct{}{}:
						defer func() { <-sem }()
					case <-ctx.Done():
						return
					}
					if ctx.Err() != nil {
						return
					}
					lbl := unit.name
					if step.lookLabel != "" && step.lookLabel != "默认常态" {
						lbl = unit.name + " · " + step.lookLabel
					}
					lookKey := ""
					if step.kind == "character" && step.lookID != "" {
						lookKey = unitKey + ":" + step.lookID
					}

					assetKitBatchGenMu.Lock()
					if ctx.Err() != nil {
						assetKitBatchGenMu.Unlock()
						return
					}
					job.Active++
					activeSet[unitKey]++
					if lookKey != "" {
						activeLookSet[lookKey]++
					}
					targetKey := firstStr(lookKey, unitKey)
					job.run.labels[targetKey] = lbl
					syncActiveLocked()
					job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
					assetKitBatchGenMu.Unlock()

					effBaseRef := ""
					if step.deriveMode != "independent" && step.sourceLookID != "" {
						lookMu.Lock()
						effBaseRef = firstStr(lookPaths[step.sourceLookID], step.baseRefPath)
						lookMu.Unlock()
					}
					res, gErr := s.executeNovelAssetImage(ctx, novelAssetImageReq{
						Kind:         step.kind,
						ID:           step.itemID,
						Name:         step.name,
						RoleTag:      step.roleTag,
						BaseFeatures: step.baseFeatures,
						LookID:       step.lookID,
						LookLabel:    step.lookLabel,
						PeriodTag:    step.periodTag,
						Age:          step.age,
						BaseAge:      step.baseAge,
						BaseRole:     step.baseRole,
						Identity:     step.identity,
						OutfitScene:  step.outfitScene,
						BaseRefPath:  effBaseRef,
						LockBaseRef:  step.baseRole != "master" && step.deriveMode != "independent" && effBaseRef != "",
						IsBaseModel:  step.isBaseModel,
						DeriveMode:   step.deriveMode,
						EraSpec:      eraSpec,
						Inscription:  step.inscription,
						Description:  step.description,
						LookContrast: step.lookContrast,
						WorldSummary: worldSummary,
						Style:        step.styleID,
						Layout:       step.layout,
						Ratio:        step.ratio,
						ModelRef:     modelRef,
						Resolution:   resMode,
						Wait:         &waitTrue,
					})

					imgPath := ""
					if gErr == nil && res != nil {
						imgPath = strings.TrimSpace(asString(res["path"]))
						if imgPath == "" {
							if im, ok := res["image"].(map[string]any); ok {
								imgPath = strings.TrimSpace(asString(im["path"]))
							}
						}
						if imgPath == "" {
							gErr = fmt.Errorf("未返回图片路径")
						}
					}
					if gErr == nil && ctx.Err() != nil {
						gErr = ctx.Err()
					}
					if gErr == nil {
						stagedPath, pErr := s.persistBatchGenImageToKit(kitID, step, imgPath)
						if pErr != nil {
							gErr = pErr
						} else if step.lookID != "" && stagedPath != "" {
							lookMu.Lock()
							lookPaths[step.lookID] = stagedPath
							lookMu.Unlock()
						}
					}

					fatal := isAssetBatchGenFatalErr(gErr)
					assetKitBatchGenMu.Lock()
					delete(job.PendingKeys, targetKey)
					delete(job.run.labels, targetKey)
					if job.Active > 0 {
						job.Active--
					}
					if activeSet[unitKey] > 0 {
						activeSet[unitKey]--
					}
					if lookKey != "" && activeLookSet[lookKey] > 0 {
						activeLookSet[lookKey]--
					}
					syncActiveLocked()
					if gErr != nil {
						if ctx.Err() == nil || fatal {
							errCode, errExtra := extractStructuredError(gErr, s.siteBaseURL())
							job.Failed++
							job.LastError = gErr.Error()
							job.LastErrorCode = errCode
							job.LastErrorExtra = errExtra
							job.FailedKeys[firstStr(lookKey, unitKey)] = gErr.Error()
						}
					} else {
						job.Completed++
						delete(job.FailedKeys, firstStr(lookKey, unitKey))
					}
					job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
					if fatal {
						job.cancel()
					}
					assetKitBatchGenMu.Unlock()
				}

				// Run waves in dependency order; sibling looks inside the same wave fan out concurrently
				// while acquiring the shared per-step semaphore (deadlock-free).
				for _, wave := range waves {
					if ctx.Err() != nil {
						return
					}
					if len(wave) == 1 {
						runStep(wave[0])
						continue
					}
					var waveWG sync.WaitGroup
					for _, st := range wave {
						if ctx.Err() != nil {
							break
						}
						waveWG.Add(1)
						go func(sStep assetKitBatchStep) {
							defer waveWG.Done()
							runStep(sStep)
						}(st)
					}
					waveWG.Wait()
				}
			}(u)
		}
		wg.Wait()

		assetKitBatchGenMu.Lock()
		job.run.submissions--
		if job.run.submissions > 0 {
			assetKitBatchGenMu.Unlock()
			return
		}
		defer job.cancel()
		job.PendingKeys = nil
		job.Active = 0
		job.ActiveKeys = nil
		job.ActiveLookKeys = nil
		job.DurationMs = time.Since(job.run.started).Milliseconds()
		if job.Status == "running" {
			if ctx.Err() != nil && job.LastError == "" {
				job.Status = "stopped"
			} else if job.Failed > 0 && job.Completed == 0 {
				job.Status = "error"
			} else if ctx.Err() != nil {
				job.Status = "stopped"
			} else {
				job.Status = "done"
			}
		}
		job.CurrentLabel = ""
		job.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		assetKitBatchGenMu.Unlock()
	}()

	return map[string]any{"ok": true, "job": initialJob, "kit": kit}, nil
}

func (s *Server) assetKitBatchGenStatus(_ http.ResponseWriter, r *http.Request) (any, error) {
	kitID := strings.TrimSpace(r.PathValue("id"))
	assetKitBatchGenMu.Lock()
	defer assetKitBatchGenMu.Unlock()
	if j, ok := assetKitBatchGenJobs[kitID]; ok {
		return map[string]any{"job": cloneAssetKitBatchGenJob(j)}, nil
	}
	return map[string]any{"job": nil}, nil
}

func (s *Server) assetKitBatchGenStop(_ http.ResponseWriter, r *http.Request) (any, error) {
	kitID := strings.TrimSpace(r.PathValue("id"))
	assetKitBatchGenMu.Lock()
	defer assetKitBatchGenMu.Unlock()
	if j, ok := assetKitBatchGenJobs[kitID]; ok && j.Status == "running" && j.cancel != nil {
		j.cancel()
		j.Status = "stopped"
		j.PendingKeys = nil
		j.Active = 0
		j.CurrentLabel = ""
		j.ActiveKeys = nil
		j.ActiveLookKeys = nil
		j.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		return map[string]any{"ok": true}, nil
	}
	return map[string]any{"ok": false}, nil
}
