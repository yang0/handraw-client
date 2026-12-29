package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/yang0/handraw-client/internal/harnesses"
	"github.com/yang0/handraw-client/internal/prompt"
	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
)

type chatPlanTurn struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatPlanSelected struct {
	Style1        string   `json:"style1"`
	Style2        string   `json:"style2"`
	Layout        string   `json:"layout"`
	Colors        []string `json:"colors"`
	Color         string   `json:"color"`
	SkipColor     bool     `json:"skipColor,omitempty"`
	ColorEnabled  *bool    `json:"colorEnabled,omitempty"`
	Tones         []string `json:"tones"`
	Tone          string   `json:"tone"`
	Moods         []string `json:"moods"`
	Mood          string   `json:"mood"`
	Mode          string   `json:"mode"`
	Ratio         string   `json:"ratio"`
	Whitespace    string   `json:"whitespace"`
	Audience      string   `json:"audience"`
	BusinessScene string   `json:"businessScene"`
}

func (sel chatPlanSelected) skipColor() bool {
	return sel.SkipColor || (sel.ColorEnabled != nil && !*sel.ColorEnabled)
}

type chatPlanCharacterChoice struct {
	Name       string `json:"name"`
	Mode       string `json:"mode"` // "reuse" | "cast" | "text" | "none"
	KitID      string `json:"kitId,omitempty"`
	CharID     string `json:"charId,omitempty"`
	RefPath    string `json:"refPath,omitempty"`
	Appearance string `json:"appearance,omitempty"`
}

type chatPlanClarifyChoices struct {
	Characters      []chatPlanCharacterChoice `json:"characters,omitempty"`
	StyleCompliance string                    `json:"styleCompliance,omitempty"` // "strict" | "cards"
	OutputMode      string                    `json:"outputMode,omitempty"`      // "multi" | "single"
	TargetCount     int                       `json:"targetCount,omitempty"`
	KeyFacts        []string                  `json:"keyFacts,omitempty"`
	CustomNote      string                    `json:"customNote,omitempty"`
}

type chatPlanRequest struct {
	Message        string                  `json:"message"`
	History        []chatPlanTurn          `json:"history"`
	Selected       chatPlanSelected        `json:"selected"`
	ModelRef       string                  `json:"modelRef"`
	RefPaths       []string                `json:"refPaths,omitempty"`
	TargetCount    int                     `json:"targetCount,omitempty"`
	DesignRequest  bool                    `json:"designRequest,omitempty"`
	AllowClarify   bool                    `json:"allowClarify,omitempty"`
	SkipClarify    bool                    `json:"skipClarify,omitempty"`
	ClarifyChoices *chatPlanClarifyChoices `json:"clarifyChoices,omitempty"`
}

type chatPlanCommon struct {
	Style1                  string   `json:"style1"`
	Style1Name              string   `json:"style1Name"`
	Style2                  string   `json:"style2"`
	Style2Name              string   `json:"style2Name"`
	Mode                    string   `json:"mode"`
	ModeOverride            bool     `json:"modeOverride,omitempty"`
	Ratio                   string   `json:"ratio"`
	Colors                  []string `json:"colors"`
	ColorNames              []string `json:"colorNames"`
	Tones                   []string `json:"tones"`
	Moods                   []string `json:"moods"`
	Whitespace              string   `json:"whitespace"`
	Audience                string   `json:"audience"`
	BusinessScene           string   `json:"businessScene"`
	SeriesTitle             string   `json:"seriesTitle,omitempty"`
	StoryMode               bool     `json:"storyMode,omitempty"`
	DisableCoverAnchor      bool     `json:"disableCoverAnchor,omitempty"`
	SuppressMultiPointCards bool     `json:"suppressMultiPointCards,omitempty"`
}

type chatPlanItem struct {
	Index       int      `json:"index"`
	Role        string   `json:"role,omitempty"` // cover | body | summary (#389)
	Title       string   `json:"title"`
	Subject     string   `json:"subject"`
	DisplayCopy string   `json:"displayCopy"`
	Layout      string   `json:"layout"`
	LayoutName  string   `json:"layoutName"`
	Ratio       string   `json:"ratio"`
	Mood        string   `json:"mood"`
	Characters  []string `json:"characters,omitempty"`
}

type chatPlanStyleConflict struct {
	StyleID       string `json:"styleId,omitempty"`
	StyleName     string `json:"styleName,omitempty"`
	Reason        string `json:"reason,omitempty"`
	StrictLabel   string `json:"strictLabel,omitempty"`
	CardsLabel    string `json:"cardsLabel,omitempty"`
	DefaultChoice string `json:"defaultChoice,omitempty"` // "strict" | "cards"
}

type chatPlanMatchedCharacter struct {
	KitID      string `json:"kitId"`
	KitName    string `json:"kitName,omitempty"`
	CharID     string `json:"charId"`
	Name       string `json:"name"`
	Appearance string `json:"appearance,omitempty"`
	RefPath    string `json:"refPath,omitempty"`
	HasImage   bool   `json:"hasImage"`
}

type chatPlanClarifyCharacter struct {
	Name                string                    `json:"name"`
	RoleHint            string                    `json:"roleHint,omitempty"`
	Importance          string                    `json:"importance,omitempty"` // "lead" | "minor"
	Matched             *chatPlanMatchedCharacter `json:"matched,omitempty"`
	SuggestedAppearance string                    `json:"suggestedAppearance,omitempty"`
	DefaultMode         string                    `json:"defaultMode,omitempty"` // "reuse" | "cast" | "text" | "none"
}

type chatPlanClarifyOutputPlan struct {
	DefaultMode  string `json:"defaultMode,omitempty"`  // "multi" | "single"
	DefaultCount int    `json:"defaultCount,omitempty"` // e.g. 4, 6, 8
	MultiLabel   string `json:"multiLabel,omitempty"`
	SingleLabel  string `json:"singleLabel,omitempty"`
	Counts       []int  `json:"counts,omitempty"`
}

type chatPlanClarify struct {
	Summary       string                     `json:"summary"`
	OutputPlan    *chatPlanClarifyOutputPlan `json:"outputPlan,omitempty"`
	ASRFixes      []string                   `json:"asrFixes,omitempty"`
	KeyFacts      []string                   `json:"keyFacts,omitempty"`
	StyleConflict *chatPlanStyleConflict     `json:"styleConflict,omitempty"`
	Characters    []chatPlanClarifyCharacter `json:"characters,omitempty"`
}

type chatPlanCharacterAnchor struct {
	Name       string `json:"name"`
	Mode       string `json:"mode"` // "reuse" | "cast" | "text"
	KitID      string `json:"kitId,omitempty"`
	CharID     string `json:"charId,omitempty"`
	RefPath    string `json:"refPath,omitempty"`
	Appearance string `json:"appearance,omitempty"`
}

type chatPlanAssetCharEntry struct {
	KitID      string   `json:"kitId"`
	KitName    string   `json:"kitName"`
	CharID     string   `json:"charId"`
	Name       string   `json:"name"`
	Aliases    []string `json:"aliases,omitempty"`
	Appearance string   `json:"appearance,omitempty"`
	HasImage   bool     `json:"hasImage"`
	RefPath    string   `json:"refPath,omitempty"`
}

type chatPlanResponse struct {
	OK               bool                      `json:"ok"`
	Source           string                    `json:"source"`
	Status           string                    `json:"status,omitempty"` // "ready" | "clarify"
	Intent           string                    `json:"intent,omitempty"`
	DesignRequest    bool                      `json:"designRequest"`
	StyleLocked      bool                      `json:"styleLocked"`
	Kind             string                    `json:"kind"` // single | multi
	SeriesTitle      string                    `json:"seriesTitle,omitempty"`
	Reply            string                    `json:"reply"`
	Clarify          *chatPlanClarify          `json:"clarify,omitempty"`
	CharacterAnchors []chatPlanCharacterAnchor `json:"characterAnchors,omitempty"`
	Common           chatPlanCommon            `json:"common"`
	Items            []chatPlanItem            `json:"items"`
}

func resolvePlanIntent(rawIntent string, itemCount int, explicitDesign bool) (string, bool) {
	in := strings.ToLower(strings.TrimSpace(rawIntent))
	isMulti := itemCount > 1
	if explicitDesign || isMulti {
		if in == "" || in == "preserve_input" || in == "preserve" || in == "verbatim" {
			if isMulti {
				return "multi", true
			}
			return "design", true
		}
		return in, true
	}
	switch in {
	case "preserve_input", "preserve", "verbatim":
		return "preserve_input", false
	case "design", "edit", "edit_previous", "multi", "multi_items", "refine", "refine_theme":
		return in, true
	case "":
		return "design", true
	default:
		return in, true
	}
}

func (s *Server) studioChatPlan(w http.ResponseWriter, r *http.Request) (any, error) {
	p, err := s.pack()
	if err != nil {
		return nil, err
	}
	var body chatPlanRequest
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	body.Message = trimOuterBlankLines(body.Message)
	if body.Message == "" {
		return nil, bad("请先输入想画的内容或修改意见")
	}
	if body.TargetCount == 1 || body.TargetCount < 0 {
		body.TargetCount = 0
	} else if body.TargetCount > 30 {
		body.TargetCount = 30
	}
	if body.ClarifyChoices != nil {
		om := strings.ToLower(strings.TrimSpace(body.ClarifyChoices.OutputMode))
		if om == "multi" {
			cnt := body.ClarifyChoices.TargetCount
			if cnt < 2 {
				cnt, _ = suggestPageCountsForText(body.Message)
			} else if cnt > 30 {
				cnt = 30
			}
			if body.TargetCount < 2 {
				body.TargetCount = cnt
			}
			body.DesignRequest = true
		} else if om == "single" {
			body.TargetCount = 0
			body.DesignRequest = true
		}
	}
	if body.TargetCount >= 2 {
		body.DesignRequest = true
	}
	body.Selected = normalizeChatSelected(body.Selected)
	snap := s.communityCatalog(r.Context(), false)
	refDataURLs, refLocalPaths := encodePlanRefThumbnails(body.RefPaths)
	assetChars := s.collectChatPlanAssetCharacters(40)
	allowClarify := body.AllowClarify && !body.SkipClarify && body.ClarifyChoices == nil
	selectedStyleRealisticMinimal, realisticStyleObj := detectSelectedRealisticMinimalStyle(p, snap, body.Selected)
	parseOpts := chatPlanParseOptions{
		AllowClarify:          allowClarify,
		AssetChars:            assetChars,
		RealisticMinimalStyle: selectedStyleRealisticMinimal,
		RealisticStyleObj:     realisticStyleObj,
		ClarifyChoices:        body.ClarifyChoices,
		TargetCount:           body.TargetCount,
		OrigMsg:               body.Message,
	}

	route, err := resolveAIRouteForScene("text", "studioPlan", body.ModelRef)
	if err != nil {
		return nil, err
	}

	planWithSite := func() (*chatPlanResponse, error) {
		if len(refDataURLs) > 0 {
			msgs := buildChatPlanMessagesWithRefsAndAssets(p, snap, body, refDataURLs, assetChars)
			aiRes, vErr := s.Site.AIChat(r.Context(), site.AIChatRequest{
				Capability:   "vision",
				Model:        route.Model,
				Messages:     msgs,
				JSONMode:     true,
				FeatureScope: "studio_plan",
			})
			if vErr == nil && strings.TrimSpace(aiRes.Content) != "" {
				raw := json.RawMessage(extractJSON(aiRes.Content))
				if resp, pErr := parseAndNormalizeChatPlanWithOptions(raw, p, body.Selected, "site", parseOpts); pErr == nil {
					return resp, nil
				}
			} else if limit, ok := parseVisionImageLimitError(vErr); ok && len(refDataURLs) > 1 {
				if digests, dErr := s.digestVisionImagesInBatches(r.Context(), "site:vision", refDataURLs, refLocalPaths, limit, "studio_plan"); dErr == nil && len(digests) > 0 {
					body.Message = body.Message + "\n\n【参考图分批识图摘要】\n" + strings.Join(digests, "\n\n")
					refDataURLs = nil
					refLocalPaths = nil
				}
			}
		}
		if route.Model != "" || allowClarify || body.ClarifyChoices != nil ||
			shouldEnableStoryMode(body.Message, body.Selected, body.ClarifyChoices, nil, false) {
			msgs := buildChatPlanMessagesWithAssets(p, snap, body, assetChars)
			aiRes, cErr := s.Site.AIChat(r.Context(), site.AIChatRequest{
				Capability:   "text",
				Model:        route.Model,
				Messages:     msgs,
				JSONMode:     true,
				FeatureScope: "studio_plan",
			})
			if cErr == nil && strings.TrimSpace(firstStr(aiRes.Content, aiRes.Text)) != "" {
				raw := json.RawMessage(extractJSON(firstStr(aiRes.Content, aiRes.Text)))
				resp, pErr := parseAndNormalizeChatPlanWithOptions(raw, p, body.Selected, "site", parseOpts)
				if pErr == nil {
					return resp, nil
				}
				if route.Model != "" {
					return nil, bad("官方智能文字服务返回的主题规划无法解析")
				}
			} else if route.Model != "" {
				if cErr != nil {
					return nil, cErr
				}
				return nil, bad("官方智能文字服务返回的主题规划无法解析")
			}
		}
		hist := make([]map[string]string, 0, len(body.History))
		start := 0
		if len(body.History) > 8 {
			start = len(body.History) - 8
		}
		for _, h := range body.History[start:] {
			role := strings.TrimSpace(h.Role)
			content := strings.TrimSpace(h.Content)
			if content == "" || (role != "user" && role != "assistant") {
				continue
			}
			hist = append(hist, map[string]string{"role": role, "content": content})
		}
		selectedPayload := map[string]any{
			"style1":        body.Selected.Style1,
			"style2":        body.Selected.Style2,
			"layout":        body.Selected.Layout,
			"colors":        body.Selected.Colors,
			"tones":         body.Selected.Tones,
			"moods":         body.Selected.Moods,
			"mode":          body.Selected.Mode,
			"ratio":         body.Selected.Ratio,
			"whitespace":    body.Selected.Whitespace,
			"audience":      body.Selected.Audience,
			"businessScene": body.Selected.BusinessScene,
		}
		if body.Selected.skipColor() {
			selectedPayload["colors"] = []string{}
			selectedPayload["skipColor"] = true
			selectedPayload["colorEnabled"] = false
		}
		// Forward non-hidden style1Traits / customStyle when falling back to handraw-web /api/studio/chat-plan (#970).
		if strings.TrimSpace(body.Selected.Style1) != "" {
			if st1, ok := resolveStyleFromSnapshot(p, snap, body.Selected.Style1); ok && !st1.PromptHidden && !st1.SiteModelOnly {
				rawTraits := strings.TrimSpace(firstStr(st1.Traits, st1.Description))
				if st1.Traits != "" && st1.Description != "" && !strings.Contains(st1.Traits, st1.Description) {
					rawTraits = strings.TrimSpace(st1.Traits) + "；" + strings.TrimSpace(st1.Description)
				}
				if traits := firstNRunes(rawTraits, 240); traits != "" {
					selectedPayload["style1Traits"] = traits
				}
				if name := firstStr(st1.NameZh, st1.GenerationName); name != "" {
					selectedPayload["style1Name"] = name
				}
				if st1.IsMine || strings.EqualFold(strings.TrimSpace(st1.Source), "mine") || strings.HasPrefix(strings.ToUpper(strings.TrimSpace(st1.Number)), "MY-S-") {
					selectedPayload["customStyle"] = true
				}
			}
		}
		siteMsg := body.Message
		isStorySite := shouldEnableStoryMode(body.Message, body.Selected, body.ClarifyChoices, nil, false)
		if body.TargetCount >= 2 {
			if isStorySite {
				siteMsg = fmt.Sprintf("请将以下故事/剧本拆分为 %d 页连贯漫画分镜大纲（第1页直接从故事第一幕开画，不要画纯标题封面页，每页使用 SB-* 漫画分镜图型，并在 displayCopy 填写完整的「旁白：…」与「对白：说话人“台词”」）：%s", body.TargetCount, body.Message)
			} else {
				siteMsg = fmt.Sprintf("请将以下小红书选题拆分为 %d 张连贯图文分镜大纲（封面+干货内页+总结收藏卡，每页配简短清晰的画面大字）：%s", body.TargetCount, body.Message)
			}
		}
		req := map[string]any{
			"message":  siteMsg,
			"history":  hist,
			"selected": selectedPayload,
		}
		if body.DesignRequest {
			req["designRequest"] = true
		}
		if allowClarify {
			req["allowClarify"] = true
		}
		if body.SkipClarify {
			req["skipClarify"] = true
		}
		if body.ClarifyChoices != nil {
			req["clarifyChoices"] = body.ClarifyChoices
		}
		raw, err := s.Site.ChatPlan(r.Context(), req)
		if err != nil {
			return nil, err
		}
		resp, err := parseAndNormalizeChatPlanWithOptions(raw, p, body.Selected, "site", parseOpts)
		if err != nil {
			return nil, err
		}
		return resp, nil
	}

	planWithSiteBatch := func(count int) (*chatPlanResponse, error) {
		req := map[string]any{
			"seed":       body.Message,
			"count":      count,
			"layoutMode": "ai",
			"styleId":    body.Selected.Style1,
		}
		if body.Selected.Layout != "" {
			req["layoutMode"] = "fixed"
			req["fixedLayout"] = body.Selected.Layout
		}
		raw, err := s.Site.BatchPlan(r.Context(), req)
		if err != nil {
			return nil, err
		}
		cards := seriesCards(raw)
		if len(cards) == 0 {
			return nil, bad("线上规划返回为空")
		}
		items := make([]chatPlanItem, 0, len(cards))
		for i, c := range cards {
			if i >= 18 {
				break
			}
			items = append(items, chatPlanItem{
				Index:       i + 1,
				Title:       firstStr(c["title"], fmt.Sprintf("第 %d 张", i+1)),
				Subject:     c["theme"],
				DisplayCopy: c["text"],
				Layout:      firstStr(c["layout"], body.Selected.Layout),
				Ratio:       body.Selected.Ratio,
			})
		}
		resp := &chatPlanResponse{
			OK:            true,
			Source:        "site",
			Status:        "ready",
			Intent:        "multi",
			DesignRequest: true,
			Reply:         fmt.Sprintf("已规划 %d 张系列主题方案，你可以直接生成或微调单张内容。", len(items)),
			Items:         items,
		}
		finalizeChatPlan(resp, p, body.Selected, body.Message)
		return resp, nil
	}

	planWithProvider := func(tp settings.Provider, model string) (*chatPlanResponse, error) {
		if len(refDataURLs) > 0 && providerModelSupportsVision(tp, model) {
			vMsgs := buildChatPlanMessagesWithRefsAndAssets(p, snap, body, refDataURLs, assetChars)
			if vReply, vErr := providers.Chat(r.Context(), tp, model, vMsgs, true); vErr == nil {
				vRaw := json.RawMessage(extractJSON(vReply))
				if vResp, pErr := parseAndNormalizeChatPlanWithOptions(vRaw, p, body.Selected, "provider", parseOpts); pErr == nil {
					return vResp, nil
				}
			} else if limit, ok := parseVisionImageLimitError(vErr); ok && len(refDataURLs) > 1 {
				if digests, dErr := s.digestVisionImagesInBatches(r.Context(), body.ModelRef, refDataURLs, refLocalPaths, limit, "studio_plan"); dErr == nil && len(digests) > 0 {
					body.Message = body.Message + "\n\n【参考图分批识图摘要】\n" + strings.Join(digests, "\n\n")
					refDataURLs = nil
					refLocalPaths = nil
				}
			}
		}
		msgs := buildChatPlanMessagesWithAssets(p, snap, body, assetChars)
		reply, err := providers.Chat(r.Context(), tp, model, msgs, true)
		if err != nil {
			return nil, err
		}
		raw := json.RawMessage(extractJSON(reply))
		resp, err := parseAndNormalizeChatPlanWithOptions(raw, p, body.Selected, "provider", parseOpts)
		if err != nil {
			return nil, bad("自定义文本模型返回的主题规划无法解析")
		}
		return resp, nil
	}

	planWithHarness := func() (*chatPlanResponse, error) {
		msgs := buildChatPlanMessagesWithAssets(p, snap, body, assetChars)
		if len(refLocalPaths) > 0 {
			hMsgs := make([]harnesses.Message, 0, len(msgs))
			for _, m := range msgs {
				txt, _ := m.Content.(string)
				hMsgs = append(hMsgs, harnesses.Message{Role: m.Role, Content: txt})
			}
			if len(hMsgs) > 0 {
				prev, _ := hMsgs[len(hMsgs)-1].Content.(string)
				hMsgs[len(hMsgs)-1].Content = prev + "\n\n【用户挂载了参考实拍图】请结合所附参考图中的产品/人物/场景特征规划分页主题，使大纲贴合实物细节。"
			}
			if hRes, hErr := harnesses.Chat(r.Context(), route.Harness, harnesses.ChatRequest{
				Messages: hMsgs,
				Images:   refLocalPaths,
				JSONMode: true,
				Model:    route.HarnessSubModel,
			}); hErr == nil {
				hRaw := json.RawMessage(extractJSON(hRes.Text))
				if hResp, pErr := parseAndNormalizeChatPlanWithOptions(hRaw, p, body.Selected, "harness", parseOpts); pErr == nil {
					return hResp, nil
				}
			}
		}
		res, err := s.callHarnessText(r.Context(), route, msgs, true)
		if err != nil {
			return nil, err
		}
		raw := json.RawMessage(extractJSON(res.Text))
		resp, err := parseAndNormalizeChatPlanWithOptions(raw, p, body.Selected, "harness", parseOpts)
		if err != nil {
			return nil, bad("本地 Harness 返回的主题规划无法解析")
		}
		return resp, nil
	}

	runForcedClarify := func(source, fallbackTitle string) *chatPlanResponse {
		fMsgs := buildForcedClarifyMessages(p, snap, body, assetChars)
		var content string
		switch route.Mode {
		case "harness":
			if hRes, hErr := s.callHarnessText(r.Context(), route, fMsgs, true); hErr == nil {
				content = hRes.Text
			}
		case "provider":
			if pReply, pErr := providers.Chat(r.Context(), route.Provider, route.Model, fMsgs, true); pErr == nil {
				content = pReply
			}
		default:
			if s.Site.LoggedIn() {
				if aiRes, aErr := s.Site.AIChat(r.Context(), site.AIChatRequest{
					Capability:   "text",
					Model:        route.Model,
					Messages:     fMsgs,
					JSONMode:     true,
					FeatureScope: "studio_plan",
				}); aErr == nil {
					content = firstStr(aiRes.Content, aiRes.Text)
				}
			}
		}
		if strings.TrimSpace(content) != "" {
			raw := json.RawMessage(extractJSON(content))
			if forced, pErr := parseAndNormalizeChatPlanWithOptions(raw, p, body.Selected, firstStr(source, "site"), parseOpts); pErr == nil && forced.Status == "clarify" && forced.Clarify != nil {
				finalizeChatPlanWithContext(forced, p, snap, body.Selected, body.Message, chatPlanFinalizeContext{
					AssetChars:     assetChars,
					ClarifyChoices: body.ClarifyChoices,
					AllowClarify:   true,
				})
				return forced
			}
		}
		return synthesizeFallbackClarify(p, snap, body, firstStr(source, "local"), fallbackTitle, parseOpts)
	}

	applyOverrides := func(res *chatPlanResponse, err error) (*chatPlanResponse, error) {
		if err != nil || res == nil {
			return res, err
		}
		if res.Status == "clarify" && res.Clarify != nil && allowClarify {
			finalizeChatPlanWithContext(res, p, snap, body.Selected, body.Message, chatPlanFinalizeContext{
				AssetChars:     assetChars,
				ClarifyChoices: body.ClarifyChoices,
				AllowClarify:   allowClarify,
			})
			return res, nil
		}
		// Safety net (#970): never let a long multi-paragraph story/novel/article/script
		// bypass clarify and auto-fire a single verbatim preserve_input image.
		if allowClarify && looksLikeLongNarrativeOrArticle(body.Message) &&
			(len(res.Items) <= 1 || strings.EqualFold(strings.TrimSpace(res.Intent), "preserve_input")) {
			fallbackTitle := strings.TrimSpace(res.SeriesTitle)
			if fallbackTitle == "" && len(res.Items) > 0 {
				fallbackTitle = strings.TrimSpace(res.Items[0].Title)
			}
			return runForcedClarify(res.Source, fallbackTitle), nil
		}
		intent, designReq := resolvePlanIntent(res.Intent, len(res.Items), body.DesignRequest)
		// Never let preserve_input collapse a pasted multi-beat/episodic script and wipe DisplayCopy (#980).
		if !designReq && intent == "preserve_input" && looksLikeMultiBeatScript(body.Message) {
			intent = "design"
			designReq = true
		}
		res.Intent = intent
		res.DesignRequest = designReq
		// Lossless backfill (#243, handraw-web#643/#644): when AI classifies a
		// single-image turn as preserve_input, copy the user's exact input into
		// items[0].subject so no word is lost. Never truncate multi-item AI plans.
		if !designReq && intent == "preserve_input" && len(res.Items) == 1 {
			first := res.Items[0]
			first.Index = 1
			first.Subject = body.Message
			first.DisplayCopy = ""
			if strings.TrimSpace(first.Title) == "" {
				first.Title = firstStr(firstNRunes(body.Message, 14), "主题创作")
			}
			res.Items = []chatPlanItem{first}
			res.Kind = "single"
		} else if hasIntentionalHorizontalSpacing(body.Message) {
			for i := range res.Items {
				res.Items[i].Subject = restoreSourceLineWhitespace(body.Message, res.Items[i].Subject)
				if res.Items[i].DisplayCopy != "" {
					res.Items[i].DisplayCopy = restoreSourceLineWhitespace(body.Message, res.Items[i].DisplayCopy)
				}
			}
		}
		finalizeChatPlanWithContext(res, p, snap, body.Selected, body.Message, chatPlanFinalizeContext{
			AssetChars:     assetChars,
			ClarifyChoices: body.ClarifyChoices,
			AllowClarify:   allowClarify,
		})
		if body.TargetCount >= 2 || res.Common.StoryMode {
			ensureXHSSuiteRecipeDefaults(res, p, body.Selected, body.Message)
		}
		return res, nil
	}

	switch route.Mode {
	case "harness":
		return applyOverrides(planWithHarness())
	case "provider":
		return applyOverrides(planWithProvider(route.Provider, route.Model))
	case "site":
		if !s.Site.LoggedIn() {
			return nil, site.ErrNotLoggedIn
		}
		return applyOverrides(planWithSite())
	default:
		if s.Site.LoggedIn() {
			if res, err := planWithSite(); err == nil {
				return applyOverrides(res, nil)
			}
		}
		if tp, model, ok := findTextProviderFor("text"); ok {
			if res, err := planWithProvider(tp, model); err == nil {
				return applyOverrides(res, nil)
			}
		}
		if s.Site.LoggedIn() {
			cnt, lines := detectMultiIntent(body.Message)
			if body.TargetCount >= 2 {
				cnt = body.TargetCount
			}
			if cnt >= 2 && len(lines) == 0 {
				if res, err := planWithSiteBatch(cnt); err == nil {
					return applyOverrides(res, nil)
				}
			}
		}
		return applyOverrides(buildLocalChatPlanWithCount(p, body.Message, body.Selected, body.TargetCount), nil)
	}
}

