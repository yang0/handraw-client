package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const (
	assetKitExportFormatVersion = 1
	maxAssetKitZipBytes         = 150 << 20 // 150 MiB
	maxAssetKitZipEntries       = 500
)

type assetKitZipManifest struct {
	FormatVersion int      `json:"formatVersion"`
	ExportedAt    string   `json:"exportedAt"`
	AppVersion    string   `json:"appVersion,omitempty"`
	Kit           AssetKit `json:"kit"`
}

func (s *Server) availableStyleIDSet() map[string]bool {
	out := map[string]bool{}
	if p, err := s.pack(); err == nil && p != nil {
		for _, st := range p.Styles {
			if n := strings.ToUpper(strings.TrimSpace(st.Number)); n != "" {
				out[n] = true
			}
		}
	}
	if customStyles, _ := s.customResources(); len(customStyles) > 0 {
		for _, st := range customStyles {
			if n := strings.ToUpper(strings.TrimSpace(st.Number)); n != "" {
				out[n] = true
			}
		}
	}
	return out
}

func (s *Server) collectMissingStyleIDs(kit *AssetKit) []string {
	if kit == nil {
		return nil
	}
	avail := s.availableStyleIDSet()
	seen := map[string]bool{}
	var missing []string
	check := func(id string) {
		raw := strings.TrimSpace(id)
		if raw == "" {
			return
		}
		up := strings.ToUpper(raw)
		if seen[up] {
			return
		}
		seen[up] = true
		if !avail[up] {
			missing = append(missing, raw)
		}
	}
	check(kit.DefaultStyleID)
	for _, id := range kit.StyleRefs {
		check(id)
	}
	for _, ch := range kit.Characters {
		for _, lk := range ch.Looks {
			check(lk.StyleID)
		}
	}
	for _, pr := range kit.Props {
		check(pr.StyleID)
	}
	for _, sc := range kit.Scenes {
		for _, sv := range sc.Variants {
			check(sv.StyleID)
		}
	}
	if kit.Persona != nil {
		check(kit.Persona.DefaultStyle)
		for _, id := range kit.Persona.StylePool {
			check(id)
		}
	}
	return missing
}

