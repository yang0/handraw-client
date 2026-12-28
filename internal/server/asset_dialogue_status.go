package server

import (
	"net/http"
	"strings"
)

// Absence of an attributed line is meaningful only if the source was read.
type dialogueCoverage struct {
	read, ambiguous, uncertain map[string]bool
	partial                    bool
}

func (c *dialogueCoverage) covers(ch NovelCharacter) bool {
	if c.uncertain[ch.ID] {
		return false
	}
	for _, name := range append([]string{ch.Name}, ch.Aliases...) {
		if c.ambiguous[strings.ToLower(strings.TrimSpace(name))] {
			return false
		}
	}
	keys := append([]string{}, ch.ChapterKeys...)
	for _, l := range ch.Looks {
		keys = append(keys, l.ChapterKeys...)
	}
	if len(keys) == 0 {
		return len(c.read) > 0 && !c.partial
	}
	for _, k := range keys {
		if !c.read[k] {
			return false
		}
	}
	return true
}

// Return evidence only, never chapter text or voice samples. The workbench
// resolves the effective voice locally, including unsaved look overrides.
func (s *Server) assetDialogueStatus(_ http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		KitID      string           `json:"kitId"`
		Dir        string           `json:"dir"`
		Text       *string          `json:"text"`
		Characters []NovelCharacter `json:"characters"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	chars := req.Characters
	dir := strings.TrimSpace(req.Dir)
	if req.Text == nil {
		s.assetKitMu.Lock()
		kit, err := s.loadAssetKitDocUnlocked(req.KitID)
		s.assetKitMu.Unlock()
		if err != nil {
			return nil, err
		}
		chars = kit.Characters
		if dir == "" {
			dir = s.voiceNovelDir(kit.ID)
		}
		if dir != "" {
			m, err := loadNovelStudioManifest(dir)
			if err != nil || m.AssetKitID != kit.ID {
				dir = ""
			}
		}
	}
	v := newVoiceEvidence(chars)
	v.coverage = &dialogueCoverage{read: map[string]bool{}, ambiguous: map[string]bool{}}
	if req.Text != nil {
		if strings.TrimSpace(*req.Text) != "" {
			v.read(*req.Text)
			v.coverage.read["script"] = true
		}
	} else if dir != "" {
		v.readProject(dir, chars, false)
	}
	statuses := map[string]string{}
	for _, c := range chars {
		if req.Text != nil {
			c.ChapterKeys = nil
			c.Looks = nil
		}
		state := "unknown"
		if len(v.samples[c.ID]) > 0 {
			state = "spoken"
		} else if v.coverage.covers(c) {
			state = "silent"
		}
		statuses[c.ID] = state
	}
	return map[string]any{"statuses": statuses}, nil
}
