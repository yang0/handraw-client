package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	_ "golang.org/x/image/webp"
	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/harnesses"
	"github.com/yang0/handraw-client/internal/profile"
	"github.com/yang0/handraw-client/internal/prompt"
	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/store"
)

func normMineKind(k string) string {
	switch strings.ToLower(strings.TrimSpace(k)) {
	case "style", "styles":
		return "style"
	case "layout", "layouts":
		return "layout"
	case "recipe", "recipes":
		return "recipe"
	case "asset", "assets":
		return "asset"
	}
	return k
}

func (s *Server) mineList(w http.ResponseWriter, r *http.Request) (any, error) {
	kind := normMineKind(r.PathValue("kind"))
	if kind == "" {
		kind = "recipe"
	}
	switch kind {
	case "style", "layout":
		s.importProfileLibraryToDB()
		docs, err := s.DB.ListDocs(kind, false)
		if err != nil {
			return nil, err
		}
		var items []json.RawMessage
		for _, d := range docs {
			var m map[string]any
			if json.Unmarshal(d.Data, &m) == nil {
				s.sanitizeAndHealMineCover(kind, d.ID, m)
				m["docId"] = d.ID
				m["remoteId"] = d.RemoteID
				m["remoteRev"] = d.RemoteRev
				m["dirty"] = d.Dirty
				if pub := s.publishedState(d.ID); pub != nil {
					m["published"] = pub
				}
				if b, err := json.Marshal(m); err == nil {
					items = append(items, b)
				}
			}
		}
		if items == nil {
			items = []json.RawMessage{}
		}
		return map[string]any{"items": items, "total": len(items)}, nil

	case "recipe":
		out := []profile.Recipe{}
		seen := map[string]bool{}
		docMeta := map[string]store.Doc{}
		if docs, err := s.DB.ListDocs("recipe", true); err == nil {
			for _, d := range docs {
				docMeta[d.ID] = d
			}
		}
		enrichSync := func(rec *profile.Recipe) {
			rec.Builtin = false
			if d, ok := docMeta[rec.ID]; ok {
				if d.RemoteID != "" {
					rec.Remote = &profile.RecipeRemote{ID: d.RemoteID, Revision: d.RemoteRev}
					if d.Dirty {
						rec.SyncStatus = "pending"
					} else {
						rec.SyncStatus = "synced"
					}
				} else if d.Dirty {
					rec.SyncStatus = "pending"
				} else {
					rec.SyncStatus = "local"
				}
			} else if rec.Remote != nil && rec.Remote.ID != "" {
				rec.SyncStatus = "synced"
			} else {
				rec.SyncStatus = "local"
			}
		}
		if list, err := profile.ListRecipes(); err == nil {
			for _, rec := range list {
				if rec.Builtin || strings.HasPrefix(rec.ID, "rcp_builtin_") {
					continue
				}
				if d, ok := docMeta[rec.ID]; ok && d.Deleted {
					continue
				}
				enrichSync(&rec)
				seen[rec.ID] = true
				out = append(out, rec)
			}
		}
		if docs, err := s.DB.ListDocs("recipe", false); err == nil {
			for _, d := range docs {
				var rec profile.Recipe
				if json.Unmarshal(d.Data, &rec) == nil && rec.ID != "" && !rec.Builtin && !strings.HasPrefix(rec.ID, "rcp_builtin_") && !seen[rec.ID] {
					enrichSync(&rec)
					seen[rec.ID] = true
					out = append(out, rec)
				}
			}
		}
		return map[string]any{"items": out, "total": len(out)}, nil

	case "asset":
		refs := s.listDefaultKitRefs()
		var out []map[string]any
		seen := map[string]bool{}
		for _, rf := range refs {
			if rf.ID != "" {
				seen[rf.ID] = true
			}
			out = append(out, map[string]any{
				"id":      rf.ID,
				"kind":    firstStr(rf.Category, "other"),
				"name":    rf.Name,
				"name_en": rf.NameEn,
				"image":   rf.Image,
				"tags":    rf.Tags,
				"source":  firstStr(rf.Source, "local"),
			})
		}
		for _, tk := range profile.ListTukuAssets() {
			if seen[tk.ID] {
				continue
			}
			out = append(out, map[string]any{
				"id":     tk.ID,
				"kind":   tk.Kind,
				"name":   tk.Name,
				"nameEn": tk.NameEn,
				"image":  tk.FilePath,
				"source": "skill",
			})
		}
		if out == nil {
			out = []map[string]any{}
		}
		return map[string]any{"items": out, "total": len(out)}, nil
	default:
		return nil, bad("未知个人资源类型：" + kind)
	}
}

func (s *Server) importProfileLibraryToDB() {
	lib, _, err := profile.ReadLibrary()
	if err != nil || len(lib) == 0 {
		return
	}
	for _, it := range lib {
		if it.Kind != "style" && it.Kind != "layout" {
			continue
		}
		docID := it.ID
		if _, err := s.DB.GetDoc(it.Kind, docID); err == nil {
			continue
		}
		var payload []byte
		if it.Kind == "style" {
			num := ""
			if raw, ok := it.Extra["local_number"]; ok {
				_ = json.Unmarshal(raw, &num)
			}
			if num == "" {
				num = s.nextCustomCode("style", "MY-S-")
			}
			st := resources.Style{
				Number:         num,
				Group:          "MY 我的画风 / My Styles",
				GroupCode:      "MY",
				GroupZh:        "我的画风",
				GroupEn:        "My Styles",
				GenerationName: it.Name,
				NameZh:         it.Name,
				Traits:         it.PromptZh,
				TraitsEn:       it.PromptEn,
				License:        it.License,
				Source:         "mine",
			}
			if it.Section == "collected" {
				st.Source = "unlocked"
			}
			payload, _ = json.Marshal(st)
		} else {
			id := ""
			if raw, ok := it.Extra["local_number"]; ok {
				_ = json.Unmarshal(raw, &id)
			}
			if id == "" {
				id = s.nextCustomCode("layout", "MY-L-")
			}
			lay := resources.Layout{
				ID:       id,
				Category: "mine",
				Name:     it.Name,
				PromptZh: it.PromptZh,
				PromptEn: it.PromptEn,
				Source:   "mine",
			}
			payload, _ = json.Marshal(lay)
		}
		doc := store.Doc{Kind: it.Kind, ID: docID, Name: it.Name, Data: payload, Dirty: it.Section == "owned"}
		_ = s.DB.PutDoc(&doc)
	}
}

func (s *Server) nextCustomCode(kind, prefix string) string {
	docs, _ := s.DB.ListDocs(kind, true)
	maxN := 0
	for _, d := range docs {
		var m map[string]any
		if json.Unmarshal(d.Data, &m) == nil {
			code, _ := m["number"].(string)
			if code == "" {
				code, _ = m["id"].(string)
			}
			if strings.HasPrefix(code, prefix) {
				var n int
				if _, err := fmt.Sscanf(strings.TrimPrefix(code, prefix), "%d", &n); err == nil && n > maxN {
					maxN = n
				}
			}
		}
	}
	return fmt.Sprintf("%s%03d", prefix, maxN+1)
}

func (s *Server) minePut(w http.ResponseWriter, r *http.Request) (any, error) {
	kind := normMineKind(r.PathValue("kind"))
	switch kind {
	case "style":
		return s.putCustomStyle(r)
	case "layout":
		return s.putCustomLayout(r)
	case "recipe":
		return s.putRecipe(r)
	case "asset":
		return s.putCustomAsset(r)
	default:
		return nil, bad("未知个人资源类型：" + kind)
	}
}

// promoteCachedResourceImage copies a temporary image residing under appdir.Cache()
// (e.g. cache/note-remix or cache/tmp) into durable appdir.Library()/uploads storage
// so custom style/layout covers survive cache cleanup (#523).
func promoteCachedResourceImage(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" || strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://") || strings.HasPrefix(p, "data:") {
		return p
	}
	cacheRoot := filepath.Clean(appdir.Cache())
	cleanP := filepath.Clean(p)
	rel, relErr := filepath.Rel(cacheRoot, cleanP)
	if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		// Covers can originate from completed works or article uploads. Copy
		// existing external files into the durable library before persisting.
		// Previously only cache/ was promoted, so cleanup of works/ broke covers.
		if !filepath.IsAbs(cleanP) {
			return p
		}
		libraryRel, libraryErr := filepath.Rel(filepath.Clean(appdir.Library()), cleanP)
		if libraryErr == nil && libraryRel != ".." && !strings.HasPrefix(libraryRel, ".."+string(filepath.Separator)) {
			return p
		}
	}
	data, err := os.ReadFile(cleanP)
	if err != nil || len(data) == 0 || len(data) > 40<<20 {
		return p
	}
	saved, err := saveUploadedBytes(data, filepath.Base(cleanP))
	if err != nil || saved.Path == "" {
		return p
	}
	return saved.Path
}

// isValidLocalCoverFile verifies a local cover path exists, is non-empty, and has
// a decodable image header (PNG/JPEG/GIF/WebP) so dead or corrupted paths are never
// persisted or served as broken thumbnails (#893).
func isValidLocalCoverFile(path string) bool {
	p := strings.TrimSpace(path)
	if p == "" || isRemoteResourceImageURL(p) || strings.HasPrefix(p, "data:") || strings.HasPrefix(p, "/files/") {
		return false
	}
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() || st.Size() <= 0 || st.Size() > 40<<20 {
		return false
	}
	_, _, err = image.DecodeConfig(f)
	return err == nil
}

var coverHealInFlight sync.Map

// sanitizeAndHealMineCover strips dead local cover paths from API responses (preventing
// broken 404 thumbnails in the style/layout list) and asynchronously re-downloads missing
// covers from remoteImageUrl when available (#893).
func (s *Server) sanitizeAndHealMineCover(kind, docID string, m map[string]any) {
	if m == nil {
		return
	}
	rawImg := strings.TrimSpace(asString(m["image"]))
	remoteURL := strings.TrimSpace(asString(m["remoteImageUrl"]))

	validImgs := []string{}
	if arr, ok := m["images"].([]any); ok && len(arr) > 0 {
		for _, v := range arr {
			p := strings.TrimSpace(asString(v))
			if p == "" {
				continue
			}
			if isRemoteResourceImageURL(p) || strings.HasPrefix(p, "data:") || isValidLocalCoverFile(p) {
				validImgs = append(validImgs, p)
			}
		}
		m["images"] = validImgs
	}

	imgOK := rawImg != "" && (isRemoteResourceImageURL(rawImg) || strings.HasPrefix(rawImg, "data:") || isValidLocalCoverFile(rawImg))
	if !imgOK {
		if len(validImgs) > 0 {
			m["image"] = validImgs[0]
			imgOK = true
		} else {
			m["image"] = ""
		}
	}

	if !imgOK && isRemoteResourceImageURL(remoteURL) && s.Site != nil && s.Site.LoggedIn() && s.DB != nil {
		s.schedulePrivateCoverHeal(kind, docID, remoteURL)
	}
}

func (s *Server) schedulePrivateCoverHeal(kind, docID, remoteURL string) {
	key := kind + ":" + docID + ":" + remoteURL
	if _, loaded := coverHealInFlight.LoadOrStore(key, struct{}{}); loaded {
		return
	}
	go func() {
		defer coverHealInFlight.Delete(key)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		localPath := s.downloadPrivateResourceCover(ctx, remoteURL)
		if localPath == "" {
			return
		}
		s.syncResMu.Lock()
		defer s.syncResMu.Unlock()
		d, err := s.DB.GetDoc(kind, docID)
		if err != nil {
			return
		}
		var raw map[string]any
		if json.Unmarshal(d.Data, &raw) != nil {
			return
		}
		if cur := strings.TrimSpace(asString(raw["image"])); cur != "" && isValidLocalCoverFile(cur) {
			return
		}
		raw["image"] = localPath
		raw["images"] = []string{localPath}
		if b, err := json.Marshal(raw); err == nil {
			d.Data = b
			_ = s.DB.PutDoc(&d)
		}
	}()
}

