package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yang0/handraw-client/internal/providers"
	"github.com/yang0/handraw-client/internal/skills"
)

func (s *Server) skillStageStore() *skills.StageStore {
	if s.skillStages == nil {
		s.skillStages = skills.NewStageStore()
	}
	return s.skillStages
}

// SmartInstallPlanItem describes one candidate Skill shown in the smart install preview.
type SmartInstallPlanItem struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Version     string   `json:"version,omitempty"`
	RelDir      string   `json:"relDir,omitempty"`
	Content     string   `json:"content"`
	ExtraFiles  []string `json:"extraFiles,omitempty"`
	SuiteID     string   `json:"suiteId,omitempty"`
	SuiteName   string   `json:"suiteName,omitempty"`
	SuiteKind   string   `json:"suiteKind,omitempty"`
	Role        string   `json:"role"` // standalone | entry | sub
	ParentID    string   `json:"parentId,omitempty"`
	OriginKind  string   `json:"originKind"` // standard | ai-converted
	Selected    bool     `json:"selected"`
}

func buildHierarchyPatchesFromGroups(groups []skills.HeuristicSuiteGroup) []skills.HierarchyPatch {
	var patches []skills.HierarchyPatch
	for _, g := range groups {
		sid := skills.SanitizeID(g.SuiteID)
		if sid == "" {
			continue
		}
		sname := strings.TrimSpace(g.SuiteName)
		if sname == "" {
			sname = sid
		}
		skind := g.SuiteKind
		if skind != skills.SuiteKindRouter && skind != skills.SuiteKindCollection {
			if g.EntryID != "" {
				skind = skills.SuiteKindRouter
			} else {
				skind = skills.SuiteKindCollection
			}
		}
		entryID := skills.SanitizeID(g.EntryID)
		if skind == skills.SuiteKindRouter && entryID != "" {
			roleEntry := skills.SkillRoleEntry
			emptyParent := ""
			patches = append(patches, skills.HierarchyPatch{
				ID:        entryID,
				SuiteID:   &sid,
				SuiteName: &sname,
				SuiteKind: &skind,
				Role:      &roleEntry,
				ParentID:  &emptyParent,
			})
		}
		roleSub := skills.SkillRoleSub
		for _, sub := range g.SubIDs {
			subID := skills.SanitizeID(sub)
			if subID == "" || subID == entryID {
				continue
			}
			pid := entryID
			patches = append(patches, skills.HierarchyPatch{
				ID:        subID,
				SuiteID:   &sid,
				SuiteName: &sname,
				SuiteKind: &skind,
				Role:      &roleSub,
				ParentID:  &pid,
			})
		}
	}
	return patches
}

