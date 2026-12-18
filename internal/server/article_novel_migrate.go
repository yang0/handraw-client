package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

func (s *Server) findPendingLegacyNovelProjects(vaultRoot string) []*NovelProject {
	all := s.listNovelProjects()
	if len(all) == 0 {
		return nil
	}
	existing := s.listArticleNovelBooksInVault(vaultRoot)
	migratedIDs := map[string]bool{}
	for _, bk := range existing {
		if lid := strings.TrimSpace(asString(bk["legacyProjectId"])); lid != "" {
			migratedIDs[lid] = true
		}
	}
	var pending []*NovelProject
	for _, p := range all {
		if p == nil || p.ID == "" || migratedIDs[p.ID] {
			continue
		}
		if strings.TrimSpace(p.ArticleBookDir) != "" {
			continue
		}
		pending = append(pending, p)
	}
	return pending
}

func (s *Server) articleNovelLegacyStatus(_ http.ResponseWriter, _ *http.Request) (any, error) {
	vaultRoot, err := s.activeArticleVaultDir()
	if err != nil {
		return map[string]any{"pendingCount": 0, "items": []any{}}, nil
	}
	pending := s.findPendingLegacyNovelProjects(vaultRoot)
	items := make([]map[string]any, 0, len(pending))
	for _, p := range pending {
		items = append(items, map[string]any{
			"id":           p.ID,
			"title":        p.Title,
			"chapterCount": len(p.Chapters),
			"hasBook":      strings.TrimSpace(p.BookID) != "",
			"assetKitId":   p.AssetKitID,
		})
	}
	return map[string]any{
		"pendingCount": len(items),
		"items":        items,
	}, nil
}