func cleanLocalImageList(cover string, list []string) (string, []string) {
	seen := map[string]bool{}
	out := make([]string, 0, len(list)+1)
	add := func(raw string) {
		p := promoteCachedResourceImage(strings.TrimSpace(raw))
		if p == "" || seen[p] {
			return
		}
		if !isRemoteResourceImageURL(p) && !strings.HasPrefix(p, "data:") && !isValidLocalCoverFile(p) {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	add(cover)
	for _, item := range list {
		add(item)
		if len(out) >= 5 {
			break
		}
	}
	if len(out) == 0 {
		return "", nil
	}
	return out[0], out
}

func (s *Server) putCustomStyle(r *http.Request) (any, error) {
	var body struct {
		DocID          string   `json:"docId"`
		Number         string   `json:"number"`
		Name           string   `json:"name"`
		GenerationName string   `json:"generation_name"`
		Reference      string   `json:"reference"`
		Description    string   `json:"description"`
		Traits         string   `json:"traits"`
		TraitsEn       string   `json:"traitsEn"`
		Image          string   `json:"image"`
		Images         []string `json:"images"`
		License        string   `json:"license"`
		Tags           []string `json:"tags"`
		Strict         bool     `json:"strict"`
		RequireCover   bool     `json:"requireCover"`
		CoverOnly      bool     `json:"coverOnly"`
		AutoShareSkip  bool     `json:"autoShareSkip"`
		AutoSharePrice int      `json:"autoSharePrice"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if body.CoverOnly {
		cover, imgList := cleanLocalImageList(body.Image, body.Images)
		if cover == "" {
			return nil, bad("所选画风封面图不存在或已损坏，请重新上传或选择图片")
		}
		s.syncResMu.Lock()
		docID := strings.TrimSpace(body.DocID)
		var oldDoc store.Doc
		var oldStyle resources.Style
		found := false
		if docID != "" {
			if existing, err := s.DB.GetDoc("style", docID); err == nil {
				oldDoc = existing
				_ = json.Unmarshal(existing.Data, &oldStyle)
				found = true
			}
		}
		if !found && strings.TrimSpace(body.Number) != "" {
			wantNum := strings.ToUpper(strings.TrimSpace(body.Number))
			if docs, err := s.DB.ListDocs("style", false); err == nil {
				for _, d := range docs {
					var st resources.Style
					if json.Unmarshal(d.Data, &st) == nil && strings.ToUpper(strings.TrimSpace(st.Number)) == wantNum {
						docID = d.ID
						oldDoc = d
						oldStyle = st
						found = true
						break
					}
				}
			}
		}
		if !found {
			s.syncResMu.Unlock()
			return nil, notFound("找不到要更新封面的自建画风")
		}
		oldStyle.Image = cover
		oldStyle.Images = imgList
		oldStyle.RemoteImageURL = ""
		b, _ := json.Marshal(oldStyle)
		doc := store.Doc{
			Kind:      "style",
			ID:        docID,
			Name:      firstStr(oldDoc.Name, oldStyle.NameZh, oldStyle.GenerationName),
			Data:      b,
			Dirty:     true,
			CreatedAt: oldDoc.CreatedAt,
			RemoteID:  oldDoc.RemoteID,
			RemoteRev: oldDoc.RemoteRev,
		}
		if err := s.DB.PutDoc(&doc); err != nil {
			s.syncResMu.Unlock()
			return nil, err
		}
		numRaw, _ := json.Marshal(oldStyle.Number)
		_ = profile.UpsertLibrary(profile.PersonalResource{
			ID:       docID,
			Kind:     "style",
			Name:     firstStr(oldStyle.NameZh, oldStyle.GenerationName, oldDoc.Name),
			PromptZh: oldStyle.Traits,
			PromptEn: oldStyle.TraitsEn,
			License:  oldStyle.License,
			Section:  "owned",
			Examples: imgList,
			Extra:    map[string]json.RawMessage{"local_number": numRaw},
		})
		s.syncResMu.Unlock()
		if settings.Get().AutoSyncResources && s.Site != nil && s.Site.LoggedIn() {
			go func() { _, _ = s.syncResourcesInternal(context.Background()) }()
		}
		return map[string]any{"style": oldStyle, "docId": docID, "coverOnly": true}, nil
	}
	name := strings.TrimSpace(firstStr(body.Name, body.GenerationName))
	if name == "" {
		return nil, bad("画风名称不能为空")
	}
	traits := strings.TrimSpace(firstStr(body.Description, body.Traits, body.TraitsEn))
	if traits == "" {
		return nil, bad("请填写画风视觉特征描述")
	}
	traitsEn := strings.TrimSpace(firstStr(body.TraitsEn, traits))
	violations := prompt.CheckTraitViolations(traits)
	if body.Strict && len(violations) > 0 {
		return nil, &apiError{Status: 400, Code: "trait_subject_violation", Msg: "画风特征不能包含具体人物、服饰或场景：" + strings.Join(violations, "、")}
	}
	docID := strings.TrimSpace(body.DocID)
	if docID == "" {
		docID = "mine:" + uuid.NewString()
	}
	cover, imgList := cleanLocalImageList(body.Image, body.Images)
	if strings.TrimSpace(body.Image) != "" && cover == "" {
		return nil, bad("所选画风封面图不存在或已损坏，请重新上传或选择图片")
	}
	if body.RequireCover && cover == "" {
		return nil, bad("请先为画风添加一张有效的参考封面图")
	}
	s.syncResMu.Lock()
	var oldStyle resources.Style
	var oldDoc store.Doc
	hasOld := false
	if existing, err := s.DB.GetDoc("style", docID); err == nil {
		oldDoc = existing
		hasOld = true
		_ = json.Unmarshal(existing.Data, &oldStyle)
	}
	num := strings.TrimSpace(firstStr(body.Number, oldStyle.Number))
	if num == "" {
		num = s.nextCustomCode("style", "MY-S-")
	}
	if strings.TrimSpace(body.License) == "" {
		body.License = firstStr(oldStyle.License, "个人与商业创作输出允许，原包不允许再次分发")
	}
	remoteImgURL := ""
	if cover != "" && cover == oldStyle.Image {
		remoteImgURL = oldStyle.RemoteImageURL
	}
	st := resources.Style{
		Number:         num,
		Group:          "MY 我的画风 / My Styles",
		GroupCode:      "MY",
		GroupZh:        "我的画风",
		GroupEn:        "My Styles",
		Reference:      firstStr(resources.CleanStyleReference(body.Reference), resources.CleanStyleReference(oldStyle.Reference)),
		GenerationName: firstStr(body.GenerationName, name),
		NameZh:         name,
		Traits:         traits,
		TraitsEn:       traitsEn,
		Image:          cover,
		Images:         imgList,
		RemoteImageURL: remoteImgURL,
		License:        body.License,
		Tags:           body.Tags,
		Source:         "mine",
	}
	b, _ := json.Marshal(st)
	doc := store.Doc{Kind: "style", ID: docID, Name: name, Data: b, Dirty: true}
	if hasOld {
		doc.CreatedAt = oldDoc.CreatedAt
		doc.RemoteID = oldDoc.RemoteID
		doc.RemoteRev = oldDoc.RemoteRev
	}
	if err := s.DB.PutDoc(&doc); err != nil {
		s.syncResMu.Unlock()
		return nil, err
	}
	numRaw, _ := json.Marshal(num)
	_ = profile.UpsertLibrary(profile.PersonalResource{
		ID:       docID,
		Kind:     "style",
		Name:     name,
		PromptZh: st.Traits,
		PromptEn: st.TraitsEn,
		License:  st.License,
		Section:  "owned",
		Examples: imgList,
		Extra:    map[string]json.RawMessage{"local_number": numRaw},
	})
	s.syncResMu.Unlock()
	if settings.Get().AutoSyncResources && s.Site.LoggedIn() {
		go func() { _, _ = s.syncResourcesInternal(context.Background()) }()
	}
	s.MaybeScheduleMineAutoShare("style", docID, name, cover, body.AutoShareSkip, body.AutoSharePrice)
	return map[string]any{"style": st, "docId": docID, "violations": violations}, nil
}

func (s *Server) putCustomLayout(r *http.Request) (any, error) {
	var body struct {
		DocID          string   `json:"docId"`
		ID             string   `json:"id"`
		Name           string   `json:"name"`
		NameEn         string   `json:"name_en"`
		Description    string   `json:"description"`
		PromptZh       string   `json:"prompt_zh"`
		PromptEn       string   `json:"prompt_en"`
		Image          string   `json:"image"`
		Images         []string `json:"images"`
		Keywords       []string `json:"keywords"`
		License        string   `json:"license"`
		RequireCover   bool     `json:"requireCover"`
		AutoShareSkip  bool     `json:"autoShareSkip"`
		AutoSharePrice int      `json:"autoSharePrice"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(body.Name)
	promptZh := strings.TrimSpace(firstStr(body.PromptZh, body.Description, body.PromptEn))
	desc := strings.TrimSpace(firstStr(body.Description, promptZh))
	if name == "" || promptZh == "" {
		return nil, bad("图型名称与排版约束不能为空")
	}
	promptEn := strings.TrimSpace(firstStr(body.PromptEn, promptZh))
	docID := strings.TrimSpace(body.DocID)
	if docID == "" {
		docID = "mine:" + uuid.NewString()
	}
	cover, imgList := cleanLocalImageList(body.Image, body.Images)
	if strings.TrimSpace(body.Image) != "" && cover == "" {
		return nil, bad("所选图型封面图不存在或已损坏，请重新上传或选择图片")
	}
	if body.RequireCover && cover == "" {
		return nil, bad("请先为图型添加一张有效的参考封面图")
	}
	s.syncResMu.Lock()
	var oldLay resources.Layout
	var oldDoc store.Doc
	hasOld := false
	if existing, err := s.DB.GetDoc("layout", docID); err == nil {
		oldDoc = existing
		hasOld = true
		_ = json.Unmarshal(existing.Data, &oldLay)
	}
	lid := strings.TrimSpace(firstStr(body.ID, oldLay.ID))
	if lid == "" {
		lid = s.nextCustomCode("layout", "MY-L-")
	}
	lic := firstStr(body.License, oldLay.License, "个人与商业创作输出允许，原包不允许再次分发")
	remoteImgURL := ""
	if cover != "" && cover == oldLay.Image {
		remoteImgURL = oldLay.RemoteImageURL
	}
	lay := resources.Layout{
		ID:             lid,
		Category:       "mine",
		Name:           name,
		NameEn:         firstStr(body.NameEn, name),
		Description:    desc,
		Image:          cover,
		Images:         imgList,
		RemoteImageURL: remoteImgURL,
		Keywords:       body.Keywords,
		PromptZh:       promptZh,
		PromptEn:       promptEn,
		License:        lic,
		Source:         "mine",
	}
	b, _ := json.Marshal(lay)
	doc := store.Doc{Kind: "layout", ID: docID, Name: lay.Name, Data: b, Dirty: true}
	if hasOld {
		doc.CreatedAt = oldDoc.CreatedAt
		doc.RemoteID = oldDoc.RemoteID
		doc.RemoteRev = oldDoc.RemoteRev
	}
	if err := s.DB.PutDoc(&doc); err != nil {
		s.syncResMu.Unlock()
		return nil, err
	}
	numRaw, _ := json.Marshal(lid)
	_ = profile.UpsertLibrary(profile.PersonalResource{
		ID:       docID,
		Kind:     "layout",
		Name:     lay.Name,
		PromptZh: lay.PromptZh,
		PromptEn: lay.PromptEn,
		License:  lic,
		Section:  "owned",
		Examples: imgList,
		Extra:    map[string]json.RawMessage{"local_number": numRaw},
	})
	s.syncResMu.Unlock()
	if settings.Get().AutoSyncResources && s.Site.LoggedIn() {
		go func() { _, _ = s.syncResourcesInternal(context.Background()) }()
	}
	s.MaybeScheduleMineAutoShare("layout", docID, lay.Name, cover, body.AutoShareSkip, body.AutoSharePrice)
	return map[string]any{"layout": lay, "docId": docID}, nil
}

func (s *Server) putRecipe(r *http.Request) (any, error) {
	var rec profile.Recipe
	if err := decode(r, &rec); err != nil {
		return nil, err
	}
	rec.Name = strings.TrimSpace(rec.Name)
	if rec.Name == "" {
		return nil, bad("请填写配方名称")
	}
	if len([]rune(rec.Name)) > 60 {
		return nil, bad("配方名称不能超过 60 个字符")
	}
	rec.Builtin = false
	rec.References = []string{} // never store/sync local reference image paths
	oldID := strings.TrimSpace(rec.ID)
	if oldID == "" || strings.HasPrefix(oldID, "rcp_builtin_") {
		rec.ID = uuid.NewString()
	} else if _, err := uuid.Parse(oldID); err != nil {
		// Upgrade legacy non-UUID recipe ID (e.g. rcp_local_xxx) to UUID for cloud sync.
		rec.ID = uuid.NewString()
		_ = profile.DeleteRecipe(oldID)
		_ = s.DB.DeleteDocHard("recipe", oldID)
	}
	var remoteID string
	var remoteRev int
	recipeSyncMu.Lock()
	if existing, err := s.DB.GetDoc("recipe", rec.ID); err == nil {
		remoteID = existing.RemoteID
		remoteRev = existing.RemoteRev
	}
	if remoteRev == 0 && rec.Remote != nil && rec.Remote.Revision > 0 && (rec.Remote.ID == "" || rec.Remote.ID == rec.ID) {
		remoteID = firstStr(remoteID, rec.ID)
		remoteRev = rec.Remote.Revision
	}
	if remoteID != "" {
		rec.Remote = &profile.RecipeRemote{ID: remoteID, Revision: remoteRev}
	}
	rec.SyncStatus = "pending"
	if err := profile.SaveRecipe(&rec); err != nil {
		recipeSyncMu.Unlock()
		return nil, bad(err.Error())
	}
	b, _ := json.Marshal(rec)
	_ = s.DB.PutDoc(&store.Doc{
		Kind:      "recipe",
		ID:        rec.ID,
		Name:      rec.Name,
		Data:      b,
		RemoteID:  remoteID,
		RemoteRev: remoteRev,
		Dirty:     true,
		Deleted:   false,
	})
	recipeSyncMu.Unlock()
	if s.Site.LoggedIn() && settings.Get().AutoSyncResources {
		go func() { _, _ = s.syncRecipesInternal(context.Background()) }()
	}
	return map[string]any{"recipe": rec}, nil
}

type AssetCategory struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Builtin bool   `json:"builtin"`
}

var builtinAssetCategories = []AssetCategory{
	{Key: "character", Label: "角色", Builtin: true},
	{Key: "prop", Label: "道具", Builtin: true},
	{Key: "scene", Label: "场景", Builtin: true},
	{Key: "other", Label: "其他", Builtin: true},
}

func isBuiltinAssetCategory(key string) bool {
	for _, c := range builtinAssetCategories {
		if c.Key == key {
			return true
		}
	}
	return false
}

func (s *Server) listAssetCategories() ([]AssetCategory, []AssetCategory) {
	all := make([]AssetCategory, 0, len(builtinAssetCategories)+8)
	all = append(all, builtinAssetCategories...)
	custom := []AssetCategory{}
	if s.DB == nil {
		return all, custom
	}
	s.EnsureAssetKitsMigrated()
	s.assetKitMu.Lock()
	defKit := s.ensureDefaultAssetKitUnlocked()
	s.assetKitMu.Unlock()
	seen := map[string]bool{}
	for _, c := range builtinAssetCategories {
		seen[c.Key] = true
	}
	for _, cat := range defKit.RefCategories {
		cat.Key = strings.TrimSpace(cat.Key)
		cat.Label = strings.TrimSpace(cat.Label)
		cat.Builtin = false
		if cat.Key == "" || cat.Label == "" || seen[cat.Key] {
			continue
		}
		seen[cat.Key] = true
		custom = append(custom, cat)
		all = append(all, cat)
	}
	return all, custom
}

func (s *Server) mineAssetCategoriesList(w http.ResponseWriter, r *http.Request) (any, error) {
	all, custom := s.listAssetCategories()
	return map[string]any{"items": all, "custom": custom}, nil
}

func (s *Server) mineAssetCategorySave(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Key   string `json:"key"`
		Label string `json:"label"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	label := strings.TrimSpace(body.Label)
	if label == "" {
		return nil, bad("分类名称不能为空")
	}
	if len([]rune(label)) > 24 {
		return nil, bad("分类名称最多 24 个字符")
	}
	key := strings.TrimSpace(body.Key)
	if key != "" && isBuiltinAssetCategory(key) {
		return nil, bad("内置分类不可修改")
	}
	all, _ := s.listAssetCategories()
	for _, c := range all {
		if c.Key != key && strings.EqualFold(strings.TrimSpace(c.Label), label) {
			return nil, bad("已存在同名分类：" + label)
		}
	}
	if key == "" {
		key = "cat_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	} else {
		// Sanitize custom key so it is safe in URL paths and JSON.
		var clean strings.Builder
		for _, ch := range key {
			if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-' {
				clean.WriteRune(ch)
			}
		}
		key = clean.String()
		if key == "" || isBuiltinAssetCategory(key) {
			key = "cat_" + strings.ReplaceAll(uuid.NewString()[:8], "-", "")
		}
	}
	cat := AssetCategory{Key: key, Label: label, Builtin: false}
	s.EnsureAssetKitsMigrated()
	s.assetKitMu.Lock()
	defKit := s.ensureDefaultAssetKitUnlocked()
	replaced := false
	for i := range defKit.RefCategories {
		if defKit.RefCategories[i].Key == key {
			defKit.RefCategories[i] = cat
			replaced = true
			break
		}
	}
	if !replaced {
		defKit.RefCategories = append(defKit.RefCategories, cat)
	}
	_, err := s.saveAssetKitDocUnlocked(defKit)
	s.assetKitMu.Unlock()
	if err != nil {
		return nil, err
	}
	updatedAll, custom := s.listAssetCategories()
	return map[string]any{"category": cat, "items": updatedAll, "custom": custom}, nil
}

func (s *Server) mineAssetCategoryDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	key := strings.TrimSpace(r.PathValue("key"))
	if key == "" {
		return nil, bad("缺少分类标识")
	}
	if isBuiltinAssetCategory(key) {
		return nil, bad("内置分类不可删除")
	}
	s.EnsureAssetKitsMigrated()
	s.assetKitMu.Lock()
	defKit := s.ensureDefaultAssetKitUnlocked()
	var kept []AssetCategory
	for _, c := range defKit.RefCategories {
		if c.Key != key {
			kept = append(kept, c)
		}
	}
	defKit.RefCategories = kept
	migrated := 0
	for i := range defKit.Refs {
		if defKit.Refs[i].Category == key {
			defKit.Refs[i].Category = "other"
			migrated++
		}
	}
	_, _ = s.saveAssetKitDocUnlocked(defKit)
	s.assetKitMu.Unlock()
	all, custom := s.listAssetCategories()
	return map[string]any{"ok": true, "migrated": migrated, "items": all, "custom": custom}, nil
}

func (s *Server) putCustomAsset(r *http.Request) (any, error) {
	var body struct {
		ID      string   `json:"id"`
		Kind    string   `json:"kind"` // character | prop | scene | other | cat_*
		Name    string   `json:"name"`
		NameEn  string   `json:"name_en"`
		Image   string   `json:"image"`
		DataURL string   `json:"dataUrl"`
		Tags    []string `json:"tags"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if strings.TrimSpace(body.Name) == "" {
		return nil, bad("资产名称不能为空")
	}
	body.Kind = strings.TrimSpace(body.Kind)
	if body.ID == "" && body.Kind == "" {
		return nil, bad("请先选择图片所属类目后再存入自建图库")
	}
	s.EnsureAssetKitsMigrated()
	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	defKit := s.ensureDefaultAssetKitUnlocked()
	var prevRef *AssetRefItem
	prevIdx := -1
	if body.ID != "" {
		for i := range defKit.Refs {
			if defKit.Refs[i].ID == body.ID {
				prevRef = &defKit.Refs[i]
				prevIdx = i
				break
			}
		}
	}
	if body.ID != "" && body.Kind == "" && prevRef != nil {
		body.Kind = strings.TrimSpace(prevRef.Category)
	}
	if body.ID != "" && body.Kind == "" {
		return nil, bad("请先选择图片所属类目")
	}
	if body.ID == "" {
		prefix := map[string]string{"character": "MY-CH-", "prop": "MY-PR-", "scene": "MY-SCN-"}[body.Kind]
		if prefix == "" {
			prefix = "MY-AS-"
		}
		body.ID = prefix + strings.ToUpper(newShortID()[:6])
	}
	if body.DataURL != "" {
		staged, err := stageAssetKitImage(defKit.ID, body.ID, body.DataURL)
		if err != nil {
			return nil, err
		}
		body.Image = staged
	} else if body.Image != "" {
		if staged, err := stageAssetKitImage(defKit.ID, body.ID, body.Image); err == nil && staged != "" {
			body.Image = staged
		}
	}
	if prevRef != nil {
		if body.Image == "" {
			body.Image = prevRef.Image
		}
		if body.Tags == nil {
			body.Tags = prevRef.Tags
		}
	}
	if strings.TrimSpace(body.Image) == "" {
		return nil, bad("请先选择或粘贴参考图片")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	rf := AssetRefItem{
		ID:        body.ID,
		Name:      strings.TrimSpace(body.Name),
		NameEn:    firstStr(body.NameEn, body.Name),
		Category:  firstStr(body.Kind, "other"),
		Image:     body.Image,
		Tags:      body.Tags,
		Source:    "local",
		CreatedAt: now,
		UpdatedAt: now,
	}
	if prevIdx >= 0 {
		rf.CreatedAt = firstStr(prevRef.CreatedAt, now)
		defKit.Refs[prevIdx] = rf
	} else {
		defKit.Refs = append(defKit.Refs, rf)
	}
	if _, err := s.saveAssetKitDocUnlocked(defKit); err != nil {
		return nil, err
	}
	asset := resources.Asset{
		ID:     rf.ID,
		Kind:   rf.Category,
		Name:   rf.Name,
		NameEn: rf.NameEn,
		Image:  rf.Image,
		Tags:   rf.Tags,
	}
	return map[string]any{"asset": asset}, nil
}

func (s *Server) mineDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	kind := normMineKind(r.PathValue("kind"))
	id := r.PathValue("id")
	if kind == "recipe" {
		recipeSyncMu.Lock()
		_ = profile.DeleteRecipe(id)
		shouldSync := false
		if doc, err := s.DB.GetDoc("recipe", id); err == nil && doc.RemoteID != "" {
			doc.Deleted = true
			doc.Dirty = true
			_ = s.DB.PutDoc(&doc)
			shouldSync = true
		} else {
			_ = s.DB.DeleteDocHard("recipe", id)
		}
		recipeSyncMu.Unlock()
		if shouldSync && s.Site.LoggedIn() && settings.Get().AutoSyncResources {
			go func() { _, _ = s.syncRecipesInternal(context.Background()) }()
		}
		return okv, nil
	}
	if kind == "style" || kind == "layout" {
		s.syncResMu.Lock()
		needSync, err := s.deleteMineDoc(kind, id)
		if err == nil {
			_ = profile.DeleteLibrary(id)
		}
		s.syncResMu.Unlock()
		if err != nil {
			return nil, err
		}
		if needSync && settings.Get().AutoSyncResources && s.Site.LoggedIn() {
			go func() { _, _ = s.syncResourcesInternal(context.Background()) }()
		}
		return okv, nil
	}
	needSync, err := s.deleteMineDoc(kind, id)
	if err != nil {
		return nil, err
	}
	if kind == "asset" {
		s.syncDeletedAssets(needSync)
	}
	return okv, nil
}

func (s *Server) deleteMineDoc(kind, id string) (bool, error) {
	if kind == "asset" {
		s.EnsureAssetKitsMigrated()
		s.assetKitMu.Lock()
		defer s.assetKitMu.Unlock()
		defKit := s.ensureDefaultAssetKitUnlocked()
		for i := range defKit.Refs {
			if defKit.Refs[i].ID != id {
				continue
			}
			if defKit.Refs[i].Source == "skill" || defKit.Refs[i].Source == "official" {
				return false, bad("无法删除此参考图")
			}
			before := collectActiveKitImagePaths(defKit)
			defKit.Refs = append(defKit.Refs[:i], defKit.Refs[i+1:]...)
			if _, err := s.saveAssetKitDocUnlocked(defKit); err != nil {
				return false, err
			}
			s.removeUnusedKitFiles(defKit, before)
			s.RemoveAutoShareByTarget(id)
			return false, nil
		}
		return false, store.ErrNotFound
	}
	needSync := false
	if doc, err := s.DB.GetDoc(kind, id); err == nil {
		if doc.RemoteID != "" {
			doc.Deleted = true
			doc.Dirty = true
			if err := s.DB.PutDoc(&doc); err != nil {
				return false, err
			}
			needSync = true
		} else if err := s.DB.DeleteDocHard(kind, id); err != nil {
			return false, err
		}
		s.RemoveAutoShareByTarget(id)
	} else if !errors.Is(err, store.ErrNotFound) {
		return false, err
	}
	return needSync, nil
}

func (s *Server) syncDeletedAssets(_ bool) {
	// Legacy asset/asset_category cloud sync is retired in favor of unified AssetKit (#649).
}

func (s *Server) mineAssetsBatchDelete(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct{ IDs []string }
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if len(body.IDs) == 0 {
		return nil, bad("请选择要删除的参考图")
	}
	seen := make(map[string]bool)
	deleted := []string{}
	needSync := false
	for _, id := range body.IDs {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		syncAsset, err := s.deleteMineDoc("asset", id)
		if err == nil {
			deleted = append(deleted, id)
			needSync = needSync || syncAsset
		}
	}
	s.syncDeletedAssets(needSync)
	return map[string]any{"deleted": deleted}, nil
}

func (s *Server) mineSync(w http.ResponseWriter, r *http.Request) (any, error) {
	if !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	var body struct {
		Resolution string `json:"resolution"` // "" | "keep_local" | "use_remote"
		ID         string `json:"id"`
	}
	_ = decode(r, &body)
	return s.syncResourcesInternal(r.Context())
}

func isRemoteResourceImageURL(s string) bool {
	u := strings.TrimSpace(s)
	return strings.HasPrefix(u, "/api/library/assets/") ||
		strings.HasPrefix(u, "/uploads/") ||
		strings.HasPrefix(u, "/generated/") ||
		strings.HasPrefix(u, "/images/")
}

func firstRemoteCoverURL(examples []string) string {
	for _, ex := range examples {
		if isRemoteResourceImageURL(ex) {
			return strings.TrimSpace(ex)
		}
	}
	return ""
}

// preparePrivateCoverUpload validates local cover bytes before uploading to
// /api/v1/me/resources/cover (#890):
//   - rejects truncated/corrupted streams cleanly instead of triggering 400 broken data stream
//   - preserves validated PNG/JPEG/WebP bytes verbatim
//   - transcodes GIF (first frame) and other decodable formats to PNG so the server never
//     rejects them with 400 invalid_image ("不支持的图片格式: GIF")
func preparePrivateCoverUpload(raw []byte) (mime string, out []byte, ok bool) {
	if len(raw) == 0 || len(raw) > 10<<20 {
		return "", nil, false
	}
	img, format, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return "", nil, false
	}
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "png":
		return "image/png", raw, true
	case "jpeg", "jpg":
		return "image/jpeg", raw, true
	case "webp":
		return "image/webp", raw, true
	default:
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil || buf.Len() == 0 || buf.Len() > 10<<20 {
			return "", nil, false
		}
		return "image/png", buf.Bytes(), true
	}
}

