package server

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/yang0/handraw-client/internal/store"
)

// Legacy files are content-addressed and can be shared by several characters.
// Store only a relative pointer outside the editable asset document. Saving a
// draft, switching looks or receiving a late autosave cannot reset playback.
type savedAudition struct {
	File string `json:"file"`
	Text string `json:"text"`
}

func characterAuditionKey(kitID, characterID string) string {
	return fmt.Sprintf("character-audition:%q:%q", kitID, characterID)
}

func (s *Server) auditionCharacter(kitID, characterID string) (NovelCharacter, error) {
	for _, c := range s.loadAssetKitCharacters(kitID) {
		if c.ID == characterID && characterID != "" {
			return c, nil
		}
	}
	return NovelCharacter{}, notFound("未找到该角色，请刷新资产库")
}

func auditionExists(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() <= 256 {
		return false
	}
	// Reject a large HTTP error page masquerading as a successful download.
	var head [512]byte
	n, err := f.Read(head[:])
	if err != nil || n < 4 {
		return false
	}
	return strings.HasPrefix(http.DetectContentType(head[:n]), "audio/") || (head[0] == 0xff && head[1]&0xe0 == 0xe0)
}

var privateTake = regexp.MustCompile(`^role_[0-9a-f]{12}\.mp3$`)

func (s *Server) rememberAudition(key, path, text string) error {
	if key == "" { // Timeline auditions are independent of the workbench.
		return nil
	}
	saved := false
	defer func() {
		if !saved && privateTake.MatchString(filepath.Base(path)) {
			_ = os.Remove(path)
		}
	}()
	if !auditionExists(path) {
		return bad("新试听音频不完整，请重试")
	}
	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	var old savedAudition
	if err := s.DB.GetKV(key, &old); err != nil && !errors.Is(err, store.ErrNotFound) {
		return bad("未能读取上次试听，原音频已保留")
	}
	if err := s.DB.SetKV(key, savedAudition{File: filepath.Base(path), Text: text}); err != nil {
		return bad("试听已生成，但未能保存试听记录，请检查数据目录空间和权限")
	}
	saved = true
	if privateTake.MatchString(old.File) && old.File != filepath.Base(path) {
		_ = os.Remove(filepath.Join(dataRoot(), "auditions", old.File))
	}
	return nil
}

// Old clients kept MP3s without a character index. Only an exact match to
// the saved audition settings is recoverable, never guess by modification time.
func legacyAudition(c NovelCharacter) savedAudition {
	text := firstStr(strings.TrimSpace(c.AuditionLine), "我一直记得，那天的风很轻，天也很蓝。")
	var file string
	if id := strings.TrimSpace(c.VoiceID); id != "" {
		file = seedTTSFileName(seedTTSSpeaker(id), 1.05, text)
	} else if prompt := strings.TrimSpace(c.VoicePrompt); prompt != "" {
		_, _, file = seedAuditionSpec(prompt, "character", strings.TrimSpace(c.Name), text, 1.05)
	}
	return savedAudition{File: file, Text: text}
}

func (s *Server) lastCharacterAudition(_ http.ResponseWriter, r *http.Request) (any, error) {
	kitID, id := r.PathValue("id"), r.PathValue("charId")
	c, err := s.auditionCharacter(kitID, id)
	if err != nil {
		return nil, err
	}
	return s.readCharacterAudition(kitID, c)
}

func (s *Server) readCharacterAudition(kitID string, c NovelCharacter) (map[string]any, error) {
	key := characterAuditionKey(kitID, c.ID)
	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	var last savedAudition
	err := s.DB.GetKV(key, &last)
	legacy := errors.Is(err, store.ErrNotFound)
	if legacy {
		last = legacyAudition(c)
	} else if err != nil {
		return nil, bad("暂时无法读取上次试听，请稍后重试")
	}
	if last.File == "" || filepath.Base(last.File) != last.File || filepath.Ext(last.File) != ".mp3" {
		return map[string]any{}, nil
	}
	path := filepath.Join(dataRoot(), "auditions", last.File)
	if !auditionExists(path) {
		if legacy {
			return map[string]any{}, nil
		}
		return nil, bad("无法读取上次试听的音频文件，请检查文件或重新生成")
	}
	if legacy {
		// Still allow playback if the original data directory is read-only.
		_ = s.DB.SetKV(key, last)
	}
	return map[string]any{"audioPath": path, "text": last.Text}, nil
}
