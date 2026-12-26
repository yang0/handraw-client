package promptpacks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

var githubRepoURLRe = regexp.MustCompile(`^https?://github\.com/([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)(?:/(?:tree|blob)/([^/]+))?/?$`)

// ParseGitHubRepoURL extracts owner, repo, and optional branch from a GitHub repo URL.
func ParseGitHubRepoURL(raw string) (owner, repo, branch string, ok bool) {
	clean := strings.TrimSuffix(strings.TrimSpace(raw), ".git")
	clean = strings.TrimRight(clean, "/")
	m := githubRepoURLRe.FindStringSubmatch(clean)
	if len(m) < 3 {
		return "", "", "", false
	}
	owner = m[1]
	repo = m[2]
	if len(m) >= 4 && strings.TrimSpace(m[3]) != "" {
		branch = strings.TrimSpace(m[3])
	}
	return owner, repo, branch, true
}

// ConvertFromGitHubRepo inspects a GitHub repository URL and converts known
// open-source prompt collections (such as freestylefly/awesome-gpt-image-2 or
// generic prompt JSON repositories) into a local Handraw Format 1 Registration.
func ConvertFromGitHubRepo(ctx context.Context, repoURL, idHint, mirror string) (Registration, error) {
	owner, repo, branch, ok := ParseGitHubRepoURL(repoURL)
	if !ok {
		return Registration{}, errors.New("不是有效的 GitHub 仓库链接")
	}
	if branch == "" {
		branch = "main"
	}
	repoClean := fmt.Sprintf("https://github.com/%s/%s", owner, repo)
	fetchRaw := func(relPath string) ([]byte, error) {
		relPath = strings.TrimLeft(relPath, "/")
		candidates := []string{
			fmt.Sprintf("https://cdn.jsdelivr.net/gh/%s/%s@%s/%s", owner, repo, branch, relPath),
			fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s/%s", owner, repo, branch, relPath),
		}
		if strings.EqualFold(mirror, "github") {
			candidates[0], candidates[1] = candidates[1], candidates[0]
		}
		var lastErr error
		for _, u := range candidates {
			b, _, err := downloadBytes(ctx, u, maxPackJSONBytes)
			if err == nil {
				return b, nil
			}
			lastErr = err
		}
		return nil, lastErr
	}

	// 1. Check for native Handraw prompt-pack.json first.
	for _, nativePath := range []string{"prompt-pack.json", "handraw-prompt-pack.json"} {
		if raw, err := fetchRaw(nativePath); err == nil {
			var reg Registration
			if json.Unmarshal(raw, &reg) == nil && len(reg.Items) > 0 {
				if reg.ID == "" {
					reg.ID = sanitizePackID(firstNonEmpty(idHint, repo))
				}
				reg.UpstreamURL = firstNonEmpty(reg.UpstreamURL, repoClean)
				reg.Homepage = firstNonEmpty(reg.Homepage, repoClean)
				reg.LocalOnly = true
				return reg, nil
			}
		}
	}

	// 2. Check for awesome-gpt-image-2 format (data/cases.json + optional data/style-library.json).
	if casesRaw, err := fetchRaw("data/cases.json"); err == nil {
		styleRaw, _ := fetchRaw("data/style-library.json")
		if reg, cErr := ConvertAwesomeGPTImage2(casesRaw, styleRaw, owner, repo, branch, idHint); cErr == nil {
			return reg, nil
		}
	}

	// 2b. Check for shuixian-prompts sharded format (shuixian-unified/data/meta.json + prompts.part*.json).
	if metaRaw, err := fetchRaw("shuixian-unified/data/meta.json"); err == nil {
		imgBase := "https://r2.qqsrc.com"
		if baseJS, bErr := fetchRaw("shuixian-unified/js/base.js"); bErr == nil {
			if m := shuixianImgBaseRe.FindSubmatch(baseJS); len(m) >= 2 {
				if extracted := strings.TrimRight(strings.TrimSpace(string(m[1])), "/"); isHTTPURL(extracted) {
					imgBase = extracted
				}
			}
		}
		// Fetch prompts.part1..part6 concurrently (most repos have 1~3 parts; missing parts return 404).
		const maxShards = 6
		shards := make([][]byte, maxShards)
		var wg sync.WaitGroup
		for idx := 0; idx < maxShards; idx++ {
			wg.Add(1)
			go func(partIdx int) {
				defer wg.Done()
				rel := fmt.Sprintf("shuixian-unified/data/prompts.part%d.json", partIdx+1)
				if b, fErr := fetchRaw(rel); fErr == nil && len(b) > 2 {
					shards[partIdx] = b
				}
			}(idx)
		}
		wg.Wait()
		var nonEmpty [][]byte
		for _, s := range shards {
			if len(s) > 0 {
				nonEmpty = append(nonEmpty, s)
			}
		}
		if len(nonEmpty) > 0 {
			if reg, cErr := ConvertShuixianPrompts(metaRaw, nonEmpty, imgBase, owner, repo, idHint); cErr == nil {
				return reg, nil
			}
		}
	}

	// 2c. Check for lukaizj/prompt-gallery sharded format (data/by-category/index.json + optional data/opennana/index.json).
	if pgIdxRaw, err := fetchRaw("data/by-category/index.json"); err == nil {
		var idxEntries []promptGalleryCategoryEntry
		if json.Unmarshal(trimUTF8BOM(pgIdxRaw), &idxEntries) == nil && len(idxEntries) > 0 {
			catFiles := make([][]byte, len(idxEntries))
			var wg sync.WaitGroup
			for i, entry := range idxEntries {
				file := strings.TrimLeft(strings.TrimSpace(entry.File), "/")
				if file == "" || strings.Contains(file, "..") {
					continue
				}
				wg.Add(1)
				go func(idx int, relName string) {
					defer wg.Done()
					if b, fErr := fetchRaw("data/by-category/" + relName); fErr == nil && len(b) > 2 {
						catFiles[idx] = b
					}
				}(i, file)
			}
			var openNanaFiles [][]byte
			if onIdxRaw, onErr := fetchRaw("data/opennana/index.json"); onErr == nil {
				var onIdx promptGalleryOpenNanaIndex
				if json.Unmarshal(trimUTF8BOM(onIdxRaw), &onIdx) == nil && len(onIdx.Parts) > 0 {
					openNanaFiles = make([][]byte, len(onIdx.Parts))
					for i, part := range onIdx.Parts {
						file := strings.TrimLeft(strings.TrimSpace(part.File), "/")
						if file == "" || strings.Contains(file, "..") {
							continue
						}
						wg.Add(1)
						go func(idx int, relName string) {
							defer wg.Done()
							if b, fErr := fetchRaw("data/opennana/" + relName); fErr == nil && len(b) > 2 {
								openNanaFiles[idx] = b
							}
						}(i, file)
					}
				}
			}
			wg.Wait()
			imgBase := fmt.Sprintf("https://cdn.jsdelivr.net/gh/%s/%s@%s/", owner, repo, branch)
			if strings.EqualFold(mirror, "github") {
				imgBase = fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s/", owner, repo, branch)
			}
			if reg, cErr := ConvertPromptGallery(pgIdxRaw, catFiles, openNanaFiles, imgBase, owner, repo, idHint); cErr == nil {
				return reg, nil
			}
		}
	}

	// 3. Fallback: try common open-source prompt JSON paths.
	for _, cand := range []string{"prompts.json", "data/prompts.json", "cases.json", "index.json"} {
		raw, err := fetchRaw(cand)
		if err != nil {
			continue
		}
		if reg, cErr := ConvertGenericPromptJSON(raw, repoClean, owner, repo, branch, idHint); cErr == nil {
			return reg, nil
		}
	}

	return Registration{}, fmt.Errorf("未在仓库 %s/%s 中识别到支持的提示词清单（支持 prompt-pack.json、awesome-gpt-image-2 或通用 prompts.json）", owner, repo)
}

