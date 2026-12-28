package server

import (
	"net/http"
	"strings"
)

// A chapter refresh only changes inputs. Never accept a replacement storyboard,
// generated output, approval or task state from the canvas.
type chapterRefreshRequest struct {
	CanvasID  string      `json:"canvasId"`
	NodeID    string      `json:"nodeId"`
	TopicID   string      `json:"topicId"`
	UpdatedAt string      `json:"updatedAt"`
	Source    *string     `json:"source,omitempty"`
	Bible     *NovelBible `json:"bible,omitempty"`
}

func (s *Server) canvasBatchRefreshChapter(_ http.ResponseWriter, req *http.Request) (any, error) {
	var in chapterRefreshRequest
	if err := decode(req, &in); err != nil {
		return nil, err
	}
	if (in.Source == nil) == (in.Bible == nil) {
		return nil, bad("请分别刷新改写稿或资产")
	}
	r, id := s.xhsBatch(), req.PathValue("id")
	r.mu.Lock()
	defer r.mu.Unlock()
	b, err := r.loadDoc(id)
	if err != nil {
		return nil, err
	}
	if b.WorkflowKind != WorkflowKindNovelPromo || len(b.Items) != 1 || b.Items[0].ID != in.TopicID ||
		in.CanvasID == "" || (b.CanvasID != "" && b.CanvasID != in.CanvasID) || b.NodeID != in.NodeID || in.NodeID == "" {
		return nil, conflict("分镜与当前章节不匹配，已保留原内容")
	}
	if b.UpdatedAt != in.UpdatedAt {
		return nil, conflict("分镜刚刚有改动，请重新刷新")
	}
	it := &b.Items[0]
	mediaKey := novelVideoTimelineDocID(id, it.ID)
	if _, busy := scriptMediaRunning.LoadOrStore(mediaKey, true); busy {
		return nil, conflict("本章正在合成音频或视频，请在完成后刷新")
	}
	defer scriptMediaRunning.Delete(mediaKey)
	if r.active[id] != nil || r.singleOps[id] > 0 || b.Status == "running" || it.VideoStatus == "planning" || it.VideoStatus == "tts" || it.VideoStatus == "rendering" {
		return nil, conflict("当前任务正在执行，请在完成后刷新")
	}
	for _, im := range r.resolveTopicSlideImages(*it) {
		if im != nil && (im.Status == "running" || im.Status == "queued") {
			return nil, conflict("请等出图结束后再刷新")
		}
	}
	if in.Bible != nil {
		next := NormalizeNovelBible(in.Bible)
		if next == nil || len(next.Characters)+len(next.Scenes)+len(next.Props) == 0 {
			return nil, bad("本章资产为空，已保留原内容")
		}
		if b.NovelBible != nil && b.NovelBible.ID != "" && next.ID != b.NovelBible.ID {
			return nil, conflict("关联资产库已变化，请核对后再刷新")
		}
		if next.Style != "" {
			b.VisualConfig.Style1, b.Persona.DefaultStyle = next.Style, next.Style
			if it.StyleOverride == "" && b.StyleStrategy == "single" {
				it.ResolvedStyle = next.Style
			}
		}
		b.NovelBible = next
	}
	changed := []int{}
	needsReplan := false
	if in.Source != nil {
		text := strings.TrimSpace(*in.Source)
		if text == "" {
			return nil, bad("改写稿为空，已保留原内容")
		}
		n := len(it.PlanSlides)
		before, after := parseNovelScript(it.SourceExcerpt, n), parseNovelScript(text, n)
		names := map[string]string{}
		if b.NovelBible != nil {
			for _, c := range b.NovelBible.Characters {
				for _, alias := range append([]string{c.ID, c.Name}, c.Aliases...) {
					if name := strings.ToLower(strings.TrimSpace(alias)); name != "" {
						names[name] = c.ID
					}
				}
			}
			// Line anchors are valid only for the text used to collect them.
			if text != it.SourceExcerpt {
				b.NovelBible.ShotLookNotes = nil
			}
		}
		if n > 0 && (!after.IsStructured() || after.Format() == ScriptFormatProse) {
			// Prose chapters have no per-page script markers to diff deterministically.
			// Save the updated source while preserving existing slides and images, and
			// signal the UI that the user may optionally replan the storyboard.
			needsReplan = true
		} else if n > 0 {
			if len(after.pages) != n {
				return nil, bad("无法按现有页数匹配改写稿，请检查旁白、对白和音效标记")
			}
			if !before.IsStructured() && after.IsStructured() {
				needsReplan = true
			}
			for i := range it.PlanSlides {
				sl := &it.PlanSlides[i]
				next := after.pageTopic(i)
				if len(before.pages) == n && before.pageTopic(i) == next {
					continue
				}
				if sl.Theme == "" || (len(before.pages) == n && strings.TrimSpace(sl.Theme) == before.pageTopic(i)) {
					sl.Theme = next
					sl.ThemeEdited = false
				}
				after.bindSlide(sl, i, names)
				changed = append(changed, i+1)
			}
		}
		it.SourceExcerpt = text
	}
	if err := r.saveDocLocked(b); err != nil {
		return nil, err
	}
	result := r.summaryView(b)
	result["changedPages"] = changed
	if needsReplan {
		result["needsReplan"] = true
		result["message"] = "改写稿已刷新，已有分镜与成图已保留；如需按新文稿重排分镜，可在导演台重新规划"
	}
	return result, nil
}