func (s *Server) skillSmartAnalyze(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()

	var (
		bundle            *skills.ScanBundle
		err               error
		modelRef          string
		useAI             = true
		autoInstallSingle = true
	)
	planID := "skp_" + strings.ReplaceAll(uuid.NewString()[:12], "-", "")

	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(36 << 20); err != nil {
			return nil, bad(err.Error())
		}
		modelRef = strings.TrimSpace(r.FormValue("modelRef"))
		if strings.EqualFold(strings.TrimSpace(r.FormValue("useAi")), "false") || r.FormValue("useAi") == "0" {
			useAI = false
		}
		if strings.EqualFold(strings.TrimSpace(r.FormValue("autoInstallSingle")), "false") || r.FormValue("autoInstallSingle") == "0" {
			autoInstallSingle = false
		}
		f, hdr, fErr := r.FormFile("file")
		if fErr != nil {
			return nil, bad("请选择要分析安装的 .zip 或 .md 文件")
		}
		defer f.Close()
		raw, rErr := io.ReadAll(io.LimitReader(f, 32<<20+1))
		if rErr != nil {
			return nil, rErr
		}
		bundle, err = skills.ScanUploadedBytes(hdr.Filename, raw, planID)
	} else {
		var body struct {
			Source            string `json:"source"`
			ModelRef          string `json:"modelRef"`
			UseAI             *bool  `json:"useAi"`
			AutoInstallSingle *bool  `json:"autoInstallSingle"`
		}
		if err := decode(r, &body); err != nil {
			return nil, err
		}
		modelRef = strings.TrimSpace(body.ModelRef)
		if body.UseAI != nil {
			useAI = *body.UseAI
		}
		if body.AutoInstallSingle != nil {
			autoInstallSingle = *body.AutoInstallSingle
		}
		bundle, err = skills.ScanSmartSource(ctx, body.Source, planID)
	}
	if err != nil {
		return nil, bad(err.Error())
	}

	// Fast path: exactly 1 standard SKILL.md found -> direct 1-click install with zero extra steps.
	if len(bundle.StandardSkills) == 1 && autoInstallSingle {
		one := bundle.StandardSkills[0]
		mgr := s.skillsManager()
		opts := skills.InstallMetaOptions{
			PreferredID: one.ID,
			Source:      firstStr(bundle.Source.CanonicalURL, bundle.Source.LocalPath, bundle.Source.Raw),
			Role:        skills.SkillRoleStandalone,
			RepoURL:     bundle.Source.CanonicalURL,
			RepoSubpath: one.RelDir,
			OriginKind:  "standard",
		}
		sk, iErr := mgr.InstallFromDirWithMeta(one.AbsDir, opts)
		if bundle.OwnsStageDir && bundle.StageDir != "" {
			_ = filepath.Clean(bundle.StageDir)
			s.skillStageStore().Put(bundle)
			s.skillStageStore().Delete(bundle.PlanID)
		}
		if iErr != nil {
			return nil, bad(iErr.Error())
		}
		s.invalidateSWRCachePrefix("swr_skill_market_v1:")
		s.Emit("skills", map[string]any{"updated": true, "id": sk.ID})
		all, _ := mgr.List()
		return map[string]any{
			"ok":     true,
			"mode":   "installed_single",
			"skill":  sk,
			"items":  all,
			"aiUsed": false,
		}, nil
	}

	// Case 2: Multi-skill repo (>= 2 SKILL.md) -> heuristic first, optional lightweight AI refinement.
	if len(bundle.StandardSkills) >= 1 {
		suites := skills.AnalyzeSuiteHeuristic(bundle)
		aiUsed := false
		aiNote := ""
		if len(bundle.StandardSkills) >= 2 && useAI {
			if refined, note, rErr := s.aiRefineScannedSuites(ctx, bundle, suites, modelRef); rErr == nil && len(refined) > 0 {
				suites = refined
				aiUsed = true
				aiNote = note
			} else if rErr != nil {
				aiNote = "AI 暂未连接，已自动按目录/前缀与引用关系完成智能归组（可直接安装）"
			}
		}

		items := buildPlanItemsFromScan(bundle, suites)
		s.skillStageStore().Put(bundle)
		return map[string]any{
			"ok":          true,
			"mode":        "preview",
			"aiConverted": false,
			"planId":      bundle.PlanID,
			"sourceKind":  bundle.Source.Kind,
			"repoLabel":   bundle.RepoLabel,
			"repoUrl":     bundle.Source.CanonicalURL,
			"aiUsed":      aiUsed,
			"aiNote":      aiNote,
			"suites":      suites,
			"items":       items,
		}, nil
	}

	// Case 3: Non-standard repo (0 SKILL.md found) -> AI extracts & synthesizes valid SKILL.md file(s).
	if len(bundle.FallbackDocs) == 0 {
		s.skillStageStore().Put(bundle)
		s.skillStageStore().Delete(bundle.PlanID)
		return nil, bad("该仓库或目录中既没有 SKILL.md，也没有可供提取的 Markdown/提示词文档")
	}
	if !useAI {
		s.skillStageStore().Put(bundle)
		s.skillStageStore().Delete(bundle.PlanID)
		return nil, bad("未找到标准 SKILL.md，请开启 AI 辅助识别来自动提炼规范 Skill")
	}

	convertedItems, suites, summaryNote, cErr := s.aiConvertNonStandardRepo(ctx, bundle, modelRef)
	if cErr != nil {
		s.skillStageStore().Put(bundle)
		s.skillStageStore().Delete(bundle.PlanID)
		return nil, bad("未检测到标准 SKILL.md，尝试由 AI 自动提炼时失败：" + cErr.Error())
	}
	s.skillStageStore().Put(bundle)
	return map[string]any{
		"ok":          true,
		"mode":        "preview",
		"aiConverted": true,
		"planId":      bundle.PlanID,
		"sourceKind":  bundle.Source.Kind,
		"repoLabel":   bundle.RepoLabel,
		"repoUrl":     bundle.Source.CanonicalURL,
		"aiUsed":      true,
		"aiNote":      firstStr(summaryNote, "该仓库非标准 Skill 目录结构，AI 已根据文档自动提炼为规范 SKILL.md（可预览微调后一键安装）"),
		"suites":      suites,
		"items":       convertedItems,
	}, nil
}