// buildAssetKitZip packs an AssetKit (excluding trash and transient novel links)
// plus all referenced local image files into a portable .handraw-kit.zip buffer.
// Styles/layouts/recipes are exported strictly as ID references (never source prompts) (#652).
func (s *Server) buildAssetKitZip(kit *AssetKit) ([]byte, error) {
	if kit == nil {
		return nil, bad("无效的资产库")
	}
	// Deep copy via JSON to avoid mutating the live object.
	raw, err := json.Marshal(kit)
	if err != nil {
		return nil, err
	}
	var exported AssetKit
	if err := json.Unmarshal(raw, &exported); err != nil {
		return nil, err
	}
	exported.IsDefaultInbox = false
	exported.Trash = nil
	exported.LinkedNovelProjectID = ""
	exported.LinkedNovelTitle = ""

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	added := map[string]string{} // absPath -> zipRelPath
	imgIdx := 0

	packFile := func(src string) string {
		trimmed := strings.TrimSpace(src)
		if trimmed == "" {
			return ""
		}
		local := normalizeLocalRef(trimmed)
		if local == "" {
			local = trimmed
		}
		abs, aErr := filepath.Abs(local)
		if aErr != nil {
			return trimmed
		}
		if rel, ok := added[abs]; ok {
			return rel
		}
		data, rErr := os.ReadFile(abs)
		if rErr != nil || len(data) == 0 {
			return trimmed
		}
		imgIdx++
		ext := strings.ToLower(filepath.Ext(abs))
		if ext == "" || len(ext) > 8 {
			ext = sniffImageExt(data)
		}
		rel := fmt.Sprintf("images/img_%03d%s", imgIdx, ext)
		fw, wErr := zw.Create(rel)
		if wErr != nil {
			return trimmed
		}
		if _, wErr := fw.Write(data); wErr != nil {
			return trimmed
		}
		added[abs] = rel
		return rel
	}

	packRefSpecs := func(specs []generateItemRef) {
		for i := range specs {
			p := firstStr(specs[i].Path, specs[i].LocalPath)
			if p == "" {
				continue
			}
			rel := packFile(p)
			specs[i].Path = rel
			if specs[i].LocalPath != "" {
				specs[i].LocalPath = rel
			}
		}
	}

	if exported.CoverImage != "" {
		exported.CoverImage = packFile(exported.CoverImage)
	}
	for i := range exported.Characters {
		packRefSpecs(exported.Characters[i].RefSpecs)
		for j := range exported.Characters[i].Looks {
			packRefSpecs(exported.Characters[i].Looks[j].RefSpecs)
		}
	}
	for i := range exported.Props {
		packRefSpecs(exported.Props[i].RefSpecs)
	}
	for i := range exported.Scenes {
		packRefSpecs(exported.Scenes[i].RefSpecs)
		for j := range exported.Scenes[i].Variants {
			packRefSpecs(exported.Scenes[i].Variants[j].RefSpecs)
		}
	}
	for i := range exported.Refs {
		exported.Refs[i].Image = packFile(exported.Refs[i].Image)
	}

	manifest := assetKitZipManifest{
		FormatVersion: assetKitExportFormatVersion,
		ExportedAt:    time.Now().UTC().Format(time.RFC3339),
		AppVersion:    s.Version,
		Kit:           exported,
	}
	mb, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		_ = zw.Close()
		return nil, err
	}
	mw, err := zw.Create("kit.json")
	if err != nil {
		_ = zw.Close()
		return nil, err
	}
	if _, err := mw.Write(mb); err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *Server) assetKitExport(w http.ResponseWriter, r *http.Request) (any, error) {
	s.EnsureAssetKitsMigrated()
	id := strings.TrimSpace(r.PathValue("id"))
	s.assetKitMu.Lock()
	kit, err := s.loadAssetKitDocUnlocked(id)
	s.assetKitMu.Unlock()
	if err != nil {
		return nil, notFound("未找到指定的资产库")
	}
	zipBytes, err := s.buildAssetKitZip(kit)
	if err != nil {
		return nil, err
	}
	safeName := strings.TrimSpace(kit.Name)
	if safeName == "" {
		safeName = kit.ID
	}
	filename := safeName + ".handraw-kit.zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename*=UTF-8''%s", url.PathEscape(filename)))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(zipBytes)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(zipBytes)
	return nil, nil
}

