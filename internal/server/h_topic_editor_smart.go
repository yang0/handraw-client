package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/store"
	"github.com/yang0/handraw-client/internal/viral"
)

type localTopicPoolCounts struct {
	Radar        int `json:"radar"`
	Vault        int `json:"vault"`
	Archive      int `json:"archive"`
	Works        int `json:"works"`
	WithComments int `json:"withComments"`
}

type localTopicPoolResult struct {
	Items     []TopicCandidateInput `json:"items"`
	Counts    localTopicPoolCounts  `json:"counts"`
	Platforms map[string]int        `json:"platforms,omitempty"`
}

type localTopicPoolOptions struct {
	Sources        []string
	Query          string
	LimitPerSource int
	PreferComments bool
	EditorID       string
	Platform       string
	SortBy         string // recommended | likes | collects | outlier | growth | comments | newest
	MinLikes       int64
	OnlyHot        bool
	ExcludeSampled bool
}

func extractCommentSnippets(comments []viral.RadarComment, maxN int) []string {
	if len(comments) == 0 || maxN <= 0 {
		return nil
	}
	out := make([]string, 0, minInt(maxN, len(comments)))
	for _, cm := range comments {
		txt := strings.TrimSpace(cm.Content)
		if txt == "" {
			continue
		}
		out = append(out, firstNRunes(txt, 140))
		if len(out) >= maxN {
			break
		}
	}
	return out
}

func (s *Server) collectLocalTopicPool(sources []string, query string, limitPerSource int, preferComments bool) localTopicPoolResult {
	return s.collectLocalTopicPoolWithOpts(localTopicPoolOptions{
		Sources:        sources,
		Query:          query,
		LimitPerSource: limitPerSource,
		PreferComments: preferComments,
	})
}