func buildPlanItemsFromScan(bundle *skills.ScanBundle, suites []skills.HeuristicSuiteGroup) []SmartInstallPlanItem {
	// Map skill ID -> assigned group role
	type assign struct {
		suiteID   string
		suiteName string
		suiteKind string
		role      string
		parentID  string
	}
	byID := map[string]assign{}
	for _, g := range suites {
		if g.SuiteKind == skills.SuiteKindRouter && g.EntryID != "" {
			byID[g.EntryID] = assign{
				suiteID:   g.SuiteID,
				suiteName: g.SuiteName,
				suiteKind: g.SuiteKind,
				role:      skills.SkillRoleEntry,
			}
		}
		for _, sub := range g.SubIDs {
			if sub == g.EntryID {
				continue
			}
			byID[sub] = assign{
				suiteID:   g.SuiteID,
				suiteName: g.SuiteName,
				suiteKind: g.SuiteKind,
				role:      skills.SkillRoleSub,
				parentID:  g.EntryID,
			}
		}
	}

	items := make([]SmartInstallPlanItem, 0, len(bundle.StandardSkills))
	for _, sk := range bundle.StandardSkills {
		a, ok := byID[sk.ID]
		role := skills.SkillRoleStandalone
		if ok && a.role != "" {
			role = a.role
		}
		items = append(items, SmartInstallPlanItem{
			ID:          sk.ID,
			Name:        sk.Name,
			Description: sk.Description,
			Version:     sk.Version,
			RelDir:      sk.RelDir,
			Content:     sk.Content,
			ExtraFiles:  sk.ExtraFiles,
			SuiteID:     a.suiteID,
			SuiteName:   a.suiteName,
			SuiteKind:   a.suiteKind,
			Role:        role,
			ParentID:    a.parentID,
			OriginKind:  "standard",
			Selected:    true,
		})
	}
	return items
}