func (s *Server) articleNovelMigrateLegacy(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		ProjectID string `json:"projectId"`
	}
	_ = decode(r, &body)
	targetID := strings.TrimSpace(body.ProjectID)

	vaultRoot, err := s.activeArticleVaultDir()
	if err != nil {
		return nil, err
	}
	pending := s.findPendingLegacyNovelProjects(vaultRoot)
	migrated := make([]map[string]any, 0)
	firstIndexPath := ""

	for _, proj := range pending {
		if targetID != "" && proj.ID != targetID {
			continue
		}
		bookTitle := firstStr(strings.TrimSpace(proj.Title), "历史小说")
		bookAbs, folderName := pickUniqueSubdir(vaultRoot, bookTitle)
		if err := os.MkdirAll(bookAbs, 0o755); err != nil {
			continue
		}

		mode := "materialized"
		totalChapters := 0
		totalRunes := 0
		var links []string

		// Map existing legacy chapters by segmentIndex and seq for metadata preservation.
		chBySeg := map[int]NovelProjectChapter{}
		for _, ch := range proj.Chapters {
			if ch.SegmentIndex != nil {
				chBySeg[*ch.SegmentIndex] = ch
			}
		}

		if bid := strings.TrimSpace(proj.BookID); bid != "" {
			if bMeta, mErr := loadNovelBookMeta(bid); mErr == nil {
				if rawContent, cErr := loadNovelBookContent(bid); cErr == nil && len(bMeta.Segments) > 0 {
					totalChapters = len(bMeta.Segments)
					totalRunes = bMeta.TotalRunes
					useIndexed := len(bMeta.Segments) > articleNovelMaterializeMaxChapters || bMeta.TotalRunes > articleNovelMaterializeMaxRunes
					if useIndexed {
						mode = "indexed"
						srcDir := filepath.Join(bookAbs, articleNovelSourceDirName)
						_ = os.MkdirAll(srcDir, 0o755)
						_ = os.WriteFile(filepath.Join(srcDir, articleNovelSourceTextFile), []byte(rawContent), 0o644)
						entries := make([]articleNovelSourceEntry, 0, len(bMeta.Segments))
						for i, seg := range bMeta.Segments {
							entries = append(entries, articleNovelSourceEntry{
								Index:     i,
								Title:     seg.Title,
								ByteStart: seg.ByteStart,
								ByteEnd:   seg.ByteEnd,
								RuneCount: seg.RuneCount,
								Preview:   seg.Preview,
							})
							// Also materialize any segment that already had production progress.
							if legacyCh, ok := chBySeg[i]; ok && isChapterAlreadyProduced(&legacyCh) {
								if seg.ByteStart >= 0 && seg.ByteEnd <= len(rawContent) && seg.ByteEnd > seg.ByteStart {
									fname := formatChapterFileName(i+1, seg.Title)
									cm := map[string]string{
										"type":           "novel_chapter",
										"bookDir":        folderName,
										"title":          seg.Title,
										"seq":            strconv.Itoa(i + 1),
										"segmentIndex":   strconv.Itoa(i),
										"status":         firstStr(legacyCh.Status, "draft"),
										"canvasId":       legacyCh.CanvasID,
										"doneImages":     strconv.Itoa(legacyCh.DoneImages),
										"handoffSummary": legacyCh.HandoffSummary,
									}
									mdBody := strings.TrimSpace(rawContent[seg.ByteStart:seg.ByteEnd])
									if !strings.HasPrefix(mdBody, "#") {
										mdBody = "# " + seg.Title + "\n\n" + mdBody
									}
									_ = os.WriteFile(filepath.Join(bookAbs, fname), []byte(renderSimpleYAMLFrontmatter(cm, []string{"type", "bookDir", "title", "seq", "segmentIndex", "status", "canvasId", "doneImages", "handoffSummary"}, mdBody+"\n")), 0o644)
								}
							}
						}
						idxRaw, _ := json.MarshalIndent(entries, "", "  ")
						_ = os.WriteFile(filepath.Join(srcDir, articleNovelSourceIndexFile), idxRaw, 0o644)
					} else {
						for i, seg := range bMeta.Segments {
							if seg.ByteStart < 0 || seg.ByteEnd > len(rawContent) || seg.ByteEnd <= seg.ByteStart {
								continue
							}
							fname := formatChapterFileName(i+1, seg.Title)
							cm := map[string]string{
								"type":    "novel_chapter",
								"bookDir": folderName,
								"title":   seg.Title,
								"seq":     strconv.Itoa(i + 1),
								"status":  "draft",
							}
							if legacyCh, ok := chBySeg[i]; ok {
								cm["status"] = firstStr(legacyCh.Status, "draft")
								cm["canvasId"] = legacyCh.CanvasID
								if legacyCh.DoneImages > 0 {
									cm["doneImages"] = strconv.Itoa(legacyCh.DoneImages)
								}
								cm["handoffSummary"] = legacyCh.HandoffSummary
							}
							mdBody := strings.TrimSpace(rawContent[seg.ByteStart:seg.ByteEnd])
							if !strings.HasPrefix(mdBody, "#") {
								mdBody = "# " + seg.Title + "\n\n" + mdBody
							}
							_ = os.WriteFile(filepath.Join(bookAbs, fname), []byte(renderSimpleYAMLFrontmatter(cm, []string{"type", "bookDir", "title", "seq", "status", "canvasId", "doneImages", "handoffSummary"}, mdBody+"\n")), 0o644)
							links = append(links, strings.TrimSuffix(fname, ".md"))
						}
					}
				}
			}
		}

		// If no book segments existed, materialize metadata-only chapter stubs preserving canvasId/handoffSummary.
		if totalChapters == 0 && len(proj.Chapters) > 0 {
			totalChapters = len(proj.Chapters)
			for i, ch := range proj.Chapters {
				seq := ch.Seq
				if seq <= 0 {
					seq = i + 1
				}
				t := firstStr(strings.TrimSpace(ch.Title), fmt.Sprintf("第 %d 章", seq))
				fname := formatChapterFileName(seq, t)
				cm := map[string]string{
					"type":           "novel_chapter",
					"bookDir":        folderName,
					"title":          t,
					"seq":            strconv.Itoa(seq),
					"status":         firstStr(ch.Status, "draft"),
					"canvasId":       ch.CanvasID,
					"doneImages":     strconv.Itoa(ch.DoneImages),
					"handoffSummary": ch.HandoffSummary,
				}
				mdBody := "# " + t + "\n\n"
				if ch.StoryCore != "" {
					mdBody += "> 梗概：" + ch.StoryCore + "\n\n"
				}
				if ch.HandoffSummary != "" {
					mdBody += ch.HandoffSummary + "\n"
				}
				_ = os.WriteFile(filepath.Join(bookAbs, fname), []byte(renderSimpleYAMLFrontmatter(cm, []string{"type", "bookDir", "title", "seq", "status", "canvasId", "doneImages", "handoffSummary"}, mdBody)), 0o644)
				links = append(links, strings.TrimSuffix(fname, ".md"))
			}
		}

		bookMeta := map[string]string{
			"type":            "novel_book",
			"title":           bookTitle,
			"assetKitId":      strings.TrimSpace(proj.AssetKitID),
			"defaultStyleId":  strings.TrimSpace(proj.Style),
			"narrativePov":    strings.TrimSpace(proj.NarrativePOV),
			"adaptStyle":      strings.TrimSpace(proj.AdaptStyle),
			"mode":            mode,
			"totalChapters":   strconv.Itoa(totalChapters),
			"totalRunes":      strconv.Itoa(totalRunes),
			"legacyProjectId": proj.ID,
		}
		indexRel := path.Join(folderName, articleNovelIndexFileName)
		_ = os.WriteFile(filepath.Join(bookAbs, articleNovelIndexFileName), []byte(renderNovelIndexMarkdown(bookMeta, links)), 0o644)
		if firstIndexPath == "" {
			firstIndexPath = indexRel
		}
		migrated = append(migrated, map[string]any{
			"projectId": proj.ID,
			"title":     bookTitle,
			"bookDir":   folderName,
			"indexPath": indexRel,
			"mode":      mode,
		})
	}

	if len(migrated) > 0 {
		invalidateVaultLinkIndex(vaultRoot)
	}
	return map[string]any{
		"ok":             true,
		"migratedCount":  len(migrated),
		"items":          migrated,
		"firstIndexPath": firstIndexPath,
	}, nil
}