func (s *Server) collectLocalTopicPoolWithOpts(opts localTopicPoolOptions) localTopicPoolResult {
	limitPerSource := opts.LimitPerSource
	if limitPerSource <= 0 || limitPerSource > 200 {
		limitPerSource = 25
	}
	wantAll := len(opts.Sources) == 0
	want := map[string]bool{}
	for _, raw := range opts.Sources {
		k := strings.ToLower(strings.TrimSpace(raw))
		if k == "all" {
			wantAll = true
		} else if k != "" {
			want[k] = true
		}
	}
	hasSource := func(name string) bool {
		return wantAll || want[name]
	}

	kw := strings.ToLower(strings.TrimSpace(opts.Query))
	matchesKW := func(parts ...string) bool {
		if kw == "" {
			return true
		}
		hay := strings.ToLower(strings.Join(parts, " "))
		return strings.Contains(hay, kw)
	}

	// Build already-sampled lookup map for this editor (if provided)
	sampledByID := map[string]string{}
	sampledByTitle := map[string]string{}
	if edID := strings.TrimSpace(opts.EditorID); edID != "" {
		for _, sm := range s.listTopicSamplesForEditor(edID) {
			pol := "negative"
			if sm.IsPositive {
				pol = "positive"
			}
			if sid := strings.TrimSpace(sm.SourceID); sid != "" {
				sampledByID[sid] = pol
			}
			if tk := strings.ToLower(strings.TrimSpace(sm.Title)); tk != "" {
				sampledByTitle[tk] = pol
			}
		}
	}

	counts := localTopicPoolCounts{}
	var radarItems, vaultItems, archiveItems, workItems []TopicCandidateInput

	// 1. Radar (last 30d non-ignored, ranked by outlier + 24h growth + comments)
	if r := s.viralRadar(); r != nil {
		accMeta := map[string]viral.RadarAccount{}
		for _, a := range r.ListAccounts() {
			accMeta[a.ID] = a
		}
		res := r.ListPosts(viral.RadarListQuery{
			TimeRange: "30d",
			Limit:     200,
		})
		counts.Radar = res.Total
		if hasSource("radar") {
			posts := make([]viral.RadarPost, 0, len(res.Posts))
			for _, p := range res.Posts {
				if p.IsIgnored || !matchesKW(p.Title, p.Summary, p.FullText, p.AuthorName, p.Group, strings.Join(p.Tags, " ")) {
					continue
				}
				posts = append(posts, p)
			}
			sort.SliceStable(posts, func(i, j int) bool {
				si := posts[i].OutlierRatio*10 + float64(posts[i].Growth24h)/100.0
				sj := posts[j].OutlierRatio*10 + float64(posts[j].Growth24h)/100.0
				if len(posts[i].TopComments) > 0 {
					si += 8
				}
				if len(posts[j].TopComments) > 0 {
					sj += 8
				}
				if si != sj {
					return si > sj
				}
				return firstStr(posts[i].PublishedAt, posts[i].FetchedAt) > firstStr(posts[j].PublishedAt, posts[j].FetchedAt)
			})
			for i, p := range posts {
				if i >= limitPerSource {
					break
				}
				cm := extractCommentSnippets(p.TopComments, 6)
				if len(cm) > 0 {
					counts.WithComments++
				}
				srcType := "radar"
				sum := firstNRunes(firstStr(p.Summary, p.FullText), 200)
				fullBody := firstNRunes(firstStr(p.FullText, p.Summary), 4000)
				var learnTags []string
				if am, ok := accMeta[p.AccountID]; ok {
					if am.IsSelf {
						srcType = "self"
						sum = strings.TrimSpace("[我的主号实战] " + sum)
					} else if len(am.LearnTags) > 0 {
						learnTags = append([]string{}, am.LearnTags...)
						sum = strings.TrimSpace("[对标学习: " + strings.Join(am.LearnTags, "/") + "] " + sum)
					}
				}
				radarItems = append(radarItems, TopicCandidateInput{
					ID:               p.ID,
					SourceType:       srcType,
					Title:            p.Title,
					Summary:          sum,
					FullText:         fullBody,
					Platform:         p.Platform,
					SourceURL:        p.SourceURL,
					AuthorName:       p.AuthorName,
					Group:            p.Group,
					AccountLearnTags: learnTags,
					Tags:             p.Tags,
					CoverURL:         p.CoverURL,
					Likes:            p.Metrics.Likes,
					Collects:         p.Metrics.Collects,
					Views:            p.Metrics.Views,
					Comments:         p.Metrics.Comments,
					Shares:           p.Metrics.Shares,
					Outlier:          p.OutlierRatio,
					Growth24h:        p.Growth24h,
					TopComments:      cm,
					PublishedAt:      firstStr(p.PublishedAt, p.FetchedAt),
				})
			}
		}
	}

	// 2. Viral Vault
	if allVault := s.loadAllViralItems(); len(allVault) > 0 {
		counts.Vault = len(allVault)
		if hasSource("vault") {
			cands := make([]viral.Item, 0, len(allVault))
			for _, it := range allVault {
				trHint := ""
				if it.Transcript != nil {
					trHint = firstStr(it.Transcript.Hook, it.Transcript.CleanScript, it.Transcript.RawText)
				}
				if !matchesKW(it.Title, it.Summary, it.RawText, it.AuthorName, trHint, strings.Join(it.Tags, " ")) {
					continue
				}
				cands = append(cands, it)
			}
			sort.SliceStable(cands, func(i, j int) bool {
				hi := cands[i].Metrics.Likes + cands[i].Metrics.Collects*2
				hj := cands[j].Metrics.Likes + cands[j].Metrics.Collects*2
				if len(cands[i].TopComments) > 0 && opts.PreferComments {
					hi += 10000
				}
				if len(cands[j].TopComments) > 0 && opts.PreferComments {
					hj += 10000
				}
				if cands[i].Favorite != cands[j].Favorite {
					return cands[i].Favorite
				}
				if hi != hj {
					return hi > hj
				}
				return cands[i].UpdatedAt > cands[j].UpdatedAt
			})
			for i, it := range cands {
				if i >= limitPerSource {
					break
				}
				cm := extractCommentSnippets(it.TopComments, 6)
				if len(cm) > 0 {
					counts.WithComments++
				}
				sum := firstStr(it.Summary, it.RawText)
				transcriptText := ""
				if it.Transcript != nil {
					transcriptText = firstNRunes(firstStr(it.Transcript.CleanScript, it.Transcript.RawText), 4000)
					if strings.TrimSpace(it.Transcript.Hook) != "" {
						sum = firstStr(sum, it.Transcript.Hook)
					}
				}
				fullBody := firstNRunes(firstStr(it.RawText, it.Summary, transcriptText), 4000)
				existingInsight := strings.TrimSpace(it.ReuseSummary)
				if existingInsight == "" && it.Analysis != nil {
					existingInsight = firstNRunes(firstStr(it.Analysis.WhyItWorked, it.Analysis.HookFormula, it.Analysis.CuratorNote), 240)
				}
				vaultItems = append(vaultItems, TopicCandidateInput{
					ID:              it.ID,
					SourceType:      "vault",
					Title:           it.Title,
					Summary:         firstNRunes(sum, 200),
					FullText:        fullBody,
					Transcript:      transcriptText,
					Platform:        it.Platform,
					SourceURL:       it.SourceURL,
					AuthorName:      it.AuthorName,
					Group:           firstStr(it.Folder, it.Category),
					Tags:            it.Tags,
					CoverURL:        it.CoverURL,
					CoverPath:       it.CoverPath,
					Likes:           it.Metrics.Likes,
					Collects:        it.Metrics.Collects,
					Views:           it.Metrics.Views,
					Comments:        it.Metrics.Comments,
					Shares:          it.Metrics.Shares,
					TopComments:     cm,
					PublishedAt:     firstStr(it.PublishedAt, it.CapturedAt),
					ExistingInsight: existingInsight,
				})
			}
		}
	}

	// 3. 180-day Cloud Archive (read purely from local SQLite, zero cost!)
	if s.DB != nil {
		if entries, _, err := s.DB.ListViralArchiveEntries("", "", 40); err == nil {
			counts.Archive = len(entries)
			if hasSource("archive") && len(entries) > 0 {
				seenTitle := map[string]bool{}
				for _, ent := range entries {
					if len(archiveItems) >= limitPerSource {
						break
					}
					ver, _, _, gErr := s.DB.GetViralArchiveVersion(ent.CacheKey, ent.LatestVersionID)
					if gErr != nil || ver == nil || len(ver.Payload) == 0 {
						continue
					}
					var payload struct {
						Items []struct {
							ID         string   `json:"id"`
							Title      string   `json:"title"`
							Name       string   `json:"name"`
							Summary    string   `json:"summary"`
							RawText    string   `json:"rawText"`
							Content    string   `json:"content"`
							Platform   string   `json:"platform"`
							AuthorName string   `json:"authorName"`
							URL        string   `json:"url"`
							SourceURL  string   `json:"sourceUrl"`
							CoverURL   string   `json:"coverUrl"`
							Tags       []string `json:"tags"`
							Metrics    struct {
								Views    int64 `json:"views"`
								Likes    int64 `json:"likes"`
								Collects int64 `json:"collects"`
								Comments int64 `json:"comments"`
								Shares   int64 `json:"shares"`
							} `json:"metrics"`
						} `json:"items"`
					}
					if json.Unmarshal(ver.Payload, &payload) != nil {
						continue
					}
					for _, it := range payload.Items {
						if len(archiveItems) >= limitPerSource {
							break
						}
						title := strings.TrimSpace(firstStr(it.Title, it.Name))
						if title == "" || seenTitle[title] {
							continue
						}
						rawBody := firstStr(it.RawText, it.Content, it.Summary)
						if !matchesKW(title, rawBody, it.AuthorName, ent.Label, strings.Join(it.Tags, " ")) {
							continue
						}
						seenTitle[title] = true
						archiveItems = append(archiveItems, TopicCandidateInput{
							ID:          firstStr(it.ID, ent.CacheKey+":"+firstNRunes(title, 20)),
							SourceType:  "archive",
							Title:       firstNRunes(title, 96),
							Summary:     firstNRunes(rawBody, 200),
							FullText:    firstNRunes(rawBody, 4000),
							Platform:    it.Platform,
							SourceURL:   firstStr(it.SourceURL, it.URL),
							AuthorName:  it.AuthorName,
							Group:       ent.Label,
							Tags:        it.Tags,
							CoverURL:    it.CoverURL,
							Likes:       it.Metrics.Likes,
							Collects:    it.Metrics.Collects,
							Views:       it.Metrics.Views,
							Comments:    it.Metrics.Comments,
							Shares:      it.Metrics.Shares,
							PublishedAt: ver.FetchedAt,
						})
					}
				}
			}
		}
	}

	// 4. Recent completed Works
	if s.DB != nil {
		if runs, _, err := s.DB.ListRuns(store.RunQuery{Limit: 80}); err == nil {
			var validCount int
			for _, run := range runs {
				if run.Status != "done" && run.Status != "partial" {
					continue
				}
				validCount++
				if !hasSource("works") || len(workItems) >= limitPerSource {
					continue
				}
				title := firstStr(strings.TrimSpace(run.Title), firstNRunes(run.OriginalRequest, 48), "未命名作品")
				if !matchesKW(title, run.OriginalRequest, run.PromptZh) {
					continue
				}
				coverPath := ""
				for _, im := range run.Images {
					if im.Status == "done" && im.Path != "" {
						coverPath = im.Path
						break
					}
				}
				rating := ""
				workPlat := ""
				workNote := ""
				var likes, collects int64
				if len(run.Meta) > 0 {
					var m map[string]any
					if json.Unmarshal(run.Meta, &m) == nil {
						if oc, ok := m["outcome"].(map[string]any); ok {
							rating = strings.TrimSpace(asString(oc["rating"]))
							workPlat = strings.TrimSpace(asString(oc["platform"]))
							workNote = strings.TrimSpace(asString(oc["note"]))
							if lv, ok := oc["likes"].(float64); ok {
								likes = int64(lv)
							}
							if cv, ok := oc["collects"].(float64); ok {
								collects = int64(cv)
							}
						}
					}
				}
				fullBody := strings.TrimSpace(firstStr(run.OriginalRequest, run.PromptZh))
				if workNote != "" {
					fullBody = strings.TrimSpace(fullBody + "\n\n【发后实战复盘】" + workNote)
				}
				workItems = append(workItems, TopicCandidateInput{
					ID:              run.ID,
					SourceType:      "works",
					Title:           title,
					Summary:         firstNRunes(firstStr(run.OriginalRequest, run.PromptZh), 200),
					FullText:        firstNRunes(fullBody, 4000),
					Platform:        workPlat,
					CoverPath:       coverPath,
					Likes:           likes,
					Collects:        collects,
					Rating:          rating,
					ExistingInsight: workNote,
					PublishedAt:     run.CreatedAt,
				})
			}
			counts.Works = validCount
		}
	}

	rawItems := make([]TopicCandidateInput, 0, len(radarItems)+len(vaultItems)+len(archiveItems)+len(workItems))
	rawItems = append(rawItems, radarItems...)
	rawItems = append(rawItems, vaultItems...)
	rawItems = append(rawItems, archiveItems...)
	rawItems = append(rawItems, workItems...)

	// Compute platform counts & annotate AlreadySampled before applying secondary filters
	platforms := map[string]int{}
	wantPlat := strings.ToLower(strings.TrimSpace(opts.Platform))
	if wantPlat == "all" {
		wantPlat = ""
	}
	items := make([]TopicCandidateInput, 0, len(rawItems))
	for _, it := range rawItems {
		normPlat := strings.ToLower(strings.TrimSpace(it.Platform))
		if normPlat != "" {
			platforms[normPlat]++
		}
		if pol, ok := sampledByID[strings.TrimSpace(it.ID)]; ok && it.ID != "" {
			it.AlreadySampled = true
			it.SampledPolarity = pol
		} else if pol, ok := sampledByTitle[strings.ToLower(strings.TrimSpace(it.Title))]; ok {
			it.AlreadySampled = true
			it.SampledPolarity = pol
		}
		if wantPlat != "" && normPlat != wantPlat {
			continue
		}
		if opts.ExcludeSampled && it.AlreadySampled {
			continue
		}
		if opts.MinLikes > 0 && it.Likes < opts.MinLikes {
			continue
		}
		if opts.OnlyHot && it.Likes < 500 && it.Outlier < 2.0 && it.Rating != "hot" && it.Collects < 300 {
			continue
		}
		items = append(items, it)
	}

	sortBy := strings.ToLower(strings.TrimSpace(opts.SortBy))
	switch sortBy {
	case "likes":
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].Likes != items[j].Likes {
				return items[i].Likes > items[j].Likes
			}
			return items[i].Collects > items[j].Collects
		})
	case "collects":
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].Collects != items[j].Collects {
				return items[i].Collects > items[j].Collects
			}
			return items[i].Likes > items[j].Likes
		})
	case "outlier":
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].Outlier != items[j].Outlier {
				return items[i].Outlier > items[j].Outlier
			}
			return items[i].Likes > items[j].Likes
		})
	case "growth":
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].Growth24h != items[j].Growth24h {
				return items[i].Growth24h > items[j].Growth24h
			}
			return items[i].Outlier > items[j].Outlier
		})
	case "comments":
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].Comments != items[j].Comments {
				return items[i].Comments > items[j].Comments
			}
			return len(items[i].TopComments) > len(items[j].TopComments)
		})
	case "newest":
		sort.SliceStable(items, func(i, j int) bool {
			return items[i].PublishedAt > items[j].PublishedAt
		})
	default:
		if opts.PreferComments {
			sort.SliceStable(items, func(i, j int) bool {
				ci := len(items[i].TopComments) > 0
				cj := len(items[j].TopComments) > 0
				if ci != cj {
					return ci
				}
				return items[i].Outlier > items[j].Outlier
			})
		}
	}

	return localTopicPoolResult{Items: items, Counts: counts, Platforms: platforms}
}