type awesomeCasesDoc struct {
	Repository string `json:"repository"`
	TotalCases int    `json:"totalCases"`
	Cases      []struct {
		ID            any      `json:"id"`
		Title         string   `json:"title"`
		Image         string   `json:"image"`
		ImageAlt      string   `json:"imageAlt"`
		SourceLabel   string   `json:"sourceLabel"`
		SourceURL     string   `json:"sourceUrl"`
		Prompt        string   `json:"prompt"`
		PromptZh      string   `json:"promptZh"`
		PromptPreview string   `json:"promptPreview"`
		Category      string   `json:"category"`
		Styles        []string `json:"styles"`
		Scenes        []string `json:"scenes"`
		Featured      bool     `json:"featured"`
		GithubURL     string   `json:"githubUrl"`
	} `json:"cases"`
}

type awesomeStyleLibDoc struct {
	Version    int `json:"version"`
	Categories []struct {
		ID          string            `json:"id"`
		Value       string            `json:"value"`
		Title       map[string]string `json:"title"`
		Description map[string]string `json:"description"`
	} `json:"categories"`
	Templates []struct {
		ID          string              `json:"id"`
		Anchor      string              `json:"anchor"`
		Cover       string              `json:"cover"`
		Title       map[string]string   `json:"title"`
		Description map[string]string   `json:"description"`
		Category    string              `json:"category"`
		Styles      []string            `json:"styles"`
		Scenes      []string            `json:"scenes"`
		Tags        []string            `json:"tags"`
		UseWhen     map[string]string   `json:"useWhen"`
		Guidance    map[string][]string `json:"guidance"`
		Pitfalls    map[string][]string `json:"pitfalls"`
	} `json:"templates"`
}