func (s *Server) skillSmartCommit(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		PlanID  string                 `json:"planId"`
		Flatten bool                   `json:"flatten"`
		Items   []SmartInstallPlanItem `json:"items"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	if len(body.Items) == 0 {
		return nil, bad("没有可安装的 Skill 条目")
	}

	bundle, hasBundle := s.skillStageStore().Get(body.PlanID)
	defer func() {
		if body.PlanID != "" {
			s.skillStageStore().Delete(body.PlanID)
		}
	}()

	scannedByID := map[string]skills.ScannedSkill{}
	scannedByRel := map[string]skills.ScannedSkill{}
	repoURL := ""
	sourceTag := "smart-install"
	if hasBundle && bundle != nil {
		repoURL = bundle.Source.CanonicalURL
		sourceTag = firstStr(bundle.Source.CanonicalURL, bundle.Source.LocalPath, bundle.Source.Raw, "smart-install")
		for _, sk := range bundle.StandardSkills {
			scannedByID[sk.ID] = sk
			if sk.RelDir != "" {
				scannedByRel[sk.RelDir] = sk
			}
		}
	}

	mgr := s.skillsManager()
	installed := make([]skills.Skill, 0, len(body.Items))
	failed := make([]map[string]string, 0)

	for _, it := range body.Items {
		if !it.Selected {
			continue
		}
		opts := skills.InstallMetaOptions{
			PreferredID: it.ID,
			Source:      sourceTag,
			RepoURL:     repoURL,
			RepoSubpath: it.RelDir,
			OriginKind:  firstStr(it.OriginKind, "standard"),
		}
		if body.Flatten {
			opts.Role = skills.SkillRoleStandalone
		} else {
			opts.SuiteID = it.SuiteID
			opts.SuiteName = it.SuiteName
			opts.SuiteKind = it.SuiteKind
			opts.Role = firstStr(it.Role, skills.SkillRoleStandalone)
			opts.ParentID = it.ParentID
		}

		// Prefer copying the full staged directory (with references/templates) for unmodified standard skills.
		var (
			sk  skills.Skill
			err error
		)
		matchedScan, foundScan := scannedByID[it.ID]
		if !foundScan && it.RelDir != "" {
			matchedScan, foundScan = scannedByRel[it.RelDir]
		}
		contentEdited := foundScan && strings.TrimSpace(it.Content) != "" &&
			strings.TrimSpace(strings.ReplaceAll(it.Content, "\r\n", "\n")) != strings.TrimSpace(matchedScan.Content)

		if foundScan && matchedScan.AbsDir != "" && it.OriginKind != "ai-converted" {
			sk, err = mgr.InstallFromDirWithMeta(matchedScan.AbsDir, opts)
			if err == nil && contentEdited {
				sk, err = mgr.UpdateContent(sk.ID, it.Content)
			}
		} else {
			sk, err = mgr.InstallInlineWithMeta(it.ID, it.Name, it.Description, it.Content, opts)
		}
		if err != nil {
			failed = append(failed, map[string]string{"id": firstStr(it.ID, it.Name), "error": err.Error()})
			continue
		}
		installed = append(installed, sk)
	}

	if len(installed) == 0 && len(failed) > 0 {
		return nil, bad("安装失败：" + failed[0]["error"])
	}
	if len(installed) > 0 {
		s.invalidateSWRCachePrefix("swr_skill_market_v1:")
		s.Emit("skills", map[string]any{"updated": true, "installedCount": len(installed)})
	}
	all, _ := mgr.List()
	if all == nil {
		all = []skills.Skill{}
	}
	return map[string]any{
		"ok":        true,
		"installed": installed,
		"failed":    failed,
		"items":     all,
	}, nil
}

func (s *Server) skillOrganizePreview(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	var body struct {
		ModelRef string `json:"modelRef"`
		UseAI    *bool  `json:"useAi"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		_ = decode(r, &body)
	}
	useAI := true
	if body.UseAI != nil {
		useAI = *body.UseAI
	}

	mgr := s.skillsManager()
	all, err := mgr.List()
	if err != nil {
		return nil, err
	}
	var userSkills []skills.Skill
	for _, sk := range all {
		if !sk.Builtin {
			userSkills = append(userSkills, sk)
		}
	}
	if len(userSkills) < 2 {
		return map[string]any{
			"ok":             true,
			"aiUsed":         false,
			"aiNote":         "当前可整理的第三方 Skill 少于 2 个，暂无需归组",
			"groups":         []skills.HeuristicSuiteGroup{},
			"ungroupedCount": len(userSkills),
		}, nil
	}

	groups := skills.AnalyzeInstalledHeuristic(userSkills)
	aiUsed := false
	aiNote := ""
	if useAI {
		if refined, note, rErr := s.aiOrganizeInstalledSkills(ctx, userSkills, groups, strings.TrimSpace(body.ModelRef)); rErr == nil {
			groups = refined
			aiUsed = true
			aiNote = note
		} else {
			aiNote = "AI 暂未连接，已按前缀与正文引用关系生成免费归组建议"
		}
	}
	if groups == nil {
		groups = []skills.HeuristicSuiteGroup{}
	}
	groupedIDs := map[string]bool{}
	for _, g := range groups {
		if g.EntryID != "" {
			groupedIDs[g.EntryID] = true
		}
		for _, sub := range g.SubIDs {
			groupedIDs[sub] = true
		}
	}
	ungrouped := 0
	for _, sk := range userSkills {
		if !groupedIDs[sk.ID] {
			ungrouped++
		}
	}
	return map[string]any{
		"ok":             true,
		"aiUsed":         aiUsed,
		"aiNote":         aiNote,
		"groups":         groups,
		"ungroupedCount": ungrouped,
	}, nil
}