// GET /api/topic-editors/local-pool (#861, #878)
func (s *Server) topicEditorLocalPool(_ http.ResponseWriter, r *http.Request) (any, error) {
	q := r.URL.Query()
	srcRaw := strings.TrimSpace(q.Get("source"))
	var sources []string
	if srcRaw != "" && srcRaw != "all" {
		sources = strings.Split(srcRaw, ",")
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 25
	}
	minLikes, _ := strconv.ParseInt(strings.TrimSpace(q.Get("minLikes")), 10, 64)
	res := s.collectLocalTopicPoolWithOpts(localTopicPoolOptions{
		Sources:        sources,
		Query:          q.Get("q"),
		LimitPerSource: limit,
		PreferComments: q.Get("preferComments") == "1" || q.Get("preferComments") == "true",
		EditorID:       strings.TrimSpace(q.Get("editorId")),
		Platform:       strings.TrimSpace(q.Get("platform")),
		SortBy:         strings.TrimSpace(q.Get("sort")),
		MinLikes:       minLikes,
		OnlyHot:        q.Get("onlyHot") == "1" || q.Get("onlyHot") == "true",
		ExcludeSampled: q.Get("excludeSampled") == "1" || q.Get("excludeSampled") == "true",
	})
	return map[string]any{
		"ok":        true,
		"items":     res.Items,
		"counts":    res.Counts,
		"platforms": res.Platforms,
	}, nil
}

