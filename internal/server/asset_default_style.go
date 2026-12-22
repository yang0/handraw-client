package server

import (
	"errors"
	"fmt"
	"strings"
)

// Old clients copied the current kit default into empty looks. Only a
// deliberate selection should survive later changes to that default.
func normalizeLookStyles(kit *AssetKit) {
	for i := range kit.Characters {
		for j := range kit.Characters[i].Looks {
			lk := &kit.Characters[i].Looks[j]
			if !lk.StylePinned && strings.EqualFold(lk.StyleID, kit.DefaultStyleID) {
				lk.StyleID = ""
			}
			lk.StylePinned = lk.StyleID != ""
		}
	}
}

// Caller holds assetKitMu. Keep the project and its linked kit in sync,
// without the image reset performed by the standalone kit switcher.
func (s *Server) saveNovelStyleUnlocked(dir string, m *NovelStudioManifest) error {
	if m.AssetKitID == "" {
		return saveNovelStudioManifest(dir, m)
	}
	kit, err := s.loadAssetKitDocUnlocked(m.AssetKitID)
	if err != nil {
		return fmt.Errorf("无法读取关联资产库，请先检查项目绑定：%w", err)
	}
	if kit.DefaultStyleID == m.DefaultStyleID {
		return saveNovelStudioManifest(dir, m)
	}
	previous := kit.DefaultStyleID
	kit.DefaultStyleID = m.DefaultStyleID
	if _, err = s.saveAssetKitDocUnlocked(kit); err != nil {
		return err
	}
	if err = saveNovelStudioManifest(dir, m); err != nil {
		kit.DefaultStyleID = previous
		_, rollback := s.saveAssetKitDocUnlocked(kit)
		return errors.Join(err, rollback)
	}
	return nil
}

// A long-running scan may have started before a style or kit change.
func (s *Server) saveScanWorld(dir, genre, era, world string) error {
	s.assetKitMu.Lock()
	defer s.assetKitMu.Unlock()
	m, err := loadNovelStudioManifest(dir)
	if err != nil {
		return err
	}
	m.Genre, m.EraSpec, m.WorldSetting = genre, era, world
	return saveNovelStudioManifest(dir, m)
}
