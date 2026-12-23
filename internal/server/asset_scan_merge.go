package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// AssetReview travels with the asset (including chapter links). An absent
// pending flag keeps existing, manually created assets usable.
type AssetReview struct {
	ScanName          string            `json:"scanName,omitempty"`
	Revision          int               `json:"assetRevision,omitempty"`
	ImageVersion      int               `json:"imageVersion,omitempty"`
	PreviousImages    []string          `json:"previousImages,omitempty"`
	Pending           bool              `json:"pending,omitempty"`
	NeedsUpdate       bool              `json:"needsUpdate,omitempty"`
	Suggestions       map[string]string `json:"suggestions,omitempty"`
	DetachedChapters  []string          `json:"detachedChapters,omitempty"`
	PreferredChapters []string          `json:"preferredChapters,omitempty"`
	ManualFields      map[string]bool   `json:"manualFields,omitempty"`
}

func backupScan(dir, id string, s *Server) error {
	path := filepath.Join(dir, novelStudioPlanningDir, novelStudioLastScanFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	snapshot := map[string]json.RawMessage{"report": raw}
	if id != "" {
		doc, err := s.DB.GetDoc(assetKitDocKind, id)
		if err != nil {
			return err
		}
		snapshot["kit"] = doc.Data
	}
	manifest, err := os.ReadFile(filepath.Join(dir, novelStudioManifestFile))
	if err != nil {
		return err
	}
	snapshot["manifest"] = manifest
	data, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	return writeJSONFileAtomic(path+".before-unification-"+newShortID()+".bak", data)
}

func (a *AssetReview) mergeField(key string, current *string, incoming string) {
	value := strings.TrimSpace(incoming)
	if value == "" || value == strings.TrimSpace(*current) {
		return
	}
	if strings.TrimSpace(*current) == "" && !a.ManualFields[key] {
		a.Revision++
		*current = value
		return
	}
	if a.Suggestions == nil {
		a.Suggestions = map[string]string{}
	}
	a.Suggestions[key] = value
}

func mergeVisualField(a *AssetReview, key string, current *string, incoming string, refs []generateItemRef) {
	before := *current
	a.mergeField(key, current, incoming)
	if before != *current && len(refs) > 0 {
		a.NeedsUpdate = true
	}
}

func withoutKeys(keys, exclude []string) []string {
	var out []string
	for _, k := range keys {
		if !slices.Contains(exclude, k) {
			out = append(out, k)
		}
	}
	return out
}
func (a *AssetReview) link(keys *[]string, incoming []string) {
	*keys = appendUniqueStrings(*keys, incoming...)
	a.DetachedChapters = withoutKeys(a.DetachedChapters, incoming)
}

// -2 denotes ambiguous names. Never choose the first of multiple matches.
func matchScanItem[T any](items []T, id, name string, aliases []string, fields func(T) (string, string, []string)) int {
	found := -1
	names := map[string]bool{normEntityKey(name): true}
	for _, a := range aliases {
		if k := normEntityKey(a); k != "" {
			names[k] = true
		}
	}
	for i, x := range items {
		xid, n, alts := fields(x)
		if id != "" && id == xid {
			return i
		}
		hit := names[normEntityKey(n)]
		for _, a := range alts {
			hit = hit || names[normEntityKey(a)]
		}
		if hit {
			if found != -1 {
				found = -2
			} else {
				found = i
			}
		}
	}
	return found
}
func scanChoice[T any](items []T, name string, review func(T) AssetReview) int {
	return slices.IndexFunc(items, func(x T) bool { return review(x).ScanName == normEntityKey(name) })
}

func matchScanCharacter(k *AssetKit, id, name string, aliases []string) int {
	if id == "" {
		if i := scanChoice(k.Characters, name, func(c NovelCharacter) AssetReview { return c.AssetReview }); i >= 0 {
			return i
		}
	}
	// Exact IDs and primary names take precedence. An alias shared by two
	// different primary names (for instance a military rank) is insufficient.
	exact, alternate := -1, -1
	key := normEntityKey(name)
	for i, c := range k.Characters {
		if id != "" && c.ID == id {
			return i
		}
		if normEntityKey(c.Name) == key {
			if exact != -1 {
				exact = -2
			} else {
				exact = i
			}
		} else if scanHasAlias(c.Aliases, key) || scanHasAlias(aliases, normEntityKey(c.Name)) {
			if alternate != -1 {
				alternate = -2
			} else {
				alternate = i
			}
		}
	}
	if exact != -1 {
		return exact
	}
	return alternate
}

var (
	reLookLabelAgePrefix = regexp.MustCompile(`^(?:\d{1,3}|[一二三四五六七八九十百零两]{1,4})(?:余|多)?岁(?:左右|出头)?`)
	reLookLabelFillers   = regexp.MustCompile(`幼童|幼年|童年|少年|少女|青年|壮年|中年|老年|成年|时期|阶段|造型|装扮|服饰|外观|形象|常态|默认|版本|版|款`)
)

// coreOutfitLabelKey strips age and generic wrapper words from a look label so
// synonymous names for the same outfit ("明光铠" vs "明光铠少年" vs "15岁明光铠")
// normalize to the same key, while distinct garments ("明光铠外罩素袍") stay separate (#831).
func coreOutfitLabelKey(label string) string {
	s := strings.TrimSpace(label)
	if s == "" {
		return ""
	}
	s = reLookLabelAgePrefix.ReplaceAllString(s, "")
	s = reLookLabelFillers.ReplaceAllString(s, "")
	core := normEntityKey(s)
	if utf8.RuneCountInString(core) < 2 {
		return normEntityKey(label)
	}
	return core
}

func looksCompatibleForDedup(labelA, ageA, periodA, modeA, labelB, ageB, periodB, modeB string) bool {
	na, nb := normEntityKey(labelA), normEntityKey(labelB)
	if na == "" || nb == "" {
		return false
	}
	ka, kb := canonicalizeAgeKey(ageA), canonicalizeAgeKey(ageB)
	if ka != "" && kb != "" && ka != kb {
		return false
	}
	if na == nb {
		return true
	}
	ca, cb := coreOutfitLabelKey(labelA), coreOutfitLabelKey(labelB)
	if utf8.RuneCountInString(ca) < 2 || ca != cb {
		return false
	}
	isStateA := strings.EqualFold(strings.TrimSpace(modeA), "state_variant") || inferLookDeriveMode(labelA, periodA, "") == "state_variant"
	isStateB := strings.EqualFold(strings.TrimSpace(modeB), "state_variant") || inferLookDeriveMode(labelB, periodB, "") == "state_variant"
	if isStateA != isStateB {
		return false
	}
	return true
}

func mergeScanAssets(k *AssetKit, b scanImport, auto bool) (added, merged, props, scenes int) {
	for _, sc := range b.Characters {
		name := strings.TrimSpace(sc.Name)
		if (!auto && !sc.Selected) || name == "" {
			continue
		}
		idx := matchScanCharacter(k, sc.MatchedKitID, name, sc.Aliases)
		if idx < 0 {
			c := NovelCharacter{ID: "char_" + newShortID(), Name: name, RoleTag: sc.RoleTag, Scope: sc.Scope, BaseFeatures: sc.BaseFeatures, Appearance: sc.Appearance}
			if sc.EntityKind == "creature" && c.RoleTag == "" {
				c.RoleTag = "妖兽"
			}
			c.Pending = auto
			if idx == -2 {
				c.ScanName = normEntityKey(name)
				c.Suggestions = map[string]string{"ambiguous": name}
			}
			k.Characters = append(k.Characters, c)
			idx = len(k.Characters) - 1
			added++
		} else {
			merged++
		}
		c := &k.Characters[idx]
		fillCharacterVoice(c, sc.VoicePrompt)
		c.link(&c.ChapterKeys, sc.ChapterKeys)
		c.Revision++
		c.Aliases = appendUniqueStrings(c.Aliases, sc.Aliases...)
		previousBase := c.BaseFeatures
		c.mergeField("baseFeatures", &c.BaseFeatures, sc.BaseFeatures)
		if previousBase != c.BaseFeatures {
			for i := range c.Looks {
				l := &c.Looks[i]
				l.Revision++
				if len(l.RefSpecs) > 0 {
					l.NeedsUpdate = true
				}
			}
		}
		if len(c.Looks) == 0 {
			c.ActiveLookID = "look_" + newShortID()
			c.Looks = []NovelCharacterLook{{ID: c.ActiveLookID, Label: "默认常态", Appearance: c.Appearance, RefSpecs: c.RefSpecs, AssetReview: AssetReview{Pending: c.Pending}}}
		}
		baseIdx := 0
		for i := range c.Looks {
			if !c.Looks[i].IsBaseModel && !isBaseModelLabel(c.Looks[i].Label) {
				baseIdx = i
				break
			}
		}
		base := &c.Looks[baseIdx]
		mergeVisualField(&base.AssetReview, "appearance", &base.Appearance, sc.Appearance, base.RefSpecs)
		base.ChapterKeys = appendUniqueStrings(base.ChapterKeys, c.ChapterKeys...)
		for _, lk := range sc.Looks {
			label := strings.TrimSpace(lk.Label)
			if label == "" {
				continue
			}
			i := slices.IndexFunc(c.Looks, func(l NovelCharacterLook) bool {
				if l.IsBaseModel || isBaseModelLabel(l.Label) {
					return false
				}
				return looksCompatibleForDedup(l.Label, l.Age, l.PeriodTag, l.DeriveMode, label, lk.Age, lk.PeriodTag, inferLookDeriveMode(label, lk.PeriodTag, lk.Appearance))
			})
			if i < 0 {
				mode := inferLookDeriveMode(label, lk.PeriodTag, lk.Appearance)
				if !effectiveLookLockBase(lk) {
					mode = "independent"
				}
				look := NovelCharacterLook{ID: "look_" + newShortID(), Label: label, PeriodTag: lk.PeriodTag, Age: lk.Age, BaseAge: lk.BaseAge, Identity: lk.Identity, OutfitScene: lk.OutfitScene, LockBaseRef: mode != "independent", DeriveMode: mode}
				if look.LockBaseRef {
					look.SourceLookID = c.Looks[0].ID
				}
				look.Pending = auto
				i = len(c.Looks)
				c.Looks = append(c.Looks, look)
			}
			l := &c.Looks[i]
			if strings.TrimSpace(lk.Identity) != "" {
				l.Identity = strings.TrimSpace(lk.Identity)
			}
			if strings.TrimSpace(lk.Age) != "" {
				l.Age = strings.TrimSpace(lk.Age)
			}
			if strings.TrimSpace(lk.BaseAge) != "" {
				l.BaseAge = strings.TrimSpace(lk.BaseAge)
			}
			if strings.TrimSpace(lk.OutfitScene) != "" {
				l.OutfitScene = strings.TrimSpace(lk.OutfitScene)
			}
			mergeVisualField(&l.AssetReview, "appearance", &l.Appearance, lk.Appearance, l.RefSpecs)
			keys := lk.ChapterKeys
			if len(keys) == 0 && len(sc.ChapterKeys) == 1 {
				keys = sc.ChapterKeys
			}
			l.ChapterKeys = appendUniqueStrings(l.ChapterKeys, keys...)
		}
		// Avoid creating a redundant "默认常态" image when the scan already supplies 2+ named looks.
		if len(c.Looks) >= 3 && c.Looks[0].Label == "默认常态" && len(c.Looks[0].RefSpecs) == 0 {
			c.Looks = c.Looks[1:]
		}
		ensureCharacterBaseModelLook(c, k.DefaultStyleID)
	}
	for _, x := range b.Props {
		if (!auto && !x.Selected) || strings.TrimSpace(x.Name) == "" {
			continue
		}
		i := matchScanItem(k.Props, x.MatchedKitID, x.Name, nil, func(p NovelProp) (string, string, []string) { return p.ID, p.Name, p.Aliases })
		if i == -2 {
			if choice := scanChoice(k.Props, x.Name, func(p NovelProp) AssetReview { return p.AssetReview }); choice >= 0 {
				i = choice
			}
		}
		if i < 0 {
			// Skip auto-importing one-off ephemeral props during background scans (#833).
			if auto && strings.EqualFold(strings.TrimSpace(x.Scope), "ephemeral") {
				continue
			}
			p := NovelProp{ID: "prop_" + newShortID(), Name: x.Name, StyleID: k.DefaultStyleID, Scope: x.Scope}
			p.Pending = auto
			if i == -2 {
				p.ScanName = normEntityKey(x.Name)
				p.Suggestions = map[string]string{"ambiguous": x.Name}
			}
			k.Props = append(k.Props, p)
			i = len(k.Props) - 1
			props++
		}
		p := &k.Props[i]
		p.link(&p.ChapterKeys, x.ChapterKeys)
		mergeVisualField(&p.AssetReview, "description", &p.Description, x.Description, p.RefSpecs)
	}
	for _, x := range b.Scenes {
		if (!auto && !x.Selected) || strings.TrimSpace(x.Name) == "" {
			continue
		}
		i := matchScanItem(k.Scenes, x.MatchedKitID, x.Name, nil, func(p NovelScene) (string, string, []string) { return p.ID, p.Name, nil })
		if i == -2 {
			if choice := scanChoice(k.Scenes, x.Name, func(p NovelScene) AssetReview { return p.AssetReview }); choice >= 0 {
				i = choice
			}
		}
		if i < 0 {
			p := NovelScene{ID: "scene_" + newShortID(), Name: x.Name, Scope: x.Scope}
			p.Pending = auto
			if i == -2 {
				p.ScanName = normEntityKey(x.Name)
				p.Suggestions = map[string]string{"ambiguous": x.Name}
			}
			k.Scenes = append(k.Scenes, p)
			i = len(k.Scenes) - 1
			scenes++
		}
		p := &k.Scenes[i]
		p.link(&p.ChapterKeys, x.ChapterKeys)
		mergeVisualField(&p.AssetReview, "description", &p.Description, x.Description, p.RefSpecs)
	}
	return
}

func (a *AssetReview) markEdit(field string) {
	if a.ManualFields == nil {
		a.ManualFields = map[string]bool{}
	}
	a.ManualFields[field] = true
}
func (a *AssetReview) edited(old AssetReview, before, after []generateItemRef, changed bool) error {
	if old.Revision != a.Revision {
		return bad("资产已更新，请刷新后重新编辑")
	}
	prev, next := refSpecsFirstPath(before), refSpecsFirstPath(after)
	if changed || prev != next {
		a.Revision++
	}
	if prev != next {
		if prev != "" {
			a.PreviousImages = appendUniqueStrings(old.PreviousImages, prev)
		}
		a.NeedsUpdate = false
		a.ImageVersion = a.Revision
	} else if changed && next != "" {
		a.NeedsUpdate = true
	}
	return nil
}

func reviewCharacterEdits(old NovelCharacter, c *NovelCharacter) error {
	shared := old.Name != c.Name || old.BaseFeatures != c.BaseFeatures || old.RoleTag != c.RoleTag
	if old.BaseFeatures != c.BaseFeatures {
		c.markEdit("baseFeatures")
	}
	if err := c.edited(old.AssetReview, nil, nil, true); err != nil {
		return err
	}
	for i := range c.Looks {
		l := &c.Looks[i]
		for _, before := range old.Looks {
			if l.ID != before.ID {
				continue
			}
			if before.Appearance != l.Appearance {
				l.markEdit("appearance")
			}
			changed := shared || before.Appearance != l.Appearance || before.Label != l.Label || before.StyleID != l.StyleID || before.SourceLookID != l.SourceLookID || before.DeriveMode != l.DeriveMode
			if err := l.edited(before.AssetReview, before.RefSpecs, l.RefSpecs, changed); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Server) mergeKitAsset(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct{ Kind, SourceID, TargetID string }
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if body.SourceID == body.TargetID {
		return nil, bad("不能合并同一项")
	}
	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	kit, err := s.loadAssetKitDocUnlocked(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	merge := func(dest *AssetReview, src AssetReview, keys *[]string, extra []string) {
		dest.link(keys, extra)
		dest.Revision++
		if src.ScanName != "" {
			dest.ScanName = src.ScanName
		}
	}
	switch body.Kind {
	case "character":
		src, dst := -1, -1
		for i, c := range kit.Characters {
			if c.ID == body.SourceID {
				src = i
			}
			if c.ID == body.TargetID {
				dst = i
			}
		}
		if src < 0 || dst < 0 {
			return nil, bad("角色已变更")
		}
		a, b := kit.Characters[src], &kit.Characters[dst]
		merge(&b.AssetReview, a.AssetReview, &b.ChapterKeys, a.ChapterKeys)
		b.Aliases = appendUniqueStrings(b.Aliases, append([]string{a.Name}, a.Aliases...)...)
		b.mergeField("baseFeatures", &b.BaseFeatures, a.BaseFeatures)
		for _, l := range a.Looks {
			if slices.ContainsFunc(b.Looks, func(x NovelCharacterLook) bool { return x.ID == l.ID }) {
				l.ID = "look_" + newShortID()
			}
			if slices.ContainsFunc(b.Looks, func(x NovelCharacterLook) bool { return x.Label == l.Label }) {
				l.Label = a.Name + " · " + l.Label
			}
			b.Looks = append(b.Looks, l)
		}
		if kit.NarratorCharacterID == a.ID {
			kit.NarratorCharacterID = b.ID
		}
		kit.Characters = slices.Delete(kit.Characters, src, src+1)
	case "prop":
		src, dst := -1, -1
		for i, p := range kit.Props {
			if p.ID == body.SourceID {
				src = i
			}
			if p.ID == body.TargetID {
				dst = i
			}
		}
		if src < 0 || dst < 0 {
			return nil, bad("道具已变更")
		}
		a, b := kit.Props[src], &kit.Props[dst]
		merge(&b.AssetReview, a.AssetReview, &b.ChapterKeys, a.ChapterKeys)
		b.mergeField("description", &b.Description, a.Description)
		b.Aliases = appendUniqueStrings(b.Aliases, append([]string{a.Name}, a.Aliases...)...)
		b.PreviousImages = appendUniqueStrings(b.PreviousImages, refSpecsFirstPath(a.RefSpecs))
		kit.Props = slices.Delete(kit.Props, src, src+1)
	case "scene":
		src, dst := -1, -1
		for i, p := range kit.Scenes {
			if p.ID == body.SourceID {
				src = i
			}
			if p.ID == body.TargetID {
				dst = i
			}
		}
		if src < 0 || dst < 0 {
			return nil, bad("场景已变更")
		}
		a, b := kit.Scenes[src], &kit.Scenes[dst]
		merge(&b.AssetReview, a.AssetReview, &b.ChapterKeys, a.ChapterKeys)
		b.mergeField("description", &b.Description, a.Description)
		b.PreviousImages = appendUniqueStrings(b.PreviousImages, refSpecsFirstPath(a.RefSpecs))
		kit.Scenes = slices.Delete(kit.Scenes, src, src+1)
	default:
		return nil, bad("不支持的资产类型")
	}
	saved, err := s.saveAssetKitDocUnlocked(kit)
	if err != nil {
		return nil, err
	}
	return map[string]any{"kit": saved}, nil
}