func (s *Server) skillOrganizeApply(w http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		ResetAll bool                         `json:"resetAll"`
		Groups   []skills.HeuristicSuiteGroup `json:"groups"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	mgr := s.skillsManager()
	if body.ResetAll {
		if err := mgr.ResetAllHierarchy(); err != nil {
			return nil, bad(err.Error())
		}
	} else {
		if err := mgr.ResetAllHierarchy(); err != nil {
			return nil, bad(err.Error())
		}
		patches := buildHierarchyPatchesFromGroups(body.Groups)
		if len(patches) > 0 {
			if err := mgr.UpdateHierarchy(patches); err != nil {
				return nil, bad(err.Error())
			}
		}
	}
	s.Emit("skills", map[string]any{"updated": true, "organized": true})
	all, _ := mgr.List()
	if all == nil {
		all = []skills.Skill{}
	}
	return map[string]any{"ok": true, "items": all}, nil
}

func (s *Server) skillSuitePatch(w http.ResponseWriter, r *http.Request) (any, error) {
	suiteID := skills.SanitizeID(r.PathValue("suiteId"))
	if suiteID == "" {
		return nil, bad("缺少套件 ID")
	}
	var body struct {
		Enabled   *bool   `json:"enabled"`
		SuiteName *string `json:"suiteName"`
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	mgr := s.skillsManager()
	if body.SuiteName != nil && strings.TrimSpace(*body.SuiteName) != "" {
		if _, err := mgr.RenameSuite(suiteID, *body.SuiteName); err != nil {
			return nil, bad(err.Error())
		}
	}
	if body.Enabled != nil {
		if _, err := mgr.SetSuiteEnabled(suiteID, *body.Enabled); err != nil {
			return nil, bad(err.Error())
		}
	}
	s.invalidateSWRCachePrefix("swr_skill_market_v1:")
	s.Emit("skills", map[string]any{"updated": true, "suiteId": suiteID})
	all, _ := mgr.List()
	return map[string]any{"ok": true, "items": all}, nil
}

func (s *Server) skillSuiteRemove(w http.ResponseWriter, r *http.Request) (any, error) {
	suiteID := skills.SanitizeID(r.PathValue("suiteId"))
	if suiteID == "" {
		return nil, bad("缺少套件 ID")
	}
	mgr := s.skillsManager()
	removed, err := mgr.RemoveSuite(suiteID)
	if err != nil {
		return nil, bad(err.Error())
	}
	s.invalidateSWRCachePrefix("swr_skill_market_v1:")
	s.Emit("skills", map[string]any{"updated": true, "removedSuite": suiteID, "removedCount": removed})
	all, _ := mgr.List()
	return map[string]any{"ok": true, "removed": removed, "items": all}, nil
}

// ==================== AI Helpers (Lightweight Refinement & Non-Standard Conversion) ====================

func (s *Server) aiRefineScannedSuites(
	ctx context.Context,
	bundle *skills.ScanBundle,
	heuristic []skills.HeuristicSuiteGroup,
	modelRef string,
) ([]skills.HeuristicSuiteGroup, string, error) {
	type compactItem struct {
		ID       string   `json:"id"`
		Name     string   `json:"name"`
		Desc     string   `json:"desc"`
		RelDir   string   `json:"relDir"`
		Mentions []string `json:"mentions,omitempty"`
	}
	catalog := make([]compactItem, 0, len(bundle.StandardSkills))
	validIDs := map[string]bool{}
	for _, sk := range bundle.StandardSkills {
		validIDs[sk.ID] = true
		catalog = append(catalog, compactItem{
			ID:       sk.ID,
			Name:     sk.Name,
			Desc:     firstNRunes(sk.Description, 90),
			RelDir:   sk.RelDir,
			Mentions: sk.Mentions,
		})
	}
	catJSON, _ := json.Marshal(catalog)
	heurJSON, _ := json.Marshal(heuristic)

	var readmeHint strings.Builder
	for _, d := range bundle.FallbackDocs {
		readmeHint.WriteString("--- " + d.RelPath + " ---\n")
		readmeHint.WriteString(firstNRunes(d.Excerpt, 1200) + "\n")
	}

	sysPrompt := `你是 Agent Skill 套件结构整理专家。给定一个仓库内扫描出的全部 SKILL.md 摘要，请判定它们应该如何分组展示，让用户不被几十个零碎子技能刷屏。
规则：
1. 若存在 1 个明显的总入口/调度台/编排器（例如 dbs 调度众多 dbs-* 子技能），设 suiteKind="router"，填写 entryId，其余相关子技能放入 subIds。
2. 若是一组同源但互相独立的工具（例如画图/翻译/漫画工具箱，没有单一总调度台），设 suiteKind="collection"，entryId 留空，将它们放入 subIds 折叠收纳。
3. 每个 skill id 只能出现一次，且必须严格来自输入的 catalog 列表，禁止编造 ID。
4. 给每个 suite 起简洁易懂的中文 suiteName（如「商业工具箱」「宝玉视觉工具集」），并写一句不超过 30 字的 reason。
5. 严格只输出 JSON：{"note":"一句话总结","suites":[{"suiteId":"...","suiteName":"...","suiteKind":"router|collection","entryId":"","subIds":["..."],"reason":"..."}]}`

	userMsg := fmt.Sprintf("仓库名称：%s\n\n扫描到的 Skill 目录（%d 个）：\n%s\n\n初步启发式分组参考：\n%s\n\n仓库文档摘录：\n%s",
		bundle.RepoLabel, len(catalog), string(catJSON), string(heurJSON), readmeHint.String())

	res, err := s.executeHostChatWithJSONFallback(ctx, hostChatRequest{
		ModelRef:  modelRef,
		System:    sysPrompt,
		Messages:  []providers.ChatMessage{{Role: "user", Content: userMsg}},
		JSONMode:  true,
		MaxTokens: 2048,
	})
	if err != nil {
		return nil, "", err
	}
	var parsed struct {
		Note   string                       `json:"note"`
		Suites []skills.HeuristicSuiteGroup `json:"suites"`
	}
	if err := unmarshalLooseJSON(asString(res["text"]), &parsed); err != nil {
		return nil, "", err
	}
	cleaned := sanitizeAIGroups(parsed.Suites, validIDs)
	if len(cleaned) == 0 {
		return nil, "", fmt.Errorf("AI 未返回有效分组")
	}
	return cleaned, strings.TrimSpace(parsed.Note), nil
}

func (s *Server) aiOrganizeInstalledSkills(
	ctx context.Context,
	installed []skills.Skill,
	heuristic []skills.HeuristicSuiteGroup,
	modelRef string,
) ([]skills.HeuristicSuiteGroup, string, error) {
	type compact struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Desc   string `json:"desc"`
		Source string `json:"source,omitempty"`
	}
	list := make([]compact, 0, len(installed))
	validIDs := map[string]bool{}
	for _, sk := range installed {
		validIDs[sk.ID] = true
		list = append(list, compact{
			ID:     sk.ID,
			Name:   sk.Name,
			Desc:   firstNRunes(sk.Description, 90),
			Source: firstNRunes(sk.Source, 60),
		})
	}
	listJSON, _ := json.Marshal(list)
	heurJSON, _ := json.Marshal(heuristic)

	sysPrompt := `你是 Agent Skill 整理助手。用户已安装了多个平铺的 Skill，请找出明显属于同一套工具箱/主入口套件的 Skill 进行归组折叠；完全无关的独立单技能不要强行凑组（直接不放入 groups 即可）。
规则：
1. 有明确总入口调度台（如 dbs + dbs-*）设 suiteKind="router" 并填 entryId；平行工具集设 suiteKind="collection" 且 entryId 留空。
2. 每个 group 至少包含 2 个有效 Skill ID（entryId + subIds 总数 >= 2），所有 ID 必须严格来自输入列表。
3. 严格只输出 JSON：{"note":"一句话总结","groups":[{"suiteId":"...","suiteName":"中文套件名","suiteKind":"router|collection","entryId":"","subIds":["..."],"reason":"简短归组原因"}]}`

	userMsg := fmt.Sprintf("当前已安装 Skill（%d 个）：\n%s\n\n启发式参考：\n%s", len(list), string(listJSON), string(heurJSON))
	res, err := s.executeHostChatWithJSONFallback(ctx, hostChatRequest{
		ModelRef:  modelRef,
		System:    sysPrompt,
		Messages:  []providers.ChatMessage{{Role: "user", Content: userMsg}},
		JSONMode:  true,
		MaxTokens: 2048,
	})
	if err != nil {
		return nil, "", err
	}
	var parsed struct {
		Note   string                       `json:"note"`
		Groups []skills.HeuristicSuiteGroup `json:"groups"`
	}
	if err := unmarshalLooseJSON(asString(res["text"]), &parsed); err != nil {
		return nil, "", err
	}
	return sanitizeAIGroups(parsed.Groups, validIDs), strings.TrimSpace(parsed.Note), nil
}

func (s *Server) aiConvertNonStandardRepo(
	ctx context.Context,
	bundle *skills.ScanBundle,
	modelRef string,
) ([]SmartInstallPlanItem, []skills.HeuristicSuiteGroup, string, error) {
	var docsBuf strings.Builder
	for _, d := range bundle.FallbackDocs {
		docsBuf.WriteString(fmt.Sprintf("\n=== FILE: %s (%s) ===\n%s\n", d.RelPath, d.Kind, d.Excerpt))
	}
	treeText := strings.Join(bundle.FileTreeSample, "\n")

	sysPrompt := `你是 Agent Skill 规范转化专家。用户提供了一个非规范仓库（目录里没有标准 SKILL.md），请根据仓库文件树和文档内容，将其核心提示词、工作流、规则与方法论精准提炼为标准可用的 SKILL.md。
规则：
1. 若仓库只聚焦 1 个主题，生成 1 个独立 Skill（role="standalone"）。
2. 若仓库包含多个独立子工作流/子提示词（≥2 个），请提炼为 1 个主入口调度 Skill（role="entry"）+ N 个子 Skill（role="sub"，最多 6 个最核心的，避免碎片化），共享同一个 suiteId 与中文 suiteName。
3. 每个 Skill 的 content 必须以规范 YAML frontmatter 开头（含 name 与 description），正文清晰可执行、保留原仓库关键规则与步骤，不要空洞套话。
4. id 只能使用小写字母、数字与连字符（如 my-writing-skill）。
5. 严格只输出 JSON：
{
  "note": "一句话说明提炼结果",
  "suite": {"suiteId":"","suiteName":"","suiteKind":"router|collection"},
  "skills": [
    {"id":"...","name":"中文或易懂名称","description":"一句话适用场景与能力","role":"standalone|entry|sub","content":"---\nname: ...\ndescription: ...\n---\n\n..."}
  ]
}`

	userMsg := fmt.Sprintf("仓库名：%s\n来源：%s\n\n文件树抽样：\n%s\n\n精选文档内容：\n%s",
		bundle.RepoLabel, firstStr(bundle.Source.CanonicalURL, bundle.Source.Raw), treeText, docsBuf.String())

	res, err := s.executeHostChatWithJSONFallback(ctx, hostChatRequest{
		ModelRef:  modelRef,
		System:    sysPrompt,
		Messages:  []providers.ChatMessage{{Role: "user", Content: userMsg}},
		JSONMode:  true,
		MaxTokens: 4096,
	})
	if err != nil {
		return nil, nil, "", err
	}
	var parsed struct {
		Note  string `json:"note"`
		Suite struct {
			SuiteID   string `json:"suiteId"`
			SuiteName string `json:"suiteName"`
			SuiteKind string `json:"suiteKind"`
		} `json:"suite"`
		Skills []struct {
			ID          string `json:"id"`
			Name        string `json:"name"`
			Description string `json:"description"`
			Role        string `json:"role"`
			Content     string `json:"content"`
		} `json:"skills"`
	}
	if err := unmarshalLooseJSON(asString(res["text"]), &parsed); err != nil {
		return nil, nil, "", fmt.Errorf("AI 返回结构解析失败：%w", err)
	}
	if len(parsed.Skills) == 0 {
		return nil, nil, "", fmt.Errorf("未能从仓库文档中提炼出可用 Skill 内容")
	}

	suiteID := skills.SanitizeID(firstStr(parsed.Suite.SuiteID, bundle.RepoLabel))
	suiteName := firstStr(strings.TrimSpace(parsed.Suite.SuiteName), bundle.RepoLabel)
	isMulti := len(parsed.Skills) > 1
	entryID := ""
	items := make([]SmartInstallPlanItem, 0, len(parsed.Skills))
	usedID := map[string]bool{}
	for idx, sk := range parsed.Skills {
		content := strings.TrimSpace(strings.ReplaceAll(sk.Content, "\r\n", "\n"))
		if content == "" {
			continue
		}
		pName, pDesc, _, _ := skills.ParseFrontmatterFull(content)
		name := firstStr(strings.TrimSpace(sk.Name), pName, fmt.Sprintf("%s-%d", bundle.RepoLabel, idx+1))
		desc := firstStr(strings.TrimSpace(sk.Description), pDesc)
		id := skills.SanitizeID(firstStr(sk.ID, name))
		if id == "" || id == skills.BuiltinHandrawSkillID {
			id = skills.SanitizeID(fmt.Sprintf("%s-%d", bundle.RepoLabel, idx+1))
		}
		if usedID[id] {
			id = fmt.Sprintf("%s-%d", id, idx+1)
		}
		usedID[id] = true

		role := skills.SkillRoleStandalone
		if isMulti {
			switch strings.ToLower(strings.TrimSpace(sk.Role)) {
			case skills.SkillRoleEntry:
				if entryID == "" {
					role = skills.SkillRoleEntry
					entryID = id
				} else {
					role = skills.SkillRoleSub
				}
			case skills.SkillRoleSub:
				role = skills.SkillRoleSub
			default:
				if idx == 0 && entryID == "" {
					role = skills.SkillRoleEntry
					entryID = id
				} else {
					role = skills.SkillRoleSub
				}
			}
		}

		it := SmartInstallPlanItem{
			ID:          id,
			Name:        name,
			Description: desc,
			Content:     content,
			Role:        role,
			OriginKind:  "ai-converted",
			Selected:    true,
		}
		if isMulti {
			it.SuiteID = suiteID
			it.SuiteName = suiteName
			if entryID != "" {
				it.SuiteKind = skills.SuiteKindRouter
			} else {
				it.SuiteKind = skills.SuiteKindCollection
			}
		}
		items = append(items, it)
	}
	if len(items) == 0 {
		return nil, nil, "", fmt.Errorf("AI 提炼结果内容为空")
	}

	var suites []skills.HeuristicSuiteGroup
	if isMulti {
		var subIDs []string
		for i := range items {
			if items[i].Role == skills.SkillRoleSub {
				items[i].ParentID = entryID
				subIDs = append(subIDs, items[i].ID)
			}
		}
		skind := skills.SuiteKindCollection
		if entryID != "" {
			skind = skills.SuiteKindRouter
		}
		suites = append(suites, skills.HeuristicSuiteGroup{
			SuiteID:   suiteID,
			SuiteName: suiteName,
			SuiteKind: skind,
			EntryID:   entryID,
			SubIDs:    subIDs,
			Reason:    firstStr(strings.TrimSpace(parsed.Note), "AI 从非规范仓库自动提炼并归组"),
		})
	}
	return items, suites, strings.TrimSpace(parsed.Note), nil
}

func sanitizeAIGroups(raw []skills.HeuristicSuiteGroup, validIDs map[string]bool) []skills.HeuristicSuiteGroup {
	claimed := map[string]bool{}
	var out []skills.HeuristicSuiteGroup
	for idx, g := range raw {
		entryID := skills.SanitizeID(g.EntryID)
		if entryID != "" && (!validIDs[entryID] || claimed[entryID]) {
			entryID = ""
		}
		var subs []string
		for _, sID := range g.SubIDs {
			sID = skills.SanitizeID(sID)
			if sID == "" || sID == entryID || !validIDs[sID] || claimed[sID] {
				continue
			}
			claimed[sID] = true
			subs = append(subs, sID)
		}
		if entryID != "" {
			claimed[entryID] = true
		}
		total := len(subs)
		if entryID != "" {
			total++
		}
		if total < 2 {
			continue
		}
		skind := g.SuiteKind
		if entryID != "" {
			skind = skills.SuiteKindRouter
		} else {
			skind = skills.SuiteKindCollection
		}
		sid := skills.SanitizeID(firstStr(g.SuiteID, entryID, fmt.Sprintf("suite-%d", idx+1)))
		sname := firstStr(strings.TrimSpace(g.SuiteName), sid)
		out = append(out, skills.HeuristicSuiteGroup{
			SuiteID:   sid,
			SuiteName: sname,
			SuiteKind: skind,
			EntryID:   entryID,
			SubIDs:    subs,
			Reason:    strings.TrimSpace(g.Reason),
		})
	}
	return out
}