func normalizeChatSelected(sel chatPlanSelected) chatPlanSelected {
	sel.Style1 = strings.TrimSpace(sel.Style1)
	sel.Style2 = strings.TrimSpace(sel.Style2)
	sel.Layout = strings.TrimSpace(sel.Layout)
	if prompt.IsLogoLayoutID(sel.Layout) {
		sel.Mode = "pure-image"
	} else if strings.TrimSpace(sel.Mode) != "" {
		sel.Mode = normalizeChatMode(sel.Mode)
	}
	sel.Ratio = strings.TrimSpace(sel.Ratio)
	sel.Whitespace = strings.TrimSpace(sel.Whitespace)
	sel.Audience = strings.TrimSpace(sel.Audience)
	sel.BusinessScene = strings.TrimSpace(sel.BusinessScene)

	if sel.skipColor() {
		sel.SkipColor = true
		sel.Color = ""
		sel.Colors = []string{}
	} else if len(sel.Colors) == 0 && strings.TrimSpace(sel.Color) != "" {
		for _, tok := range strings.FieldsFunc(sel.Color, func(r rune) bool { return r == ',' || r == '+' || r == '，' }) {
			if t := strings.TrimSpace(tok); t != "" {
				sel.Colors = append(sel.Colors, t)
			}
		}
	}
	if len(sel.Tones) == 0 && strings.TrimSpace(sel.Tone) != "" {
		sel.Tones = []string{strings.TrimSpace(sel.Tone)}
	}
	if len(sel.Moods) == 0 && strings.TrimSpace(sel.Mood) != "" {
		for _, tok := range strings.FieldsFunc(sel.Mood, func(r rune) bool { return r == ',' || r == '，' || r == '、' }) {
			if t := strings.TrimSpace(tok); t != "" {
				sel.Moods = append(sel.Moods, t)
			}
		}
	}
	return sel
}

func normalizeChatMode(m string) string {
	switch strings.ToLower(strings.TrimSpace(m)) {
	case "pure", "pure-image", "pure_image":
		return "pure-image"
	case "poster":
		return "poster"
	case "graphic-text", "graphic_text", "text", "":
		return "graphic-text"
	default:
		return "graphic-text"
	}
}

var reValidRatio = regexp.MustCompile(`^\d+(?:\.\d+)?:\d+(?:\.\d+)?$`)
var reStrayCopyLine = regexp.MustCompile(`(?m)(?:^|\n)\s*画面文字[：:][^\n]*`)

func normalizeChatRatio(r, fallback string) string {
	r = strings.TrimSpace(r)
	if reValidRatio.MatchString(r) {
		return r
	}
	fallback = strings.TrimSpace(fallback)
	if reValidRatio.MatchString(fallback) {
		return fallback
	}
	return "3:4"
}

// isRealisticOrMinimalCustomStyle reports whether a style carries custom realistic,
// architectural, photographic, or explicit no-text/no-sticker constraints that
// conflict with forced IG-* card templates and extra C-* color overrides (#970, #980).
// Official/exclusive cinematic styles (e.g. FI-030 in group "写实摄影与视觉大片" /
// "Photography & Cinematic Styles") MUST NOT false-positive on broad category labels:
// only inspect the style's own metadata (never Group/GroupZh), and restrict realistic/
// photographic/minimalist suppression to user custom styles (MY-S-* / mine) or explicit
// no-text/no-sticker/pure-canvas constraints.
func isRealisticOrMinimalCustomStyle(st resources.Style) bool {
	ownHay := strings.ToLower(strings.Join([]string{
		st.NameZh, st.GenerationName, st.Traits, st.Description, strings.Join(st.Tags, " "),
	}, " "))
	if strings.TrimSpace(ownHay) == "" {
		return false
	}
	for _, kw := range []string{
		"无字", "无小字", "极简留白", "纯画面",
		"无贴纸", "不要贴纸", "禁止贴纸", "不加贴纸", "无装饰", "去装饰",
	} {
		if strings.Contains(ownHay, kw) {
			return true
		}
	}
	isCustom := st.IsMine ||
		strings.EqualFold(strings.TrimSpace(st.Source), "mine") ||
		strings.HasPrefix(strings.ToUpper(strings.TrimSpace(st.Number)), "MY-S-")
	if isCustom {
		for _, kw := range []string{
			"实景", "摄影", "建筑", "装修", "照片", "实拍", "纪实",
			"固定配色", "极简", "minimalist", "photoreal", "architecture", "photography",
		} {
			if strings.Contains(ownHay, kw) {
				return true
			}
		}
	}
	return false
}

func detectSelectedRealisticMinimalStyle(p *resources.Pack, snap communityCatalogSnapshot, sel chatPlanSelected) (bool, resources.Style) {
	for _, code := range []string{sel.Style1, sel.Style2} {
		if strings.TrimSpace(code) == "" {
			continue
		}
		if st, ok := resolveStyleFromSnapshot(p, snap, code); ok && isRealisticOrMinimalCustomStyle(st) {
			return true, st
		}
	}
	return false, resources.Style{}
}

var (
	reGreetingLead = regexp.MustCompile(`^(?:你好|您好|大家好|哈喽|嗨|各位好|各位朋友|朋友们)[，,！!。.\s]*`)
	reSelfIntro    = regexp.MustCompile(`^(?:我是|这里是|今天我是|我叫)[^，,。.\n！!]{1,14}[，,。.\s]*`)
	reTalkLead     = regexp.MustCompile(`^(?:今天(?:来聊聊|分享|给大家讲讲|给大家聊聊|聊聊|说说|讲讲)|本期(?:聊聊|分享|讲讲)|这期(?:聊聊|分享|讲讲))[：:，,\s]*`)
)

func cleanSeriesTitle(raw, fallbackMsg string) string {
	strip := func(s string) string {
		s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
		if idx := strings.IndexByte(s, '\n'); idx >= 0 {
			s = strings.TrimSpace(s[:idx])
		}
		s = strings.Trim(s, "《》\"'“”‘’【】[] ")
		for i := 0; i < 3; i++ {
			next := reGreetingLead.ReplaceAllString(s, "")
			next = reSelfIntro.ReplaceAllString(next, "")
			next = reTalkLead.ReplaceAllString(next, "")
			next = strings.TrimSpace(strings.TrimLeft(next, "，,。.:：!！?？ "))
			if next == s {
				break
			}
			s = next
		}
		return firstNRunes(strings.TrimSpace(s), 18)
	}
	if t := strip(raw); t != "" {
		return t
	}
	return strip(fallbackMsg)
}

func (s *Server) collectChatPlanAssetCharacters(maxCount int) []chatPlanAssetCharEntry {
	if s == nil || s.DB == nil || maxCount <= 0 {
		return nil
	}
	s.EnsureAssetKitsMigrated()
	s.assetKitMu.Lock()
	kits := s.listAssetKitsUnlocked()
	s.assetKitMu.Unlock()
	out := make([]chatPlanAssetCharEntry, 0, min(maxCount, 16))
	for _, kit := range kits {
		if kit == nil {
			continue
		}
		for _, ch := range kit.Characters {
			if len(out) >= maxCount {
				return out
			}
			name := strings.TrimSpace(ch.Name)
			if name == "" {
				continue
			}
			refPath := ""
			appearance := ""
			if lk := ch.ActiveLook(); lk != nil {
				appearance = strings.TrimSpace(lk.Appearance)
				for _, sp := range lk.RefSpecs {
					if rp := strings.TrimSpace(firstStr(sp.Path, sp.LocalPath)); rp != "" {
						refPath = rp
						break
					}
				}
			}
			if refPath == "" {
				for _, sp := range ch.RefSpecs {
					if rp := strings.TrimSpace(firstStr(sp.Path, sp.LocalPath)); rp != "" {
						refPath = rp
						break
					}
				}
			}
			if refPath == "" {
				for _, lk := range ch.Looks {
					for _, sp := range lk.RefSpecs {
						if rp := strings.TrimSpace(firstStr(sp.Path, sp.LocalPath)); rp != "" {
							refPath = rp
							break
						}
					}
					if refPath != "" {
						break
					}
				}
			}
			appearance = firstStr(appearance, strings.TrimSpace(ch.Appearance), strings.TrimSpace(ch.BaseFeatures))
			out = append(out, chatPlanAssetCharEntry{
				KitID:      kit.ID,
				KitName:    kit.Name,
				CharID:     ch.ID,
				Name:       name,
				Aliases:    append([]string(nil), ch.Aliases...),
				Appearance: firstNRunes(appearance, 160),
				HasImage:   refPath != "",
				RefPath:    refPath,
			})
		}
	}
	// Also include standalone character-category refs if space remains.
	for _, kit := range kits {
		if kit == nil || len(out) >= maxCount {
			break
		}
		for _, rf := range kit.Refs {
			if len(out) >= maxCount {
				return out
			}
			if !strings.EqualFold(strings.TrimSpace(rf.Category), "character") {
				continue
			}
			name := strings.TrimSpace(rf.Name)
			if name == "" {
				continue
			}
			img := strings.TrimSpace(rf.Image)
			out = append(out, chatPlanAssetCharEntry{
				KitID:      kit.ID,
				KitName:    kit.Name,
				CharID:     rf.ID,
				Name:       name,
				Appearance: firstNRunes(strings.TrimSpace(rf.Note), 160),
				HasImage:   img != "",
				RefPath:    img,
			})
		}
	}
	return out
}

func matchAssetCharacterFromIndex(name, charID string, index []chatPlanAssetCharEntry) *chatPlanMatchedCharacter {
	if len(index) == 0 {
		return nil
	}
	wantID := strings.TrimSpace(charID)
	wantName := strings.ToLower(strings.TrimSpace(name))
	toMatched := func(e chatPlanAssetCharEntry) *chatPlanMatchedCharacter {
		return &chatPlanMatchedCharacter{
			KitID:      e.KitID,
			KitName:    e.KitName,
			CharID:     e.CharID,
			Name:       e.Name,
			Appearance: e.Appearance,
			RefPath:    e.RefPath,
			HasImage:   e.HasImage,
		}
	}
	// 1. Exact CharID match.
	if wantID != "" {
		for _, e := range index {
			if strings.EqualFold(strings.TrimSpace(e.CharID), wantID) {
				return toMatched(e)
			}
		}
	}
	if wantName == "" {
		return nil
	}
	// 2. Exact name match (prefer image-backed entry if duplicates exist).
	var exactFallback *chatPlanMatchedCharacter
	for _, e := range index {
		if strings.ToLower(strings.TrimSpace(e.Name)) == wantName {
			if e.HasImage {
				return toMatched(e)
			}
			if exactFallback == nil {
				exactFallback = toMatched(e)
			}
		}
	}
	if exactFallback != nil {
		return exactFallback
	}
	// 3. Exact alias match.
	var aliasFallback *chatPlanMatchedCharacter
	for _, e := range index {
		for _, al := range e.Aliases {
			if strings.ToLower(strings.TrimSpace(al)) == wantName {
				if e.HasImage {
					return toMatched(e)
				}
				if aliasFallback == nil {
					aliasFallback = toMatched(e)
				}
			}
		}
	}
	if aliasFallback != nil {
		return aliasFallback
	}
	// 4. Safe containment match for names >= 2 runes.
	if len([]rune(wantName)) >= 2 {
		var subFallback *chatPlanMatchedCharacter
		for _, e := range index {
			en := strings.ToLower(strings.TrimSpace(e.Name))
			if len([]rune(en)) < 2 {
				continue
			}
			if strings.Contains(en, wantName) || strings.Contains(wantName, en) {
				if e.HasImage {
					return toMatched(e)
				}
				if subFallback == nil {
					subFallback = toMatched(e)
				}
			}
		}
		if subFallback != nil {
			return subFallback
		}
	}
	return nil
}

func buildChatPlanMessages(p *resources.Pack, snap communityCatalogSnapshot, body chatPlanRequest) []providers.ChatMessage {
	return buildChatPlanMessagesWithAssets(p, snap, body, nil)
}