// POST /api/topic-editors/auto-bootstrap (#861)
// Reads the user's real local data (radar, vault, works, archive) and creates a ready-to-use
// persona-specific Topic Editor + initial curated positive/negative samples + compiled SKILL.md in 1 click.
func (s *Server) topicEditorAutoBootstrap(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Sources  []string `json:"sources"`
		Hint     string   `json:"hint"`
		Platform string   `json:"platform"`
		ModelRef string   `json:"modelRef"`
	}
	_ = decode(r, &body)

	srcs := body.Sources
	if len(srcs) == 0 {
		srcs = []string{"radar", "vault", "works", "archive"}
	}
	pool := s.collectLocalTopicPool(srcs, "", 16, false)
	if len(pool.Items) == 0 {
		return nil, bad("当前本地雷达、爆款库、已购档案和作品里还没有可用数据，请先收藏几条爆款或直接选用下方官方模板")
	}

	sampleSet := pool.Items
	if len(sampleSet) > 36 {
		sampleSet = sampleSet[:36]
	}
	byIdx := make(map[int]TopicCandidateInput, len(sampleSet))
	var user strings.Builder
	if h := strings.TrimSpace(body.Hint); h != "" {
		user.WriteString("【用户补充的一句话方向】" + h + "\n\n")
	}
	if p := strings.TrimSpace(body.Platform); p != "" {
		user.WriteString("【首选平台】" + p + "\n\n")
	}
	user.WriteString(fmt.Sprintf("【用户本地真实内容数据（共 %d 条）】\n", len(sampleSet)))
	for i, it := range sampleSet {
		byIdx[i+1] = it
		line := fmt.Sprintf("#%d [%s", i+1, it.SourceType)
		if it.Platform != "" {
			line += "/" + it.Platform
		}
		line += "] 《" + firstNRunes(it.Title, 56) + "》"
		if it.Outlier >= 1.8 {
			line += fmt.Sprintf(" %.1fx", it.Outlier)
		}
		if it.Likes > 0 {
			line += fmt.Sprintf(" 赞:%d", it.Likes)
		}
		if it.Rating != "" {
			line += " 实战:" + it.Rating
		}
		if it.Summary != "" {
			line += " | " + firstNRunes(it.Summary, 90)
		}
		user.WriteString(line + "\n")
	}

	sys := `你是「手绘风」首席内容策略总监。请根据用户本地已沉淀的对标雷达、爆款库、历史作品和已购档案，**零猜测、全量归纳**出这位创作者专属的「毒舌选题主编」人设、爆款母题与首批正反例样本。
严格只输出一个 JSON 对象，不要输出 Markdown 代码块：
{
  "name": "≤14字专属主编名（体现真实赛道与调性）",
  "platform": "xiaohongshu | wechat_article | x | douyin",
  "niche": "归纳出的真实垂直赛道",
  "audience": "推测最匹配的目标受众",
  "goal": "followers | traffic | authority | conversion",
  "tasteProfile": "80-140字鲜明毒舌的选题审美定位（不要官话）",
  "patterns": [
    {
      "id": "pat_1",
      "name": "爆款母题名",
      "formula": "可直接套用的结构公式",
      "bestFor": "适用场景",
      "preferredLayout": "IG-003 或 SC-014 或 SB-006",
      "pageRange": "4-6页",
      "weight": 1.0
    }
  ],
  "antiPatterns": ["3-5条从数据中反推出的绝对避雷红线"],
  "customRules": ["2-4条适合这位创作者的硬偏好"],
  "positivePicks": [{"idx": 1, "reasonTags": ["反常识戳痛点"], "whyVerdict": "一句话为什么是最值得学的正例"}],
  "negativePicks": [{"idx": 2, "reasonTags": ["太像营销号套路"], "whyVerdict": "一句话为什么偏弱/不适合模仿（最多2条）"}],
  "changelog": "一句话总结基于多少条本地数据冷启动生成"
}`

	chatRes, err := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
		ModelRef:   strings.TrimSpace(body.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sys,
		Messages:   []providers.ChatMessage{{Role: "user", Content: user.String()}},
		JSONMode:   true,
	})
	if err != nil {
		return nil, bad("AI 读取本地数据生成主编失败：" + err.Error())
	}

	var parsed struct {
		Name          string         `json:"name"`
		Platform      string         `json:"platform"`
		Niche         string         `json:"niche"`
		Audience      string         `json:"audience"`
		Goal          string         `json:"goal"`
		TasteProfile  string         `json:"tasteProfile"`
		Patterns      []TopicPattern `json:"patterns"`
		AntiPatterns  []string       `json:"antiPatterns"`
		CustomRules   []string       `json:"customRules"`
		PositivePicks []struct {
			Idx        int      `json:"idx"`
			ReasonTags []string `json:"reasonTags"`
			WhyVerdict string   `json:"whyVerdict"`
		} `json:"positivePicks"`
		NegativePicks []struct {
			Idx        int      `json:"idx"`
			ReasonTags []string `json:"reasonTags"`
			WhyVerdict string   `json:"whyVerdict"`
		} `json:"negativePicks"`
		Changelog string `json:"changelog"`
	}
	if err := unmarshalLooseJSON(strings.TrimSpace(asString(chatRes["text"])), &parsed); err != nil {
		return nil, bad("AI 返回的主编配置解析失败，请重试")
	}

	edName := firstStr(strings.TrimSpace(parsed.Name), "我的专属选题主编")
	edPlat := normalizeTopicPlatform(firstStr(body.Platform, parsed.Platform, "xiaohongshu"))
	for i := range parsed.Patterns {
		if strings.TrimSpace(parsed.Patterns[i].ID) == "" {
			parsed.Patterns[i].ID = fmt.Sprintf("pat_%d", i+1)
		}
		if parsed.Patterns[i].Weight <= 0 {
			parsed.Patterns[i].Weight = 1.0
		}
	}

	ed := &TopicEditorDoc{
		ID:           jobs.NewID("te"),
		Name:         edName,
		Platform:     edPlat,
		Niche:        firstStr(strings.TrimSpace(parsed.Niche), "综合创作"),
		Audience:     strings.TrimSpace(parsed.Audience),
		Goal:         firstStr(strings.TrimSpace(parsed.Goal), "followers"),
		Version:      1,
		TasteProfile: strings.TrimSpace(parsed.TasteProfile),
		Patterns:     parsed.Patterns,
		AntiPatterns: parsed.AntiPatterns,
		CustomRules:  parsed.CustomRules,
		LastChangelog: firstStr(
			strings.TrimSpace(parsed.Changelog),
			fmt.Sprintf("AI 基于本地 %d 条真实素材一键生成", len(sampleSet)),
		),
	}

	var savedSamples []TopicSampleDoc
	usedIdx := map[int]bool{}
	savePickedSample := func(idx int, isPos bool, tags []string, verdict string) {
		it, ok := byIdx[idx]
		if !ok || usedIdx[idx] {
			return
		}
		usedIdx[idx] = true
		sm := &TopicSampleDoc{
			ID:         jobs.NewID("ts"),
			EditorID:   ed.ID,
			IsPositive: isPos,
			SourceType: firstStr(it.SourceType, "vault"),
			SourceID:   it.ID,
			Platform:   it.Platform,
			Title:      it.Title,
			Content:    it.Summary,
			SourceURL:  it.SourceURL,
			CoverPath:  it.CoverPath,
			CoverURL:   it.CoverURL,
			ReasonTags: tags,
			Gene: TopicGeneCard{
				HookPattern: firstNRunes(it.Title, 40),
				WhyVerdict:  strings.TrimSpace(verdict),
			},
		}
		if s.saveTopicSample(sm) == nil {
			savedSamples = append(savedSamples, *sm)
			ed.AnchorSamples = append(ed.AnchorSamples, TopicAnchorRef{
				SampleID:   sm.ID,
				IsPositive: isPos,
				Title:      sm.Title,
				Takeaway:   firstStr(verdict, strings.Join(tags, "/")),
			})
			if isPos {
				ed.PositiveCount++
			} else {
				ed.NegativeCount++
			}
		}
	}

	for _, pp := range parsed.PositivePicks {
		if len(savedSamples) >= 6 {
			break
		}
		savePickedSample(pp.Idx, true, pp.ReasonTags, pp.WhyVerdict)
	}
	// Guarantee at least 3 positive anchors if model omitted indices.
	for i := 1; i <= len(sampleSet) && ed.PositiveCount < 3; i++ {
		if !usedIdx[i] {
			savePickedSample(i, true, []string{"本地高潜素材"}, "AI 自动选取")
		}
	}
	for _, np := range parsed.NegativePicks {
		if ed.NegativeCount >= 2 {
			break
		}
		savePickedSample(np.Idx, false, np.ReasonTags, np.WhyVerdict)
	}

	ed.CompiledMD = renderTopicEditorSkillMD(ed)
	if err := s.saveTopicEditor(ed); err != nil {
		return nil, err
	}
	s.syncTopicEditorSkillFile(ed)

	return map[string]any{
		"ok":           true,
		"editor":       ed,
		"samples":      savedSamples,
		"scannedCount": len(sampleSet),
	}, nil
}

