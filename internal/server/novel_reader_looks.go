package server

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// Reader choices are separate from the manuscript and the character's global default.
// Each document keeps ordered edits, including resets (empty LookID).
type readerLookEdit struct {
	Chapter       string `json:"chapter"`
	Adaptation    string `json:"adaptation,omitempty"`
	Path          string `json:"path,omitempty"`
	KitID         string `json:"kitId"`
	CharacterID   string `json:"characterId"`
	CharacterName string `json:"characterName"`
	LookID        string `json:"lookId"`
	LookLabel     string `json:"lookLabel,omitempty"`
	Scene         string `json:"scene"`
	Anchor        string `json:"anchor,omitempty"`
	Text          string `json:"text"`
	Line          int    `json:"line"`
	UpdatedAt     string `json:"updatedAt"`
}

func readerLookFile(dir, chapter string) string {
	return filepath.Join(dir, novelStudioPlanningDir, "角色造型关联", fmt.Sprintf("%x.json", sha256.Sum256([]byte(chapter))))
}

func readReaderLooks(dir, chapter string) ([]readerLookEdit, error) {
	data, err := os.ReadFile(readerLookFile(dir, chapter))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var edits []readerLookEdit
	if err := json.Unmarshal(data, &edits); err != nil {
		return nil, err
	}
	return edits, nil
}

func (s *Server) saveReaderLook(_ http.ResponseWriter, r *http.Request) (any, error) {
	var body struct {
		Dir string `json:"dir"`
		readerLookEdit
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	dir, err := s.activeNovelProjectDir(body.Dir)
	if err != nil {
		return nil, err
	}
	e := body.readerLookEdit
	if (e.Chapter == "" && e.Path == "") || e.Scene == "" || e.CharacterID == "" || e.KitID == "" || e.Text == "" || e.Line < 1 || (e.Anchor == "" && e.Scene == "intro") {
		return nil, bad("缺少章节、角色或正文定位信息")
	}
	m, err := loadNovelStudioManifest(dir)
	if err != nil || m == nil || m.AssetKitID != e.KitID {
		return nil, bad("项目关联的资产库已变更，请重新打开章节")
	}
	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	kit, err := s.loadAssetKitDocUnlocked(e.KitID)
	if err != nil {
		return nil, bad("无法读取角色资产库")
	}
	valid := false
	for _, ch := range kit.Characters {
		if ch.ID != e.CharacterID {
			continue
		}
		e.CharacterName, e.LookLabel = ch.Name, ""
		valid = e.LookID == ""
		for _, lk := range ch.Looks {
			if lk.ID == e.LookID && !isBaseModelLook(lk) {
				e.LookLabel = lk.Label
				valid = true
				break
			}
		}
		break
	}
	if !valid {
		return nil, bad("角色或造型已失效，请重新选择")
	}
	edits, err := readReaderLooks(dir, e.Chapter)
	if err != nil {
		return nil, bad("无法读取造型记录，已保留原文件")
	}
	e.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	data, err := json.MarshalIndent(append(edits, e), "", "  ")
	if err != nil {
		return nil, err
	}
	if err = writeJSONFileAtomic(readerLookFile(dir, e.Chapter), data); err != nil {
		return nil, err
	}
	return map[string]any{"edit": e}, nil
}