func buildChatPlanMessagesWithAssets(p *resources.Pack, snap communityCatalogSnapshot, body chatPlanRequest, assetChars []chatPlanAssetCharEntry) []providers.ChatMessage {
	allStyles := mergedCanvasStyles(p, snap)
	byCode := make(map[string]resources.Style, len(allStyles))
	for _, st := range allStyles {
		if k := strings.ToUpper(strings.TrimSpace(st.Number)); k != "" {
			byCode[k] = st
		}
	}
	selectedCodes := map[string]bool{}
	for _, selCode := range []string{body.Selected.Style1, body.Selected.Style2} {
		if k := strings.ToUpper(strings.TrimSpace(selCode)); k != "" {
			selectedCodes[k] = true
		}
	}
	formatStyleEntry := func(st resources.Style, isSelected bool) string {
		name := firstStr(st.NameZh, st.GenerationName, st.Number)
		if st.PromptHidden || st.SiteModelOnly {
			return fmt.Sprintf("%s(%s)", st.Number, name)
		}
		rawTrait := strings.TrimSpace(firstStr(st.Traits, st.Description))
		if isSelected {
			// Pass full traits/description (up to 240 runes) for user-selected styles so
			// negative constraints ("禁止贴纸/无小字/实景/固定配色") reach the planner (#970).
			if st.Traits != "" && st.Description != "" && !strings.Contains(st.Traits, st.Description) {
				rawTrait = strings.TrimSpace(st.Traits) + "；" + strings.TrimSpace(st.Description)
			}
			trait := firstNRunes(rawTrait, 240)
			if trait != "" {
				return fmt.Sprintf("%s(%s)-%s", st.Number, name, trait)
			}
			return fmt.Sprintf("%s(%s)", st.Number, name)
		}
		trait := firstNRunes(rawTrait, 20)
		if trait != "" {
			return fmt.Sprintf("%s(%s)-%s", st.Number, name, trait)
		}
		return fmt.Sprintf("%s(%s)", st.Number, name)
	}

	var styleCatalog []string
	var selectedStyleFullNotes []string
	added := map[string]bool{}
	addStyle := func(st resources.Style) {
		k := strings.ToUpper(strings.TrimSpace(st.Number))
		if k == "" || added[k] {
			return
		}
		added[k] = true
		isSel := selectedCodes[k]
		entry := formatStyleEntry(st, isSel)
		styleCatalog = append(styleCatalog, entry)
		if isSel && !st.PromptHidden && !st.SiteModelOnly {
			selectedStyleFullNotes = append(selectedStyleFullNotes, entry)
		}
	}

	// Always include user-selected exclusive/community/custom styles with their live name
	// and full traits (up to 240 chars) (#212, #970).
	for _, selCode := range []string{body.Selected.Style1, body.Selected.Style2} {
		if st, ok := byCode[strings.ToUpper(strings.TrimSpace(selCode))]; ok {
			addStyle(st)
		}
	}

	// Curate a cross-group candidate pool sorted by content affinity first (#295),
	// avoiding the positional bias of feeding only the first 40 FA-* styles (where FA-002 sits #1).
	usablePool := filterUsableChatStyles(allStyles, body.Message)
	for _, rc := range recommendCanvasStylesLocally(body.Message, usablePool, 16) {
		if st, ok := byCode[strings.ToUpper(strings.TrimSpace(rc.ID))]; ok {
			addStyle(st)
		}
	}
	// Round-robin fill across all style groups (FA, FB, FC, FD, FE, ...) up to 48 entries.
	byGroup := map[string][]resources.Style{}
	var groupKeys []string
	for _, st := range usablePool {
		grp := canvasStyleGroupCode(st)
		if _, exists := byGroup[grp]; !exists {
			groupKeys = append(groupKeys, grp)
		}
		byGroup[grp] = append(byGroup[grp], st)
	}
	sort.Strings(groupKeys)
	for round := 0; len(styleCatalog) < 48; round++ {
		progressed := false
		for _, grp := range groupKeys {
			if len(styleCatalog) >= 48 {
				break
			}
			list := byGroup[grp]
			if round < len(list) {
				addStyle(list[round])
				progressed = true
			}
		}
		if !progressed {
			break
		}
	}
	isStory := shouldEnableStoryMode(body.Message, body.Selected, body.ClarifyChoices, nil, false)
	layoutCatalog := curateChatPlanLayoutsForMode(p, body.TargetCount >= 2, isStory, body.Selected.Layout)
	skipColor := body.Selected.skipColor()
	var colorCatalog []string
	if !skipColor {
		for i, c := range p.Colors {
			if i >= 24 {
				break
			}
			colorCatalog = append(colorCatalog, fmt.Sprintf("%s(%s)", c.ID, c.NameZh))
		}
	}

	realisticMinimal, realisticStyleObj := detectSelectedRealisticMinimalStyle(p, snap, body.Selected)
	strictCustomStyle := realisticMinimal && !isStory && body.Selected.Layout == "" && len(body.Selected.Colors) == 0 &&
		(body.ClarifyChoices == nil || !strings.EqualFold(strings.TrimSpace(body.ClarifyChoices.StyleCompliance), "cards"))

	multiTurnReminder := ""
	if len(body.History) > 0 {
		multiTurnReminder = "\n【多轮语义判别提醒】当前会话存在历史记录。请结合上下文语境准确区分：（a）只有当用户明显针对上一轮方案提修改（如“把背景换成海边”“第2张字少点”）时才设 intent=\"edit\"；（b）若用户发来一篇待拆分的笔记/多要点内容并要求分段输出图片，设 intent=\"multi\" 与 kind=\"multi\"；（c）若用户发来的是一段全新的独立单图画面、场景或长短提示词（即使文本内含“换”“改”“保留”等字眼，如台词“换位思考”），必须设 intent=\"preserve_input\" 并原样保留用户输入，严禁改写。"
	}
	colorRule := ""
	colorSchemaVal := `["主题色编号"]`
	colorCatalogLine := "\n可选主题色示例：" + strings.Join(colorCatalog, "、")
	if skipColor {
		colorRule = "\n【主题色已关闭】用户已在界面关闭主题色开关：严禁推荐、补齐或填写任何主题色，common.colors 必须始终返回空数组 []，且不要在 items[].subject 中额外强加主题色编号。"
		colorSchemaVal = "[]"
		colorCatalogLine = ""
	} else if strictCustomStyle {
		colorRule = "\n【自定义实景/极简画风保护】用户已锁定的画风具备实景/摄影/极简/无贴纸/无小字等约束：不要强行分配 IG-* 信息图卡片版式，不要额外强加 C-* 主题色编号（用户未锁定主题色时 common.colors 保持 []），items[].layout 保持空字符串 \"\"，严格遵守该画风的负向约束（如禁止贴纸、无小字、不堆砌装饰框）。"
		colorSchemaVal = "[]"
	}

	asrAndTitleRule := "\n【口播纠错、事实极性与干净标题硬约束】\n- 请始终在顶层输出干净的 seriesTitle（≤18字），务必去掉口播寒暄/自我介绍前缀（如“你好，我是…”“大家好…”“今天来聊聊…”），提炼真正的核心主题。\n- 若原文包含明显语音转写同音错字（如“全域混”→“全预混”、“壁瓜炉”→“壁挂炉”、“地暖管到”→“地暖管道”），请准确纠偏为正确专业术语。\n- 严禁篡改或反转任何型号字母、数字、单位或极性词（如“最高/最低”“大于/小于”“高于/低于”“开启/关闭”“有/无”“省气/费气”），核心事实必须 100% 忠于原文！"

	allowClarify := body.AllowClarify && !body.SkipClarify && body.ClarifyChoices == nil
	clarifyTopRule := ""
	preserveCarveOut := ""
	if allowClarify {
		preserveCarveOut = "\n   - **【重要例外 — 长故事/小说/剧本/文章/口播先澄清】**：若用户输入是较长故事、小说章节、分集/多场剧本（即使文中包含 `【画面】` / `画面：` / `【旁白】` / `【对白】` / `【音效】` / `## 场` / `△` 等分镜脚本标记）、文章或口播文稿（包含多段剧情/对话/要点或具名角色，且**不是**单幅现成提示词），**严禁**设为 `intent=\"preserve_input\"` 直接单图出图或清空 `displayCopy`，必须按下方「第 0 条：前置轻量沟通」返回 `status=\"clarify\"` 先和用户确认拆页方案与角色处理方式！"
		clarifyTopRule = `
0. **【最高优先级 — 前置轻量沟通（status="clarify"）】**：
   - 在决定直接出大纲前，先判断是否存在以下任一高价值确认点；只要命中任一项，**必须优先返回 status="clarify"（items 为 []）并填写 clarify 对象**，不要猜错直接生图：
     (a) 用户发来较长故事/小说章节/多幕剧本/文章/口播稿（≥200 字或包含 ` + "`【第N集】`/`【旁白】`/`【对白】`/`【音效】`/`## 场`/`△`" + ` 或多段 ` + "`【画面】`" + ` 的多幕脚本，且不是单幅现成画面提示词），未明确说要画 1 张封面还是拆成几页分镜 —— 必须填写 clarify.outputPlan，并**严格按原文长度与实际剧情节拍数推算页数**（严禁对两三千字长章节偷懒只给 4/6/8 页！参考尺度：200~600 字建议 4/6/8 页；600~1400 字建议 6/9/12 页；1400~2200 字建议 10/14/18 页；≥2200 字长篇章节建议 12/16/20/24 页，每页承载 1 个核心剧情幕或 1 组连贯分格，上限 30 页）；
     (b) 文案中出现需要固定外形的具名角色/人物/重要伴生生物（1 个或多个，如小说主角、配角、召唤物、博主本人）—— 优先对照下方「本地角色库索引」识别同名或别名角色，并在 clarify.characters 中**每个角色单独列 1 条**（绝不合并，优先列 1~4 个核心出镜角色；若库里已有则 defaultMode="reuse"，故事/漫画主力未建档可建议 "cast" 或 "text"，极简实景画风默认 "none"）；
     (c) 用户选用了实景/摄影/极简/无贴纸类自定义画风，且当前为多图/干货选题，存在“保持极简实景 vs 叠加信息卡片”取舍（填写 clarify.styleConflict）；
     (d) 输入存在明显语音错别字（填写 clarify.asrFixes）或关键数字/型号/结论极性值得核对（填写 clarify.keyFacts）。
   - 若用户只是简短明确的单图主题（如“云中雀”“一只晒太阳的橘猫”）或仅描述单一幅画面的现成提示词（仅含单段 ` + "`【画面：...】【文字：...】【留白：...】`" + `，不含多幕分镜/旁白/对白/分集脚本），且无未建档多页角色/无冲突，则直接返回 status="ready" 与完整 items。
   - **严禁在 reply 或 clarify 的任何字段里提及价格、费用、元、¥、积分或成本数字！**
   - 返回 status="clarify" 时，严格按以下 JSON 结构返回：
{
  "status": "clarify",
  "seriesTitle": "干净的系列标题（≤18字）",
  "reply": "1-2句自然友好的简短说明（不含任何价格/积分词）",
  "clarify": {
    "summary": "一句话概括我对需求的理解",
    "outputPlan": {
      "defaultMode": "multi" | "single",
      "defaultCount": 16,
      "multiLabel": "拆成多页连载分镜（推荐）",
      "singleLabel": "只画 1 张核心名场面",
      "counts": [12, 16, 20, 24]
    },
    "asrFixes": ["原错词 → 纠正词"],
    "keyFacts": ["关键数字/型号/结论核对条目"],
    "styleConflict": {
      "styleId": "画风编号",
      "styleName": "画风名称",
      "reason": "冲突说明",
      "strictLabel": "严格保持极简实景",
      "cardsLabel": "允许叠加信息卡片",
      "defaultChoice": "strict"
    },
    "characters": [
      {
        "name": "角色名",
        "roleHint": "主角/召唤物/配角/出镜博主",
        "importance": "lead" | "minor",
        "suggestedAppearance": "具体年龄、发型、五官与常服/外形特征描写（30-60字）",
        "defaultMode": "reuse" | "cast" | "text" | "none"
      }
    ]
  },
  "common": { "style1": "画风编号", "style2": "", "mode": "graphic-text", "ratio": "3:4", "colors": [] },
  "items": []
}
`
	} else {
		clarifyTopRule = "\n0. 【直接输出完整大纲】本次必须直接返回 status=\"ready\" 和完整的 items 列表，严禁返回 status=\"clarify\"。\n"
	}

	assetCatalogLine := ""
	if len(assetChars) > 0 {
		type compactChar struct {
			KitID      string   `json:"kitId"`
			KitName    string   `json:"kitName"`
			CharID     string   `json:"charId"`
			Name       string   `json:"name"`
			Aliases    []string `json:"aliases,omitempty"`
			Appearance string   `json:"appearance,omitempty"`
			HasImage   bool     `json:"hasImage"`
		}
		compact := make([]compactChar, 0, len(assetChars))
		for _, c := range assetChars {
			compact = append(compact, compactChar{
				KitID:      c.KitID,
				KitName:    c.KitName,
				CharID:     c.CharID,
				Name:       c.Name,
				Aliases:    c.Aliases,
				Appearance: firstNRunes(c.Appearance, 80),
				HasImage:   c.HasImage,
			})
		}
		if b, err := json.Marshal(compact); err == nil {
			assetCatalogLine = "\n本地角色库索引（最多40条，供角色匹配参考）：" + string(b)
		}
	}

	sys := fmt.Sprintf(`你是「手绘风」主题策划与配方搭配助手。
核心铁律（必须严格遵守）：%s
1. 不要在提示词里设计画面！画面设计（构图、镜头视角、光影布局、人物动作姿态、道具摆设、前景中景背景细节、视觉隐喻）完全是生图模型的事情。
2. 由你语义裁决意图 intent（在不触发第 0 条前置沟通的前提下，尽量原样保留简短主题或现成单图提示词）：
   - 无论用户输入很短（如“云中雀”“猫”）还是仅描述单幅画面的现成单图提示词（单段【画面：...】【文字：...】【留白：...】，不含【第N集】【旁白】【对白】【音效】/多段【画面】/## 场/△ 等多幕脚本结构），只要未触发第 0 条前置沟通且用户没有明确要求设计、润色、写海报文案、拆分多张或修改上一轮方案，就设为 intent="preserve_input"、kind="single"，只从目录补齐未选的画风%s，并原原本本把用户输入放入 items[0].subject，严禁概括、压缩、改写或脑补！**注意**：粘贴的分集/多幕剧本（即使带有【画面】或画面：标记）严禁判为 preserve_input，更不可清空 displayCopy！%s
   - 当 intent="preserve_input" 且用户输入里已经自带明确画面/文字/留白要求时，items[0].layout 必须留空 ""，不要强行套用社媒排版图型覆盖用户构图。
   - 只有当用户明确提出设计请求（如要求设计主题、写海报文案、拆多张套图，或在澄清卡确认后），才设为 intent="design" 或 intent="multi"，且只细化主题要点或拆分主题，不要替生图模型设计镜头光影。
   - 若有历史对话（多轮模式）：基于上下文语义判断用户最新消息是在修改上一轮方案（intent="edit"）还是发出全新的独立主题/画面输入（intent="preserve_input"）。
3. 多图拆分与数量规划（完全由你自主判断，不要硬塞成 1 张）：
   - 只要用户表达了想输出多张图，或粘贴了一篇包含多个要点/段落/案例的笔记、文章、文案并要求分段出图、做配图、拆成多张图或做系列套图，必须设 intent="multi"、kind="multi"。
   - 输出几张（2~30 张）、每张的主题与内容如何拆分，完全由你根据原文逻辑、剧情幕数与信息密度自主合理决定（例如封面/痛点引入 + 各核心要点 + 案例或互动收尾；若为小说/漫画/故事连载分镜，第 1 页直接从故事第一幕动作场景开画，不要画纯标题海报封面！每张的 items[i].subject 应忠实保留该段原文的核心观点、具体数字与金句，严禁把多段长笔记硬压成 1 张图，也严禁编造原文不存在的事实）。
   - **严禁破坏空格与缩进对齐结构**：若原文包含树状图、词根分支图、流程图、表格或依赖行首空格/连续多空格上下对齐的排版文本，拆分到每页 items[i].subject 时必须**逐字逐空格原样保留每一行的行首缩进和行内连续空格**，严禁去掉行首空格或把多个空格压缩成单个空格！
   - 若只是单幅主题或单幅场景描述且无需拆图，设 kind="single"，items 只包含 1 项。
4. 写主题（items[].subject）时绝对不要把画风考虑进去！无论用户锁定或推荐了什么画风（哪怕画风名称带有题材联想，如山海奇兽、赛博朋克、古风等），主题内容都必须 100%% 忠于用户输入，绝不允许为了迎合画风而改写、替换或偏移主题的题材、角色、时代背景或措辞；也不要在 items[].subject 里写入任何画风名称、风格特征或参数标签。若用户在 selected 中已经指定了 style1/style2/mode/ratio/colors/layout，必须尊重用户已选项；**唯一例外**：当用户本次需求中明确要求不要有文字/不要文字/不要字/无文字/不加字/纯图/不要文案/no text 时（排除“不要文字重叠/遮挡/错别字/太小/太多/乱码”等对文字质量的要求），即使 selected.mode 为 "graphic-text"，本次也必须将 common.mode 设为 "pure-image"、items[].displayCopy 留空 ""，非 Logo 场景 items[].layout 留空 ""。未指定画风时必须结合主题题材、受众与氛围从下方跨分组画风目录中挑选最契合的编号，严禁偷懒固定选列表第 1 个或 FA-002。无明确结构化版式需求时 items[].layout 优先留空 ""。
5. 影调（tones）、情绪（moods）、留白（whitespace）、目标受众（audience）、业务场景（businessScene）属于左侧「更多设置」的用户自选项，Skill 严禁代填；若用户已填写则作为参考，未填写时不要输出或编造这些字段。%s%s%s
6. 只返回严格 JSON，不要包含 Markdown 代码块或多余解释，结构如下（不含任何价格/费用/积分词）：
{
  "status": "ready",
  "seriesTitle": "干净的系列标题（≤18字，去掉问候语）",
  "intent": "preserve_input" | "design" | "edit" | "multi",
  "kind": "single" | "multi",
  "reply": "简短中文说明（1-2 句）",
  "common": {
    "style1": "画风编号",
    "style2": "可选第二画风编号或空字符串",
    "mode": "graphic-text" | "pure-image" | "poster",
    "ratio": "3:4",
    "colors": %s
  },
  "items": [
    {
      "index": 1,
      "role": "cover" | "body" | "summary",
      "title": "短标题（12字内）",
      "subject": "原样主题或细化/拆分后的纯主题要点（每页独立自洽，写出出场角色全名与简短辨识特征，禁用她/他/两人/主角/对方/同上等裸代词；不含画面文字字段）",
      "displayCopy": "仅用户明确要求必现文字时填写，纯图模式留空",
      "layout": "无明确版式需求留空",
      "ratio": "3:4",
      "characters": ["仅列出本页实际出镜的角色全名，无角色出镜时为空数组 []"]
    }
  ]
}
可选画风示例：%s
可选图型示例：%s%s%s`,
		clarifyTopRule,
		func() string {
			if skipColor {
				return ""
			}
			return "/主题色"
		}(),
		preserveCarveOut,
		multiTurnReminder,
		colorRule,
		asrAndTitleRule,
		colorSchemaVal,
		strings.Join(styleCatalog, "、"),
		strings.Join(layoutCatalog, "、"),
		colorCatalogLine,
		assetCatalogLine,
	)

	msgs := []providers.ChatMessage{{Role: "system", Content: sys}}
	start := 0
	if len(body.History) > 6 {
		start = len(body.History) - 6
	}
	for _, h := range body.History[start:] {
		role := strings.TrimSpace(h.Role)
		content := strings.TrimSpace(h.Content)
		if content == "" || (role != "user" && role != "assistant") {
			continue
		}
		msgs = append(msgs, providers.ChatMessage{Role: role, Content: content})
	}
	selJSON, _ := json.Marshal(body.Selected)
	userContent := fmt.Sprintf("用户已选参数：%s\n用户需求：%s", string(selJSON), body.Message)
	if len(selectedStyleFullNotes) > 0 {
		userContent += "\n【用户已选画风完整特征与约束】" + strings.Join(selectedStyleFullNotes, " | ")
	}
	if realisticMinimal && realisticStyleObj.Number != "" && strictCustomStyle {
		userContent += fmt.Sprintf("\n【画风冲突提醒】当前画风 %s(%s) 为实景/极简/去贴纸类型，请保持画面干净纯粹，不要强加 IG-* 卡片或多余 C-* 主题色。", realisticStyleObj.Number, firstStr(realisticStyleObj.NameZh, realisticStyleObj.GenerationName))
	}
	if body.ClarifyChoices != nil {
		var cb strings.Builder
		cb.WriteString("\n【用户已确认的前置设定（请 100% 严格执行，直接输出 status=\"ready\" 完整分镜大纲）】")
		switch strings.ToLower(strings.TrimSpace(body.ClarifyChoices.OutputMode)) {
		case "multi":
			cnt := body.ClarifyChoices.TargetCount
			if cnt < 2 {
				cnt = body.TargetCount
			}
			if cnt < 2 {
				cnt, _ = suggestPageCountsForText(body.Message)
			}
			if isStory {
				cb.WriteString(fmt.Sprintf("\n- 生成形式与页数：必须拆分为共 %d 页连贯故事/漫剧分镜（intent=\"multi\"、kind=\"multi\"，items 长度为 %d）。第 1 页直接从故事第一幕动作场景开画，严禁画纯标题封面海报页！每页必须分配 SB-* 漫画分镜图型（如 SB-006、SB-003、SB-007、SB-002、SB-004，严禁留空、严禁 SC-001/SC-005/IG-*）；每页 items[].subject 写 40–90 字独立自洽的纯画面视觉描述（出场角色全名+外貌穿搭、场景时间、可见动作神态与关键道具，严禁写 1. 2. 3. 干货清单）；每页 items[].displayCopy **必填（30–90 字）**，写要直接画在图上的完整可读叙事文字（包含「旁白：…」交代剧情推进 + 「对白：说话人“台词/系统提示”」保留原文最有张力的台词或面板信息），确保观众光看画面和图上文字就能完全看懂剧情，严禁只写一句几字小标题！", cnt, cnt))
			} else {
				cb.WriteString(fmt.Sprintf("\n- 生成形式与页数：必须拆分为共 %d 页连贯分镜（intent=\"multi\"、kind=\"multi\"，items 长度为 %d）。每页 subject 为 40–90 字独立自洽的具体要点与场景，displayCopy 写出要呈现在画面上的醒目主标题与核心短句（不要只留空或过于简短导致看不懂）。", cnt, cnt))
			}
		case "single":
			if isStory {
				cb.WriteString("\n- 生成形式：只画 1 页最具张力的核心漫画分镜（intent=\"design\"、kind=\"single\"，items 长度为 1），提炼核心场景与出场角色可见动作（50–100 字）；items[0].layout 必须选用 SB-* 漫画分镜图型（如 SB-006、SB-003、SB-007、SB-002，除非用户已锁定图型，严禁留空或选 SC-001/SC-005/IG-*）；非纯图模式下 items[0].displayCopy **必填（30–90 字）**，包含「旁白：…」与「对白：说话人“台词”」，严禁把整篇长文原封不动塞进 subject 或把 displayCopy 留空。")
			} else {
				cb.WriteString("\n- 生成形式：只画 1 张最具张力的核心名场面（intent=\"design\"、kind=\"single\"，items 长度为 1），提炼核心场景与出场角色可见动作（50–100 字），若为图文模式在 displayCopy 写简明旁白或经典台词，严禁把整篇长文原封不动塞进 subject。")
			}
		}
		if len(body.ClarifyChoices.Characters) > 0 {
			cb.WriteString("\n- 角色出镜与锁定策略（每页 items[i].characters 必须只列出该页实际出镜的角色全名，未出镜页填 []；每页 items[i].subject 必须写清角色全名与简短外貌/穿搭，严禁使用她/他/两人/主角/对方/同上等裸代词）：")
			for _, ch := range body.ClarifyChoices.Characters {
				mode := strings.ToLower(strings.TrimSpace(ch.Mode))
				name := strings.TrimSpace(ch.Name)
				if name == "" {
					continue
				}
				app := strings.TrimSpace(ch.Appearance)
				switch mode {
				case "reuse", "cast":
					if app != "" {
						cb.WriteString(fmt.Sprintf("\n  · 角色「%s」：使用定妆参考图锁脸（外形设定：%s）", name, app))
					} else {
						cb.WriteString(fmt.Sprintf("\n  · 角色「%s」：使用定妆参考图锁脸", name))
					}
				case "text":
					if app != "" {
						cb.WriteString(fmt.Sprintf("\n  · 角色「%s」：纯文字锁定外形（每页出镜时必须完整保持该外形：%s）", name, app))
					} else {
						cb.WriteString(fmt.Sprintf("\n  · 角色「%s」：纯文字锁定外形", name))
					}
				case "none":
					cb.WriteString(fmt.Sprintf("\n  · 角色「%s」：不出镜（严禁出现在任何页面的 subject 或 characters 中）", name))
				}
			}
		}
		switch strings.ToLower(strings.TrimSpace(body.ClarifyChoices.StyleCompliance)) {
		case "strict":
			cb.WriteString("\n- 画风排版策略：严格遵循当前画风的极简/实景约束，严禁强行分配 IG-* 信息图卡片版式或额外 C-* 主题色，items[].layout 留空 \"\"，common.colors 留空 []。")
		case "cards":
			cb.WriteString("\n- 画风排版策略：用户明确允许在当前画风下叠加结构化信息卡片排版（可按需搭配合适的信息卡片图型）。")
		}
		if len(body.ClarifyChoices.KeyFacts) > 0 {
			cb.WriteString("\n- 用户已核对的核心事实（严禁篡改数字、型号或反转极性）：" + strings.Join(body.ClarifyChoices.KeyFacts, "；"))
		}
		if note := strings.TrimSpace(body.ClarifyChoices.CustomNote); note != "" {
			cb.WriteString("\n- 用户补充说明：" + note)
		}
		userContent += cb.String()
	}
	if body.TargetCount >= 2 {
		colorGuidance := "主题色开关已关闭，common.colors 必须保持 []。"
		if strictCustomStyle {
			colorGuidance = "用户当前锁定了实景/极简类自定义画风且未锁定主题色，请保持 common.colors 为 []，不要强行叠加额外主题色。"
		} else if !skipColor {
			if len(body.Selected.Colors) > 0 {
				colorGuidance = "用户已锁定主题色 " + strings.Join(body.Selected.Colors, "+") + "，common.colors 必须严格沿用。"
			} else {
				colorGuidance = "用户未锁定主题色，请务必从上方主题色目录中挑选 1 个最契合选题氛围的主题色编号填入 common.colors。"
			}
		}
		styleGuidance := "用户未锁定画风，请从上方画风目录挑选最契合选题调性的画风编号填入 common.style1。"
		if strings.TrimSpace(body.Selected.Style1) != "" {
			styleGuidance = "用户已锁定画风 " + strings.TrimSpace(body.Selected.Style1) + "，common.style1 必须严格沿用。"
		}
		if isStory {
			storyLayoutGuidance := "用户未锁定图型，这是连载故事/漫剧分镜，每一页（含第 1 页）都**必须**选用 SB-* 漫画分镜图型（如 SB-006、SB-003、SB-007、SB-002、SB-004、SB-008 等），严禁留空 \"\"、严禁使用 SC-001 封面海报、SC-005 留白思考卡或 IG-* 干货信息图卡！"
			if strings.TrimSpace(body.Selected.Layout) != "" {
				storyLayoutGuidance = "用户已锁定图型 " + strings.TrimSpace(body.Selected.Layout) + "，所有页的 items[].layout 必须统一填为该图型编号。"
			}
			userContent += fmt.Sprintf("\n【连载故事/漫剧分镜页数与画面文字规范】请将上述故事按剧情推进拆分为共 %d 页连贯分镜（必须设 intent=\"multi\"、kind=\"multi\"，items 长度严格为 %d）：\n1. 所有页（含第 1 页）均设 role=\"body\"，第 1 页直接从故事第一幕开画，严禁画纯标题封面页。\n2. 每页的 items[].subject 只写给画师看的纯视觉画面描述（40–90 字：具体时间地点、出场角色全名+外貌穿搭、可见动作表情、关键道具与冲突瞬间，不要写成 1. 2. 3. 干货条列）。\n3. 每页的 items[].displayCopy **必须填写完整可读的画面叙事文字（30–90 字，绝不能只写一个简短小标题！）**，使用两行清晰格式让读者光看图就能完全看懂剧情：\n   旁白：<1~2句简明剧情解说，交代本幕发生了什么>\n   对白：<摘录原文最有冲击力的1~2句角色台词/内心独白/系统提示，标明说话人，如 岳重：“这是怎么回事？” / 系统：“新手木棒·攻击0-5”>\n4. 视觉配方要求：\n- 画风：%s\n- 图型：%s\n- 主题色：%s", body.TargetCount, body.TargetCount, styleGuidance, storyLayoutGuidance, colorGuidance)
		} else {
			layoutGuidance := "用户未锁定图型，请结合每页定位从上方图型目录中为每页搭配合适的排版图型编号填入 items[].layout：第 1 页 cover（封面）适合吸睛封面型（如 SC-008/SC-023/SC-001/SC-014）；中间页 body（干货分卡）与尾页 summary（总结/收藏清单卡）只要包含多条要点或清单，必须选用支持多要点信息展示的图型（如 IG-007 粗体标题标签小图卡、IG-003 多行左文右图信息图、IG-008 多路径流程步骤图、SC-010 上下双格标题列表卡、SC-014 留白驱动主视觉信息卡、SC-020 一大一组非对称信息卡、IG-032 手绘编辑式知识信息图），严禁为多要点内容页或清单总结页分配 SC-016/SC-008/SC-001/SC-002/SC-024 等极简单句封面图型！"
			if strings.TrimSpace(body.Selected.Layout) != "" {
				layoutGuidance = "用户已锁定图型 " + strings.TrimSpace(body.Selected.Layout) + "，所有页的 items[].layout 必须统一填为该图型编号。"
			} else if strictCustomStyle {
				layoutGuidance = "用户当前锁定了实景/极简类自定义画风且未锁定图型：请将 items[].layout 留空 \"\"，严禁强行套用 IG-* 多点信息卡片或贴纸类版式。"
			}
			userContent += fmt.Sprintf("\n【指定小红书套图页数与视觉配方】用户开启了小红书成套图文模式，请务必将上述选题拆分为共 %d 页连贯的分镜大纲（必须设 intent=\"multi\"、kind=\"multi\"，items 数组长度严格为 %d）：第 1 页 role=\"cover\"（吸睛封面主标题），中间页 role=\"body\"（核心干货要点分卡），第 %d 页 role=\"summary\"（一图流总结或互动收藏卡）。其中每页的 displayCopy 写清晰醒目的画面主标题或核心金句（10–28 字），而 body / summary 页的 subject 请用 3~4 条清晰精炼的短分点（如「1. …；2. …；3. …」）写出该页要呈现在画面中的全部核心要点，方便生图模型逐条完整绘制入图不丢文案。视觉配方要求：\n- 画风：%s\n- 图型：%s\n- 主题色：%s", body.TargetCount, body.TargetCount, body.TargetCount, styleGuidance, layoutGuidance, colorGuidance)
		}
	} else if isStory {
		storyLayoutGuidance := "用户未锁定图型，必须为每一页分配 SB-* 漫画分镜图型（如 SB-006、SB-003、SB-007、SB-002、SB-004），严禁留空 \"\"、严禁使用 SC-001/SC-005/IG-*！"
		if strings.TrimSpace(body.Selected.Layout) != "" {
			storyLayoutGuidance = "用户已锁定图型 " + strings.TrimSpace(body.Selected.Layout) + "，必须沿用该图型编号。"
		}
		userContent += fmt.Sprintf("\n【故事/漫画分镜画面与文字规范】上述内容属于故事/剧本/漫画分镜，禁止按纯干货海报或 preserve_input 原文塌缩处理：\n1. 每页 items[].subject 只写给画师看的纯视觉画面描述（40–90 字：具体时间地点、出场角色全名+外貌穿搭、可见动作神态与关键道具）。\n2. 非纯图模式下，每页 items[].displayCopy **必须填写完整可读的画面叙事文字（30–90 字）**，使用清晰两行格式：\n   旁白：<1~2句剧情推进解说>\n   对白：<1~2句最有冲击力的角色台词，标明说话人，如 陈默：“别信警察，我不是自杀……”>\n3. 图型要求：%s", storyLayoutGuidance)
	}
	msgs = append(msgs, providers.ChatMessage{Role: "user", Content: userContent})
	return msgs
}