// ConvertAwesomeGPTImage2 normalizes awesome-gpt-image-2 data/cases.json and
// data/style-library.json into a clean Handraw Prompt Pack Format 1 manifest.
func ConvertAwesomeGPTImage2(casesRaw, styleLibRaw []byte, owner, repo, branch, idHint string) (Registration, error) {
	var doc awesomeCasesDoc
	if err := json.Unmarshal(trimUTF8BOM(casesRaw), &doc); err != nil {
		return Registration{}, err
	}
	if len(doc.Cases) == 0 {
		return Registration{}, errors.New("cases.json 中未包含案例条目")
	}

	catByValue := map[string]Category{}
	var categories []Category
	var styleDoc awesomeStyleLibDoc
	if len(styleLibRaw) > 0 && json.Unmarshal(trimUTF8BOM(styleLibRaw), &styleDoc) == nil {
		for _, c := range styleDoc.Categories {
			cid := slugifyCategory(firstNonEmpty(c.ID, c.Value))
			cat := Category{
				ID:          cid,
				Name:        firstNonEmpty(c.Title["zh"], c.Title["en"], c.Value, cid),
				NameEn:      firstNonEmpty(c.Title["en"], c.Value),
				Description: firstNonEmpty(c.Description["zh"], c.Description["en"]),
			}
			categories = append(categories, cat)
			if v := strings.TrimSpace(c.Value); v != "" {
				catByValue[strings.ToLower(v)] = cat
			}
			catByValue[strings.ToLower(cid)] = cat
		}
	}

	resolveCat := func(raw string) (string, string) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return "other", "其他案例"
		}
		if c, ok := catByValue[strings.ToLower(raw)]; ok {
			return c.ID, c.Name
		}
		cid := slugifyCategory(raw)
		return cid, raw
	}

	items := make([]Item, 0, len(doc.Cases)+len(styleDoc.Templates))
	for _, c := range doc.Cases {
		idStr := formatAnyID(c.ID)
		if idStr == "" {
			continue
		}
		catID, catName := resolveCat(c.Category)
		imgRel := strings.TrimLeft(strings.TrimSpace(c.Image), "/")
		tags := mergeUniqueStrings(c.Styles, c.Scenes)
		prompt := strings.TrimSpace(c.Prompt)
		it := Item{
			ID:            "case-" + idStr,
			Type:          ItemTypeCase,
			Title:         firstNonEmpty(strings.TrimSpace(c.Title), strings.TrimSpace(c.ImageAlt), "Case #"+idStr),
			Category:      catID,
			CategoryName:  catName,
			Tags:          tags,
			Styles:        c.Styles,
			Scenes:        c.Scenes,
			Prompt:        prompt,
			PromptZh:      strings.TrimSpace(c.PromptZh),
			PromptPreview: strings.TrimSpace(c.PromptPreview),
			Slots:         ExtractSlots(prompt),
			Image:         imgRel,
			Author:        strings.TrimSpace(c.SourceLabel),
			SourceURL:     strings.TrimSpace(c.SourceURL),
			GithubURL:     strings.TrimSpace(c.GithubURL),
			Featured:      c.Featured,
			ModelHint:     "GPT Image 2",
		}
		items = append(items, it)
	}

	for _, t := range styleDoc.Templates {
		tid := strings.TrimSpace(t.ID)
		if tid == "" {
			continue
		}
		catID, catName := resolveCat(t.Category)
		imgRel := strings.TrimLeft(strings.TrimSpace(t.Cover), "/")
		zhTitle := firstNonEmpty(t.Title["zh"], t.Title["en"], tid)
		enTitle := strings.TrimSpace(t.Title["en"])
		desc := firstNonEmpty(t.Description["zh"], t.Description["en"])
		useWhen := firstNonEmpty(t.UseWhen["zh"], t.UseWhen["en"])
		guidance := t.Guidance["zh"]
		if len(guidance) == 0 {
			guidance = t.Guidance["en"]
		}
		pitfalls := t.Pitfalls["zh"]
		if len(pitfalls) == 0 {
			pitfalls = t.Pitfalls["en"]
		}
		tplPrompt := buildTemplateStarterPrompt(zhTitle, desc, useWhen, guidance, pitfalls)
		items = append(items, Item{
			ID:            "tpl-" + tid,
			Type:          ItemTypeTemplate,
			Title:         zhTitle,
			TitleEn:       enTitle,
			Category:      catID,
			CategoryName:  catName,
			Tags:          mergeUniqueStrings(t.Tags, t.Styles, t.Scenes),
			Styles:        t.Styles,
			Scenes:        t.Scenes,
			Prompt:        tplPrompt,
			PromptPreview: desc,
			Image:         imgRel,
			Author:        owner,
			SourceURL:     fmt.Sprintf("https://github.com/%s/%s/blob/%s/docs/templates.md#%s", owner, repo, branch, url.PathEscape(firstNonEmpty(t.Anchor, tid))),
			ModelHint:     "GPT Image 2 模板",
			Meta: &TemplateMeta{
				Description: desc,
				UseWhen:     useWhen,
				Guidance:    guidance,
				Pitfalls:    pitfalls,
				Anchor:      t.Anchor,
			},
		})
	}

	packID := sanitizePackID(firstNonEmpty(idHint, repo))
	repoURL := fmt.Sprintf("https://github.com/%s/%s", owner, repo)
	name := repo
	if strings.EqualFold(repo, "awesome-gpt-image-2") {
		name = "GPT Image 2 提示词与案例库"
	}

	return Registration{
		Format:      1,
		Kind:        "prompt-pack",
		ID:          packID,
		Version:     fmt.Sprintf("1.0.%d", len(doc.Cases)),
		Name:        name,
		NameEn:      repo,
		Description: fmt.Sprintf("来自 %s/%s 的开源提示词与案例库，共 %d 条案例与 %d 套结构化模板。", owner, repo, len(doc.Cases), len(styleDoc.Templates)),
		Badge:       formatDefaultBadge(len(doc.Cases), len(styleDoc.Templates)),
		Author:      owner,
		License:     "MIT",
		Homepage:    repoURL,
		UpstreamURL: repoURL,
		LocalOnly:   true,
		ModelTags:   []string{"GPT Image 2", "GPT Image 2.5", "通用多模态"},
		ImageMirrors: map[string]string{
			"jsdelivr": fmt.Sprintf("https://cdn.jsdelivr.net/gh/%s/%s@%s/data/", owner, repo, branch),
			"github":   fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s/data/", owner, repo, branch),
		},
		Categories: categories,
		Items:      items,
	}, nil
}