func (s *Server) uploadPrivateResourceCover(ctx context.Context, localPath, label string) string {
	path := normalizeLocalRef(localPath)
	if path == "" {
		path = strings.TrimSpace(localPath)
	}
	if path == "" {
		return ""
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 || len(raw) > 10<<20 {
		return ""
	}
	mime, uploadBytes, ok := preparePrivateCoverUpload(raw)
	if !ok {
		return ""
	}
	cleanName := strings.TrimSpace(label)
	if cleanName == "" {
		cleanName = "自定义封面"
	}
	if rs := []rune(cleanName); len(rs) > 72 {
		cleanName = string(rs[:72])
	}
	// Upload private style/layout covers to the dedicated non-gallery endpoint so they
	// never pollute Web's personal image library ("我的图库") (#159, handraw-web#535).
	respRaw, err := s.Site.Send(ctx, "POST", "/api/v1/me/resources/cover", map[string]any{
		"name":    cleanName,
		"dataUrl": "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(uploadBytes),
		"origin":  "skill",
	})
	if err != nil {
		return ""
	}
	var parsed struct {
		UID      string `json:"uid"`
		ImageURL string `json:"imageUrl"`
		Item     struct {
			UID      string `json:"uid"`
			ImageURL string `json:"imageUrl"`
		} `json:"item"`
	}
	_ = json.Unmarshal(respRaw, &parsed)
	uid := firstStr(parsed.Item.UID, parsed.UID)
	fallback := ""
	if uid != "" {
		fallback = "/api/library/assets/" + uid + "/image"
	}
	return firstStr(parsed.Item.ImageURL, parsed.ImageURL, fallback)
}

func (s *Server) downloadPrivateResourceCover(ctx context.Context, remoteURL string) string {
	if !isRemoteResourceImageURL(remoteURL) {
		return ""
	}
	raw, err := s.Site.GetBytes(ctx, remoteURL)
	if err != nil || len(raw) == 0 || len(raw) > 15<<20 {
		return ""
	}
	if _, _, err := image.DecodeConfig(bytes.NewReader(raw)); err != nil {
		return ""
	}
	up, err := saveUploadedBytes(raw, filepath.Base(remoteURL))
	if err != nil {
		return ""
	}
	return up.Path
}

type remoteResourceWire struct {
	ID         string            `json:"id"`
	Kind       string            `json:"kind"`
	Name       string            `json:"name"`
	Definition map[string]string `json:"definition"`
	License    string            `json:"license"`
	Examples   []string          `json:"examples"`
	Version    string            `json:"version"`
	Revision   int               `json:"revision"`
	DeletedAt  string            `json:"deletedAt"`
	Published  json.RawMessage   `json:"published"`
}

func resourcePrefix(kind string) string {
	if kind == "layout" {
		return "USR-L"
	}
	return "USR-S"
}

func (s *Server) syncResourcesInternal(ctx context.Context) (map[string]any, error) {
	s.syncResMu.Lock()
	defer s.syncResMu.Unlock()
	if !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	me, err := s.cachedSiteMe(ctx, siteMeSyncCacheTTL)
	if err != nil {
		return nil, err
	}
	username, _ := me["username"].(string)
	syncState := profile.ReadSyncState(username)
	pushed, pulled := 0, 0
	var conflicts []map[string]any

	for _, kind := range []string{"style", "layout"} {
		docs, _ := s.DB.ListDocs(kind, true)
		for _, d := range docs {
			if !d.Dirty {
				continue
			}
			uid := strings.TrimPrefix(d.ID, "mine:")
			if _, err := uuid.Parse(uid); err != nil {
				continue
			}
			if d.Deleted {
				if d.RemoteID != "" {
					rev := d.RemoteRev
					if rev <= 0 {
						if sr, ok := syncState.Resources[d.ID]; ok && sr.Revision > 0 {
							rev = sr.Revision
						}
					}
					q := ""
					if rev > 0 {
						q = fmt.Sprintf("?baseRevision=%d", rev)
					}
					_, err := s.Site.Send(ctx, "DELETE", "/api/v1/me/resources/"+uid+q, nil)
					if err != nil && (isBaseRevisionRequired(err) || isSiteConflictError(err)) {
						if remoteRes, fErr := s.fetchRemoteResourceByID(ctx, uid); fErr == nil {
							if remoteRes == nil || remoteRes.DeletedAt != "" {
								err = nil
							} else if remoteRes.Revision > 0 {
								_, err = s.Site.Send(ctx, "DELETE", fmt.Sprintf("/api/v1/me/resources/%s?baseRevision=%d", uid, remoteRes.Revision), nil)
							}
						}
					}
					if err == nil || isNotFoundOrConflictDeleted(err) {
						_ = s.DB.DeleteDocHard(kind, d.ID)
						_ = profile.DeleteLibrary(d.ID)
						delete(syncState.Resources, d.ID)
						pushed++
					}
				} else {
					_ = s.DB.DeleteDocHard(kind, d.ID)
				}
				continue
			}
			var zh, en, lic, localCover, remoteCover string
			examples := []string{} // never null: the site rejects a null list
			var st resources.Style
			var lay resources.Layout
			if kind == "style" {
				_ = json.Unmarshal(d.Data, &st)
				zh, en, lic = st.Traits, firstStr(st.TraitsEn, st.Traits), firstStr(st.License, "个人使用")
				localCover, remoteCover = st.Image, st.RemoteImageURL
			} else {
				_ = json.Unmarshal(d.Data, &lay)
				zh, en, lic = lay.PromptZh, firstStr(lay.PromptEn, lay.PromptZh), firstStr(lay.License, "个人使用")
				localCover, remoteCover = lay.Image, lay.RemoteImageURL
			}
			if localCover != "" && remoteCover == "" {
				if uploadedURL := s.uploadPrivateResourceCover(ctx, localCover, d.Name); uploadedURL != "" {
					remoteCover = uploadedURL
					if kind == "style" {
						st.RemoteImageURL = remoteCover
						if nb, mErr := json.Marshal(st); mErr == nil {
							d.Data = nb
						}
					} else {
						lay.RemoteImageURL = remoteCover
						if nb, mErr := json.Marshal(lay); mErr == nil {
							d.Data = nb
						}
					}
				} else {
					// Never push a coverless style/layout when private cover upload fails:
					// keep d.Dirty=true so the next sync retries cleanly (#910).
					slog.Warn("mine_sync_skip_cover_upload_failed", "kind", kind, "id", d.ID, "name", d.Name)
					continue
				}
			}
			if remoteCover == "" {
				// Never push a completely coverless style/layout (examples: []) to cloud (#910).
				slog.Warn("mine_sync_skip_empty_cover", "kind", kind, "id", d.ID, "name", d.Name)
				continue
			}
			examples = append(examples, remoteCover)
			payload := map[string]any{
				"id":            uid,
				"kind":          kind,
				"name":          d.Name,
				"definition":    map[string]string{"zh": zh, "en": en},
				"license":       lic,
				"examples":      examples,
				"version":       "1.0.0",
				"visibility":    "private",
				"schemaVersion": 1,
			}
			rev := d.RemoteRev
			if rev <= 0 {
				if sr, ok := syncState.Resources[d.ID]; ok && sr.Revision > 0 {
					rev = sr.Revision
					d.RemoteRev = rev
				}
			}
			if rev > 0 {
				payload["baseRevision"] = rev
			}
			raw, err := s.Site.Send(ctx, "PUT", "/api/v1/me/resources/"+uid, payload)
			if err != nil {
				var ae *site.APIError
				if isBaseRevisionRequired(err) {
					if remoteRes, fErr := s.fetchRemoteResourceByID(ctx, uid); fErr == nil {
						if remoteRes != nil {
							if remoteRes.DeletedAt == "" && resourceMatchesRemote(kind, d.Name, zh, en, lic, remoteCover, *remoteRes) {
								d.RemoteID = firstStr(remoteRes.ID, uid)
								d.RemoteRev = remoteRes.Revision
								d.Dirty = false
								_ = s.DB.PutDoc(&d)
								syncState.Resources[d.ID] = profile.SyncResource{
									UID:      uid,
									Code:     resourcePrefix(kind) + strings.ToUpper(strings.ReplaceAll(uid, "-", "")),
									Revision: d.RemoteRev,
								}
								pushed++
							} else if s.resolveResourceConflictFork(ctx, d, kind, zh, en, lic, localCover, remoteCover, remoteRes, &syncState) {
								conflicts = append(conflicts, map[string]any{"id": d.ID, "kind": kind, "name": d.Name, "error": err.Error()})
								pushed++
							}
						} else if s.rekeyStuckPersonalResource(ctx, d, kind, zh, en, lic, localCover, remoteCover, &syncState) {
							// Remote rejected PUT with base_revision_required, yet this UUID is
							// absent from GET /api/v1/me/resources (e.g. tombstoned/deleted or
							// UUID collision across accounts). Re-key to a fresh UUID to break
							// the infinite 10-minute auto-sync retry storm (#890).
							pushed++
						}
					}
					continue
				}
				if errors.As(err, &ae) && ae.Status == 409 {
					conflicts = append(conflicts, map[string]any{"id": d.ID, "kind": kind, "name": d.Name, "error": err.Error()})
					continue
				}
				continue
			}
			var res struct {
				Resource struct {
					ID       string `json:"id"`
					Revision int    `json:"revision"`
				} `json:"resource"`
			}
			if json.Unmarshal(raw, &res) == nil {
				d.RemoteID = firstStr(res.Resource.ID, uid)
				d.RemoteRev = res.Resource.Revision
				d.Dirty = false
				_ = s.DB.PutDoc(&d)
				syncState.Resources[d.ID] = profile.SyncResource{
					UID:      uid,
					Code:     resourcePrefix(kind) + strings.ToUpper(strings.ReplaceAll(uid, "-", "")),
					Revision: d.RemoteRev,
				}
				pushed++
			}
		}
	}

	since, _ := syncState.Cursors["resources"].(string)
	if since == "" {
		since = "0"
	}
	for pageIdx := 0; pageIdx < 10; pageIdx++ {
		raw, err := s.Site.Get(ctx, "/api/v1/me/resources?limit=100&since="+url.QueryEscape(since))
		if err != nil {
			break
		}
		var page struct {
			Items      []remoteResourceWire `json:"items"`
			HasMore    bool                 `json:"hasMore"`
			NextCursor string               `json:"nextCursor"`
		}
		if json.Unmarshal(raw, &page) != nil {
			break
		}
		for _, it := range page.Items {
			docID := "mine:" + it.ID
			if it.DeletedAt != "" {
				_ = s.DB.DeleteDocHard(it.Kind, docID)
				_ = profile.DeleteLibrary(docID)
				delete(syncState.Resources, docID)
				continue
			}
			oldDoc, oldErr := s.DB.GetDoc(it.Kind, docID)
			if oldErr == nil && oldDoc.Dirty && oldDoc.RemoteRev != it.Revision {
				conflicts = append(conflicts, map[string]any{"id": docID, "kind": it.Kind, "name": it.Name, "remoteRev": it.Revision})
				continue
			}
			s.saveRemoteResourceDoc(ctx, it, &oldDoc, oldErr == nil, &syncState)
			pulled++
		}
		if page.NextCursor != "" {
			since = page.NextCursor
			syncState.Cursors["resources"] = page.NextCursor
		}
		if !page.HasMore || len(page.Items) == 0 {
			break
		}
	}
	_ = profile.WriteSyncState(username, syncState)
	if rRes, rErr := s.syncRecipesInternal(ctx); rErr == nil {
		if rp, ok := rRes["pushed"].(int); ok {
			pushed += rp
		}
		if rpl, ok := rRes["pulled"].(int); ok {
			pulled += rpl
		}
	}
	// Legacy asset_category and asset cloud sync are retired in favor of unified AssetKit (#649).
	return map[string]any{"ok": true, "pushed": pushed, "pulled": pulled, "conflicts": conflicts}, nil
}

func (s *Server) saveRemoteResourceDoc(ctx context.Context, it remoteResourceWire, oldDoc *store.Doc, hasOld bool, syncState *profile.SyncState) {
	docID := "mine:" + it.ID
	zh := strings.TrimSpace(firstStr(it.Definition["zh"], it.Definition["en"]))
	en := strings.TrimSpace(firstStr(it.Definition["en"], zh))
	remoteCover := firstRemoteCoverURL(it.Examples)
	var data []byte
	var localCode string
	var imgList []string
	if it.Kind == "style" {
		var prev resources.Style
		if hasOld && oldDoc != nil {
			_ = json.Unmarshal(oldDoc.Data, &prev)
		}
		num := firstStr(prev.Number, s.nextCustomCode("style", "MY-S-"))
		localCode = num
		cover := prev.Image
		if remoteCover != "" && (remoteCover != prev.RemoteImageURL || cover == "" || !fileExists(cover)) {
			if dl := s.downloadPrivateResourceCover(ctx, remoteCover); dl != "" {
				cover = dl
			}
		}
		cover, imgList = cleanLocalImageList(cover, prev.Images)
		st := resources.Style{
			Number: num, Group: "MY 我的画风 / My Styles", GroupCode: "MY", GroupZh: "我的画风", GroupEn: "My Styles",
			Reference:      resources.CleanStyleReference(prev.Reference),
			GenerationName: it.Name, NameZh: it.Name, Traits: zh, TraitsEn: en,
			Image: cover, Images: imgList, RemoteImageURL: firstStr(remoteCover, prev.RemoteImageURL),
			License: it.License, Source: "mine",
		}
		data, _ = json.Marshal(st)
	} else {
		var prev resources.Layout
		if hasOld && oldDoc != nil {
			_ = json.Unmarshal(oldDoc.Data, &prev)
		}
		lid := firstStr(prev.ID, s.nextCustomCode("layout", "MY-L-"))
		localCode = lid
		cover := prev.Image
		if remoteCover != "" && (remoteCover != prev.RemoteImageURL || cover == "" || !fileExists(cover)) {
			if dl := s.downloadPrivateResourceCover(ctx, remoteCover); dl != "" {
				cover = dl
			}
		}
		cover, imgList = cleanLocalImageList(cover, prev.Images)
		lay := resources.Layout{
			ID: lid, Category: "mine", Name: it.Name, NameEn: firstStr(prev.NameEn, it.Name),
			Image: cover, Images: imgList, RemoteImageURL: firstStr(remoteCover, prev.RemoteImageURL),
			PromptZh: zh, PromptEn: en, License: it.License, Source: "mine",
		}
		data, _ = json.Marshal(lay)
	}
	_ = s.DB.PutDoc(&store.Doc{Kind: it.Kind, ID: docID, Name: it.Name, Data: data, RemoteID: it.ID, RemoteRev: it.Revision, Dirty: false})
	if len(it.Published) > 2 && string(it.Published) != "null" {
		_ = s.DB.PutDoc(&store.Doc{Kind: publishStateKind, ID: docID, Name: it.Name, Data: it.Published})
	}
	numRaw, _ := json.Marshal(localCode)
	_ = profile.UpsertLibrary(profile.PersonalResource{
		ID: docID, Kind: it.Kind, Name: it.Name, PromptZh: zh, PromptEn: en,
		License: firstStr(it.License, "个人使用"), Version: firstStr(it.Version, "1.0.0"), Section: "owned",
		Examples: imgList, Extra: map[string]json.RawMessage{"local_number": numRaw},
	})
	if syncState != nil && syncState.Resources != nil {
		syncState.Resources[docID] = profile.SyncResource{
			UID:      it.ID,
			Code:     resourcePrefix(it.Kind) + strings.ToUpper(strings.ReplaceAll(it.ID, "-", "")),
			Revision: it.Revision,
		}
	}
}

func (s *Server) fetchRemoteResourceByID(ctx context.Context, rid string) (*remoteResourceWire, error) {
	since := "0"
	for pageIdx := 0; pageIdx < 20; pageIdx++ {
		raw, err := s.Site.Get(ctx, "/api/v1/me/resources?limit=100&since="+url.QueryEscape(since))
		if err != nil {
			return nil, err
		}
		var page struct {
			Items      []remoteResourceWire `json:"items"`
			HasMore    bool                 `json:"hasMore"`
			NextCursor string               `json:"nextCursor"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, err
		}
		for i := range page.Items {
			if page.Items[i].ID == rid {
				hit := page.Items[i]
				return &hit, nil
			}
		}
		if !page.HasMore || page.NextCursor == "" || page.NextCursor == since || len(page.Items) == 0 {
			return nil, nil
		}
		since = page.NextCursor
	}
	return nil, errors.New("remote resource list truncated before exhaustion")
}

// rekeyStuckPersonalResource breaks an unrecoverable base_revision_required loop when
// PUT /api/v1/me/resources/{uid} fails without a baseRevision and the remote resource
// listing does not contain {uid} (e.g. tombstoned or owned by another account) (#890).
// It pushes the exact local resource under a fresh UUID first, and only replaces the
// stuck local record after the cloud PUT succeeds so local work is never lost.
func (s *Server) rekeyStuckPersonalResource(
	ctx context.Context,
	d store.Doc,
	kind, zh, en, lic, localCover, remoteCover string,
	syncState *profile.SyncState,
) bool {
	if strings.TrimSpace(remoteCover) == "" {
		slog.Warn("mine_rekey_skip_empty_cover", "kind", kind, "id", d.ID, "name", d.Name)
		return false
	}
	newUID := uuid.NewString()
	newDocID := "mine:" + newUID
	examples := []string{remoteCover}
	raw, err := s.Site.Send(ctx, "PUT", "/api/v1/me/resources/"+newUID, map[string]any{
		"id":            newUID,
		"kind":          kind,
		"name":          d.Name,
		"definition":    map[string]string{"zh": zh, "en": en},
		"license":       firstStr(lic, "个人使用"),
		"examples":      examples,
		"version":       "1.0.0",
		"visibility":    "private",
		"schemaVersion": 1,
	})
	if err != nil {
		return false
	}
	var res struct {
		Resource struct {
			ID       string `json:"id"`
			Revision int    `json:"revision"`
		} `json:"resource"`
	}
	if json.Unmarshal(raw, &res) != nil {
		return false
	}

	var newData []byte
	var localCode string
	_, imgList := cleanLocalImageList(localCover, nil)
	if kind == "style" {
		var prev resources.Style
		_ = json.Unmarshal(d.Data, &prev)
		localCode = strings.TrimSpace(prev.Number)
		if localCode == "" {
			localCode = s.nextCustomCode("style", "MY-S-")
			prev.Number = localCode
		}
		prev.RemoteImageURL = remoteCover
		newData, _ = json.Marshal(prev)
	} else {
		var prev resources.Layout
		_ = json.Unmarshal(d.Data, &prev)
		localCode = strings.TrimSpace(prev.ID)
		if localCode == "" {
			localCode = s.nextCustomCode("layout", "MY-L-")
			prev.ID = localCode
		}
		prev.RemoteImageURL = remoteCover
		newData, _ = json.Marshal(prev)
	}
	newDoc := store.Doc{
		Kind:      kind,
		ID:        newDocID,
		Name:      d.Name,
		Data:      newData,
		RemoteID:  firstStr(res.Resource.ID, newUID),
		RemoteRev: res.Resource.Revision,
		Dirty:     false,
	}
	_ = s.DB.PutDoc(&newDoc)
	numRaw, _ := json.Marshal(localCode)
	_ = profile.UpsertLibrary(profile.PersonalResource{
		ID:       newDocID,
		Kind:     kind,
		Name:     d.Name,
		PromptZh: zh,
		PromptEn: en,
		License:  firstStr(lic, "个人使用"),
		Section:  "owned",
		Examples: imgList,
		Extra:    map[string]json.RawMessage{"local_number": numRaw},
	})
	_ = s.DB.DeleteDocHard(kind, d.ID)
	_ = profile.DeleteLibrary(d.ID)
	if syncState != nil && syncState.Resources != nil {
		delete(syncState.Resources, d.ID)
		syncState.Resources[newDocID] = profile.SyncResource{
			UID:      newUID,
			Code:     resourcePrefix(kind) + strings.ToUpper(strings.ReplaceAll(newUID, "-", "")),
			Revision: newDoc.RemoteRev,
		}
	}
	return true
}

func resourceMatchesRemote(kind, name, zh, en, lic, remoteCover string, remote remoteResourceWire) bool {
	if remote.Kind != "" && remote.Kind != kind {
		return false
	}
	rZh := strings.TrimSpace(firstStr(remote.Definition["zh"], remote.Definition["en"]))
	rEn := strings.TrimSpace(firstStr(remote.Definition["en"], rZh))
	return strings.TrimSpace(remote.Name) == strings.TrimSpace(name) &&
		rZh == strings.TrimSpace(zh) &&
		rEn == strings.TrimSpace(en) &&
		firstStr(strings.TrimSpace(remote.License), "个人使用") == firstStr(strings.TrimSpace(lic), "个人使用") &&
		strings.TrimSpace(firstRemoteCoverURL(remote.Examples)) == strings.TrimSpace(remoteCover)
}

func (s *Server) resolveResourceConflictFork(
	ctx context.Context,
	d store.Doc,
	kind, zh, en, lic, localCover, remoteCover string,
	remote *remoteResourceWire,
	syncState *profile.SyncState,
) bool {
	if remote != nil && remote.ID != "" {
		if remote.DeletedAt != "" {
			_ = s.DB.DeleteDocHard(kind, d.ID)
			_ = profile.DeleteLibrary(d.ID)
			if syncState != nil && syncState.Resources != nil {
				delete(syncState.Resources, d.ID)
			}
		} else {
			s.saveRemoteResourceDoc(ctx, *remote, &d, true, syncState)
		}
	}

	forkName := strings.TrimSpace(d.Name)
	const suffix = " (本地冲突副本)"
	if !strings.HasSuffix(forkName, suffix) {
		runes := []rune(forkName)
		maxBase := 60 - len([]rune(suffix))
		if len(runes) > maxBase {
			forkName = string(runes[:maxBase])
		}
		forkName += suffix
	}
	forkUID := uuid.NewString()
	forkDocID := "mine:" + forkUID
	var forkData []byte
	var localCode string
	var imgList []string
	_, imgList = cleanLocalImageList(localCover, nil)
	if kind == "style" {
		var prev resources.Style
		_ = json.Unmarshal(d.Data, &prev)
		localCode = s.nextCustomCode("style", "MY-S-")
		prev.Number = localCode
		prev.NameZh = forkName
		prev.GenerationName = forkName
		prev.RemoteImageURL = remoteCover
		forkData, _ = json.Marshal(prev)
	} else {
		var prev resources.Layout
		_ = json.Unmarshal(d.Data, &prev)
		localCode = s.nextCustomCode("layout", "MY-L-")
		prev.ID = localCode
		prev.Name = forkName
		prev.RemoteImageURL = remoteCover
		forkData, _ = json.Marshal(prev)
	}
	forkDoc := store.Doc{
		Kind:  kind,
		ID:    forkDocID,
		Name:  forkName,
		Data:  forkData,
		Dirty: true,
	}
	_ = s.DB.PutDoc(&forkDoc)
	numRaw, _ := json.Marshal(localCode)
	_ = profile.UpsertLibrary(profile.PersonalResource{
		ID:       forkDocID,
		Kind:     kind,
		Name:     forkName,
		PromptZh: zh,
		PromptEn: en,
		License:  firstStr(lic, "个人使用"),
		Section:  "owned",
		Examples: imgList,
		Extra:    map[string]json.RawMessage{"local_number": numRaw},
	})

	if strings.TrimSpace(remoteCover) == "" {
		slog.Warn("mine_fork_skip_empty_cover", "kind", kind, "id", forkDocID, "name", forkName)
		return true
	}
	examples := []string{remoteCover}
	raw, err := s.Site.Send(ctx, "PUT", "/api/v1/me/resources/"+forkUID, map[string]any{
		"id":            forkUID,
		"kind":          kind,
		"name":          forkName,
		"definition":    map[string]string{"zh": zh, "en": en},
		"license":       firstStr(lic, "个人使用"),
		"examples":      examples,
		"version":       "1.0.0",
		"visibility":    "private",
		"schemaVersion": 1,
	})
	if err == nil {
		var res struct {
			Resource struct {
				ID       string `json:"id"`
				Revision int    `json:"revision"`
			} `json:"resource"`
		}
		if json.Unmarshal(raw, &res) == nil {
			forkDoc.RemoteID = firstStr(res.Resource.ID, forkUID)
			forkDoc.RemoteRev = res.Resource.Revision
			forkDoc.Dirty = false
			_ = s.DB.PutDoc(&forkDoc)
			if syncState != nil && syncState.Resources != nil {
				syncState.Resources[forkDocID] = profile.SyncResource{
					UID:      forkUID,
					Code:     resourcePrefix(kind) + strings.ToUpper(strings.ReplaceAll(forkUID, "-", "")),
					Revision: forkDoc.RemoteRev,
				}
			}
		}
	}
	return true
}

func isSiteConflictError(err error) bool {
	if err == nil {
		return false
	}
	var ae *site.APIError
	return errors.As(err, &ae) && ae.Status == 409
}

func clientCatToWebCat(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "character", "characters":
		return "characters"
	case "prop", "props":
		return "props"
	case "scene", "scenes":
		return "scenes"
	case "", "other":
		return "other"
	default:
		return strings.ToLower(strings.TrimSpace(kind))
	}
}

func webCatToClientCat(cat string) string {
	switch strings.ToLower(strings.TrimSpace(cat)) {
	case "characters", "character":
		return "character"
	case "props", "prop":
		return "prop"
	case "scenes", "scene":
		return "scene"
	case "", "other":
		return "other"
	default:
		return strings.ToLower(strings.TrimSpace(cat))
	}
}

func (s *Server) syncAssetCategoriesInternal(ctx context.Context) (map[string]any, error) {
	if !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	pushed, pulled := 0, 0

	// 1. Push dirty local custom categories (saves & deletes) to Web (#161).
	localDocs, _ := s.DB.ListDocs("asset_category", true)
	for _, d := range localDocs {
		if !d.Dirty {
			continue
		}
		if d.Deleted {
			if d.RemoteID != "" {
				_, err := s.Site.Send(ctx, "DELETE", "/api/studio/asset-categories/"+url.PathEscape(d.RemoteID), nil)
				if err == nil || isNotFoundOrConflictDeleted(err) {
					_ = s.DB.DeleteDocHard("asset_category", d.ID)
					pushed++
				}
			} else {
				_ = s.DB.DeleteDocHard("asset_category", d.ID)
			}
			continue
		}
		var cat AssetCategory
		if json.Unmarshal(d.Data, &cat) != nil {
			cat = AssetCategory{Key: d.ID, Label: d.Name}
		}
		cat.Key = strings.TrimSpace(firstStr(cat.Key, d.ID))
		cat.Label = strings.TrimSpace(firstStr(cat.Label, d.Name))
		if cat.Key == "" || cat.Label == "" || isBuiltinAssetCategory(cat.Key) {
			continue
		}
		raw, err := s.Site.Send(ctx, "POST", "/api/studio/asset-categories", map[string]any{
			"key":   cat.Key,
			"label": cat.Label,
		})
		if err != nil {
			continue
		}
		var resp struct {
			Category AssetCategory `json:"category"`
		}
		if json.Unmarshal(raw, &resp) == nil && resp.Category.Key != "" {
			cat.Key = resp.Category.Key
			cat.Label = firstStr(resp.Category.Label, cat.Label)
		}
		b, _ := json.Marshal(AssetCategory{Key: cat.Key, Label: cat.Label, Builtin: false})
		d.Name = cat.Label
		d.Data = b
		d.RemoteID = cat.Key
		d.Dirty = false
		_ = s.DB.PutDoc(&d)
		pushed++
	}

	// 2. Pull remote custom categories from Web.
	raw, err := s.Site.Get(ctx, "/api/studio/asset-categories")
	if err != nil {
		return map[string]any{"ok": true, "pushed": pushed, "pulled": pulled}, nil
	}
	var listing struct {
		Items  []AssetCategory `json:"items"`
		Custom []AssetCategory `json:"custom"`
	}
	if json.Unmarshal(raw, &listing) != nil {
		return map[string]any{"ok": true, "pushed": pushed, "pulled": pulled}, nil
	}
	remoteList := listing.Custom
	if len(remoteList) == 0 && len(listing.Items) > 0 {
		for _, it := range listing.Items {
			if !it.Builtin {
				remoteList = append(remoteList, it)
			}
		}
	}
	remoteKeys := map[string]bool{}
	for _, rc := range remoteList {
		key := strings.TrimSpace(rc.Key)
		label := strings.TrimSpace(rc.Label)
		if key == "" || label == "" || isBuiltinAssetCategory(key) || clientCatToWebCat(key) != strings.ToLower(key) {
			continue
		}
		remoteKeys[key] = true
		existing, exErr := s.DB.GetDoc("asset_category", key)
		if exErr == nil && existing.Dirty {
			continue
		}
		if exErr == nil && !existing.Deleted && existing.Name == label && existing.RemoteID == key {
			continue
		}
		b, _ := json.Marshal(AssetCategory{Key: key, Label: label, Builtin: false})
		_ = s.DB.PutDoc(&store.Doc{Kind: "asset_category", ID: key, Name: label, Data: b, RemoteID: key, Dirty: false})
		pulled++
	}

	// Remove categories that were previously synced from Web but deleted remotely.
	freshLocal, _ := s.DB.ListDocs("asset_category", false)
	for _, d := range freshLocal {
		if d.RemoteID != "" && !d.Dirty && !remoteKeys[d.RemoteID] {
			_ = s.DB.DeleteDocHard("asset_category", d.ID)
			// Migrate assets under that deleted category back to "other".
			assetDocs, _ := s.DB.ListDocs("asset", false)
			for _, ad := range assetDocs {
				var a resources.Asset
				if json.Unmarshal(ad.Data, &a) == nil && a.Kind == d.ID {
					a.Kind = "other"
					if nb, mErr := json.Marshal(a); mErr == nil {
						ad.Data = nb
						_ = s.DB.PutDoc(&ad)
					}
				}
			}
		}
	}
	return map[string]any{"ok": true, "pushed": pushed, "pulled": pulled}, nil
}

func (s *Server) syncGalleryAssetsInternal(ctx context.Context) (map[string]any, error) {
	if !s.Site.LoggedIn() {
		return nil, site.ErrNotLoggedIn
	}
	me, err := s.cachedSiteMe(ctx, siteMeSyncCacheTTL)
	if err != nil {
		return nil, err
	}
	username, _ := me["username"].(string)
	syncState := profile.ReadSyncState(username)
	pushed, pulled := 0, 0

	// 1. Push dirty local gallery assets (creates, metadata/category updates, deletes) to Web (#161).
	localDocs, _ := s.DB.ListDocs("asset", true)
	for _, d := range localDocs {
		if !d.Dirty {
			continue
		}
		if d.Deleted {
			if d.RemoteID != "" {
				rev := d.RemoteRev
				if rev <= 0 {
					rev = 1
				}
				_, err := s.Site.Send(ctx, "DELETE", fmt.Sprintf("/api/library/assets/%s?baseRevision=%d", url.PathEscape(d.RemoteID), rev), nil)
				if err == nil || isNotFoundOrConflictDeleted(err) {
					_ = s.DB.DeleteDocHard("asset", d.ID)
					pushed++
				}
			} else {
				_ = s.DB.DeleteDocHard("asset", d.ID)
			}
			continue
		}
		var a resources.Asset
		if json.Unmarshal(d.Data, &a) != nil {
			continue
		}
		uid := strings.TrimSpace(d.RemoteID)
		isCreate := uid == ""
		if isCreate {
			uid = uuid.NewString()
		}
		tags := a.Tags
		if tags == nil {
			tags = []string{}
		}
		payload := map[string]any{
			"uid":     uid,
			"cat":     clientCatToWebCat(a.Kind),
			"name":    firstStr(a.Name, d.Name, "自建资产"),
			"nameEn":  a.NameEn,
			"localId": a.ID,
			"tags":    tags,
			"origin":  "skill",
		}
		if !isCreate && d.RemoteRev > 0 {
			payload["baseRevision"] = d.RemoteRev
		}
		if isCreate {
			imgPath := normalizeLocalRef(a.Image)
			if imgPath == "" {
				imgPath = strings.TrimSpace(a.Image)
			}
			rawImg, rErr := os.ReadFile(imgPath)
			if rErr != nil || len(rawImg) == 0 || len(rawImg) > 15<<20 {
				continue
			}
			mime := "image/png"
			switch strings.ToLower(sniffImageExt(rawImg)) {
			case ".jpg", ".jpeg":
				mime = "image/jpeg"
			case ".webp":
				mime = "image/webp"
			}
			payload["dataUrl"] = "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(rawImg)
		}
		raw, err := s.Site.Send(ctx, "PUT", "/api/library/assets/"+url.PathEscape(uid), payload)
		if err != nil {
			continue
		}
		var resp struct {
			UID      string `json:"uid"`
			Revision int    `json:"revision"`
			Item     struct {
				UID      string `json:"uid"`
				Revision int    `json:"revision"`
			} `json:"item"`
		}
		if json.Unmarshal(raw, &resp) == nil {
			d.RemoteID = firstStr(resp.Item.UID, resp.UID, uid)
			rev := resp.Item.Revision
			if rev <= 0 {
				rev = resp.Revision
			}
			if rev <= 0 {
				rev = d.RemoteRev + 1
			}
			d.RemoteRev = rev
			d.Dirty = false
			_ = s.DB.PutDoc(&d)
			pushed++
		}
	}

	// 2. Pull remote gallery assets from Web (incremental when cursor exists).
	byRemote := map[string]store.Doc{}
	byID := map[string]store.Doc{}
	existingAll, _ := s.DB.ListDocs("asset", true)
	for _, doc := range existingAll {
		byID[doc.ID] = doc
		if doc.RemoteID != "" {
			byRemote[doc.RemoteID] = doc
		}
	}

	since, _ := syncState.Cursors["library_assets"].(string)
	for pageIdx := 0; pageIdx < 10; pageIdx++ {
		endpoint := "/api/library/assets?limit=100"
		if since != "" {
			endpoint += "&since=" + url.QueryEscape(since)
		}
		raw, err := s.Site.Get(ctx, endpoint)
		if err != nil {
			break
		}
		var page struct {
			Items []struct {
				UID       string   `json:"uid"`
				LocalID   string   `json:"localId"`
				Cat       string   `json:"cat"`
				Name      string   `json:"name"`
				NameEn    string   `json:"nameEn"`
				Tags      []string `json:"tags"`
				Revision  int      `json:"revision"`
				DeletedAt string   `json:"deletedAt"`
				ImageURL  string   `json:"imageUrl"`
			} `json:"items"`
			HasMore    bool   `json:"hasMore"`
			NextCursor string `json:"nextCursor"`
		}
		if json.Unmarshal(raw, &page) != nil {
			break
		}
		for _, it := range page.Items {
			if strings.TrimSpace(it.UID) == "" {
				continue
			}
			existing, hasExisting := byRemote[it.UID]
			if !hasExisting && it.LocalID != "" {
				existing, hasExisting = byID[it.LocalID]
			}
			if it.DeletedAt != "" {
				if hasExisting {
					_ = s.DB.DeleteDocHard("asset", existing.ID)
					delete(byRemote, it.UID)
					delete(byID, existing.ID)
				}
				continue
			}
			if hasExisting && existing.Dirty && existing.RemoteRev != it.Revision {
				continue
			}
			var prev resources.Asset
			if hasExisting {
				_ = json.Unmarshal(existing.Data, &prev)
			}
			localImg := prev.Image
			if localImg == "" || !fileExists(localImg) {
				if dl := s.downloadPrivateResourceCover(ctx, it.ImageURL); dl != "" {
					localImg = dl
				}
			}
			if localImg == "" {
				continue
			}
			clientKind := webCatToClientCat(it.Cat)
			localID := ""
			if hasExisting {
				localID = existing.ID
			} else if strings.TrimSpace(it.LocalID) != "" {
				localID = strings.TrimSpace(it.LocalID)
			} else {
				prefix := map[string]string{"character": "MY-CH-", "prop": "MY-PR-", "scene": "MY-SCN-"}[clientKind]
				if prefix == "" {
					prefix = "MY-AS-"
				}
				localID = s.nextCustomCode("asset", prefix)
			}
			asset := resources.Asset{
				ID:     localID,
				Kind:   clientKind,
				Name:   firstStr(it.Name, prev.Name, "自建资产"),
				NameEn: firstStr(it.NameEn, prev.NameEn, it.Name),
				Image:  localImg,
				Tags:   it.Tags,
			}
			b, _ := json.Marshal(asset)
			doc := store.Doc{
				Kind:      "asset",
				ID:        localID,
				Name:      asset.Name,
				Data:      b,
				RemoteID:  it.UID,
				RemoteRev: it.Revision,
				Dirty:     false,
			}
			if s.DB.PutDoc(&doc) == nil {
				byRemote[it.UID] = doc
				byID[localID] = doc
				pulled++
			}
		}
		if page.NextCursor != "" {
			since = page.NextCursor
			syncState.Cursors["library_assets"] = page.NextCursor
		}
		if !page.HasMore || len(page.Items) == 0 {
			break
		}
	}
	_ = profile.WriteSyncState(username, syncState)
	return map[string]any{"ok": true, "pushed": pushed, "pulled": pulled}, nil
}

func fileExists(p string) bool {
	if strings.TrimSpace(p) == "" {
		return false
	}
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

func (s *Server) mineAnalyze(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Images     []string `json:"images"`
		SourceText string   `json:"sourceText"`
		Mode       string   `json:"mode"`    // "" | "vision" | "prompt"
		Kind       string   `json:"kind"`    // style | layout
		Purpose    string   `json:"purpose"` // find | create
		ModelRef   string   `json:"modelRef"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	kind := strings.ToLower(strings.TrimSpace(body.Kind))
	if kind != "layout" {
		kind = "style"
	}
	mode := strings.ToLower(strings.TrimSpace(body.Mode))
	srcText := strings.TrimSpace(body.SourceText)
	if mode == "prompt" || (srcText != "" && len(body.Images) == 0) {
		return s.mineDistillFromPrompt(r.Context(), kind, srcText, body.ModelRef)
	}
	if len(body.Images) == 0 {
		return nil, bad("请先选择、粘贴或拖入参考图")
	}
	route, err := resolveAIRoute("vision", body.ModelRef)
	if err != nil {
		return nil, err
	}
	dataURLs := make([]string, 0, len(body.Images))
	localPaths := make([]string, 0, len(body.Images))
	var tempPaths []string
	defer func() {
		for _, tp := range tempPaths {
			_ = os.Remove(tp)
		}
	}()
	for _, img := range body.Images {
		if strings.HasPrefix(img, "data:image/") {
			dataURLs = append(dataURLs, img)
			if raw, dErr := decodeDataURL(img); dErr == nil && len(raw) > 0 {
				if tf, tErr := os.CreateTemp("", "handraw-analyze-*"+sniffImageExt(raw)); tErr == nil {
					_, _ = tf.Write(raw)
					_ = tf.Close()
					localPaths = append(localPaths, tf.Name())
					tempPaths = append(tempPaths, tf.Name())
				}
			}
			continue
		}
		path := normalizeLocalRef(img)
		if path == "" {
			path = img
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("无法读取图片 %s：%w", filepath.Base(path), err)
		}
		if abs, aErr := filepath.Abs(path); aErr == nil {
			localPaths = append(localPaths, abs)
		} else {
			localPaths = append(localPaths, path)
		}
		mime := "image/png"
		switch strings.ToLower(filepath.Ext(path)) {
		case ".jpg", ".jpeg":
			mime = "image/jpeg"
		case ".webp":
			mime = "image/webp"
		}
		dataURLs = append(dataURLs, "data:"+mime+";base64,"+base64.StdEncoding.EncodeToString(b))
	}

	p, err := s.pack()
	if err != nil {
		return nil, err
	}
	purpose := firstStr(body.Purpose, "find")

	promptText := "请仅提取以下参考图的纯粹视觉艺术语言（媒介、笔触线条、纸张材质肌理、色彩倾向、光影质感、空间氛围）。严禁描述任何具体人物、性别、发型、服饰、动物、道具、建筑或场景故事。只用一段精炼清晰的中文概括视觉特征即可。返回严格 JSON: {\"name\":\"画风名称（4-12字）\",\"description\":\"纯视觉艺术语言描述\"}"
	if kind == "layout" {
		promptText = "请仅提取以下参考图的精确画面构图与版面排版骨架，使其即使在不传参考图（纯文字生图）的情况下也能稳定复现网格结构：开头必须明确画格数量（单幅/上下两宫格/左右两宫格/四宫格/多格）、切分方向与面积比例（如上50%:下50%）、格间分隔线颜色粗细与外框留白，再逐区说明主体区与标题/注释文字区的空间位置；若为多宫格必须明确强调各格独立成框、严禁合并为单幅连续场景。严禁描述具体画风笔触、具体人物或故事题材。返回严格 JSON: {\"name\":\"图型名称（4-12字）\",\"description\":\"构图与版面排版约束中文描述\",\"promptZh\":\"无图参可直接复用的中文几何分格排版指令\",\"promptEn\":\"English geometric grid & zone layout blueprint with anti-collapse rule\"}"
	}

	buildResult := func(source, service, modelName, rawReply string) (map[string]any, error) {
		var out struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			TraitsZh    string `json:"traitsZh"`
			TraitsEn    string `json:"traitsEn"`
			PromptZh    string `json:"promptZh"`
			PromptEn    string `json:"promptEn"`
		}
		if json.Unmarshal([]byte(extractJSON(rawReply)), &out) != nil {
			return nil, bad("视觉解析模型返回格式无法解析，请确认所选模型支持看图（Vision）并重试")
		}
		desc := strings.TrimSpace(firstStr(out.Description, out.TraitsZh, out.PromptZh, out.TraitsEn, out.PromptEn))
		promptZhVal := strings.TrimSpace(firstStr(out.PromptZh, out.TraitsZh, out.Description, out.PromptEn, out.TraitsEn))
		if desc == "" && promptZhVal == "" {
			return nil, bad("视觉解析模型未返回有效特征描述，请重试或切换支持视觉识图的模型")
		}
		if desc == "" {
			desc = promptZhVal
		}
		res := map[string]any{
			"source":      source,
			"kind":        kind,
			"name":        strings.TrimSpace(out.Name),
			"description": desc,
			"traitsZh":    firstStr(strings.TrimSpace(out.TraitsZh), desc),
			"traitsEn":    firstStr(strings.TrimSpace(out.TraitsEn), desc),
			"promptZh":    promptZhVal,
			"promptEn":    firstStr(strings.TrimSpace(out.PromptEn), promptZhVal),
		}
		if service != "" {
			res["service"] = service
		}
		if modelName != "" {
			res["model"] = modelName
		}
		if kind == "style" {
			snap := s.communityCatalog(r.Context(), false)
			matchQuery := strings.TrimSpace(strings.TrimSpace(out.Name) + " " + desc)
			matchLimit := 8
			rawMatches := p.SearchStyles(matchQuery, matchLimit)
			matches := make([]resources.Style, 0, len(rawMatches))
			for _, st := range rawMatches {
				if eff, ok := resolveStyleFromSnapshot(p, snap, st.Number); ok {
					matches = append(matches, eff)
				}
			}
			res["matches"] = matches
			res["violations"] = prompt.CheckTraitViolations(desc)
		} else {
			res["violations"] = []string{}
		}
		return res, nil
	}

	analyzeWithSite := func() (map[string]any, error) {
		if kind == "style" {
			raw, err := s.Site.AnalyzeStyle(r.Context(), dataURLs, purpose)
			if err == nil {
				var parsed struct {
					Name     string   `json:"name"`
					TraitsZh string   `json:"traitsZh"`
					TraitsEn string   `json:"traitsEn"`
					Matches  []string `json:"matches"`
				}
				_ = json.Unmarshal(raw, &parsed)
				desc := strings.TrimSpace(firstStr(parsed.TraitsZh, parsed.TraitsEn))
				if desc != "" {
					snap := s.communityCatalog(r.Context(), false)
					var matched []resources.Style
					for _, id := range parsed.Matches {
						if st, ok := resolveStyleFromSnapshot(p, snap, id); ok {
							matched = append(matched, st)
						}
					}
					if len(matched) == 0 {
						matchQuery := strings.TrimSpace(strings.TrimSpace(parsed.Name) + " " + desc)
						for _, st := range p.SearchStyles(matchQuery, 8) {
							if eff, ok := resolveStyleFromSnapshot(p, snap, st.Number); ok {
								matched = append(matched, eff)
							}
						}
					}
					return map[string]any{
						"source":      "site",
						"kind":        kind,
						"name":        strings.TrimSpace(parsed.Name),
						"description": desc,
						"traitsZh":    desc,
						"traitsEn":    firstStr(strings.TrimSpace(parsed.TraitsEn), desc),
						"matches":     matched,
						"violations":  prompt.CheckTraitViolations(desc),
					}, nil
				}
			} else {
				var ae *site.APIError
				if !errors.As(err, &ae) || (ae.Status != 404 && ae.Status != 403 && ae.Status < 500) {
					return nil, err
				}
			}
		}
		parts := []any{map[string]any{"type": "text", "text": promptText}}
		for _, du := range dataURLs {
			parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": du}})
		}
		aiRes, aiErr := s.Site.AIChat(r.Context(), site.AIChatRequest{
			Capability:   "vision",
			Model:        route.Model,
			Messages:     []providers.ChatMessage{{Role: "user", Content: parts}},
			JSONMode:     true,
			FeatureScope: "vision_extract",
		})
		if aiErr != nil {
			return nil, aiErr
		}
		return buildResult("site", aiRes.Service, firstStr(aiRes.Model, route.Model), aiRes.Content)
	}

	analyzeWithProvider := func(tp settings.Provider, model string) (map[string]any, error) {
		parts := []any{map[string]any{"type": "text", "text": promptText}}
		for _, du := range dataURLs {
			parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": du}})
		}
		reply, err := providers.Chat(r.Context(), tp, model, []providers.ChatMessage{{Role: "user", Content: parts}}, true)
		if err != nil {
			return nil, err
		}
		return buildResult("provider", "", tp.Name+":"+model, reply)
	}

	analyzeWithHarness := func(hst harnesses.Status, subModel string) (map[string]any, error) {
		res, err := harnesses.Chat(r.Context(), hst, harnesses.ChatRequest{
			Messages: []harnesses.Message{{Role: "user", Content: promptText}},
			Images:   localPaths,
			JSONMode: true,
			Model:    subModel,
		})
		if err != nil {
			return nil, err
		}
		modelLabel := hst.Name
		if res.Model != "" {
			modelLabel += " · " + res.Model
		}
		return buildResult("harness", "", modelLabel, res.Text)
	}

	switch route.Mode {
	case "harness":
		return analyzeWithHarness(route.Harness, route.HarnessSubModel)
	case "provider":
		return analyzeWithProvider(route.Provider, route.Model)
	case "site":
		if !s.Site.LoggedIn() {
			return nil, site.ErrNotLoggedIn
		}
		res, err := analyzeWithSite()
		if err != nil {
			return nil, analyzeSiteError(err)
		}
		return res, nil
	default:
		var siteErr error
		if s.Site.LoggedIn() {
			res, err := analyzeWithSite()
			if err == nil {
				return res, nil
			}
			siteErr = err
		}
		if tp, model, ok := findTextProviderFor("vision"); ok {
			res, err := analyzeWithProvider(tp, model)
			if err == nil {
				return res, nil
			}
			if siteErr == nil {
				return nil, err
			}
		}
		if siteErr != nil {
			return nil, analyzeSiteError(siteErr)
		}
		if !s.Site.LoggedIn() {
			return nil, &site.APIError{
				Status:  http.StatusUnauthorized,
				Code:    "login_required",
				Message: "请先登录手绘风账号，或选择第三方接口 / 本地 AI Harness 进行识别提取",
			}
		}
		return nil, &apiError{
			Status: 503,
			Code:   "analyze_unavailable",
			Msg:    "请先登录手绘风账号，或选择第三方接口 / 本地 AI Harness 进行识别提取",
		}
	}
}

func (s *Server) mineDistillFromPrompt(ctx context.Context, kind, sourceText, modelRef string) (map[string]any, error) {
	src := strings.TrimSpace(sourceText)
	if src == "" {
		return nil, bad("请先填写或带入提示词内容，再进行提炼")
	}
	if rs := []rune(src); len(rs) > 8000 {
		src = string(rs[:8000])
	}
	p, err := s.pack()
	if err != nil {
		return nil, err
	}
	route, err := resolveAIRouteForScene("text", "studioPlan", modelRef)
	if err != nil {
		return nil, err
	}

	promptText := "请从下面这段生图提示词中，彻底剔除具体人物、动物、服饰、物品、建筑和故事情节，只提炼出纯粹可复用的视觉艺术语言（媒介、笔触线条、纸张肌理、色彩倾向、光影质感与空间氛围），输出一段精炼清晰的中文画风特征描述。返回严格 JSON: {\"name\":\"画风名称（4-10字）\",\"description\":\"纯视觉画风特征描述\"}\n\n原始提示词：\n" + src
	if kind == "layout" {
		promptText = "请从下面这段生图提示词中，彻底剔除具体画风笔触与具体人物/故事情节，只提炼出纯粹可复用的画面构图与版面排版约束（区域划分、视觉动线、标题区/主画面区/注释区位置与比例、边框分隔与留白机制），输出一段精炼清晰的中文排版约束描述。返回严格 JSON: {\"name\":\"图型名称（4-10字）\",\"description\":\"构图与版面排版约束描述\"}\n\n原始提示词：\n" + src
	}

	finish := func(source, service, modelName, rawReply string) (map[string]any, error) {
		var out struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			TraitsZh    string `json:"traitsZh"`
			TraitsEn    string `json:"traitsEn"`
			PromptZh    string `json:"promptZh"`
			PromptEn    string `json:"promptEn"`
		}
		if json.Unmarshal([]byte(extractJSON(rawReply)), &out) != nil {
			return nil, bad("模型返回格式无法解析，请重试或换一个模型")
		}
		desc := strings.TrimSpace(firstStr(out.Description, out.TraitsZh, out.PromptZh, out.TraitsEn, out.PromptEn))
		if desc == "" {
			return nil, bad("模型未返回有效提炼结果，请重试")
		}
		res := map[string]any{
			"source":      source,
			"mode":        "prompt",
			"kind":        kind,
			"name":        cleanSuggestedResourceName(out.Name),
			"description": desc,
			"traitsZh":    desc,
			"traitsEn":    firstStr(strings.TrimSpace(out.TraitsEn), desc),
			"promptZh":    desc,
			"promptEn":    firstStr(strings.TrimSpace(out.PromptEn), desc),
		}
		if service != "" {
			res["service"] = service
		}
		if modelName != "" {
			res["model"] = modelName
		}
		if kind == "style" {
			snap := s.communityCatalog(ctx, false)
			rawMatches := p.SearchStyles(desc, 5)
			matches := make([]resources.Style, 0, len(rawMatches))
			for _, st := range rawMatches {
				if eff, ok := resolveStyleFromSnapshot(p, snap, st.Number); ok {
					matches = append(matches, eff)
				}
			}
			res["matches"] = matches
			res["violations"] = prompt.CheckTraitViolations(desc)
		} else {
			res["violations"] = []string{}
		}
		return res, nil
	}

	distillWithSite := func() (map[string]any, error) {
		aiRes, aiErr := s.Site.AIChat(ctx, site.AIChatRequest{
			Capability:   "text",
			Model:        route.Model,
			Messages:     []providers.ChatMessage{{Role: "user", Content: promptText}},
			JSONMode:     true,
			FeatureScope: "resource_distill",
		})
		if aiErr != nil {
			return nil, aiErr
		}
		return finish("site", aiRes.Service, firstStr(aiRes.Model, route.Model), aiRes.Content)
	}

	distillWithProvider := func(tp settings.Provider, model string) (map[string]any, error) {
		reply, err := providers.Chat(ctx, tp, model, []providers.ChatMessage{{Role: "user", Content: promptText}}, true)
		if err != nil {
			return nil, err
		}
		return finish("provider", "", tp.Name+":"+model, reply)
	}

	distillWithHarness := func(hst harnesses.Status, subModel string) (map[string]any, error) {
		res, err := harnesses.Chat(ctx, hst, harnesses.ChatRequest{
			Messages: []harnesses.Message{{Role: "user", Content: promptText}},
			JSONMode: true,
			Model:    subModel,
		})
		if err != nil {
			return nil, err
		}
		lbl := hst.Name
		if res.Model != "" {
			lbl += " · " + res.Model
		}
		return finish("harness", "", lbl, res.Text)
	}

	switch route.Mode {
	case "harness":
		return distillWithHarness(route.Harness, route.HarnessSubModel)
	case "provider":
		return distillWithProvider(route.Provider, route.Model)
	case "site":
		if !s.Site.LoggedIn() {
			return nil, site.ErrNotLoggedIn
		}
		return distillWithSite()
	default:
		var siteErr error
		if s.Site.LoggedIn() {
			if res, err := distillWithSite(); err == nil {
				return res, nil
			} else {
				siteErr = err
			}
		}
		if tp, model, ok := findTextProviderFor("text"); ok {
			if res, err := distillWithProvider(tp, model); err == nil {
				return res, nil
			} else if siteErr == nil {
				return nil, err
			}
		}
		for _, hst := range harnesses.Discover(settings.Get().Harnesses) {
			if hst.Available {
				if res, err := distillWithHarness(hst, ""); err == nil {
					return res, nil
				}
				break
			}
		}
		if siteErr != nil {
			return nil, siteErr
		}
		if !s.Site.LoggedIn() {
			return nil, &site.APIError{
				Status:  http.StatusUnauthorized,
				Code:    "login_required",
				Message: "请先登录手绘风账号，或选择第三方接口 / 本地 AI Harness 进行提示词提炼",
			}
		}
		return nil, bad("请先登录手绘风账号，或选择第三方接口 / 本地 AI Harness 进行提示词提炼")
	}
}

func cleanSuggestedResourceName(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	var parsed struct {
		Name  string `json:"name"`
		Title string `json:"title"`
	}
	if json.Unmarshal([]byte(extractJSON(s)), &parsed) == nil {
		if cand := strings.TrimSpace(firstStr(parsed.Name, parsed.Title)); cand != "" {
			s = cand
		}
	}
	if idx := strings.IndexAny(s, "\r\n"); idx >= 0 {
		s = s[:idx]
	}
	s = strings.TrimSpace(strings.Trim(s, `"'“”‘’《》【】「」()（）.:：。`))
	if rs := []rune(s); len(rs) > 24 {
		s = string(rs[:24])
	}
	return strings.TrimSpace(s)
}

func (s *Server) mineSuggestName(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Kind        string `json:"kind"` // style | layout
		Description string `json:"description"`
		ModelRef    string `json:"modelRef"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	desc := strings.TrimSpace(body.Description)
	if desc == "" {
		return nil, bad("请先填写描述内容，再让 AI 推荐名称")
	}
	if rs := []rune(desc); len(rs) > 4000 {
		desc = string(rs[:4000])
	}
	kind := strings.ToLower(strings.TrimSpace(body.Kind))
	if kind != "layout" {
		kind = "style"
	}
	route, err := resolveAIRouteForScene("text", "studioPlan", body.ModelRef)
	if err != nil {
		return nil, err
	}

	promptText := "请根据以下画风视觉特征描述，起一个简洁优雅、好记且贴合视觉气质的中文画风名称（4 到 10 个汉字，不要加书名号、引号、编号或多余解释）。只返回严格 JSON：{\"name\":\"画风名称\"}\n\n画风视觉特征描述：\n" + desc
	if kind == "layout" {
		promptText = "请根据以下图型排版与构图约束描述，起一个简洁直观、便于复用检索的中文图型名称（4 到 10 个汉字，不要加书名号、引号、编号或多余解释）。只返回严格 JSON：{\"name\":\"图型名称\"}\n\n图型排版约束描述：\n" + desc
	}

	finish := func(source, modelName, rawReply string) (map[string]any, error) {
		name := cleanSuggestedResourceName(rawReply)
		if name == "" {
			return nil, bad("AI 未返回有效名称，请重试或换一个模型")
		}
		out := map[string]any{"name": name, "source": source}
		if modelName != "" {
			out["model"] = modelName
		}
		return out, nil
	}

	suggestWithSite := func() (map[string]any, error) {
		aiRes, aiErr := s.Site.AIChat(r.Context(), site.AIChatRequest{
			Capability:   "text",
			Model:        route.Model,
			Messages:     []providers.ChatMessage{{Role: "user", Content: promptText}},
			JSONMode:     true,
			FeatureScope: "resource_name",
		})
		if aiErr != nil {
			return nil, aiErr
		}
		return finish("site", firstStr(aiRes.Model, route.Model, aiRes.Service), aiRes.Content)
	}

	suggestWithProvider := func(tp settings.Provider, model string) (map[string]any, error) {
		reply, err := providers.Chat(r.Context(), tp, model, []providers.ChatMessage{{Role: "user", Content: promptText}}, true)
		if err != nil {
			return nil, err
		}
		return finish("provider", tp.Name+":"+model, reply)
	}

	suggestWithHarness := func(hst harnesses.Status, subModel string) (map[string]any, error) {
		res, err := harnesses.Chat(r.Context(), hst, harnesses.ChatRequest{
			Messages: []harnesses.Message{{Role: "user", Content: promptText}},
			JSONMode: true,
			Model:    subModel,
		})
		if err != nil {
			return nil, err
		}
		lbl := hst.Name
		if res.Model != "" {
			lbl += " · " + res.Model
		}
		return finish("harness", lbl, res.Text)
	}

	switch route.Mode {
	case "harness":
		return suggestWithHarness(route.Harness, route.HarnessSubModel)
	case "provider":
		return suggestWithProvider(route.Provider, route.Model)
	case "site":
		if !s.Site.LoggedIn() {
			return nil, site.ErrNotLoggedIn
		}
		return suggestWithSite()
	default:
		var siteErr error
		if s.Site.LoggedIn() {
			if res, err := suggestWithSite(); err == nil {
				return res, nil
			} else {
				siteErr = err
			}
		}
		if tp, model, ok := findTextProviderFor("text"); ok {
			if res, err := suggestWithProvider(tp, model); err == nil {
				return res, nil
			} else if siteErr == nil {
				return nil, err
			}
		}
		for _, hst := range harnesses.Discover(settings.Get().Harnesses) {
			if hst.Available {
				if res, err := suggestWithHarness(hst, ""); err == nil {
					return res, nil
				}
				break
			}
		}
		if siteErr != nil {
			return nil, siteErr
		}
		if !s.Site.LoggedIn() {
			return nil, &site.APIError{
				Status:  http.StatusUnauthorized,
				Code:    "login_required",
				Message: "请先登录手绘风账号，或配置第三方文字接口 / 本地 AI Harness 后再使用 AI 推荐名称",
			}
		}
		return nil, bad("请先登录手绘风账号，或配置第三方文字接口 / 本地 AI Harness 后再使用 AI 推荐名称")
	}
}

func analyzeSiteError(err error) error {
	var ae *site.APIError
	if errors.As(err, &ae) && (ae.Status == 404 || ae.Code == "token_scope_denied") {
		return &apiError{
			Status: 503,
			Code:   "analyze_unavailable",
			Msg:    "网站线上视觉分析接口暂未对桌面端开放，请在「设置 → 模型与接口配置」添加或切换支持视觉识图的第三方中转站",
		}
	}
	return err
}

type uploadedFile struct {
	Path   string `json:"path"`
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	SHA256 string `json:"sha256"`
}

func saveUploadedDataURL(dataURL, name string) (uploadedFile, error) {
	raw, err := decodeDataURL(dataURL)
	if err != nil {
		return uploadedFile{}, err
	}
	return saveUploadedBytes(raw, name)
}

func saveUploadedBytes(raw []byte, origName string) (uploadedFile, error) {
	if len(raw) == 0 {
		return uploadedFile{}, bad("图片内容为空")
	}
	ext := sniffImageExt(raw)
	sum := sha256.Sum256(raw)
	hashHex := hex.EncodeToString(sum[:])
	dir := filepath.Join(appdir.Library(), "uploads")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return uploadedFile{}, err
	}
	fn := hashHex[:16] + ext
	dst := filepath.Join(dir, fn)
	if err := os.WriteFile(dst, raw, 0o644); err != nil {
		return uploadedFile{}, err
	}
	w, h, _, _ := inspectBytes(raw)
	_ = origName
	return uploadedFile{
		Path:   dst,
		URL:    "/files/local?p=" + url.QueryEscape(dst),
		Width:  w,
		Height: h,
		SHA256: hashHex,
	}, nil
}

func (s *Server) uploadImage(w http.ResponseWriter, r *http.Request) (any, error) {
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(40 << 20); err != nil {
			return nil, bad("解析上传文件失败：" + err.Error())
		}
		f, hdr, err := r.FormFile("file")
		if err != nil {
			return nil, bad("缺少文件字段 file")
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, 40<<20))
		if err != nil {
			return nil, err
		}
		return saveUploadedBytes(b, hdr.Filename)
	}
	var body struct {
		Name    string `json:"name"`
		DataURL string `json:"dataUrl"`
		URL     string `json:"url"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if strings.TrimSpace(body.URL) != "" {
		rawURL := strings.TrimSpace(body.URL)
		if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
			return nil, bad("仅支持 http/https 图片链接")
		}
		hc := &http.Client{Timeout: 20 * time.Second}
		req, err := http.NewRequestWithContext(r.Context(), "GET", rawURL, nil)
		if err != nil {
			return nil, bad("图片链接无效")
		}
		req.Header.Set("User-Agent", "HandrawClient/1.0")
		resp, err := hc.Do(req)
		if err != nil {
			return nil, bad("下载远端图片失败：" + err.Error())
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 400 {
			return nil, bad(fmt.Sprintf("远端图片返回状态 %d", resp.StatusCode))
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, 25<<20))
		if err != nil || len(b) == 0 {
			return nil, bad("读取远端图片失败")
		}
		return saveUploadedBytes(b, firstStr(body.Name, "remote"))
	}
	if body.DataURL == "" {
		return nil, bad("缺少 dataUrl 或 url")
	}
	return saveUploadedDataURL(body.DataURL, body.Name)
}

func decodeDataURL(s string) ([]byte, error) {
	if !strings.HasPrefix(s, "data:") {
		return nil, errors.New("不是有效的 data URL")
	}
	_, b64, ok := strings.Cut(s, ",")
	if !ok {
		return nil, errors.New("data URL 缺少编码内容")
	}
	return base64.StdEncoding.DecodeString(b64)
}

func extractJSON(s string) string {
	if repaired, ok := extractAndRepairJSON(s); ok && repaired != "" {
		return repaired
	}
	cand, _ := extractBalancedJSON(s)
	return strings.TrimSpace(cand)
}