func (s *Server) assetKitImport(w http.ResponseWriter, r *http.Request) (any, error) {
	s.EnsureAssetKitsMigrated()
	var zipRaw []byte
	var err error

	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(maxAssetKitZipBytes); err != nil {
			return nil, bad("解析导入压缩包失败：" + err.Error())
		}
		f, _, fErr := r.FormFile("file")
		if fErr != nil {
			return nil, bad("请选择要导入的 .handraw-kit.zip 文件")
		}
		defer f.Close()
		zipRaw, err = io.ReadAll(io.LimitReader(f, maxAssetKitZipBytes+1))
		if err != nil {
			return nil, err
		}
	} else {
		var body struct {
			DataURL string `json:"dataUrl"`
		}
		if err := decode(r, &body); err != nil {
			return nil, err
		}
		if strings.TrimSpace(body.DataURL) == "" {
			return nil, bad("缺少导入文件数据")
		}
		zipRaw, err = decodeDataURL(body.DataURL)
		if err != nil {
			return nil, bad("无法解析压缩包数据：" + err.Error())
		}
	}
	if len(zipRaw) == 0 || len(zipRaw) > maxAssetKitZipBytes {
		return nil, bad("压缩包为空或超过 150MB 限制")
	}

	zr, err := zip.NewReader(bytes.NewReader(zipRaw), int64(len(zipRaw)))
	if err != nil {
		return nil, bad("不是合法的 .zip 资产包：" + err.Error())
	}
	if len(zr.File) > maxAssetKitZipEntries {
		return nil, bad("资产包内文件数量过多")
	}

	var manifestBytes []byte
	imageFiles := map[string][]byte{}
	for _, zf := range zr.File {
		if zf.FileInfo().IsDir() {
			continue
		}
		clean := path.Clean(strings.ReplaceAll(zf.Name, "\\", "/"))
		if strings.HasPrefix(clean, "../") || clean == ".." || strings.HasPrefix(clean, "/") {
			continue
		}
		if zf.UncompressedSize64 > 40<<20 {
			continue
		}
		rc, oErr := zf.Open()
		if oErr != nil {
			continue
		}
		data, rErr := io.ReadAll(io.LimitReader(rc, 40<<20))
		_ = rc.Close()
		if rErr != nil {
			continue
		}
		if clean == "kit.json" {
			manifestBytes = data
		} else if strings.HasPrefix(clean, "images/") {
			imageFiles[clean] = data
		}
	}
	if len(manifestBytes) == 0 {
		return nil, bad("资产包缺少 kit.json")
	}

	var manifest assetKitZipManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return nil, bad("kit.json 解析失败：" + err.Error())
	}
	imported := manifest.Kit
	newID := "kit_" + newShortID()
	imported.ID = newID
	imported.IsDefaultInbox = false
	imported.Pinned = false
	imported.Trash = nil
	imported.CreatedAt = ""
	imported.UpdatedAt = ""
	imported.LinkedNovelProjectID = ""
	imported.LinkedNovelTitle = ""
	if strings.TrimSpace(imported.Name) == "" {
		imported.Name = "导入的资产库"
	}

	// Deduplicate name against existing kits.
	s.assetKitMu.Lock()
	existingKits := s.listAssetKitsUnlocked()
	existingNames := map[string]bool{}
	for _, k := range existingKits {
		existingNames[strings.ToLower(strings.TrimSpace(k.Name))] = true
	}
	baseName := strings.TrimSpace(imported.Name)
	candidate := baseName
	for i := 1; existingNames[strings.ToLower(candidate)]; i++ {
		if i == 1 {
			candidate = baseName + "（导入）"
		} else {
			candidate = fmt.Sprintf("%s（导入 %d）", baseName, i)
		}
	}
	imported.Name = candidate

	// Extract images into managed kit directory.
	relToLocal := map[string]string{}
	idx := 0
	for rel, data := range imageFiles {
		idx++
		if dst, wErr := writeAssetKitImageBytes(newID, fmt.Sprintf("imp_%03d", idx), data); wErr == nil {
			relToLocal[rel] = dst
		}
	}
	remapPath := func(p string) string {
		clean := path.Clean(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/"))
		if dst, ok := relToLocal[clean]; ok {
			return dst
		}
		// Never trust arbitrary host paths from an untrusted zip.
		if strings.HasPrefix(clean, "images/") {
			return ""
		}
		return ""
	}
	remapSpecs := func(specs []generateItemRef) {
		for i := range specs {
			p := firstStr(specs[i].Path, specs[i].LocalPath)
			mapped := remapPath(p)
			specs[i].Path = mapped
			if specs[i].LocalPath != "" {
				specs[i].LocalPath = mapped
			}
		}
	}
	imported.CoverImage = remapPath(imported.CoverImage)
	for i := range imported.Characters {
		remapSpecs(imported.Characters[i].RefSpecs)
		for j := range imported.Characters[i].Looks {
			remapSpecs(imported.Characters[i].Looks[j].RefSpecs)
		}
	}
	for i := range imported.Props {
		remapSpecs(imported.Props[i].RefSpecs)
	}
	for i := range imported.Scenes {
		remapSpecs(imported.Scenes[i].RefSpecs)
		for j := range imported.Scenes[i].Variants {
			remapSpecs(imported.Scenes[i].Variants[j].RefSpecs)
		}
	}
	for i := range imported.Refs {
		imported.Refs[i].Image = remapPath(imported.Refs[i].Image)
	}

	saved, err := s.saveAssetKitDocUnlocked(&imported)
	s.assetKitMu.Unlock()
	if err != nil {
		return nil, err
	}
	missingStyles := s.collectMissingStyleIDs(saved)
	return map[string]any{"kit": saved, "missingStyles": missingStyles, "importedImages": len(relToLocal)}, nil
}