func buildTemplateStarterPrompt(title, desc, useWhen string, guidance, pitfalls []string) string {
	var b strings.Builder
	b.WriteString("【模板主题】")
	b.WriteString(title)
	b.WriteString("\n【画面目标】[SUBJECT]\n")
	if desc != "" {
		b.WriteString("【定位】")
		b.WriteString(desc)
		b.WriteString("\n")
	}
	if useWhen != "" {
		b.WriteString("【适用场景】")
		b.WriteString(useWhen)
		b.WriteString("\n")
	}
	if len(guidance) > 0 {
		b.WriteString("\n【核心规范】\n")
		for _, g := range guidance {
			b.WriteString("- ")
			b.WriteString(g)
			b.WriteString("\n")
		}
	}
	if len(pitfalls) > 0 {
		b.WriteString("\n【避坑要求】\n")
		for _, p := range pitfalls {
			b.WriteString("- ")
			b.WriteString(p)
			b.WriteString("\n")
		}
	}
	return strings.TrimSpace(b.String())
}

// ConvertGenericPromptJSON heuristically converts common JSON prompt collections
// (either an array of objects or an object with items/prompts/cases array).
func ConvertGenericPromptJSON(raw []byte, repoURL, owner, repo, branch, idHint string) (Registration, error) {
	trimmed := trimUTF8BOM(raw)
	// First check if it's already a Format 1 Registration.
	var native Registration
	if json.Unmarshal(trimmed, &native) == nil && len(native.Items) > 0 && (native.Kind == "prompt-pack" || native.Format == 1) {
		if native.ID == "" {
			native.ID = sanitizePackID(firstNonEmpty(idHint, repo))
		}
		native.LocalOnly = true
		return native, nil
	}

	var rows []map[string]any
	if err := json.Unmarshal(trimmed, &rows); err != nil {
		var wrapper map[string]any
		if wErr := json.Unmarshal(trimmed, &wrapper); wErr != nil {
			return Registration{}, wErr
		}
		for _, key := range []string{"items", "prompts", "cases", "data", "list"} {
			if arr, ok := wrapper[key].([]any); ok && len(arr) > 0 {
				for _, el := range arr {
					if m, ok := el.(map[string]any); ok {
						rows = append(rows, m)
					}
				}
				break
			}
		}
	}
	if len(rows) == 0 {
		return Registration{}, errors.New("未识别到有效的提示词数组")
	}

	items := make([]Item, 0, len(rows))
	for idx, row := range rows {
		prompt := firstMapString(row, "prompt", "promptEn", "text", "content")
		promptZh := firstMapString(row, "promptZh", "prompt_zh", "cn_prompt")
		if prompt == "" && promptZh == "" {
			continue
		}
		id := firstMapString(row, "id", "slug", "key")
		if id == "" {
			id = fmt.Sprintf("item-%d", idx+1)
		}
		title := firstMapString(row, "title", "name", "titleZh", "label")
		if title == "" {
			title = truncateRunes(collapseSpaces(firstNonEmpty(promptZh, prompt)), 28)
		}
		img := firstMapString(row, "image", "imageUrl", "image_url", "cover", "preview", "thumb")
		cat := firstMapString(row, "category", "group", "type")
		author := firstMapString(row, "author", "sourceLabel", "creator")
		srcURL := firstMapString(row, "sourceUrl", "source_url", "url", "link")
		var tags []string
		for _, tk := range []string{"tags", "styles", "scenes", "keywords"} {
			if arr, ok := row[tk].([]any); ok {
				for _, v := range arr {
					if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
						tags = append(tags, strings.TrimSpace(s))
					}
				}
			}
		}
		it := Item{
			ID:           id,
			Type:         ItemTypeCase,
			Title:        title,
			Category:     slugifyCategory(cat),
			CategoryName: cat,
			Tags:         mergeUniqueStrings(tags),
			Prompt:       prompt,
			PromptZh:     promptZh,
			Slots:        ExtractSlots(firstNonEmpty(prompt, promptZh)),
			Author:       author,
			SourceURL:    srcURL,
		}
		if isHTTPURL(img) {
			it.RemoteImage = img
		} else if img != "" {
			it.Image = strings.TrimLeft(img, "/")
		}
		items = append(items, it)
	}
	if len(items) == 0 {
		return Registration{}, errors.New("JSON 数组中没有包含 prompt 字段的有效条目")
	}
	packID := sanitizePackID(firstNonEmpty(idHint, repo, "custom-pack"))
	reg := Registration{
		Format:      1,
		Kind:        "prompt-pack",
		ID:          packID,
		Version:     "1.0.0",
		Name:        firstNonEmpty(repo, packID),
		Author:      owner,
		Homepage:    repoURL,
		UpstreamURL: repoURL,
		LocalOnly:   true,
		Items:       items,
	}
	if owner != "" && repo != "" && branch != "" {
		reg.ImageMirrors = map[string]string{
			"jsdelivr": fmt.Sprintf("https://cdn.jsdelivr.net/gh/%s/%s@%s/", owner, repo, branch),
			"github":   fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s/", owner, repo, branch),
		}
	}
	return reg, nil
}