// POST /api/topic-editors/{id}/samples/batch-import (#861)
// Imports multiple existing radar/vault/archive/work items as positive or negative samples
// using one batched LLM gene-extraction pass instead of N slow sequential calls.
func (s *Server) topicEditorSamplesBatchImport(_ http.ResponseWriter, r *http.Request) (any, error) {
	ed, err := s.loadTopicEditor(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var body struct {
		Items []struct {
			IsPositive bool     `json:"isPositive"`
			SourceType string   `json:"sourceType"`
			SourceID   string   `json:"sourceId"`
			Platform   string   `json:"platform"`
			Title      string   `json:"title"`
			Content    string   `json:"content"`
			SourceURL  string   `json:"sourceUrl"`
			CoverPath  string   `json:"coverPath"`
			CoverURL   string   `json:"coverUrl"`
			ReasonTags []string `json:"reasonTags"`
			UserNote   string   `json:"userNote"`
		} `json:"items"`
		ModelRef    string `json:"modelRef"`
		AutoCompile bool   `json:"autoCompile"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if len(body.Items) == 0 {
		return nil, bad("请至少勾选 1 条素材")
	}
	if len(body.Items) > 20 {
		body.Items = body.Items[:20]
	}

	// Single batched LLM gene extraction (best-effort; never blocks import if offline)
	type genePatch struct {
		Idx               int    `json:"idx"`
		HookPattern       string `json:"hookPattern"`
		HumanTrigger      string `json:"humanTrigger"`
		StructureSkeleton string `json:"structureSkeleton"`
		VisualFit         string `json:"visualFit"`
		WhyVerdict        string `json:"whyVerdict"`
	}
	geneByIdx := map[int]genePatch{}
	var promptBuf strings.Builder
	promptBuf.WriteString("请为以下批量导入的选题样本分别提炼简短爆款基因（严格只输出 JSON）：\n{\"genes\":[{\"idx\":1,\"hookPattern\":\"\",\"humanTrigger\":\"\",\"structureSkeleton\":\"\",\"visualFit\":\"\",\"whyVerdict\":\"\"}]}\n\n")
	for i, it := range body.Items {
		pol := "正例"
		if !it.IsPositive {
			pol = "反例"
		}
		promptBuf.WriteString(fmt.Sprintf("#%d [%s] 《%s》 | %s\n", i+1, pol, firstNRunes(it.Title, 60), firstNRunes(it.Content, 420)))
	}
	if chatRes, cErr := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
		ModelRef:   strings.TrimSpace(body.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     "你是爆款选题基因分析师。严格只输出 JSON 对象，不要 Markdown 代码块。",
		Messages:   []providers.ChatMessage{{Role: "user", Content: promptBuf.String()}},
		JSONMode:   true,
	}); cErr == nil {
		var gp struct {
			Genes []genePatch `json:"genes"`
		}
		if unmarshalLooseJSON(strings.TrimSpace(asString(chatRes["text"])), &gp) == nil {
			for _, g := range gp.Genes {
				geneByIdx[g.Idx] = g
			}
		}
	}

	saved := make([]TopicSampleDoc, 0, len(body.Items))
	for i, it := range body.Items {
		title := strings.TrimSpace(it.Title)
		if title == "" {
			continue
		}
		g := geneByIdx[i+1]
		sm := &TopicSampleDoc{
			ID:         jobs.NewID("ts"),
			EditorID:   ed.ID,
			IsPositive: it.IsPositive,
			SourceType: firstStr(strings.TrimSpace(it.SourceType), "vault"),
			SourceID:   strings.TrimSpace(it.SourceID),
			Platform:   strings.TrimSpace(it.Platform),
			Title:      title,
			Content:    strings.TrimSpace(it.Content),
			SourceURL:  strings.TrimSpace(it.SourceURL),
			CoverPath:  strings.TrimSpace(it.CoverPath),
			CoverURL:   strings.TrimSpace(it.CoverURL),
			ReasonTags: it.ReasonTags,
			UserNote:   strings.TrimSpace(it.UserNote),
			Gene: TopicGeneCard{
				HookPattern:       firstStr(g.HookPattern, firstNRunes(title, 40)),
				HumanTrigger:      g.HumanTrigger,
				StructureSkeleton: g.StructureSkeleton,
				VisualFit:         g.VisualFit,
				WhyVerdict:        firstStr(g.WhyVerdict, it.UserNote),
			},
		}
		if s.saveTopicSample(sm) == nil {
			saved = append(saved, *sm)
		}
	}
	if len(saved) == 0 {
		return nil, bad("没有成功导入的有效样本")
	}

	ed.FeedbackSinceCompile += len(saved)
	_ = s.saveTopicEditor(ed)

	// Recompute counts for caller
	allSamples := s.listTopicSamplesForEditor(ed.ID)
	pos, neg := 0, 0
	for _, sm := range allSamples {
		if sm.IsPositive {
			pos++
		} else {
			neg++
		}
	}
	ed.PositiveCount = pos
	ed.NegativeCount = neg

	compiled := false
	changelog := ""
	compileWarning := ""
	if body.AutoCompile {
		if chg, cErr := s.compileTopicEditor(r.Context(), ed, body.ModelRef); cErr == nil {
			compiled = true
			changelog = chg
		} else {
			compileWarning = cErr.Error()
		}
	}

	return map[string]any{
		"ok":             true,
		"editor":         ed,
		"samples":        saved,
		"added":          len(saved),
		"compiled":       compiled,
		"changelog":      changelog,
		"compileWarning": compileWarning,
	}, nil
}

type sampleAIRecommendation struct {
	Idx             int      `json:"idx"`
	ID              string   `json:"id,omitempty"`
	SourceType      string   `json:"sourceType,omitempty"`
	Title           string   `json:"title,omitempty"`
	Polarity        string   `json:"polarity"` // positive | negative
	Confidence      string   `json:"confidence,omitempty"`
	Reason          string   `json:"reason"`
	ReasonTags      []string `json:"reasonTags,omitempty"`
	HighlightMetric string   `json:"highlightMetric,omitempty"`
}

func formatCompactCNCount(n int64) string {
	if n >= 10000 {
		return fmt.Sprintf("%.1f万", float64(n)/10000.0)
	}
	return fmt.Sprintf("%d", n)
}

func heuristicSampleRecommend(ed *TopicEditorDoc, items []TopicCandidateInput, maxPos, maxNeg int) ([]sampleAIRecommendation, string) {
	type scored struct {
		idx   int
		item  TopicCandidateInput
		score float64
		anti  string
	}
	antiTokens := make([]string, 0, len(ed.AntiPatterns))
	for _, ap := range ed.AntiPatterns {
		if t := strings.TrimSpace(ap); t != "" {
			antiTokens = append(antiTokens, t)
		}
	}
	rows := make([]scored, 0, len(items))
	for i, it := range items {
		sc := float64(it.Likes)*0.012 + float64(it.Collects)*0.025 + float64(it.Comments)*0.05 + it.Outlier*18.0 + float64(it.Growth24h)*0.04
		if it.Rating == "hot" {
			sc += 45
		} else if it.Rating == "cold" {
			sc -= 40
		}
		if len(it.TopComments) > 0 {
			sc += 8
		}
		hitAnti := ""
		hay := strings.ToLower(it.Title + " " + it.Summary)
		for _, ap := range antiTokens {
			if len([]rune(ap)) >= 2 && strings.Contains(hay, strings.ToLower(firstNRunes(ap, 6))) {
				hitAnti = ap
				sc -= 35
				break
			}
		}
		rows = append(rows, scored{idx: i + 1, item: it, score: sc, anti: hitAnti})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].score > rows[j].score })

	var recs []sampleAIRecommendation
	used := map[int]bool{}
	for _, r := range rows {
		if len(recs) >= maxPos {
			break
		}
		if r.anti != "" || r.item.Rating == "cold" {
			continue
		}
		used[r.idx] = true
		metricParts := []string{}
		if r.item.Outlier >= 1.8 {
			metricParts = append(metricParts, fmt.Sprintf("爆款倍率 %.1f×", r.item.Outlier))
		}
		if r.item.Likes > 0 {
			metricParts = append(metricParts, "赞 "+formatCompactCNCount(r.item.Likes))
		}
		if r.item.Collects > 0 {
			metricParts = append(metricParts, "藏 "+formatCompactCNCount(r.item.Collects))
		}
		if r.item.Rating == "hot" {
			metricParts = append(metricParts, "实战小爆")
		}
		hm := strings.Join(metricParts, " · ")
		reason := "互动表现领先同类素材，标题切入明确，适合作为正例让主编学习。"
		if hm != "" {
			reason = fmt.Sprintf("数据突出（%s），读者反馈强，适合收入正例。", hm)
		}
		tags := []string{"标题3秒钩子强"}
		if r.item.Collects > 0 && r.item.Collects*2 >= r.item.Likes {
			tags = append(tags, "收藏型强干货")
		}
		if len(r.item.TopComments) > 0 {
			tags = append(tags, "评论区天然有争议")
		}
		recs = append(recs, sampleAIRecommendation{
			Idx:             r.idx,
			ID:              r.item.ID,
			SourceType:      r.item.SourceType,
			Title:           r.item.Title,
			Polarity:        "positive",
			Confidence:      "medium",
			Reason:          reason,
			ReasonTags:      tags,
			HighlightMetric: hm,
		})
	}

	negAdded := 0
	for i := len(rows) - 1; i >= 0 && negAdded < maxNeg; i-- {
		r := rows[i]
		if used[r.idx] {
			continue
		}
		if r.anti == "" && r.item.Rating != "cold" && len(items) < 4 {
			continue
		}
		reason := "相对同批素材互动偏弱，可作为反例帮主编划清低效表达边界。"
		tags := []string{"正确废话没新意"}
		if r.anti != "" {
			reason = fmt.Sprintf("疑似触碰避雷方向（%s），适合作为反例强化过滤。", firstNRunes(r.anti, 18))
			tags = []string{"和我人设风格不符"}
		} else if r.item.Rating == "cold" {
			reason = "过往实战表现偏凉，录入反例可避免主编重复推荐类似写法。"
			tags = []string{"太大太空假大空"}
		}
		recs = append(recs, sampleAIRecommendation{
			Idx:        r.idx,
			ID:         r.item.ID,
			SourceType: r.item.SourceType,
			Title:      r.item.Title,
			Polarity:   "negative",
			Confidence: "medium",
			Reason:     reason,
			ReasonTags: tags,
		})
		negAdded++
	}
	return recs, fmt.Sprintf("已按社媒数据与主编规则初筛 %d 条候选，挑出 %d 条正例、%d 条反例供你核对。", len(items), len(recs)-negAdded, negAdded)
}

// POST /api/topic-editors/{id}/samples/ai-recommend (#878)
// Pre-screens candidate posts (with text + concrete social metrics + top comments) and recommends
// positive/negative samples with newbie-friendly Chinese explanations & suggested tags.
func (s *Server) topicEditorSamplesAIRecommend(_ http.ResponseWriter, r *http.Request) (any, error) {
	ed, err := s.loadTopicEditor(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var body struct {
		Items       []TopicCandidateInput `json:"items"`
		Hint        string                `json:"hint"`
		MaxPositive int                   `json:"maxPositive"`
		MaxNegative int                   `json:"maxNegative"`
		ModelRef    string                `json:"modelRef"`
	}
	_ = decode(r, &body)

	items := body.Items
	if len(items) == 0 {
		pool := s.collectLocalTopicPoolWithOpts(localTopicPoolOptions{
			LimitPerSource: 20,
			EditorID:       ed.ID,
			ExcludeSampled: true,
		})
		items = pool.Items
	}
	if len(items) == 0 {
		return nil, bad("当前没有可供初筛的候选素材")
	}
	if len(items) > 30 {
		items = items[:30]
	}

	maxPos := body.MaxPositive
	if maxPos <= 0 || maxPos > 10 {
		maxPos = 5
	}
	maxNeg := body.MaxNegative
	if maxNeg <= 0 || maxNeg > 6 {
		maxNeg = 2
	}
	if len(items) == 1 {
		maxPos = 1
		maxNeg = 1
	}

	var user strings.Builder
	user.WriteString(fmt.Sprintf("【主编信息】名称：%s｜平台：%s｜赛道：%s｜受众：%s\n",
		ed.Name, ed.Platform, firstStr(ed.Niche, "通用"), firstStr(ed.Audience, "泛兴趣读者")))
	if ed.TasteProfile != "" {
		user.WriteString("【主编品味定位】" + firstNRunes(ed.TasteProfile, 220) + "\n")
	}
	if len(ed.AntiPatterns) > 0 {
		user.WriteString("【已知避雷红线】" + strings.Join(ed.AntiPatterns, "；") + "\n")
	}
	if h := strings.TrimSpace(body.Hint); h != "" {
		user.WriteString("【用户本次挑样偏好】" + h + "\n")
	}
	if len(items) == 1 {
		user.WriteString("\n【请只对下面这 1 篇候选原文做深度判断是否值得录入（输出 1 条正例或反例建议）】\n")
	} else {
		user.WriteString(fmt.Sprintf("\n【候选素材列表（共 %d 篇，请从中挑出最值得录的 %d 篇正例和 %d 篇反例）】\n", len(items), maxPos, maxNeg))
	}

	for i, it := range items {
		metrics := []string{}
		if it.Likes > 0 {
			metrics = append(metrics, "赞:"+formatCompactCNCount(it.Likes))
		}
		if it.Collects > 0 {
			metrics = append(metrics, "藏:"+formatCompactCNCount(it.Collects))
		}
		if it.Comments > 0 {
			metrics = append(metrics, "评:"+formatCompactCNCount(it.Comments))
		}
		if it.Views > 0 {
			metrics = append(metrics, "播/阅:"+formatCompactCNCount(it.Views))
		}
		if it.Outlier >= 1.5 {
			metrics = append(metrics, fmt.Sprintf("倍率:%.1fx", it.Outlier))
		}
		if it.Growth24h > 0 {
			metrics = append(metrics, fmt.Sprintf("24h+%d", it.Growth24h))
		}
		if it.Rating != "" {
			metrics = append(metrics, "实战:"+it.Rating)
		}
		bodyText := firstNRunes(firstStr(it.FullText, it.Transcript, it.Summary), 260)
		if len(items) == 1 {
			bodyText = firstNRunes(firstStr(it.FullText, it.Transcript, it.Summary), 1500)
		}
		line := fmt.Sprintf("#%d [%s/%s] 《%s》", i+1, firstStr(it.SourceType, "local"), firstStr(it.Platform, "-"), firstNRunes(it.Title, 64))
		if len(metrics) > 0 {
			line += " | 数据(" + strings.Join(metrics, " ") + ")"
		}
		if bodyText != "" {
			line += "\n   正文摘要：" + strings.ReplaceAll(bodyText, "\n", " ")
		}
		if len(it.TopComments) > 0 {
			line += "\n   热评：" + strings.Join(it.TopComments[:minInt(2, len(it.TopComments))], " / ")
		}
		user.WriteString(line + "\n")
	}

	sys := `你是「手绘风」选题主编的贴身挑样助教，面向运营新手，用大白话、结合真实社媒数据和原文内容，帮用户筛选最适合喂给主编学习的正反例样本。
规则：
1. 正例（positive）：挑「贴合主编赛道 + 社媒数据亮眼或角度极强 + 容易手绘视觉化」的标杆篇；
2. 反例（negative）：挑「数据偏弱 / 假大空说教 / 营销号套路 / 偏离人设」的避雷篇；
3. 理由必须说人话（35~65字），一定要结合具体数据或原文亮点，不要空泛套话；
4. reasonTags 从这些直觉标签里选 1~2 个最贴切的：
   正例可选：["反常识戳痛点","一眼能画出画面","收藏型强干货","评论区天然有争议","标题3秒钩子强","极度贴合我人设"]
   反例可选：["太大太空假大空","太像营销号套路","全是抽象概念画不出","正确废话没新意","和我人设风格不符","审美疲劳老掉牙"]
严格只输出一个 JSON 对象，不要 Markdown 代码块：
{
  "summary": "一句话大白话总结本次初筛结论（40字内）",
  "recommendations": [
    {
      "idx": 1,
      "polarity": "positive",
      "confidence": "high",
      "reason": "结合原文与数据的白话推荐理由",
      "reasonTags": ["收藏型强干货"],
      "highlightMetric": "如：3.4× 爆款 · 赞 1.2万"
    }
  ]
}`

	chatRes, chatErr := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
		ModelRef:   strings.TrimSpace(body.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sys,
		Messages:   []providers.ChatMessage{{Role: "user", Content: user.String()}},
		JSONMode:   true,
	})
	if chatErr == nil {
		var parsed struct {
			Summary         string                   `json:"summary"`
			Recommendations []sampleAIRecommendation `json:"recommendations"`
		}
		if unmarshalLooseJSON(strings.TrimSpace(asString(chatRes["text"])), &parsed) == nil && len(parsed.Recommendations) > 0 {
			seenIdx := map[int]bool{}
			out := make([]sampleAIRecommendation, 0, len(parsed.Recommendations))
			for _, rec := range parsed.Recommendations {
				if rec.Idx < 1 || rec.Idx > len(items) || seenIdx[rec.Idx] {
					continue
				}
				seenIdx[rec.Idx] = true
				it := items[rec.Idx-1]
				pol := strings.ToLower(strings.TrimSpace(rec.Polarity))
				if pol != "negative" {
					pol = "positive"
				}
				rec.Polarity = pol
				rec.ID = it.ID
				rec.SourceType = it.SourceType
				rec.Title = it.Title
				rec.Reason = strings.TrimSpace(rec.Reason)
				if rec.Reason == "" {
					if pol == "positive" {
						rec.Reason = "契合当前主编赛道且表现亮眼，适合作为正例学习。"
					} else {
						rec.Reason = "与当前主编审美存在偏差，适合作为反例划清边界。"
					}
				}
				out = append(out, rec)
			}
			if len(out) > 0 {
				return map[string]any{
					"ok":              true,
					"mode":            "ai",
					"summary":         firstStr(strings.TrimSpace(parsed.Summary), fmt.Sprintf("AI 已读完 %d 篇候选，为你圈出 %d 篇推荐样例", len(items), len(out))),
					"recommendations": out,
				}, nil
			}
		}
	}

	// Graceful fallback to deterministic metric + rule heuristic when LLM is unavailable
	recs, summary := heuristicSampleRecommend(ed, items, maxPos, maxNeg)
	return map[string]any{
		"ok":              true,
		"mode":            "heuristic",
		"summary":         summary,
		"recommendations": recs,
	}, nil
}

// POST /api/topic-editors/{id}/ai-tune (#861)
// Lets the user tune the editor's white-box taste, patterns, and anti-patterns in plain Chinese.
func (s *Server) topicEditorAITune(_ http.ResponseWriter, r *http.Request) (any, error) {
	ed, err := s.loadTopicEditor(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	var body struct {
		Instruction string `json:"instruction"`
		ModelRef    string `json:"modelRef"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	instr := strings.TrimSpace(body.Instruction)
	if instr == "" {
		return nil, bad("请说一句你想怎么调教这位主编")
	}

	curJSON, _ := json.Marshal(map[string]any{
		"name":         ed.Name,
		"niche":        ed.Niche,
		"audience":     ed.Audience,
		"tasteProfile": ed.TasteProfile,
		"patterns":     ed.Patterns,
		"antiPatterns": ed.AntiPatterns,
		"customRules":  ed.CustomRules,
	})

	sys := `你是「手绘风」选题主编规则调教助手。请严格按用户的【调教指令】对当前主编的白盒规则做精准修订（保留未要求改动的好规则，强化或替换用户提到的方向）。
严格只输出一个 JSON 对象，不要输出 Markdown 代码块：
{
  "name": "主编名",
  "niche": "垂直赛道",
  "audience": "目标受众",
  "tasteProfile": "修订后的品味与网感定位",
  "patterns": [{"id":"pat_1","name":"母题名","formula":"公式","bestFor":"适用场景","preferredLayout":"IG-003","pageRange":"4-6页","weight":1.0}],
  "antiPatterns": ["避雷红线列表"],
  "customRules": ["个人硬偏好列表"],
  "changelog": "一句话说明本次调教改了什么"
}`

	user := fmt.Sprintf("【当前主编规则】\n%s\n\n【用户调教指令】\n%s", string(curJSON), instr)
	chatRes, err := s.executeHostChatWithJSONFallback(r.Context(), hostChatRequest{
		ModelRef:   strings.TrimSpace(body.ModelRef),
		Scene:      "canvas",
		Capability: "text",
		System:     sys,
		Messages:   []providers.ChatMessage{{Role: "user", Content: user}},
		JSONMode:   true,
	})
	if err != nil {
		return nil, bad("AI 调教规则失败：" + err.Error())
	}

	var parsed struct {
		Name         string         `json:"name"`
		Niche        string         `json:"niche"`
		Audience     string         `json:"audience"`
		TasteProfile string         `json:"tasteProfile"`
		Patterns     []TopicPattern `json:"patterns"`
		AntiPatterns []string       `json:"antiPatterns"`
		CustomRules  []string       `json:"customRules"`
		Changelog    string         `json:"changelog"`
	}
	if err := unmarshalLooseJSON(strings.TrimSpace(asString(chatRes["text"])), &parsed); err != nil {
		return nil, bad("AI 返回的修订规则解析失败，请重试")
	}

	// Snapshot previous version for instant rollback
	prevSnap := TopicEditorVersion{
		Version:      ed.Version,
		CompiledAt:   firstStr(ed.UpdatedAt, time.Now().UTC().Format(time.RFC3339)),
		Changelog:    ed.LastChangelog,
		TasteProfile: ed.TasteProfile,
		Patterns:     append([]TopicPattern{}, ed.Patterns...),
		AntiPatterns: append([]string{}, ed.AntiPatterns...),
		CustomRules:  append([]string{}, ed.CustomRules...),
		CompiledMD:   ed.CompiledMD,
	}
	ed.Versions = prependTopicVersionDedup(ed.Versions, prevSnap, 12)

	ed.Version++
	ed.RestoredFrom = 0
	if strings.TrimSpace(parsed.Name) != "" {
		ed.Name = strings.TrimSpace(parsed.Name)
	}
	if strings.TrimSpace(parsed.Niche) != "" {
		ed.Niche = strings.TrimSpace(parsed.Niche)
	}
	if strings.TrimSpace(parsed.Audience) != "" {
		ed.Audience = strings.TrimSpace(parsed.Audience)
	}
	if strings.TrimSpace(parsed.TasteProfile) != "" {
		ed.TasteProfile = strings.TrimSpace(parsed.TasteProfile)
	}
	if len(parsed.Patterns) > 0 {
		for i := range parsed.Patterns {
			if strings.TrimSpace(parsed.Patterns[i].ID) == "" {
				parsed.Patterns[i].ID = fmt.Sprintf("pat_%d", i+1)
			}
			if parsed.Patterns[i].Weight <= 0 {
				parsed.Patterns[i].Weight = 1.0
			}
		}
		ed.Patterns = parsed.Patterns
	}
	if len(parsed.AntiPatterns) > 0 {
		ed.AntiPatterns = parsed.AntiPatterns
	}
	if len(parsed.CustomRules) > 0 {
		ed.CustomRules = parsed.CustomRules
	}
	ed.LastChangelog = firstStr(strings.TrimSpace(parsed.Changelog), "AI 调教："+firstNRunes(instr, 48))
	ed.CompiledMD = renderTopicEditorSkillMD(ed)
	if err := s.saveTopicEditor(ed); err != nil {
		return nil, err
	}
	s.syncTopicEditorSkillFile(ed)
	return map[string]any{
		"ok":        true,
		"editor":    ed,
		"changelog": ed.LastChangelog,
	}, nil
}

// Keep unused context import check clean in case callers pass ctx helper later
var _ = context.Background