func buildChatPlanMessagesWithRefsAndAssets(p *resources.Pack, snap communityCatalogSnapshot, body chatPlanRequest, dataURLs []string, assetChars []chatPlanAssetCharEntry) []providers.ChatMessage {
	msgs := buildChatPlanMessagesWithAssets(p, snap, body, assetChars)
	if len(dataURLs) == 0 || len(msgs) == 0 {
		return msgs
	}
	lastIdx := len(msgs) - 1
	baseText, _ := msgs[lastIdx].Content.(string)
	baseText += "\n\n【用户挂载了参考实拍图】请仔细观察所附参考图中的真实主体（如产品形态色彩、人物穿搭造型、美食或空间陈设细节），在规划分页主题（items[].subject）与标题时自然呼应图中的真实细节，使大纲与实拍图紧密契合。"
	parts := make([]any, 0, 1+len(dataURLs))
	parts = append(parts, map[string]any{"type": "text", "text": baseText})
	for _, du := range dataURLs {
		parts = append(parts, map[string]any{
			"type":      "image_url",
			"image_url": map[string]any{"url": du},
		})
	}
	msgs[lastIdx].Content = parts
	return msgs
}

func providerModelSupportsVision(tp settings.Provider, modelID string) bool {
	for _, m := range tp.Models {
		if m.ID == modelID {
			if m.CanVision || m.Kind == "vision" {
				return true
			}
			break
		}
	}
	return providers.LooksVision(modelID)
}

func encodePlanRefThumbnails(refPaths []string) (dataURLs []string, localPaths []string) {
	return encodeRefThumbnails(refPaths, maxRemixImages, 768, 78)
}

func encodeRefThumbnails(refPaths []string, maxCount, maxEdge, quality int) (dataURLs []string, localPaths []string) {
	urls, paths, _ := encodeRefThumbnailsDetailed(refPaths, maxCount, maxEdge, quality)
	return urls, paths
}