func firstMapString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			switch tv := v.(type) {
			case string:
				if s := strings.TrimSpace(tv); s != "" {
					return s
				}
			case float64:
				return strconv.FormatInt(int64(tv), 10)
			}
		}
	}
	return ""
}

func formatAnyID(v any) string {
	switch tv := v.(type) {
	case string:
		return strings.TrimSpace(tv)
	case float64:
		return strconv.FormatInt(int64(tv), 10)
	case int:
		return strconv.Itoa(tv)
	case int64:
		return strconv.FormatInt(tv, 10)
	}
	return ""
}

func slugifyCategory(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "other"
	}
	s = strings.TrimPrefix(s, "cat-")
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if r >= 0x4e00 && r <= 0x9fff {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "other"
	}
	return out
}

func sanitizePackID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	out := strings.Trim(b.String(), "-_")
	if len(out) > 56 {
		out = strings.Trim(out[:56], "-_")
	}
	if !ValidPackID(out) {
		return "prompt-pack"
	}
	return out
}

func mergeUniqueStrings(lists ...[]string) []string {
	seen := map[string]bool{}
	var out []string
	for _, list := range lists {
		for _, raw := range list {
			s := strings.TrimSpace(raw)
			if s == "" {
				continue
			}
			k := strings.ToLower(s)
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, s)
		}
	}
	return out
}

func trimUTF8BOM(b []byte) []byte {
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		return b[3:]
	}
	return b
}

var shuixianImgBaseRe = regexp.MustCompile(`IMG_BASE\s*=\s*["'](https?://[^"']+)["']`)

type shuixianMetaDoc struct {
	Total  int `json:"total"`
	Majors []struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
		Subs  []struct {
			Name  string `json:"name"`
			Count int    `json:"count"`
		} `json:"subs"`
	} `json:"majors"`
}

type shuixianPromptRow struct {
	ID       any      `json:"id"`
	Title    string   `json:"title"`
	Category string   `json:"category"`
	Image    string   `json:"image"`
	Thumb    string   `json:"thumb"`
	Themes   []string `json:"themes"`
	Styles   []string `json:"styles"`
	Prompt   string   `json:"prompt"`
	W        int      `json:"w"`
	H        int      `json:"h"`
}

