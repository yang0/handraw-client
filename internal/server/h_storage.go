package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/storagehealth"
)

func (s *Server) storageAction(_ http.ResponseWriter, r *http.Request) (any, error) {
	root := appdir.Root()
	enabled := storagehealth.Enabled()
	action := r.PathValue("action")
	if action != "inspect" && !enabled {
		return nil, bad("当前环境不支持迁移")
	}
	switch action {
	case "inspect":
	case "choose":
		picker, ok := s.Host.(directoryPickerHost)
		if !ok {
			return nil, bad("无法打开目录选择器")
		}
		parent, e := picker.PickDirectory()
		if e != nil {
			return nil, bad(e.Error())
		}
		if parent != "" {
			if e = storagehealth.Queue(storagehealth.Plan{Source: root, Parent: parent}); e != nil {
				return nil, bad(e.Error())
			}
		}
	case "queue":
		var req struct {
			Parent string `json:"parent"`
		}
		if e := json.NewDecoder(r.Body).Decode(&req); e != nil {
			return nil, bad("请求参数格式无效")
		}
		parent := strings.TrimSpace(req.Parent)
		if parent == "" {
			return nil, bad("请选择目标目录")
		}
		if e := storagehealth.Queue(storagehealth.Plan{Source: root, Parent: parent}); e != nil {
			return nil, bad(e.Error())
		}
	case "cancel":
		if e := storagehealth.Cancel(); e != nil {
			return nil, bad(e.Error())
		}
	default:
		return nil, bad("未知操作")
	}
	var plan storagehealth.Plan
	if enabled {
		plan, _ = storagehealth.Pending()
	}
	return map[string]any{"report": storagehealth.Inspect(root, settings.Get().WorksDir, s.Version, s.DB), "enabled": enabled, "pending": plan.Parent}, nil
}