func encodeRefThumbnailsDetailed(refPaths []string, maxCount, maxEdge, quality int) (dataURLs []string, localPaths []string, errs []string) {
	if len(refPaths) == 0 || maxCount <= 0 {
		return nil, nil, nil
	}
	if maxEdge <= 0 {
		maxEdge = 768
	}
	if quality <= 0 || quality > 100 {
		quality = 80
	}
	seen := map[string]bool{}
	for idx, raw := range refPaths {
		if len(dataURLs) >= maxCount {
			break
		}
		p := normalizeLocalRef(raw)
		if p == "" {
			errs = append(errs, fmt.Sprintf("第 %d 张图片路径为空", idx+1))
			continue
		}
		clean := filepath.Clean(p)
		key := strings.ToLower(clean)
		if seen[key] {
			continue
		}
		seen[key] = true
		label := firstStr(filepath.Base(clean), fmt.Sprintf("第 %d 张图片", idx+1))
		b, err := os.ReadFile(clean)
		if err != nil {
			errs = append(errs, fmt.Sprintf("「%s」不存在或无法读取", label))
			continue
		}
		if len(b) == 0 {
			errs = append(errs, fmt.Sprintf("「%s」文件内容为空", label))
			continue
		}
		absPath := clean
		if abs, aErr := filepath.Abs(clean); aErr == nil {
			absPath = abs
		}
		if src, _, dErr := image.Decode(bytes.NewReader(b)); dErr == nil {
			bd := src.Bounds()
			sw, sh := bd.Dx(), bd.Dy()
			if sw > maxEdge || sh > maxEdge {
				if sw >= sh {
					sh = max(1, sh*maxEdge/sw)
					sw = maxEdge
				} else {
					sw = max(1, sw*maxEdge/sh)
					sh = maxEdge
				}
			}
			dst := image.NewRGBA(image.Rect(0, 0, sw, sh))
			draw.CatmullRom.Scale(dst, dst.Bounds(), src, bd, draw.Over, nil)
			var out bytes.Buffer
			if jpeg.Encode(&out, dst, &jpeg.Options{Quality: quality}) == nil {
				dataURLs = append(dataURLs, "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString(out.Bytes()))
				localPaths = append(localPaths, absPath)
				continue
			}
		}
		mime := "image/png"
		ext := strings.ToLower(filepath.Ext(clean))
		switch ext {
		case ".jpg", ".jpeg":
			mime = "image/jpeg"
		case ".webp":
			mime = "image/webp"
		case ".png", ".gif":
			if ext == ".gif" {
				mime = "image/gif"
			}
		default:
			errs = append(errs, fmt.Sprintf("「%s」格式暂不支持直接识图（请转为 JPG/PNG/WebP）", label))
			continue
		}
		if len(b) <= 2<<20 {
			dataURLs = append(dataURLs, "data:"+mime+";base64,"+base64.StdEncoding.EncodeToString(b))
			localPaths = append(localPaths, absPath)
		} else {
			errs = append(errs, fmt.Sprintf("「%s」图片数据异常或超过 2MB 且无法重编码", label))
		}
	}
	return dataURLs, localPaths, errs
}

type chatPlanParseOptions struct {
	AllowClarify          bool
	AssetChars            []chatPlanAssetCharEntry
	RealisticMinimalStyle bool
	RealisticStyleObj     resources.Style
	ClarifyChoices        *chatPlanClarifyChoices
	TargetCount           int
	OrigMsg               string
}

type chatPlanFinalizeContext struct {
	AssetChars     []chatPlanAssetCharEntry
	ClarifyChoices *chatPlanClarifyChoices
	AllowClarify   bool
}

func normalizeClarifyCharacterMode(raw string, matched *chatPlanMatchedCharacter) string {
	m := strings.ToLower(strings.TrimSpace(raw))
	switch m {
	case "reuse", "cast", "text", "none":
	default:
		m = ""
	}
	if matched != nil && matched.HasImage {
		if m == "" || m == "cast" {
			return "reuse"
		}
		return m
	}
	if matched != nil && !matched.HasImage {
		if m == "" || m == "reuse" {
			return "text"
		}
		return m
	}
	if m == "" || m == "reuse" {
		return "text"
	}
	return m
}

var (
	reClarifyPriceParen = regexp.MustCompile(`(?i)[（(][^）)\n]*(?:[¥￥]\s*\d|\d+(?:\.\d+)?\s*(?:元|块钱|积分|点数)|扣费|收费|计费|费用|价格)[^）)\n]*[）)]`)
	reClarifyPriceAmt   = regexp.MustCompile(`(?i)(?:大约|预计|大概|仅需|需要|每张|单张|约|需|共)?\s*(?:[¥￥]\s*\d+(?:\.\d+)?(?:\s*元)?|\d+(?:\.\d+)?\s*(?:元|块钱|积分|点数))(?:\s*[/／]\s*(?:张|次|个))?`)
	reClarifyFeeTerm    = regexp.MustCompile(`(?:不?扣费|免费额度|需?收费|额外计费|计费标准|参考价格|[¥￥]|积分)`)
	reClarifyDupPunct   = regexp.MustCompile(`([，,、；;])\s*[，,、；;]+`)
	reClarifySpacePunct = regexp.MustCompile(`\s+([，,。；;！!？?])`)
)

// scrubClarifyPriceText deterministically removes any hallucinated currency,
// yuan, credit, or billing phrasing from clarify cards and replies (#970).
func scrubClarifyPriceText(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = reClarifyPriceParen.ReplaceAllString(s, "")
	s = reClarifyPriceAmt.ReplaceAllString(s, "")
	s = reClarifyFeeTerm.ReplaceAllString(s, "")
	s = reClarifySpacePunct.ReplaceAllString(s, "$1")
	s = reClarifyDupPunct.ReplaceAllString(s, "$1")
	s = strings.TrimSpace(strings.TrimLeft(s, "，,、；; "))
	s = strings.TrimSpace(strings.TrimRight(s, "，,、；; "))
	return s
}

func scrubClarifyStringSlice(list []string, maxLen int) []string {
	cleaned := cleanStringList(list, maxLen)
	if len(cleaned) == 0 {
		return nil
	}
	out := make([]string, 0, len(cleaned))
	for _, item := range cleaned {
		if s := scrubClarifyPriceText(item); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func enrichClarifyPayload(cl *chatPlanClarify, opts chatPlanParseOptions, sel chatPlanSelected) {
	if cl == nil {
		return
	}
	cl.Summary = scrubClarifyPriceText(cl.Summary)
	cl.ASRFixes = scrubClarifyStringSlice(cl.ASRFixes, 16)
	cl.KeyFacts = scrubClarifyStringSlice(cl.KeyFacts, 16)
	if len(cl.Characters) > 0 {
		outChars := make([]chatPlanClarifyCharacter, 0, len(cl.Characters))
		seenName := map[string]bool{}
		for i, ch := range cl.Characters {
			name := strings.TrimSpace(ch.Name)
			if name == "" {
				continue
			}
			key := strings.ToLower(name)
			if seenName[key] {
				continue
			}
			seenName[key] = true
			ch.Name = name
			ch.RoleHint = scrubClarifyPriceText(ch.RoleHint)
			imp := strings.ToLower(strings.TrimSpace(ch.Importance))
			if imp != "lead" && imp != "minor" {
				if i == 0 {
					imp = "lead"
				} else {
					imp = "minor"
				}
			}
			ch.Importance = imp
			hintCharID := ""
			if ch.Matched != nil {
				hintCharID = strings.TrimSpace(ch.Matched.CharID)
			}
			// Always match deterministically from local AssetKit index so refPath/kitId/charId/hasImage are exact (#970).
			if matched := matchAssetCharacterFromIndex(name, hintCharID, opts.AssetChars); matched != nil {
				ch.Matched = matched
				if strings.TrimSpace(ch.SuggestedAppearance) == "" && strings.TrimSpace(matched.Appearance) != "" {
					ch.SuggestedAppearance = matched.Appearance
				}
			} else {
				ch.Matched = nil
			}
			ch.SuggestedAppearance = scrubClarifyPriceText(ch.SuggestedAppearance)
			ch.DefaultMode = normalizeClarifyCharacterMode(ch.DefaultMode, ch.Matched)
			outChars = append(outChars, ch)
		}
		cl.Characters = outChars
	}
	if cl.OutputPlan != nil {
		op := cl.OutputPlan
		dm := strings.ToLower(strings.TrimSpace(op.DefaultMode))
		if dm != "single" {
			dm = "multi"
		}
		op.DefaultMode = dm
		recDef, recCounts := suggestPageCountsForText(opts.OrigMsg)
		if op.DefaultCount < 2 || op.DefaultCount > 30 {
			op.DefaultCount = recDef
		}
		op.MultiLabel = firstStr(scrubClarifyPriceText(op.MultiLabel), "拆成多页分镜（推荐）")
		op.SingleLabel = firstStr(scrubClarifyPriceText(op.SingleLabel), "只画 1 张核心画面")
		var cleanCounts []int
		seenCnt := map[int]bool{}
		maxCnt := 0
		for _, c := range op.Counts {
			if c >= 2 && c <= 30 && !seenCnt[c] {
				seenCnt[c] = true
				cleanCounts = append(cleanCounts, c)
				if c > maxCnt {
					maxCnt = c
				}
			}
		}
		// Guard against stingy 4/6/8 defaults on long 1500+ char stories/novels (#970).
		if len(cleanCounts) == 0 || (len([]rune(strings.TrimSpace(opts.OrigMsg))) >= 1500 && maxCnt < recDef) {
			cleanCounts = recCounts
			if op.DefaultCount < recCounts[0] {
				op.DefaultCount = recDef
			}
		}
		if !seenCnt[op.DefaultCount] && op.DefaultCount >= 2 && op.DefaultCount <= 30 {
			found := false
			for _, c := range cleanCounts {
				if c == op.DefaultCount {
					found = true
					break
				}
			}
			if !found {
				cleanCounts = append(cleanCounts, op.DefaultCount)
				sort.Ints(cleanCounts)
			}
		}
		op.Counts = cleanCounts
	}
	if cl.StyleConflict == nil && opts.RealisticMinimalStyle && !looksLikeNarrativeStory(opts.OrigMsg) && sel.Layout == "" && len(sel.Colors) == 0 && opts.TargetCount >= 2 {
		stName := firstStr(opts.RealisticStyleObj.NameZh, opts.RealisticStyleObj.GenerationName, opts.RealisticStyleObj.Number)
		cl.StyleConflict = &chatPlanStyleConflict{
			StyleID:       opts.RealisticStyleObj.Number,
			StyleName:     stName,
			Reason:        fmt.Sprintf("当前所选画风「%s」偏向极简实景风格，是否严格保持纯粹画面，还是允许叠加多要点信息卡片？", stName),
			StrictLabel:   "严格保持极简实景",
			CardsLabel:    "允许叠加信息卡片",
			DefaultChoice: "strict",
		}
	} else if cl.StyleConflict != nil {
		cl.StyleConflict.StyleID = firstStr(strings.TrimSpace(cl.StyleConflict.StyleID), opts.RealisticStyleObj.Number)
		cl.StyleConflict.StyleName = firstStr(strings.TrimSpace(cl.StyleConflict.StyleName), opts.RealisticStyleObj.NameZh, opts.RealisticStyleObj.GenerationName)
		cl.StyleConflict.Reason = scrubClarifyPriceText(cl.StyleConflict.Reason)
		cl.StyleConflict.StrictLabel = firstStr(scrubClarifyPriceText(cl.StyleConflict.StrictLabel), "严格保持极简实景")
		cl.StyleConflict.CardsLabel = firstStr(scrubClarifyPriceText(cl.StyleConflict.CardsLabel), "允许叠加信息卡片")
		dc := strings.ToLower(strings.TrimSpace(cl.StyleConflict.DefaultChoice))
		if dc != "cards" {
			dc = "strict"
		}
		cl.StyleConflict.DefaultChoice = dc
	}
}

func buildCharacterAnchorsFromChoices(choices *chatPlanClarifyChoices, assetChars []chatPlanAssetCharEntry) ([]chatPlanCharacterAnchor, map[string]bool) {
	if choices == nil || len(choices.Characters) == 0 {
		return nil, nil
	}
	excluded := map[string]bool{}
	anchors := make([]chatPlanCharacterAnchor, 0, len(choices.Characters))
	seen := map[string]bool{}
	for _, ch := range choices.Characters {
		name := strings.TrimSpace(ch.Name)
		if name == "" {
			continue
		}
		mode := strings.ToLower(strings.TrimSpace(ch.Mode))
		if mode == "none" {
			excluded[strings.ToLower(name)] = true
			continue
		}
		switch mode {
		case "reuse", "cast", "text":
		default:
			if strings.TrimSpace(ch.RefPath) != "" {
				mode = "reuse"
			} else {
				mode = "text"
			}
		}
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		anchor := chatPlanCharacterAnchor{
			Name:       name,
			Mode:       mode,
			KitID:      strings.TrimSpace(ch.KitID),
			CharID:     strings.TrimSpace(ch.CharID),
			RefPath:    strings.TrimSpace(ch.RefPath),
			Appearance: strings.TrimSpace(ch.Appearance),
		}
		if matched := matchAssetCharacterFromIndex(name, anchor.CharID, assetChars); matched != nil {
			if anchor.KitID == "" {
				anchor.KitID = matched.KitID
			}
			if anchor.CharID == "" {
				anchor.CharID = matched.CharID
			}
			if anchor.RefPath == "" && mode == "reuse" && matched.HasImage {
				anchor.RefPath = matched.RefPath
			}
			if anchor.Appearance == "" {
				anchor.Appearance = matched.Appearance
			}
		}
		if mode == "reuse" && anchor.RefPath == "" {
			anchor.Mode = "text"
		}
		anchors = append(anchors, anchor)
	}
	return anchors, excluded
}

func parseAndNormalizeChatPlan(raw json.RawMessage, p *resources.Pack, sel chatPlanSelected, source string) (*chatPlanResponse, error) {
	return parseAndNormalizeChatPlanWithOptions(raw, p, sel, source, chatPlanParseOptions{})
}

func parseAndNormalizeChatPlanWithOptions(raw json.RawMessage, p *resources.Pack, sel chatPlanSelected, source string, opts chatPlanParseOptions) (*chatPlanResponse, error) {
	type rawStyleConflict struct {
		StyleID       string `json:"styleId"`
		StyleCode     string `json:"styleCode"`
		StyleName     string `json:"styleName"`
		Reason        string `json:"reason"`
		Message       string `json:"message"`
		StrictLabel   string `json:"strictLabel"`
		CardsLabel    string `json:"cardsLabel"`
		DefaultChoice string `json:"defaultChoice"`
		DefaultMode   string `json:"defaultMode"`
	}
	type rawClarifyPayload struct {
		Summary       string                     `json:"summary"`
		OutputPlan    *chatPlanClarifyOutputPlan `json:"outputPlan"`
		ASRFixes      []string                   `json:"asrFixes"`
		KeyFacts      []string                   `json:"keyFacts"`
		StyleConflict *rawStyleConflict          `json:"styleConflict"`
		Characters    []chatPlanClarifyCharacter `json:"characters"`
	}
	type rawCharacterAnchor struct {
		Name         string `json:"name"`
		Mode         string `json:"mode"`
		KitID        string `json:"kitId"`
		CharID       string `json:"charId"`
		AssetID      string `json:"assetId"`
		RefPath      string `json:"refPath"`
		ImageURL     string `json:"imageUrl"`
		Appearance   string `json:"appearance"`
		NeedsCasting bool   `json:"needsCasting"`
	}
	var parsed struct {
		OK               bool                 `json:"ok"`
		Source           string               `json:"source"`
		Status           string               `json:"status"`
		Intent           string               `json:"intent"`
		DesignRequest    *bool                `json:"designRequest"`
		StyleLocked      bool                 `json:"styleLocked"`
		Kind             string               `json:"kind"`
		SeriesTitle      string               `json:"seriesTitle"`
		Reply            string               `json:"reply"`
		Clarify          *rawClarifyPayload   `json:"clarify"`
		CharacterAnchors []rawCharacterAnchor `json:"characterAnchors"`
		Common           struct {
			Style1                  string   `json:"style1"`
			Style1Name              string   `json:"style1Name"`
			Style2                  string   `json:"style2"`
			Style2Name              string   `json:"style2Name"`
			Mode                    string   `json:"mode"`
			Ratio                   string   `json:"ratio"`
			Colors                  []string `json:"colors"`
			Color                   string   `json:"color"`
			ColorNames              []string `json:"colorNames"`
			Tones                   []string `json:"tones"`
			Tone                    string   `json:"tone"`
			Moods                   []string `json:"moods"`
			Mood                    string   `json:"mood"`
			Whitespace              string   `json:"whitespace"`
			Audience                string   `json:"audience"`
			BusinessScene           string   `json:"businessScene"`
			SeriesTitle             string   `json:"seriesTitle"`
			StoryMode               bool     `json:"storyMode"`
			DisableCoverAnchor      bool     `json:"disableCoverAnchor"`
			SuppressMultiPointCards bool     `json:"suppressMultiPointCards"`
		} `json:"common"`
		Items []struct {
			Index       int      `json:"index"`
			Role        string   `json:"role"`
			Title       string   `json:"title"`
			Subject     string   `json:"subject"`
			Theme       string   `json:"theme"`
			Prompt      string   `json:"prompt"`
			DisplayCopy string   `json:"displayCopy"`
			Text        string   `json:"text"`
			Layout      string   `json:"layout"`
			LayoutName  string   `json:"layoutName"`
			Ratio       string   `json:"ratio"`
			Mood        string   `json:"mood"`
			Characters  []string `json:"characters"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	var normClarify *chatPlanClarify
	if parsed.Clarify != nil {
		normClarify = &chatPlanClarify{
			Summary:    parsed.Clarify.Summary,
			OutputPlan: parsed.Clarify.OutputPlan,
			ASRFixes:   parsed.Clarify.ASRFixes,
			KeyFacts:   parsed.Clarify.KeyFacts,
			Characters: parsed.Clarify.Characters,
		}
		if sc := parsed.Clarify.StyleConflict; sc != nil {
			normClarify.StyleConflict = &chatPlanStyleConflict{
				StyleID:       firstStr(sc.StyleID, sc.StyleCode),
				StyleName:     sc.StyleName,
				Reason:        firstStr(sc.Reason, sc.Message),
				StrictLabel:   sc.StrictLabel,
				CardsLabel:    sc.CardsLabel,
				DefaultChoice: firstStr(sc.DefaultChoice, sc.DefaultMode),
			}
		}
	}
	var normAnchors []chatPlanCharacterAnchor
	for _, ra := range parsed.CharacterAnchors {
		name := strings.TrimSpace(ra.Name)
		if name == "" {
			continue
		}
		refPath := firstStr(strings.TrimSpace(ra.RefPath), strings.TrimSpace(ra.ImageURL))
		mode := strings.ToLower(strings.TrimSpace(ra.Mode))
		if mode != "reuse" && mode != "cast" && mode != "text" {
			if refPath != "" {
				mode = "reuse"
			} else if ra.NeedsCasting {
				mode = "cast"
			} else {
				mode = "text"
			}
		}
		normAnchors = append(normAnchors, chatPlanCharacterAnchor{
			Name:       name,
			Mode:       mode,
			KitID:      strings.TrimSpace(ra.KitID),
			CharID:     firstStr(strings.TrimSpace(ra.CharID), strings.TrimSpace(ra.AssetID)),
			RefPath:    refPath,
			Appearance: strings.TrimSpace(ra.Appearance),
		})
	}
	status := strings.ToLower(strings.TrimSpace(parsed.Status))
	isClarify := opts.AllowClarify && status == "clarify" && normClarify != nil
	if !isClarify && len(parsed.Items) == 0 {
		return nil, bad("规划未返回任何画面条目")
	}
	colors := parsed.Common.Colors
	if len(colors) == 0 && strings.TrimSpace(parsed.Common.Color) != "" {
		colors = []string{strings.TrimSpace(parsed.Common.Color)}
	}
	tones := parsed.Common.Tones
	if len(tones) == 0 && strings.TrimSpace(parsed.Common.Tone) != "" {
		tones = []string{strings.TrimSpace(parsed.Common.Tone)}
	}
	moods := parsed.Common.Moods
	if len(moods) == 0 && strings.TrimSpace(parsed.Common.Mood) != "" {
		moods = []string{strings.TrimSpace(parsed.Common.Mood)}
	}
	parsedIntent := strings.ToLower(strings.TrimSpace(parsed.Intent))
	if parsedIntent == "" && parsed.DesignRequest != nil {
		if *parsed.DesignRequest {
			parsedIntent = "design"
		} else {
			parsedIntent = "preserve_input"
		}
	}
	seriesTitle := firstStr(strings.TrimSpace(parsed.SeriesTitle), strings.TrimSpace(parsed.Common.SeriesTitle))
	resp := &chatPlanResponse{
		OK:               true,
		Source:           source,
		Status:           "ready",
		Intent:           parsedIntent,
		Kind:             parsed.Kind,
		SeriesTitle:      seriesTitle,
		Reply:            strings.TrimSpace(parsed.Reply),
		CharacterAnchors: normAnchors,
		Common: chatPlanCommon{
			Style1:                  strings.TrimSpace(parsed.Common.Style1),
			Style1Name:              strings.TrimSpace(parsed.Common.Style1Name),
			Style2:                  strings.TrimSpace(parsed.Common.Style2),
			Style2Name:              strings.TrimSpace(parsed.Common.Style2Name),
			Mode:                    strings.TrimSpace(parsed.Common.Mode),
			ModeOverride:            false,
			Ratio:                   strings.TrimSpace(parsed.Common.Ratio),
			Colors:                  colors,
			ColorNames:              parsed.Common.ColorNames,
			Tones:                   tones,
			Moods:                   moods,
			Whitespace:              strings.TrimSpace(parsed.Common.Whitespace),
			Audience:                strings.TrimSpace(parsed.Common.Audience),
			BusinessScene:           strings.TrimSpace(parsed.Common.BusinessScene),
			SeriesTitle:             seriesTitle,
			StoryMode:               parsed.Common.StoryMode,
			DisableCoverAnchor:      parsed.Common.DisableCoverAnchor,
			SuppressMultiPointCards: parsed.Common.SuppressMultiPointCards,
		},
	}
	if isClarify {
		resp.Status = "clarify"
		resp.Clarify = normClarify
		resp.Reply = scrubClarifyPriceText(resp.Reply)
		enrichClarifyPayload(resp.Clarify, opts, sel)
		resp.Items = []chatPlanItem{}
		finalizeChatPlanWithContext(resp, p, communityCatalogSnapshot{}, sel, opts.OrigMsg, chatPlanFinalizeContext{
			AssetChars:     opts.AssetChars,
			ClarifyChoices: opts.ClarifyChoices,
			AllowClarify:   true,
		})
		return resp, nil
	}
	for i, it := range parsed.Items {
		if i >= 30 {
			break
		}
		subj := firstStr(trimOuterBlankLines(it.Subject), trimOuterBlankLines(it.Theme), trimOuterBlankLines(it.Prompt))
		if subj == "" {
			continue
		}
		resp.Items = append(resp.Items, chatPlanItem{
			Index:       len(resp.Items) + 1,
			Role:        strings.ToLower(strings.TrimSpace(it.Role)),
			Title:       firstStr(strings.TrimSpace(it.Title), fmt.Sprintf("图 %d", len(resp.Items)+1)),
			Subject:     subj,
			DisplayCopy: firstStr(trimOuterBlankLines(it.DisplayCopy), trimOuterBlankLines(it.Text)),
			Layout:      strings.TrimSpace(it.Layout),
			LayoutName:  strings.TrimSpace(it.LayoutName),
			Ratio:       strings.TrimSpace(it.Ratio),
			Mood:        strings.TrimSpace(it.Mood),
			Characters:  cleanStringList(it.Characters, 8),
		})
	}
	if len(resp.Items) == 0 {
		return nil, bad("规划未包含有效画面描述")
	}
	finalizeChatPlanWithContext(resp, p, communityCatalogSnapshot{}, sel, opts.OrigMsg, chatPlanFinalizeContext{
		AssetChars:     opts.AssetChars,
		ClarifyChoices: opts.ClarifyChoices,
		AllowClarify:   opts.AllowClarify,
	})
	return resp, nil
}

func finalizeChatPlan(resp *chatPlanResponse, p *resources.Pack, sel chatPlanSelected, origMsg string) {
	finalizeChatPlanWithOverrides(resp, p, communityCatalogSnapshot{}, sel, origMsg)
}

func finalizeChatPlanWithOverrides(resp *chatPlanResponse, p *resources.Pack, snap communityCatalogSnapshot, sel chatPlanSelected, origMsg string) {
	finalizeChatPlanWithContext(resp, p, snap, sel, origMsg, chatPlanFinalizeContext{})
}

func finalizeChatPlanWithContext(resp *chatPlanResponse, p *resources.Pack, snap communityCatalogSnapshot, sel chatPlanSelected, origMsg string, fctx chatPlanFinalizeContext) {
	resp.OK = true
	resp.StyleLocked = sel.Style1 != ""
	if resp.Status == "clarify" && resp.Clarify != nil && fctx.AllowClarify && fctx.ClarifyChoices == nil {
		resp.Status = "clarify"
	} else {
		resp.Status = "ready"
		resp.Clarify = nil
	}

	// Resolve style1 (locked by user if provided). Online exclusive overrides win over bundled pack (#211).
	hintText := strings.TrimSpace(origMsg)
	if hintText == "" && len(resp.Items) > 0 {
		hintText = strings.TrimSpace(resp.Items[0].Subject)
	}
	style1 := sel.Style1
	if style1 == "" {
		style1 = resp.Common.Style1
	}
	var resolvedStyle1 resources.Style
	hasResolvedStyle1 := false
	if st, ok := resolveStyleFromSnapshot(p, snap, style1); ok {
		// If the user did NOT lock a style, never auto-assign a locked paid exclusive/community style.
		if sel.Style1 == "" && (st.PromptHidden || st.SiteModelOnly || st.Source == "exclusive" || st.Source == "community") && !st.Unlocked && !st.IsMine {
			defStyle := pickContentMatchedChatStyle(p, snap, hintText)
			resp.Common.Style1 = defStyle.Number
			resp.Common.Style1Name = firstStr(defStyle.NameZh, defStyle.GenerationName, defStyle.Number)
			resolvedStyle1, hasResolvedStyle1 = defStyle, true
		} else {
			resp.Common.Style1 = st.Number
			resp.Common.Style1Name = firstStr(st.NameZh, st.GenerationName, st.Number)
			resolvedStyle1, hasResolvedStyle1 = st, true
		}
	} else if looksLikeProtectedCode(style1) {
		// Preserve community/exclusive protected style codes that live outside the local pack (#207).
		code := strings.ToUpper(strings.TrimSpace(style1))
		resp.Common.Style1 = code
		resp.Common.Style1Name = firstStr(resp.Common.Style1Name, code)
	} else {
		defStyle := pickContentMatchedChatStyle(p, snap, hintText)
		resp.Common.Style1 = defStyle.Number
		resp.Common.Style1Name = firstStr(defStyle.NameZh, defStyle.GenerationName, defStyle.Number)
		resolvedStyle1, hasResolvedStyle1 = defStyle, true
	}

	// Resolve style2.
	style2 := sel.Style2
	if style2 == "" && !resp.StyleLocked {
		style2 = resp.Common.Style2
	}
	var resolvedStyle2 resources.Style
	hasResolvedStyle2 := false
	if style2 != "" {
		if st2, ok := resolveStyleFromSnapshot(p, snap, style2); ok {
			resp.Common.Style2 = st2.Number
			resp.Common.Style2Name = firstStr(st2.NameZh, st2.GenerationName, st2.Number)
			resolvedStyle2, hasResolvedStyle2 = st2, true
		} else if looksLikeProtectedCode(style2) {
			code := strings.ToUpper(strings.TrimSpace(style2))
			resp.Common.Style2 = code
			resp.Common.Style2Name = firstStr(resp.Common.Style2Name, code)
		} else {
			resp.Common.Style2 = ""
			resp.Common.Style2Name = ""
		}
	} else {
		resp.Common.Style2 = ""
		resp.Common.Style2Name = ""
	}

	// Populate CharacterAnchors from ClarifyChoices when supplied (#970).
	var excludedChars map[string]bool
	if fctx.ClarifyChoices != nil {
		anchors, excl := buildCharacterAnchorsFromChoices(fctx.ClarifyChoices, fctx.AssetChars)
		resp.CharacterAnchors = anchors
		excludedChars = excl
		for _, a := range anchors {
			if (a.Mode == "reuse" || a.Mode == "cast") && strings.TrimSpace(a.RefPath) != "" {
				resp.Common.DisableCoverAnchor = true
				break
			}
		}
	}

	// Detect StoryMode (for both single-page and multi-page story/script/comic plans, #980).
	if shouldEnableStoryMode(origMsg, sel, fctx.ClarifyChoices, resp.CharacterAnchors, resp.Common.StoryMode) {
		resp.Common.StoryMode = true
	}

	// Detect realistic / minimal custom style constraints when user selected a style (#970, #980).
	// In StoryMode, NEVER set SuppressMultiPointCards=true to suppress SB-* story/comic layouts.
	realisticMinimal := (sel.Style1 != "" && hasResolvedStyle1 && isRealisticOrMinimalCustomStyle(resolvedStyle1)) ||
		(sel.Style2 != "" && hasResolvedStyle2 && isRealisticOrMinimalCustomStyle(resolvedStyle2))
	userChoseCards := fctx.ClarifyChoices != nil && strings.EqualFold(strings.TrimSpace(fctx.ClarifyChoices.StyleCompliance), "cards")
	if realisticMinimal && sel.Layout == "" && len(sel.Colors) == 0 && !userChoseCards {
		resp.Common.DisableCoverAnchor = true
		if !resp.Common.StoryMode {
			resp.Common.SuppressMultiPointCards = true
		} else {
			resp.Common.SuppressMultiPointCards = false
		}
	} else if userChoseCards || resp.Common.StoryMode {
		resp.Common.SuppressMultiPointCards = false
	}

	// Mode & Ratio.
	// Only switch graphic-text to pure-image when the user explicitly expressed no-text intent.
	// Never let an unprompted LLM "pure-image" response silently override sel.Mode=="graphic-text"
	// and wipe DisplayCopy when explicitNoText is false (#753, #980).
	selModeNorm := ""
	if sel.Mode != "" {
		selModeNorm = normalizeChatMode(sel.Mode)
	}
	explicitNoText := prompt.HasExplicitNoTextIntent(origMsg)
	if !explicitNoText && len(resp.Items) == 1 {
		explicitNoText = prompt.HasExplicitNoTextIntent(resp.Items[0].Subject)
	}
	if (selModeNorm == "" || selModeNorm == "graphic-text") && explicitNoText {
		resp.Common.Mode = "pure-image"
		resp.Common.ModeOverride = true
	} else if selModeNorm != "" {
		resp.Common.Mode = selModeNorm
		resp.Common.ModeOverride = false
	} else {
		m := normalizeChatMode(resp.Common.Mode)
		if resp.Common.StoryMode && m == "pure-image" {
			m = "graphic-text"
		}
		resp.Common.Mode = m
		resp.Common.ModeOverride = false
	}
	defaultRatio := "3:4"
	if resp.Common.Mode == "poster" && sel.Ratio == "" {
		defaultRatio = "9:16"
	}
	if sel.Ratio != "" {
		resp.Common.Ratio = normalizeChatRatio(sel.Ratio, defaultRatio)
	} else {
		resp.Common.Ratio = normalizeChatRatio(resp.Common.Ratio, defaultRatio)
	}

	// Colors.
	if sel.skipColor() || (resp.Common.SuppressMultiPointCards && len(sel.Colors) == 0) {
		resp.Common.Colors = []string{}
		resp.Common.ColorNames = []string{}
	} else {
		rawColors := sel.Colors
		if len(rawColors) == 0 {
			rawColors = resp.Common.Colors
		}
		validColors := make([]string, 0, len(rawColors))
		colorNames := make([]string, 0, len(rawColors))
		for _, cid := range rawColors {
			if c, ok := p.Color(strings.TrimSpace(cid)); ok {
				validColors = append(validColors, c.ID)
				colorNames = append(colorNames, firstStr(c.NameZh, c.ID))
			}
		}
		resp.Common.Colors = validColors
		resp.Common.ColorNames = colorNames
	}

	// User-only "More Settings" fields (tones, moods, whitespace, audience, businessScene):
	// Skill planner must NEVER auto-fill them; preserve ONLY what the user explicitly selected (#204, handraw-web#588).
	validTones := make([]string, 0, len(sel.Tones))
	for _, tid := range sel.Tones {
		if t, ok := p.Tone(strings.TrimSpace(tid)); ok {
			validTones = append(validTones, t.ID)
		}
	}
	resp.Common.Tones = validTones
	if len(sel.Moods) > 0 {
		resp.Common.Moods = append([]string{}, sel.Moods...)
	} else {
		resp.Common.Moods = []string{}
	}
	resp.Common.Whitespace = sel.Whitespace
	resp.Common.Audience = sel.Audience
	resp.Common.BusinessScene = sel.BusinessScene

	// Clean seriesTitle synced across top-level & common (#970).
	cleanTitle := cleanSeriesTitle(firstStr(resp.SeriesTitle, resp.Common.SeriesTitle), origMsg)
	if cleanTitle != "" {
		resp.SeriesTitle = cleanTitle
		resp.Common.SeriesTitle = cleanTitle
	}

	// Early exit for clarify status (items intentionally empty).
	if resp.Status == "clarify" && resp.Clarify != nil {
		if resp.Kind == "" {
			resp.Kind = "multi"
		}
		resp.Reply = scrubClarifyPriceText(resp.Reply)
		if resp.Reply == "" {
			resp.Reply = "我先帮你核对一下关键设定，确认后立刻生成完整分镜大纲。"
		}
		return
	}

	// Items normalization.
	if len(resp.Items) > 30 {
		resp.Items = resp.Items[:30]
	}
	isStorySeries := len(resp.Items) > 1 && resp.Common.StoryMode
	for i := range resp.Items {
		it := &resp.Items[i]
		it.Index = i + 1
		if len(it.Characters) > 0 {
			filtered := make([]string, 0, len(it.Characters))
			seenCh := map[string]bool{}
			for _, cn := range it.Characters {
				cn = strings.TrimSpace(cn)
				if cn == "" {
					continue
				}
				lk := strings.ToLower(cn)
				if excludedChars[lk] || seenCh[lk] {
					continue
				}
				seenCh[lk] = true
				filtered = append(filtered, cn)
			}
			it.Characters = filtered
		}
		if len(resp.Items) > 1 {
			if isStorySeries {
				// Story/comic series starts directly on Scene 1 (no cover poster page, per AGENTS.md).
				it.Role = "body"
			} else {
				switch strings.ToLower(strings.TrimSpace(it.Role)) {
				case "cover":
					it.Role = "cover"
				case "summary", "ending", "outro":
					it.Role = "summary"
				case "body", "content":
					it.Role = "body"
				default:
					if i == 0 {
						it.Role = "cover"
					} else if i == len(resp.Items)-1 && len(resp.Items) >= 3 {
						it.Role = "summary"
					} else {
						it.Role = "body"
					}
				}
			}
		} else {
			it.Role = ""
		}
		if resp.Intent != "preserve_input" {
			it.Subject = trimOuterBlankLines(reStrayCopyLine.ReplaceAllString(it.Subject, ""))
		}
		it.Mood = ""
		if it.Title == "" {
			if len(resp.Items) == 1 {
				it.Title = firstStr(firstNRunes(origMsg, 14), "当前画面")
			} else {
				it.Title = fmt.Sprintf("第 %d 张", i+1)
			}
		}
		it.Ratio = normalizeChatRatio(it.Ratio, resp.Common.Ratio)
		lid := firstStr(sel.Layout, it.Layout)
		if resp.Common.SuppressMultiPointCards && sel.Layout == "" && strings.HasPrefix(strings.ToUpper(strings.TrimSpace(lid)), "IG-") {
			lid = ""
			it.Layout = ""
			it.LayoutName = ""
		}
		isLogo := prompt.IsLogoLayoutID(lid)
		keepInPureImage := strings.HasPrefix(strings.ToUpper(strings.TrimSpace(lid)), "MY-L-") ||
			prompt.IsComicStoryboardLayoutID(lid) ||
			strings.TrimSpace(sel.Layout) != ""
		if p != nil && lid != "" {
			if l, ok := p.Layout(lid); ok {
				if prompt.IsLogoLayout(l) {
					isLogo = true
				}
				if strings.EqualFold(strings.TrimSpace(l.Source), "mine") ||
					strings.EqualFold(strings.TrimSpace(l.Category), "mine") ||
					prompt.IsComicStoryboardLayout(l) {
					keepInPureImage = true
				}
			}
		}
		if isLogo {
			resp.Common.Mode = "pure-image"
		}
		if resp.Common.Mode == "pure-image" && !isLogo && !keepInPureImage {
			it.Layout = ""
			it.LayoutName = ""
			it.DisplayCopy = ""
		} else {
			if resp.Common.Mode == "pure-image" || isLogo {
				it.DisplayCopy = ""
			}
			if lid != "" {
				if p != nil {
					if l, ok := p.Layout(lid); ok {
						it.Layout = l.ID
						it.LayoutName = firstStr(l.Name, l.ID)
					} else if looksLikeProtectedCode(lid) {
						code := strings.ToUpper(strings.TrimSpace(lid))
						it.Layout = code
						it.LayoutName = firstStr(it.LayoutName, code)
					} else {
						it.Layout = ""
						it.LayoutName = ""
					}
				} else if looksLikeProtectedCode(lid) {
					code := strings.ToUpper(strings.TrimSpace(lid))
					it.Layout = code
					it.LayoutName = firstStr(it.LayoutName, code)
				} else {
					it.Layout = ""
					it.LayoutName = ""
				}
			}
			// In StoryMode (both single-page and multi-page comics), ensure every page receives an
			// SB-* comic storyboard layout when the user has not locked a layout (#980).
			if resp.Common.StoryMode && resp.Common.Mode != "pure-image" && sel.Layout == "" && p != nil {
				up := strings.ToUpper(strings.TrimSpace(it.Layout))
				if up == "" || (!prompt.IsComicStoryboardLayoutID(up) && !strings.HasPrefix(up, "MY-L-")) {
					if up == "SC-001" || up == "SC-005" || up == "SC-025" || strings.HasPrefix(up, "IG-") {
						it.Layout = ""
						it.LayoutName = ""
					}
					if l, ok := pickStorySlideLayout(p, i, hintText); ok {
						it.Layout = l.ID
						it.LayoutName = firstStr(l.Name, l.ID)
					}
				}
			} else if !resp.Common.SuppressMultiPointCards && sel.Layout == "" && len(resp.Items) > 1 && p != nil && (it.Role == "body" || it.Role == "summary") && isMinimalNoListLayout(it.Layout) && subjectHasMultiPointCopy(it.Subject) {
				// Guard against assigning minimalist no-list layouts (e.g. SC-016/SC-008) to
				// multi-point body/summary slides when the user has not locked a global layout (#460).
				// Skip when SuppressMultiPointCards is active for realistic/minimal custom styles (#970).
				if upgraded, ok := pickMultiPointSlideLayout(p, it.Role, i); ok {
					it.Layout = upgraded.ID
					it.LayoutName = firstStr(upgraded.Name, upgraded.ID)
				}
			}
		}
	}

	if len(resp.Items) > 1 {
		resp.Kind = "multi"
	} else {
		resp.Kind = "single"
	}
	if resp.Reply == "" {
		if resp.Kind == "multi" {
			resp.Reply = fmt.Sprintf("已为你规划 %d 张连贯画面方案（画风 %s），可直接生成或点击任意缩略图微调。", len(resp.Items), resp.Common.Style1Name)
		} else {
			resp.Reply = fmt.Sprintf("已准备好单图方案（画风 %s · %s），正在为你绘制。", resp.Common.Style1Name, resp.Common.Ratio)
		}
	}
}

// minimalNoListLayouts lists cover / ultra-minimal single-headline layouts whose
// layout prompts explicitly forbid bullet lists or multi-block information cards (#460).
var minimalNoListLayouts = map[string]bool{
	"SC-001": true,
	"SC-002": true,
	"SC-006": true,
	"SC-007": true,
	"SC-008": true,
	"SC-009": true,
	"SC-016": true,
	"SC-024": true,
}

func isMinimalNoListLayout(lid string) bool {
	return minimalNoListLayouts[strings.ToUpper(strings.TrimSpace(lid))]
}

// subjectHasMultiPointCopy detects whether a slide subject carries multiple concrete
// informational points or checklist items that would be lost if rendered with a
// single-headline minimalist layout (#460).
func subjectHasMultiPointCopy(subject string) bool {
	s := strings.TrimSpace(subject)
	if s == "" {
		return false
	}
	runes := []rune(s)
	// Explicit multi-line or numbered list markers.
	if strings.Contains(s, "\n") && len(runes) >= 18 {
		return true
	}
	listMarkers := 0
	for _, tok := range []string{"1.", "2.", "3.", "1、", "2、", "①", "②", "•", "·", "；", ";"} {
		if strings.Contains(s, tok) {
			listMarkers++
		}
	}
	if listMarkers >= 2 {
		return true
	}
	if len(runes) >= 28 {
		// Count clause separators to identify multi-point prose (e.g. "换下湿衣、披上保暖层，补充热饮，舒缓拉伸").
		seps := strings.Count(s, "，") + strings.Count(s, ",") + strings.Count(s, "、") + strings.Count(s, "；") + strings.Count(s, ";")
		if seps >= 2 {
			return true
		}
		for _, kw := range []string{"清单", "要点", "步骤", "攻略", "方法", "注意", "建议", "技巧", "总结"} {
			if strings.Contains(s, kw) {
				return true
			}
		}
	}
	return false
}

func pickMultiPointSlideLayout(p *resources.Pack, role string, slideIdx int) (resources.Layout, bool) {
	if p == nil {
		return resources.Layout{}, false
	}
	var candidates []string
	if strings.EqualFold(strings.TrimSpace(role), "summary") {
		candidates = []string{"IG-003", "SC-010", "IG-007", "SC-014", "SC-020", "IG-032"}
	} else {
		bodyPool := []string{"IG-007", "SC-014", "SC-020", "IG-003", "SC-010", "IG-008"}
		start := 0
		if slideIdx > 1 {
			start = (slideIdx - 1) % len(bodyPool)
		}
		candidates = append(candidates, bodyPool[start:]...)
		candidates = append(candidates, bodyPool[:start]...)
	}
	for _, code := range candidates {
		if l, ok := p.Layout(code); ok {
			return l, true
		}
	}
	return resources.Layout{}, false
}

// curateChatPlanLayouts builds a balanced cross-category layout catalog for the
// chat planner instead of slicing only the first 24 comic-storyboard layouts (#460).
func curateChatPlanLayouts(p *resources.Pack, isXhsSuite bool, selectedLayout string) []string {
	return curateChatPlanLayoutsForMode(p, isXhsSuite, false, selectedLayout)
}

// curateChatPlanLayoutsForMode builds a layout catalog prioritizing SB-* comic storyboard
// layouts when isStory is true, or XHS covers + multi-point cards otherwise (#460, #980).
func curateChatPlanLayoutsForMode(p *resources.Pack, isXhsSuite bool, isStory bool, selectedLayout string) []string {
	if p == nil || len(p.Layouts) == 0 {
		return nil
	}
	const maxEntries = 32
	out := make([]string, 0, maxEntries)
	seen := map[string]bool{}
	formatEntry := func(l resources.Layout) string {
		tag := ""
		if prompt.IsComicStoryboardLayout(l) {
			tag = "·漫画/故事分镜"
		} else if isMinimalNoListLayout(l.ID) {
			tag = "·封面/极简单句"
		} else if strings.HasPrefix(l.ID, "IG-") || l.ID == "SC-010" || l.ID == "SC-011" || l.ID == "SC-014" || l.ID == "SC-018" || l.ID == "SC-019" || l.ID == "SC-020" {
			tag = "·多要点/干货清单"
		}
		return fmt.Sprintf("%s(%s%s)", l.ID, l.Name, tag)
	}
	addByID := func(id string) {
		id = strings.ToUpper(strings.TrimSpace(id))
		if id == "" || seen[id] || len(out) >= maxEntries {
			return
		}
		if l, ok := p.Layout(id); ok {
			seen[strings.ToUpper(l.ID)] = true
			out = append(out, formatEntry(l))
		}
	}

	if sel := strings.TrimSpace(selectedLayout); sel != "" {
		addByID(sel)
	}

	if isStory {
		preferredStory := []string{
			"SB-006", "SB-003", "SB-007", "SB-002", "SB-004", "SB-008", "SB-005", "SB-001",
			"SB-009", "SB-010", "SB-011", "SB-012", "SB-013", "SB-014", "SB-015",
		}
		for _, id := range preferredStory {
			addByID(id)
		}
	} else if isXhsSuite {
		// Surface the strongest Xiaohongshu covers + multi-point infographic/list cards first.
		preferred := []string{
			"SC-008", "SC-023", "SC-014", "SC-001",
			"IG-007", "IG-003", "SC-010", "SC-020", "IG-008", "IG-004", "IG-005", "IG-006",
			"SC-011", "SC-018", "SC-019", "IG-009", "IG-032", "IG-001", "IG-002", "SC-003",
			"SC-015", "SC-017", "IG-010", "IG-011", "SC-016",
		}
		for _, id := range preferred {
			addByID(id)
		}
	}

	// Round-robin across categories (comic-storyboard first when isStory, else social-card/infographic first).
	catOrder := []string{"social-card", "infographic", "comic-storyboard", "ecommerce", "ip-character"}
	if isStory {
		catOrder = []string{"comic-storyboard", "social-card", "infographic", "ecommerce", "ip-character"}
	}
	byCat := map[string][]resources.Layout{}
	for _, l := range p.Layouts {
		if prompt.IsLogoLayout(l) && !strings.EqualFold(l.ID, strings.TrimSpace(selectedLayout)) {
			continue
		}
		c := strings.TrimSpace(l.Category)
		if c == "" {
			c = "other"
		}
		byCat[c] = append(byCat[c], l)
	}
	for c := range byCat {
		found := false
		for _, known := range catOrder {
			if known == c {
				found = true
				break
			}
		}
		if !found {
			catOrder = append(catOrder, c)
		}
	}
	for round := 0; len(out) < maxEntries; round++ {
		progressed := false
		for _, c := range catOrder {
			if len(out) >= maxEntries {
				break
			}
			list := byCat[c]
			if round < len(list) {
				addByID(list[round].ID)
				progressed = true
			}
		}
		if !progressed {
			break
		}
	}
	return out
}

func defaultPackStyle(p *resources.Pack) resources.Style {
	for _, code := range []string{"FA-002", "FA-006", "FA-018"} {
		if st, ok := p.Style(code); ok {
			return st
		}
	}
	if len(p.Styles) > 0 {
		return p.Styles[0]
	}
	return resources.Style{Number: "FA-002", NameZh: "手绘插画"}
}

func filterUsableChatStyles(allStyles []resources.Style, promptText string) []resources.Style {
	mentioned := extractExplicitStyleMentions(promptText, allStyles)
	allowBiased := articleMentionsFashionOrWomen(promptText)
	var filtered []resources.Style
	var unlockedAll []resources.Style
	for _, st := range allStyles {
		code := strings.ToUpper(strings.TrimSpace(st.Number))
		if code == "" {
			continue
		}
		if isCanvasStyleLocked(st) && !mentioned[code] {
			continue
		}
		unlockedAll = append(unlockedAll, st)
		if !allowBiased && !mentioned[code] && prompt.StyleHasSubjectBias(st.GenerationName, st.Traits) {
			continue
		}
		filtered = append(filtered, st)
	}
	if len(filtered) > 0 {
		return filtered
	}
	return unlockedAll
}

func hasCanvasStyleRuleMatch(promptText string) bool {
	low := strings.ToLower(strings.TrimSpace(promptText))
	if low == "" {
		return false
	}
	for _, rule := range canvasStyleAffinityRules {
		for _, kw := range rule.promptKeys {
			if strings.Contains(low, kw) {
				return true
			}
		}
	}
	return false
}

func countStyleBigramOverlap(promptText string, st resources.Style) int {
	runes := []rune(strings.ToLower(strings.TrimSpace(promptText)))
	if len(runes) < 2 {
		return 0
	}
	hay := strings.ToLower(strings.Join([]string{
		st.NameZh, st.GenerationName, st.Traits, st.Description, st.GroupZh, strings.Join(st.Tags, " "),
	}, " "))
	overlap := 0
	seen := map[string]bool{}
	for i := 0; i+1 < len(runes); i++ {
		if runes[i] < 0x4e00 || runes[i+1] < 0x4e00 {
			continue
		}
		gram := string(runes[i : i+2])
		if seen[gram] {
			continue
		}
		seen[gram] = true
		if strings.Contains(hay, gram) {
			overlap++
		}
	}
	return overlap
}

// pickContentMatchedChatStyle selects a usable (free/unlocked/mine) style that fits promptText
// instead of blindly defaulting to FA-002 (#295).
func pickContentMatchedChatStyle(p *resources.Pack, snap communityCatalogSnapshot, promptText string) resources.Style {
	allStyles := mergedCanvasStyles(p, snap)
	if len(allStyles) == 0 {
		return defaultFreePackStyle(p, snap)
	}
	pool := filterUsableChatStyles(allStyles, promptText)
	if len(pool) == 0 {
		return defaultFreePackStyle(p, snap)
	}
	if len(pool) == 1 {
		return pool[0]
	}
	byCode := make(map[string]resources.Style, len(pool))
	for _, st := range pool {
		byCode[strings.ToUpper(strings.TrimSpace(st.Number))] = st
	}

	mentioned := extractExplicitStyleMentions(promptText, pool)
	recs := recommendCanvasStylesLocally(promptText, pool, 8)
	if len(recs) == 0 {
		return defaultFreePackStyle(p, snap)
	}

	// 1. Explicit style mention always wins.
	if len(mentioned) > 0 {
		if st, ok := byCode[strings.ToUpper(strings.TrimSpace(recs[0].ID))]; ok {
			return st
		}
	}

	// 2. Score direct Chinese bigram overlap against style names/traits across the pool
	// so domain-specific styles (e.g. 科技蓝图架构 / 工笔水墨 / 治愈水彩) beat generic FA-* tie-breakers.
	bestOverlap := 0
	var overlapTop []resources.Style
	for _, st := range pool {
		ov := countStyleBigramOverlap(promptText, st)
		if ov <= 0 {
			continue
		}
		if ov > bestOverlap {
			bestOverlap = ov
			overlapTop = []resources.Style{st}
		} else if ov == bestOverlap {
			overlapTop = append(overlapTop, st)
		}
	}
	if bestOverlap > 0 && len(overlapTop) > 0 {
		if len(overlapTop) == 1 {
			return overlapTop[0]
		}
		// Break exact overlap ties using affinity recommendation rank first, then stable hash.
		recRank := map[string]int{}
		for i, rc := range recs {
			recRank[strings.ToUpper(strings.TrimSpace(rc.ID))] = i
		}
		bestRank := 999
		var ranked []resources.Style
		for _, st := range overlapTop {
			r, ok := recRank[strings.ToUpper(strings.TrimSpace(st.Number))]
			if !ok {
				r = 500
			}
			if r < bestRank {
				bestRank = r
				ranked = []resources.Style{st}
			} else if r == bestRank {
				ranked = append(ranked, st)
			}
		}
		h := fnv.New32a()
		_, _ = h.Write([]byte(strings.TrimSpace(promptText)))
		return ranked[int(h.Sum32())%len(ranked)]
	}

	// 3. Affinity rule match without direct bigram overlap -> pick top semantic rule winner.
	if hasCanvasStyleRuleMatch(promptText) || len(recs) == 1 {
		if st, ok := byCode[strings.ToUpper(strings.TrimSpace(recs[0].ID))]; ok {
			return st
		}
	}

	// 4. Generic prompt with no keyword hits -> deterministically diversify across top versatile styles
	// rather than collapsing to alphabetical #1 (FA-002).
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.TrimSpace(promptText)))
	chosen := recs[int(h.Sum32())%len(recs)]
	if st, ok := byCode[strings.ToUpper(strings.TrimSpace(chosen.ID))]; ok {
		return st
	}
	return defaultFreePackStyle(p, snap)
}

var (
	reExplicitCount = regexp.MustCompile(`(?:出|画|生成|做|来|要|写|排|共|一共)?\s*(\d{1,2}|[两二三四五六七八九十])\s*(?:张|幅|页|图|幕|屏)`)
	reCoverPlus     = regexp.MustCompile(`封面\s*[+＋加和与]\s*(\d{1,2}|[两二三四五六七八九十])\s*(?:张|幅|页|图)`)
	reListPrefix    = regexp.MustCompile(`^(?:[-*•·]\s*|\d+[.、)）]\s*|第[一二三四五六七八九十\d]+[张幅页图幕][:：]?\s*)`)
)

func parseZhOrInt(s string) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	switch s {
	case "两", "二":
		return 2
	case "三":
		return 3
	case "四":
		return 4
	case "五":
		return 5
	case "六":
		return 6
	case "七":
		return 7
	case "八":
		return 8
	case "九":
		return 9
	case "十":
		return 10
	default:
		return 0
	}
}

// detectMultiIntent inspects a message for multi-image intent:
// returns desired count (>=2 for multi, 1 for single) and optional parsed lines when user pasted a list.
func detectMultiIntent(msg string) (int, []string) {
	msg = strings.TrimSpace(strings.ReplaceAll(msg, "\r\n", "\n"))
	if msg == "" {
		return 1, nil
	}
	rawLines := strings.Split(msg, "\n")
	var cleanLines []string
	allPrefixed := true
	for _, ln := range rawLines {
		trimmed := strings.TrimSpace(ln)
		if trimmed == "" {
			continue
		}
		if !reListPrefix.MatchString(trimmed) {
			allPrefixed = false
		}
		t := strings.TrimSpace(reListPrefix.ReplaceAllString(trimmed, ""))
		if t != "" {
			cleanLines = append(cleanLines, t)
		}
	}
	// Only treat multi-line input as a multi-image list when every line has an
	// explicit list prefix (1./2./-/第1张); plain multi-line prose stays a single verbatim theme (#234).
	if allPrefixed && len(cleanLines) >= 2 {
		if len(cleanLines) > 18 {
			cleanLines = cleanLines[:18]
		}
		return len(cleanLines), cleanLines
	}

	if m := reCoverPlus.FindStringSubmatch(msg); len(m) > 1 {
		if n := parseZhOrInt(m[1]); n >= 1 {
			total := n + 1
			if total > 18 {
				total = 18
			}
			return total, nil
		}
	}
	if strings.Contains(msg, "九宫格") {
		return 9, nil
	}
	if strings.Contains(msg, "六宫格") {
		return 6, nil
	}
	if strings.Contains(msg, "四宫格") {
		return 4, nil
	}
	if m := reExplicitCount.FindStringSubmatch(msg); len(m) > 1 {
		n := parseZhOrInt(m[1])
		if n >= 2 {
			if n > 18 {
				n = 18
			}
			return n, nil
		}
	}
	for _, kw := range []string{"一套", "一组", "系列", "多图", "合集", "分镜", "连续"} {
		if strings.Contains(msg, kw) {
			return 4, nil
		}
	}
	return 1, nil
}

func buildLocalChatPlan(p *resources.Pack, msg string, sel chatPlanSelected) *chatPlanResponse {
	return buildLocalChatPlanWithCount(p, msg, sel, 0)
}

func buildLocalChatPlanWithCount(p *resources.Pack, msg string, sel chatPlanSelected, targetCount int) *chatPlanResponse {
	cnt, lines := detectMultiIntent(msg)
	if targetCount >= 2 {
		cnt = targetCount
	}
	resp := &chatPlanResponse{
		OK:     true,
		Source: "local",
	}
	if cnt <= 1 {
		resp.Intent = "preserve_input"
		resp.DesignRequest = false
		resp.Items = []chatPlanItem{{
			Index:   1,
			Title:   firstStr(firstNRunes(msg, 14), "当前画面"),
			Subject: msg,
			Layout:  sel.Layout,
			Ratio:   sel.Ratio,
		}}
		finalizeChatPlan(resp, p, sel, msg)
		return resp
	}
	resp.Intent = "multi"
	resp.DesignRequest = true

	items := make([]chatPlanItem, 0, cnt)
	if len(lines) >= 2 {
		for i, ln := range lines {
			items = append(items, chatPlanItem{
				Index:   i + 1,
				Title:   firstStr(firstNRunes(ln, 12), fmt.Sprintf("第 %d 张", i+1)),
				Subject: ln,
				Layout:  sel.Layout,
				Ratio:   sel.Ratio,
			})
		}
	} else {
		beats := []string{
			"主题引入",
			"核心要点",
			"细节展开",
			"总结收束",
			"延伸视角",
			"补充案例",
			"关键对比",
			"实践建议",
			"尾声呼应",
		}
		for i := 0; i < cnt; i++ {
			beat := beats[i%len(beats)]
			title := fmt.Sprintf("第 %d 张", i+1)
			if i == 0 && strings.Contains(msg, "封面") {
				title = "封面主图"
			}
			items = append(items, chatPlanItem{
				Index:   i + 1,
				Title:   title,
				Subject: fmt.Sprintf("%s — %s", msg, beat),
				Layout:  sel.Layout,
				Ratio:   sel.Ratio,
			})
		}
	}
	resp.Items = items
	finalizeChatPlan(resp, p, sel, msg)
	return resp
}

func pickContentMatchedChatColor(p *resources.Pack, topic string) (resources.Color, bool) {
	if p == nil || len(p.Colors) == 0 {
		return resources.Color{}, false
	}
	runes := []rune(strings.TrimSpace(topic))
	bestScore := 0
	var top []resources.Color
	for _, c := range p.Colors {
		hay := strings.ToLower(strings.Join([]string{c.NameZh, c.CategoryZh, c.QuoteZh, c.PromptZh}, " "))
		score := 0
		for i := 0; i+1 < len(runes); i++ {
			if runes[i] < 0x4e00 || runes[i+1] < 0x4e00 {
				continue
			}
			if strings.Contains(hay, string(runes[i:i+2])) {
				score++
			}
		}
		if score > bestScore {
			bestScore = score
			top = []resources.Color{c}
		} else if score == bestScore && score > 0 {
			top = append(top, c)
		}
	}
	pool := top
	if len(pool) == 0 {
		pool = p.Colors
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.TrimSpace(topic)))
	return pool[int(h.Sum32())%len(pool)], true
}

func pickXHSRoleLayout(p *resources.Pack, role string, idx int, topic string) (resources.Layout, bool) {
	if p == nil || len(p.Layouts) == 0 {
		return resources.Layout{}, false
	}
	var usable []resources.Layout
	for _, l := range p.Layouts {
		if prompt.IsLogoLayout(l) || l.PromptHidden || l.SiteModelOnly {
			continue
		}
		usable = append(usable, l)
	}
	if len(usable) == 0 {
		return resources.Layout{}, false
	}
	var roleKeywords []string
	switch role {
	case "cover":
		roleKeywords = []string{"封面", "海报", "小红书", "社媒", "杂志", "主视觉", "卡片"}
	case "summary":
		roleKeywords = []string{"清单", "总结", "对比", "卡片", "笔记", "图鉴", "指南"}
	default:
		roleKeywords = []string{"信息", "卡片", "步骤", "笔记", "攻略", "手账", "图文", "分栏"}
	}
	bestScore := 0
	var matched []resources.Layout
	for _, l := range usable {
		hay := strings.ToLower(strings.Join([]string{l.ID, l.Category, l.Name, l.Description, strings.Join(l.Keywords, " ")}, " "))
		score := 0
		for _, kw := range roleKeywords {
			if strings.Contains(hay, kw) {
				score++
			}
		}
		if score > bestScore {
			bestScore = score
			matched = []resources.Layout{l}
		} else if score == bestScore && score > 0 {
			matched = append(matched, l)
		}
	}
	pool := matched
	if len(pool) == 0 {
		pool = usable
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(fmt.Sprintf("%s|%s|%d", strings.TrimSpace(topic), role, idx)))
	return pool[int(h.Sum32())%len(pool)], true
}

// ensureXHSSuiteRecipeDefaults guarantees that Xiaohongshu Suite plans always carry
// concrete color (unless skipColor or realistic/minimal custom style) and role-matched
// per-slide layouts (unless pure-image or SuppressMultiPointCards).
// For StoryMode (single-page or multi-page comics/stories), NEVER suppress SB-* layouts:
// always assign SB-* comic storyboard layouts starting from Page 1 Scene 1 (#389, #970, #980).
func ensureXHSSuiteRecipeDefaults(resp *chatPlanResponse, p *resources.Pack, sel chatPlanSelected, origMsg string) {
	if resp == nil || p == nil || resp.Status == "clarify" || len(resp.Items) == 0 {
		return
	}
	if !resp.Common.StoryMode && len(resp.Items) <= 1 {
		return
	}
	if resp.Common.StoryMode {
		resp.Common.SuppressMultiPointCards = false
	} else if resp.Common.SuppressMultiPointCards {
		return
	}
	hint := firstStr(strings.TrimSpace(origMsg), resp.Items[0].Subject)
	if !sel.skipColor() && len(resp.Common.Colors) == 0 && len(resp.Items) > 1 {
		if c, ok := pickContentMatchedChatColor(p, hint); ok {
			resp.Common.Colors = []string{c.ID}
			resp.Common.ColorNames = []string{firstStr(c.NameZh, c.ID)}
		}
	}
	if resp.Common.Mode == "pure-image" {
		return
	}
	for i := range resp.Items {
		it := &resp.Items[i]
		if resp.Common.StoryMode {
			// Story/comic series starts directly on Scene 1 (no cover poster page, per AGENTS.md).
			if len(resp.Items) > 1 {
				it.Role = "body"
			}
			// Always assign SB-* comic storyboard layouts (never empty, SC-001, SC-005, SC-025, or IG-*)
			// unless the user explicitly locked a layout or a custom MY-L-* layout is present.
			up := strings.ToUpper(strings.TrimSpace(it.Layout))
			if sel.Layout == "" && (up == "" || (!prompt.IsComicStoryboardLayoutID(up) && !strings.HasPrefix(up, "MY-L-"))) {
				it.Layout = ""
				it.LayoutName = ""
				if l, ok := pickStorySlideLayout(p, i, hint); ok {
					it.Layout = l.ID
					it.LayoutName = firstStr(l.Name, l.ID)
				}
			}
			continue
		}
		if strings.TrimSpace(it.Layout) != "" {
			continue
		}
		if l, ok := pickXHSRoleLayout(p, it.Role, i, hint); ok {
			it.Layout = l.ID
			it.LayoutName = firstStr(l.Name, l.ID)
		}
	}
}

var (
	reScriptEpisodeScene = regexp.MustCompile(`(?m)(?:^|[\s【\[（(])(?:第[0-9一二三四五六七八九十百千]+[集场幕回章话]|#{1,4}\s*(?:场|第?[0-9一二三四五六七八九十]+场|场景|镜头|分镜|幕|集)(?:[\s0-9一二三四五六七八九十：:.\-]|$))`)
	reScreenplaySceneNum = regexp.MustCompile(`(?m)^\s*\d{1,2}-\d{1,2}\s+(\S+)`)
	reScriptCueTag       = regexp.MustCompile(`(?i)(?:【\s*(?:旁白|对白|台词|音效|画外音|内心|独白|动作|镜头|转场)\s*(?:】|[：:][^】\n]{0,16}】)|\[\s*(?:vo|os|sfx|旁白|对白|音效|画外音|内心)\s*(?:\]|[：:][^\]\n]{0,16}\]))`)
	reScriptVisualBlock  = regexp.MustCompile(`(?m)(?:【\s*画面(?:\s*\d+)?\s*(?:】|[：:])|^\s*画面(?:\s*\d+)?\s*[：:])`)
	reScriptTriangleLine = regexp.MustCompile(`(?m)^\s*[△▲]\s*\S+`)
	reScriptSpeakerLine  = regexp.MustCompile(`(?m)^\s*(?:[-*•]\s*)?(?:\*\*|__)?([\p{Han}A-Za-z0-9·_]{1,8})(?:\*\*|__)?(?:\s*[（(][^）)\n]{1,10}[）)])?\s*[：:]\s*\S+`)
	reBookTitle          = regexp.MustCompile(`《[^》\n]{2,40}》`)
	reNumberedDryPoint   = regexp.MustCompile(`(?m)(?:^|\s)[1-9][.、)）]\s*\S+`)
	reDryListLabel       = regexp.MustCompile(`^第[0-9一二三四五六七八九十]+[点步条项招种类个页张天周月]`)
	reAllDigits          = regexp.MustCompile(`^\d+$`)
)

var nonSpeakerLabels = map[string]bool{
	"画面": true, "文字": true, "文案": true, "留白": true, "构图": true, "风格": true, "画风": true,
	"配色": true, "主题色": true, "色调": true, "比例": true, "尺寸": true, "背景": true, "主体": true,
	"前景": true, "中景": true, "远景": true, "光线": true, "光影": true, "要点": true, "重点": true,
	"注意": true, "注意事项": true, "提示": true, "温馨提示": true, "总结": true, "小结": true, "结论": true,
	"建议": true, "技巧": true, "方法": true, "步骤": true, "原因": true, "缺点": true, "优点": true,
	"对比": true, "参数": true, "价格": true, "费用": true, "预算": true, "清单": true, "攻略": true,
	"指南": true, "避坑": true, "案例": true, "示例": true, "说明": true, "备注": true, "标题": true,
	"副标题": true, "封面": true, "内页": true, "尾页": true, "标签": true, "人群": true, "受众": true,
	"场景": true, "时间": true, "地点": true, "天气": true, "人物": true, "角色": true, "道具": true,
	"第一": true, "第二": true, "第三": true, "第四": true, "第五": true,
	"第一步": true, "第二步": true, "第三步": true, "赛前": true, "赛中": true, "赛后": true,
	"核心": true, "痛点": true, "工具": true, "效果": true, "结果": true, "原理": true, "特点": true,
	"适用": true, "适合": true, "推荐": true, "必看": true, "干货": true, "福利": true, "互动": true,
	"彩蛋": true, "问": true, "答": true, "q": true, "a": true,
	"prompt": true, "negative": true, "style": true, "ratio": true, "layout": true,
	"color": true, "colors": true, "text": true, "title": true, "subject": true,
	"note": true, "tip": true, "tips": true, "step": true, "summary": true, "cover": true, "body": true,
}

func hasScreenplaySceneNumber(text string) bool {
	matches := reScreenplaySceneNum.FindAllStringSubmatch(text, 4)
	if len(matches) == 0 {
		return false
	}
	unitPrefixes := []string{
		"岁", "天", "周", "月", "年", "小时", "分钟", "秒", "次", "个", "人",
		"元", "块", "米", "厘米", "公里", "克", "斤", "倍", "成", "点", "步",
		"条", "页", "张", "种", "类", "款", "套", "件", "杯", "勺", "碗", "平", "万", "千", "百", "%",
	}
	for _, m := range matches {
		tok := strings.TrimSpace(m[1])
		if tok == "" {
			continue
		}
		isUnit := false
		for _, u := range unitPrefixes {
			if strings.HasPrefix(tok, u) {
				isUnit = true
				break
			}
		}
		if !isUnit {
			return true
		}
	}
	return false
}

func countScriptSpeakerLines(text string) (lineCount int, distinctSpeakers int) {
	matches := reScriptSpeakerLine.FindAllStringSubmatch(text, 20)
	if len(matches) == 0 {
		return 0, 0
	}
	seen := map[string]bool{}
	for _, m := range matches {
		name := strings.TrimSpace(m[1])
		if name == "" || reAllDigits.MatchString(name) || reDryListLabel.MatchString(name) {
			continue
		}
		low := strings.ToLower(name)
		if nonSpeakerLabels[low] {
			continue
		}
		skip := false
		for _, sub := range []string{"技巧", "要点", "方法", "步骤", "建议", "指南", "攻略", "避坑", "清单", "总结", "准备", "恢复", "阶段", "注意", "参数"} {
			if strings.Contains(name, sub) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		lineCount++
		seen[low] = true
	}
	return lineCount, len(seen)
}

// looksLikeMultiBeatScript reports whether msg contains explicit multi-beat or
// episodic script notation (episode/scene headers, 【旁白】/【对白】/【音效】/[VO]/[OS]/[SFX],
// △/▲ stage directions, multiple 【画面】/画面： blocks, or multi-line speaker dialogue) (#980).
func looksLikeMultiBeatScript(msg string) bool {
	text := strings.TrimSpace(msg)
	if len([]rune(text)) < 24 {
		return false
	}
	if reScriptEpisodeScene.MatchString(text) || hasScreenplaySceneNumber(text) {
		return true
	}
	if reScriptCueTag.MatchString(text) {
		return true
	}
	if reScriptTriangleLine.MatchString(text) {
		return true
	}
	if len(reScriptVisualBlock.FindAllString(text, 2)) >= 2 {
		return true
	}
	lines, distinct := countScriptSpeakerLines(text)
	if lines >= 3 || (lines >= 2 && distinct >= 2) {
		return true
	}
	return false
}

func looksLikeDryGoodsListicle(text string) bool {
	if len(reNumberedDryPoint.FindAllString(text, 3)) < 2 {
		return false
	}
	for _, kw := range []string{"攻略", "指南", "避坑", "干货", "教程", "清单", "注意事项", "选购", "测评", "推荐", "技巧", "方法", "复盘", "笔记", "食谱"} {
		if strings.Contains(text, kw) {
			return true
		}
	}
	return false
}

func looksLikeDryGoodsTopic(text string) bool {
	for _, kw := range []string{"攻略", "指南", "避坑", "干货", "教程", "清单", "注意事项", "选购", "测评", "热效率", "参数", "装修", "壁挂炉", "食谱", "科普"} {
		if strings.Contains(text, kw) {
			return true
		}
	}
	return false
}

func clarifyChoicesIndicatesStory(cc *chatPlanClarifyChoices) bool {
	if cc == nil {
		return false
	}
	hay := strings.ToLower(strings.TrimSpace(cc.CustomNote + " " + strings.Join(cc.KeyFacts, " ")))
	if hay == "" {
		return false
	}
	cleaned := strings.NewReplacer("漫画风", "", "绘本风", "").Replace(hay)
	for _, kw := range []string{
		"漫画", "漫剧", "故事", "分镜", "剧情", "剧本", "连载", "绘本", "叙事", "对白", "气泡", "role_series",
		"comic", "manga", "storyboard", "narrative", "story",
	} {
		if strings.Contains(cleaned, kw) {
			return true
		}
	}
	return false
}

func shouldEnableStoryMode(origMsg string, sel chatPlanSelected, cc *chatPlanClarifyChoices, anchors []chatPlanCharacterAnchor, existingStoryMode bool) bool {
	if existingStoryMode {
		return true
	}
	if prompt.IsComicStoryboardLayoutID(sel.Layout) {
		return true
	}
	if looksLikeNarrativeStory(origMsg) {
		return true
	}
	if strings.Contains(strings.ToLower(origMsg), "role_series") {
		return true
	}
	if clarifyChoicesIndicatesStory(cc) {
		return true
	}
	// Multi-character casting planned (2+ characters cast, or 2+ active cast/reuse
	// characters on a non-dry-goods topic) forces StoryMode (#980).
	castCount := 0
	activeVisualChars := 0
	if cc != nil {
		for _, ch := range cc.Characters {
			m := strings.ToLower(strings.TrimSpace(ch.Mode))
			if m == "cast" {
				castCount++
				activeVisualChars++
			} else if m == "reuse" {
				activeVisualChars++
			}
		}
	}
	if castCount == 0 && activeVisualChars == 0 && len(anchors) > 0 {
		for _, a := range anchors {
			m := strings.ToLower(strings.TrimSpace(a.Mode))
			if m == "cast" {
				castCount++
				activeVisualChars++
			} else if m == "reuse" {
				activeVisualChars++
			}
		}
	}
	if castCount >= 2 {
		return true
	}
	if activeVisualChars >= 2 && strings.TrimSpace(origMsg) != "" && !looksLikeDryGoodsTopic(origMsg) {
		return true
	}
	return false
}

func looksLikeNarrativeStory(msg string) bool {
	text := strings.TrimSpace(msg)
	n := len([]rune(text))
	if n < 24 {
		return false
	}
	if looksLikeMultiBeatScript(text) {
		return true
	}
	if n < 50 {
		return false
	}
	score := 0
	hasQuotes := false
	for _, q := range []string{"“", "”", "「", "」"} {
		if strings.Contains(text, q) {
			hasQuotes = true
			score++
			break
		}
	}
	if hasQuotes && reBookTitle.MatchString(text) && !looksLikeDryGoodsListicle(text) {
		score++
	}
	for _, sfx := range []string{"叮铃铃", "嘟——", "嘟嘟", "咔嚓", "砰", "轰隆", "咚咚", "滋啦", "嘀嗒", "啪嗒", "嘎吱", "铃声大作"} {
		if strings.Contains(text, sfx) {
			score++
			break
		}
	}
	for _, verb := range []string{
		"说道", "想道", "问道", "喊道", "笑道", "惊骇", "心头", "脑海", "只见", "骤然",
		"一个箭步", "咬牙", "咆哮", "冲了过来",
		"传来", "喘息", "惊恐", "冲到", "惨叫", "颤抖", "盯着", "推门", "低声",
		"嘶吼", "怒吼", "猛地", "浑身一震", "脸色煞白", "瞳孔骤缩", "尖叫", "攥紧", "掀开", "颤声", "沉声", "厉声",
	} {
		if strings.Contains(text, verb) {
			score++
			if score >= 3 {
				return true
			}
		}
	}
	genreText := strings.NewReplacer("漫画风", "", "绘本风", "", "故事感", "").Replace(text)
	for _, genre := range []string{"小说", "漫画", "漫剧", "连载", "故事分镜", "分镜脚本", "绘本", "短剧", "剧本", "丧尸", "末世", "系统降临", "技能书", "骷髅", "role_series"} {
		if strings.Contains(genreText, genre) {
			score++
			if score >= 3 {
				return true
			}
		}
	}
	return score >= 2
}

func pickStorySlideLayout(p *resources.Pack, idx int, hint string) (resources.Layout, bool) {
	if p == nil || len(p.Layouts) == 0 {
		return resources.Layout{}, false
	}
	byID := make(map[string]resources.Layout, len(p.Layouts))
	for _, l := range p.Layouts {
		byID[strings.ToUpper(strings.TrimSpace(l.ID))] = l
	}
	// Pure SB-* comic storyboard layouts only (never SC-001 cover poster or SC-005 sparse card, #980).
	preferred := []string{"SB-006", "SB-003", "SB-007", "SB-002", "SB-004", "SB-008", "SB-005"}
	var pool []resources.Layout
	for _, id := range preferred {
		if l, ok := byID[id]; ok {
			pool = append(pool, l)
		}
	}
	if len(pool) == 0 {
		for _, l := range p.Layouts {
			if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(l.ID)), "SB-") {
				pool = append(pool, l)
			}
		}
	}
	if len(pool) == 0 {
		return resources.Layout{}, false
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(fmt.Sprintf("story:%s:%d", hint, idx)))
	return pool[int(h.Sum32())%len(pool)], true
}

// looksLikeLongNarrativeOrArticle returns true when user input is a long story,
// novel chapter, multi-beat script, article, or video transcript (NOT a single-image
// authored prompt) that should always enter pre-plan clarify rather than auto-firing
// a single verbatim preserve_input image (#970, #980).
func looksLikeLongNarrativeOrArticle(msg string) bool {
	text := strings.TrimSpace(msg)
	n := len([]rune(text))
	// Multi-beat / episodic scripts (even with 【画面】/画面： tags) MUST NOT be treated
	// as single-image power-user prompts (#980).
	if n >= 50 && looksLikeMultiBeatScript(text) {
		return true
	}
	if n < 220 {
		return false
	}
	lower := strings.ToLower(text)
	// Respect explicit single-image prompt templates authored by power users.
	promptMarkers := []string{
		"【画面", "【构图", "【留白", "【文字", "【风格",
		"画面：", "构图：", "留白：", "prompt:", "negative prompt",
		"--ar ", "aspect ratio", "masterpiece", "best quality",
	}
	for _, m := range promptMarkers {
		if strings.Contains(lower, m) {
			return false
		}
	}
	if n >= 360 {
		return true
	}
	nonEmptyLines := 0
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) != "" {
			nonEmptyLines++
		}
	}
	if nonEmptyLines >= 3 {
		return true
	}
	narrativeCues := []string{"“", "”", "「", "」", "说道", "想道", "问道", "喊道", "笑道", "大家好", "我是"}
	for _, cue := range narrativeCues {
		if strings.Contains(text, cue) {
			return true
		}
	}
	return false
}

func buildForcedClarifyMessages(p *resources.Pack, snap communityCatalogSnapshot, body chatPlanRequest, assetChars []chatPlanAssetCharEntry) []providers.ChatMessage {
	assetCatalogLine := ""
	if len(assetChars) > 0 {
		type compactChar struct {
			KitID      string   `json:"kitId"`
			KitName    string   `json:"kitName"`
			CharID     string   `json:"charId"`
			Name       string   `json:"name"`
			Aliases    []string `json:"aliases,omitempty"`
			Appearance string   `json:"appearance,omitempty"`
			HasImage   bool     `json:"hasImage"`
		}
		compact := make([]compactChar, 0, len(assetChars))
		for _, c := range assetChars {
			compact = append(compact, compactChar{
				KitID:      c.KitID,
				KitName:    c.KitName,
				CharID:     c.CharID,
				Name:       c.Name,
				Aliases:    c.Aliases,
				Appearance: firstNRunes(c.Appearance, 80),
				HasImage:   c.HasImage,
			})
		}
		if b, err := json.Marshal(compact); err == nil {
			assetCatalogLine = "\n本地角色库索引：" + string(b)
		}
	}
	styleNote := ""
	if strings.TrimSpace(body.Selected.Style1) != "" {
		if st, ok := resolveStyleFromSnapshot(p, snap, body.Selected.Style1); ok {
			name := firstStr(st.NameZh, st.GenerationName, st.Number)
			if st.PromptHidden || st.SiteModelOnly {
				styleNote = fmt.Sprintf("\n当前已选画风：%s(%s)", st.Number, name)
			} else {
				traits := firstNRunes(strings.TrimSpace(firstStr(st.Traits, st.Description)), 240)
				styleNote = fmt.Sprintf("\n当前已选画风：%s(%s) - %s", st.Number, name, traits)
			}
		}
	}
	recDef, recCounts := suggestPageCountsForText(body.Message)
	recCountsJSON, _ := json.Marshal(recCounts)
	sys := fmt.Sprintf(`你是「手绘风」的创作策划搭档。用户刚发来一段较长的故事、小说章节、文章或口播文稿。
在正式出分镜和生图前，你**必须**只返回 status="clarify"（items 为 []）的轻量确认 JSON，帮用户快速确认两件事：
1. 生成形式与页数（outputPlan）：必须根据原文长度与实际剧情幕数合理推算页数（上限 30 页；当前原文长度建议默认 %d 页，候选档位参考 %s），也允许用户选只画 1 张核心名场面；
2. 出镜角色与重要伴生生物（characters）：从文稿中准确提取 1~4 个核心出镜角色（例如小说主角、关键配角、召唤生物、出镜博主），每个角色单独一条，绝不合并！
   - 若命中下方「本地角色库索引」的同名或别名角色，defaultMode 填 "reuse"；
   - 未建档的故事/漫画主角默认填 "cast"（建议先画定妆照）或 "text"（配角/快出可纯文字锁定）；
   - 每个角色给出 30~60 字具体可见的外形/服装特征（suggestedAppearance）。
3. 若文稿有明显语音错别字填 asrFixes；若有关键数字/型号/极性填 keyFacts；若用户自选极简实景画风与信息卡片冲突填 styleConflict。
4. **严禁提及任何价格、元、¥、积分或费用数字！**
只返回严格 JSON：
{
  "status": "clarify",
  "seriesTitle": "干净的主题标题（≤18字）",
  "reply": "1-2句自然友好的开场说明（不含价格/积分词）",
  "clarify": {
    "summary": "一句话概括文稿剧情/主题与建议拆页方向",
    "outputPlan": {
      "defaultMode": "multi",
      "defaultCount": %d,
      "multiLabel": "拆成多页分镜（推荐）",
      "singleLabel": "只画 1 张核心名场面",
      "counts": %s
    },
    "asrFixes": [],
    "keyFacts": [],
    "characters": [
      {
        "name": "角色名",
        "roleHint": "主角/配角/召唤物",
        "importance": "lead",
        "suggestedAppearance": "具体年龄、发型、五官与服装/外形描写",
        "defaultMode": "cast"
      }
    ]
  },
  "common": { "style1": "%s", "style2": "%s", "mode": "%s", "ratio": "%s", "colors": [] },
  "items": []
}%s%s`,
		recDef,
		string(recCountsJSON),
		recDef,
		string(recCountsJSON),
		strings.TrimSpace(body.Selected.Style1),
		strings.TrimSpace(body.Selected.Style2),
		firstStr(strings.TrimSpace(body.Selected.Mode), "graphic-text"),
		firstStr(strings.TrimSpace(body.Selected.Ratio), "3:4"),
		styleNote,
		assetCatalogLine,
	)
	return []providers.ChatMessage{
		{Role: "system", Content: sys},
		{Role: "user", Content: body.Message},
	}
}

func suggestPageCountsForText(msg string) (defaultCount int, counts []int) {
	n := len([]rune(strings.TrimSpace(msg)))
	switch {
	case n >= 2200:
		return 16, []int{12, 16, 20, 24}
	case n >= 1400:
		return 12, []int{10, 12, 16, 20}
	case n >= 650:
		return 9, []int{6, 9, 12, 15}
	default:
		return 6, []int{4, 6, 8}
	}
}

func synthesizeFallbackClarify(p *resources.Pack, snap communityCatalogSnapshot, body chatPlanRequest, source, fallbackTitle string, opts chatPlanParseOptions) *chatPlanResponse {
	title := cleanSeriesTitle(fallbackTitle, body.Message)
	if title == "" {
		title = "长文分镜创作"
	}
	recDef, recCounts := suggestPageCountsForText(body.Message)
	cl := &chatPlanClarify{
		Summary: fmt.Sprintf("已收到关于《%s》的长篇文稿，动手前先确认拆页数量与角色设定，避免直接单图出图失真。", title),
		OutputPlan: &chatPlanClarifyOutputPlan{
			DefaultMode:  "multi",
			DefaultCount: recDef,
			MultiLabel:   "拆成多页分镜（推荐）",
			SingleLabel:  "只画 1 张核心名场面",
			Counts:       recCounts,
		},
	}
	// Deterministically surface any existing AssetKit characters mentioned verbatim in the text.
	for _, ac := range opts.AssetChars {
		if strings.TrimSpace(ac.Name) == "" {
			continue
		}
		matched := strings.Contains(body.Message, ac.Name)
		if !matched {
			for _, al := range ac.Aliases {
				if al = strings.TrimSpace(al); al != "" && strings.Contains(body.Message, al) {
					matched = true
					break
				}
			}
		}
		if matched {
			defMode := "text"
			if ac.HasImage && strings.TrimSpace(ac.RefPath) != "" {
				defMode = "reuse"
			}
			cl.Characters = append(cl.Characters, chatPlanClarifyCharacter{
				Name:                ac.Name,
				RoleHint:            "已建档角色",
				Importance:          "lead",
				SuggestedAppearance: ac.Appearance,
				DefaultMode:         defMode,
			})
			if len(cl.Characters) >= 4 {
				break
			}
		}
	}
	enrichClarifyPayload(cl, opts, body.Selected)
	resp := &chatPlanResponse{
		OK:          true,
		Source:      firstStr(source, "local"),
		Status:      "clarify",
		Kind:        "multi",
		SeriesTitle: title,
		Reply:       "内容较长且包含多段剧情，先确认一下拆页方式与角色安排，确认后我再为你排分镜。",
		Clarify:     cl,
		Common: chatPlanCommon{
			Style1: body.Selected.Style1,
			Style2: body.Selected.Style2,
			Mode:   firstStr(body.Selected.Mode, "graphic-text"),
			Ratio:  firstStr(body.Selected.Ratio, "3:4"),
			Colors: body.Selected.Colors,
		},
		Items: []chatPlanItem{},
	}
	finalizeChatPlanWithContext(resp, p, snap, body.Selected, body.Message, chatPlanFinalizeContext{
		AssetChars:     opts.AssetChars,
		ClarifyChoices: body.ClarifyChoices,
		AllowClarify:   true,
	})
	return resp
}