func isShuixianAdultCategory(name string) bool {
	s := strings.TrimSpace(name)
	if s == "" {
		return false
	}
	for _, kw := range []string{"大凶", "媚眼诱惑", "不漏诱惑", "NSFW", "18+", "成人"} {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}

// ConvertShuixianPrompts normalizes shuixian-prompts sharded JSON files into a
// local-only Handraw Prompt Pack Format 1 manifest while filtering adult-only
// categories and preserving upstream non-commercial attribution (#481).
func ConvertShuixianPrompts(metaRaw []byte, promptShards [][]byte, imgBase, owner, repo, idHint string) (Registration, error) {
	var meta shuixianMetaDoc
	_ = json.Unmarshal(trimUTF8BOM(metaRaw), &meta)

	subToMajor := map[string]string{}
	blockedSubs := map[string]bool{}
	var categories []Category
	seenCat := map[string]bool{}
	for _, maj := range meta.Majors {
		mName := strings.TrimSpace(maj.Name)
		if mName == "" {
			continue
		}
		isAdult := isShuixianAdultCategory(mName)
		for _, sub := range maj.Subs {
			sName := strings.TrimSpace(sub.Name)
			if sName == "" {
				continue
			}
			if isAdult || isShuixianAdultCategory(sName) {
				blockedSubs[sName] = true
			} else {
				subToMajor[sName] = mName
			}
		}
		if !isAdult {
			cid := slugifyCategory(mName)
			if !seenCat[cid] {
				seenCat[cid] = true
				categories = append(categories, Category{ID: cid, Name: mName})
			}
		}
	}

	var items []Item
	seenID := map[string]bool{}
	for _, shard := range promptShards {
		var rows []shuixianPromptRow
		if err := json.Unmarshal(trimUTF8BOM(shard), &rows); err != nil {
			continue
		}
		for _, row := range rows {
			idStr := formatAnyID(row.ID)
			if idStr == "" || seenID[idStr] {
				continue
			}
			subCat := strings.TrimSpace(row.Category)
			if blockedSubs[subCat] || isShuixianAdultCategory(subCat) {
				continue
			}
			prompt := strings.TrimSpace(row.Prompt)
			if prompt == "" {
				continue
			}
			seenID[idStr] = true
			majorName := firstNonEmpty(subToMajor[subCat], subCat, "其他/未归类")
			catID := slugifyCategory(majorName)
			tags := mergeUniqueStrings(
				[]string{subCat},
				row.Themes,
				row.Styles,
			)
			imgRel := strings.TrimLeft(strings.TrimSpace(row.Image), "/")
			thumbRel := strings.TrimLeft(strings.TrimSpace(row.Thumb), "/")
			if thumbRel == imgRel {
				thumbRel = ""
			}
			items = append(items, Item{
				ID:       "sx-" + idStr,
				Title:    firstNonEmpty(strings.TrimSpace(row.Title), "提示词 #"+idStr),
				Category: catID,
				Tags:     tags,
				Prompt:   prompt,
				Image:    imgRel,
				Thumb:    thumbRel,
				Width:    row.W,
				Height:   row.H,
			})
		}
	}

	if len(items) == 0 {
		return Registration{}, errors.New("未在 shuixian-prompts 分片中解析到有效提示词")
	}

	packID := sanitizePackID(firstNonEmpty(idHint, repo, "shuixian-prompts"))
	repoURL := fmt.Sprintf("https://github.com/%s/%s", owner, repo)
	name := repo
	author := owner
	if strings.EqualFold(repo, "shuixian-prompts") {
		name = "水仙的 AI 提示词库"
		author = "水仙 (BaYue-SYJ)"
	}

	reg := Registration{
		Format:      1,
		Kind:        "prompt-pack",
		ID:          packID,
		Version:     fmt.Sprintf("1.0.%d", len(items)),
		Name:        name,
		NameEn:      repo,
		Description: fmt.Sprintf("基于「%s」（%s）个人本地导入的中文 AI 绘画提示词库（共 %d 条，已自动过滤成人向分类；非商用署名协议，仅限个人学习使用）。", name, repoURL, len(items)),
		Badge:       fmt.Sprintf("%d 条中文提示词", len(items)),
		Author:      author,
		License:     "Attribution Required (Non-Commercial)",
		Homepage:    repoURL,
		UpstreamURL: repoURL,
		LocalOnly:   true,
		ModelTags:   []string{"中文提示词", "Midjourney", "Flux", "即梦", "可灵", "GPT Image"},
		Categories:  categories,
		Items:       items,
	}
	if isHTTPURL(imgBase) {
		reg.ImageBaseURL = strings.TrimRight(imgBase, "/") + "/"
	}
	return reg, nil
}

type promptGalleryCategoryEntry struct {
	Name  string `json:"name"`
	Slug  string `json:"slug"`
	Count int    `json:"count"`
	File  string `json:"file"`
}

type promptGalleryOpenNanaIndex struct {
	Total int `json:"total"`
	Parts []struct {
		File  string `json:"file"`
		Count int    `json:"count"`
	} `json:"parts"`
}

type promptGalleryItemRow struct {
	ID          any      `json:"id"`
	Title       string   `json:"title"`
	TitleEn     string   `json:"titleEn"`
	Category    string   `json:"category"`
	Subcategory string   `json:"subcategory"`
	Width       int      `json:"width"`
	Height      int      `json:"height"`
	Prompt      string   `json:"prompt"`
	Image       string   `json:"image"`
	Thumb       string   `json:"thumb"`
	Keys        []string `json:"keys"`
	Keywords    string   `json:"keywords"`
	Note        string   `json:"note"`
	Style       string   `json:"style"`
	Source      string   `json:"source"`
	SourceName  string   `json:"sourceName"`
	SourceURL   string   `json:"sourceUrl"`
	Model       string   `json:"model"`
}

// ConvertPromptGallery normalizes lukaizj/prompt-gallery category shards and optional
// OpenNana shards into a local-only Handraw Prompt Pack Format 1 manifest, preserving
// all categories (including 性感写真 and 画风图鉴) and upstream attribution (#942).
func ConvertPromptGallery(indexRaw []byte, categoryShards [][]byte, openNanaShards [][]byte, imgBase, owner, repo, idHint string) (Registration, error) {
	var idxEntries []promptGalleryCategoryEntry
	if err := json.Unmarshal(trimUTF8BOM(indexRaw), &idxEntries); err != nil {
		return Registration{}, err
	}
	if len(idxEntries) == 0 {
		return Registration{}, errors.New("prompt-gallery 分类索引为空")
	}

	var categories []Category
	seenCat := map[string]bool{}
	catIDByName := map[string]string{}
	var items []Item
	seenID := map[string]bool{}

	ensureCat := func(name, slug string) string {
		catID := slugifyCategory(firstNonEmpty(slug, name))
		catName := firstNonEmpty(strings.TrimSpace(name), catID)
		if !seenCat[catID] {
			seenCat[catID] = true
			categories = append(categories, Category{ID: catID, Name: catName})
		}
		if catName != "" {
			catIDByName[catName] = catID
		}
		return catID
	}

	appendRows := func(rows []promptGalleryItemRow, defaultCatID, defaultCatName, idPrefix string) {
		for _, row := range rows {
			idStr := formatAnyID(row.ID)
			if idStr == "" {
				continue
			}
			fullID := idStr
			if idPrefix != "" && !strings.HasPrefix(strings.ToLower(idStr), strings.ToLower(idPrefix)) {
				fullID = idPrefix + idStr
			}
			if seenID[fullID] {
				continue
			}
			prompt := strings.TrimSpace(row.Prompt)
			if prompt == "" {
				continue
			}
			seenID[fullID] = true
			itemCatName := firstNonEmpty(strings.TrimSpace(row.Category), defaultCatName, "其他")
			catID := defaultCatID
			if catID == "" {
				if existing, ok := catIDByName[itemCatName]; ok {
					catID = existing
				} else {
					catID = ensureCat(itemCatName, "")
				}
			}
			var kwTags []string
			if kw := strings.TrimSpace(row.Keywords); kw != "" {
				for _, part := range strings.FieldsFunc(kw, func(r rune) bool { return r == ',' || r == '，' || r == '/' || r == '|' }) {
					if t := strings.TrimSpace(part); t != "" {
						kwTags = append(kwTags, t)
					}
				}
			}
			var srcTag []string
			if strings.EqualFold(strings.TrimSpace(row.Source), "opennana") {
				srcTag = []string{"OpenNana"}
			}
			tags := mergeUniqueStrings([]string{strings.TrimSpace(row.Subcategory)}, row.Keys, kwTags, srcTag)
			var styles []string
			if s := strings.TrimSpace(row.Style); s != "" {
				styles = []string{s}
			}
			imgRaw := strings.TrimSpace(row.Image)
			if !isHTTPURL(imgRaw) {
				imgRaw = strings.TrimLeft(imgRaw, "/")
			}
			thumbRaw := strings.TrimSpace(row.Thumb)
			if !isHTTPURL(thumbRaw) {
				thumbRaw = strings.TrimLeft(thumbRaw, "/")
			}
			if thumbRaw == imgRaw {
				thumbRaw = ""
			}
			items = append(items, Item{
				ID:            fullID,
				Type:          ItemTypeCase,
				Title:         firstNonEmpty(strings.TrimSpace(row.Title), strings.TrimSpace(row.TitleEn), "提示词 #"+idStr),
				TitleEn:       strings.TrimSpace(row.TitleEn),
				Category:      catID,
				CategoryName:  itemCatName,
				Tags:          tags,
				Styles:        styles,
				Prompt:        prompt,
				PromptPreview: strings.TrimSpace(row.Note),
				Image:         imgRaw,
				Thumb:         thumbRaw,
				Width:         row.Width,
				Height:        row.Height,
				Author:        strings.TrimSpace(row.SourceName),
				SourceURL:     strings.TrimSpace(row.SourceURL),
				ModelHint:     strings.TrimSpace(row.Model),
			})
		}
	}

	curatedCount := 0
	for i, entry := range idxEntries {
		catID := ensureCat(entry.Name, entry.Slug)
		catName := firstNonEmpty(strings.TrimSpace(entry.Name), catID)
		if i >= len(categoryShards) || len(categoryShards[i]) == 0 {
			continue
		}
		var rows []promptGalleryItemRow
		if err := json.Unmarshal(trimUTF8BOM(categoryShards[i]), &rows); err != nil {
			continue
		}
		appendRows(rows, catID, catName, "pg-")
	}
	curatedCount = len(items)

	for _, shard := range openNanaShards {
		if len(shard) == 0 {
			continue
		}
		var rows []promptGalleryItemRow
		if err := json.Unmarshal(trimUTF8BOM(shard), &rows); err != nil {
			continue
		}
		appendRows(rows, "", "", "on-")
	}
	openNanaCount := len(items) - curatedCount

	if len(items) == 0 {
		return Registration{}, errors.New("未在 prompt-gallery 分类分片中解析到有效提示词")
	}

	packID := sanitizePackID(firstNonEmpty(idHint, repo, "prompt-gallery"))
	repoURL := fmt.Sprintf("https://github.com/%s/%s", owner, repo)
	name := repo
	author := owner
	if strings.EqualFold(repo, "prompt-gallery") {
		name = "Prompt Gallery 提示词档案"
		author = "奇点造物所 (lukaizj)"
	}

	desc := fmt.Sprintf("直连上游「%s」（%s）按需本机缓存的 AI 图像与提示词库（共 %d 条：精选原库 %d 条 + OpenNana %d 条，含全部分类与 32 套画风图鉴；非商用学习参考，版权归原作者）。", name, repoURL, len(items), curatedCount, openNanaCount)
	if openNanaCount == 0 {
		desc = fmt.Sprintf("直连上游「%s」（%s）按需本机缓存的精选 AI 图像与提示词库（共 %d 条，含全部分类与 32 套画风图鉴；非商用学习参考，版权归原作者）。", name, repoURL, len(items))
	}

	reg := Registration{
		Format:      1,
		Kind:        "prompt-pack",
		ID:          packID,
		Version:     fmt.Sprintf("1.0.%d", len(items)),
		Name:        name,
		NameEn:      "Prompt Gallery",
		Description: desc,
		Badge:       fmt.Sprintf("%d 条中文提示词", len(items)),
		Author:      author,
		License:     "Attribution Required (Non-Commercial)",
		Homepage:    repoURL,
		UpstreamURL: repoURL,
		LocalOnly:   true,
		ModelTags:   []string{"中文提示词", "GPT Image", "Nano Banana Pro", "SeeDream", "Grok", "通用多模态"},
		Categories:  categories,
		Items:       items,
	}
	if isHTTPURL(imgBase) {
		reg.ImageBaseURL = strings.TrimRight(imgBase, "/") + "/"
	}
	jsdBase := fmt.Sprintf("https://cdn.jsdelivr.net/gh/%s/%s@main/", owner, repo)
	rawBase := fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/main/", owner, repo)
	pagesBase := fmt.Sprintf("https://%s.github.io/%s/", strings.ToLower(owner), repo)
	if isHTTPURL(imgBase) && strings.Contains(imgBase, "cdn.jsdelivr.net/gh/") {
		jsdBase = strings.TrimRight(imgBase, "/") + "/"
	} else if isHTTPURL(imgBase) && strings.Contains(imgBase, "raw.githubusercontent.com/") {
		rawBase = strings.TrimRight(imgBase, "/") + "/"
	}
	mirrors := map[string]string{
		"jsdelivr": jsdBase,
		"cdn":      pagesBase,
		"github":   rawBase,
	}
	reg.ImageMirrors = mirrors
	reg.ThumbMirrors = mirrors
	return reg, nil
}
