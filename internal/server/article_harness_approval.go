package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	approvalWaitTimeout = 5 * time.Minute
	maxUnifiedDiffLines = 42
)

type articleApprovalBroker struct {
	mu              sync.Mutex
	pending         map[string]chan string
	sessionApproved map[string]map[string]bool
}

func newArticleApprovalBroker() *articleApprovalBroker {
	return &articleApprovalBroker{
		pending:         map[string]chan string{},
		sessionApproved: map[string]map[string]bool{},
	}
}

func (s *Server) approvalBroker() *articleApprovalBroker {
	if s.approvals == nil {
		s.approvalMu.Lock()
		if s.approvals == nil {
			s.approvals = newArticleApprovalBroker()
		}
		s.approvalMu.Unlock()
	}
	return s.approvals
}

func (b *articleApprovalBroker) isSessionApproved(sessionKey, category string) bool {
	sk := strings.TrimSpace(sessionKey)
	if sk == "" || category == "" {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sessionApproved[sk][category]
}

func (b *articleApprovalBroker) markSessionApproved(sessionKey, category string) {
	sk := strings.TrimSpace(sessionKey)
	if sk == "" || category == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sessionApproved[sk] == nil {
		b.sessionApproved[sk] = map[string]bool{}
	}
	b.sessionApproved[sk][category] = true
}

func (b *articleApprovalBroker) register() (string, chan string) {
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	id := "apr_" + hex.EncodeToString(raw)
	ch := make(chan string, 1)
	b.mu.Lock()
	b.pending[id] = ch
	b.mu.Unlock()
	return id, ch
}

func (b *articleApprovalBroker) cleanup(id string) {
	b.mu.Lock()
	delete(b.pending, id)
	b.mu.Unlock()
}

func (b *articleApprovalBroker) resolve(id, decision string) bool {
	b.mu.Lock()
	ch, ok := b.pending[id]
	if ok {
		delete(b.pending, id)
	}
	b.mu.Unlock()
	if !ok {
		return false
	}
	select {
	case ch <- decision:
	default:
	}
	return true
}

func approvalCategoryForTool(tool string) string {
	switch tool {
	case "run_command":
		return "command"
	case "write_file", "edit_file":
		return "file_write"
	case "configure_mcp":
		return "mcp_config"
	default:
		return ""
	}
}

func (s *Server) requestToolApproval(
	ctx context.Context,
	tracker *harnessResearchTracker,
	tc harnessToolCall,
	target string,
	diffPreview string,
	summary string,
) (bool, string) {
	if tracker == nil || !tracker.RequireApproval {
		return true, ""
	}
	cat := approvalCategoryForTool(tc.Tool)
	if cat == "" {
		return true, ""
	}
	broker := s.approvalBroker()
	if broker.isSessionApproved(tracker.SessionKey, cat) {
		return true, ""
	}
	approvalID, ch := broker.register()
	defer broker.cleanup(approvalID)

	if s.events != nil && strings.TrimSpace(tracker.TraceID) != "" {
		s.Emit("article_ai_approval", map[string]any{
			"traceId":    tracker.TraceID,
			"approvalId": approvalID,
			"tool":       tc.Tool,
			"category":   cat,
			"target":     target,
			"command":    tc.Command,
			"summary":    summary,
			"diff":       diffPreview,
		})
	}

	timer := time.NewTimer(approvalWaitTimeout)
	defer timer.Stop()

	select {
	case dec := <-ch:
		switch strings.ToLower(strings.TrimSpace(dec)) {
		case "allow_once":
			return true, ""
		case "allow_session":
			broker.markSessionApproved(tracker.SessionKey, cat)
			return true, ""
		default:
			return false, "用户拒绝执行"
		}
	case <-ctx.Done():
		return false, "已取消"
	case <-timer.C:
		return false, "审批超时（5 分钟未确认）"
	}
}

func (s *Server) articleAIApproval(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		ApprovalID string `json:"approvalId"`
		Decision   string `json:"decision"` // allow_once | allow_session | deny
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(req.ApprovalID)
	if id == "" {
		return nil, bad("approvalId 不能为空")
	}
	dec := strings.ToLower(strings.TrimSpace(req.Decision))
	switch dec {
	case "allow_once", "allow_session", "deny":
	default:
		return nil, bad("decision 仅支持 allow_once / allow_session / deny")
	}
	if !s.approvalBroker().resolve(id, dec) {
		return nil, notFound("该审批请求已过期或已处理")
	}
	return map[string]any{"ok": true, "approvalId": id, "decision": dec}, nil
}

// buildCompactUnifiedDiff produces a compact unified diff suitable for approval cards
// and collapsible tool traces (#440).
func buildCompactUnifiedDiff(path, before, after string, maxLines int) string {
	if maxLines <= 0 {
		maxLines = maxUnifiedDiffLines
	}
	bNorm := strings.ReplaceAll(before, "\r\n", "\n")
	aNorm := strings.ReplaceAll(after, "\r\n", "\n")
	if bNorm == aNorm {
		return ""
	}
	var oldLines, newLines []string
	if bNorm != "" {
		oldLines = strings.Split(bNorm, "\n")
	}
	if aNorm != "" {
		newLines = strings.Split(aNorm, "\n")
	}

	// Trim common prefix and suffix to keep diff calculation fast even on long articles.
	prefix := 0
	for prefix < len(oldLines) && prefix < len(newLines) && oldLines[prefix] == newLines[prefix] {
		prefix++
	}
	oldEnd := len(oldLines)
	newEnd := len(newLines)
	for oldEnd > prefix && newEnd > prefix && oldLines[oldEnd-1] == newLines[newEnd-1] {
		oldEnd--
		newEnd--
	}

	var out []string
	if path != "" {
		out = append(out, "--- a/"+path, "+++ b/"+path)
	}
	ctxBefore := prefix - 2
	if ctxBefore < 0 {
		ctxBefore = 0
	}
	ctxAfterOld := oldEnd + 2
	if ctxAfterOld > len(oldLines) {
		ctxAfterOld = len(oldLines)
	}
	ctxAfterNew := newEnd + 2
	if ctxAfterNew > len(newLines) {
		ctxAfterNew = len(newLines)
	}

	oldSpan := ctxAfterOld - ctxBefore
	newSpan := ctxAfterNew - ctxBefore
	out = append(out, fmt.Sprintf("@@ -%d,%d +%d,%d @@", ctxBefore+1, oldSpan, ctxBefore+1, newSpan))
	for i := ctxBefore; i < prefix; i++ {
		out = append(out, " "+oldLines[i])
	}

	midOld := oldLines[prefix:oldEnd]
	midNew := newLines[prefix:newEnd]

	// Use LCS diff for reasonably sized changed blocks; fall back to block replace for huge rewrites.
	if len(midOld)*len(midNew) <= 64000 && len(midOld) > 0 && len(midNew) > 0 {
		m, n := len(midOld), len(midNew)
		dp := make([][]int, m+1)
		for i := range dp {
			dp[i] = make([]int, n+1)
		}
		for i := m - 1; i >= 0; i-- {
			for j := n - 1; j >= 0; j-- {
				if midOld[i] == midNew[j] {
					dp[i][j] = dp[i+1][j+1] + 1
				} else if dp[i+1][j] >= dp[i][j+1] {
					dp[i][j] = dp[i+1][j]
				} else {
					dp[i][j] = dp[i][j+1]
				}
			}
		}
		i, j := 0, 0
		for i < m || j < n {
			if i < m && j < n && midOld[i] == midNew[j] {
				out = append(out, " "+midOld[i])
				i++
				j++
			} else if i < m && (j == n || dp[i+1][j] >= dp[i][j+1]) {
				out = append(out, "-"+midOld[i])
				i++
			} else {
				out = append(out, "+"+midNew[j])
				j++
			}
		}
	} else {
		for _, ln := range midOld {
			out = append(out, "-"+ln)
		}
		for _, ln := range midNew {
			out = append(out, "+"+ln)
		}
	}

	for i := oldEnd; i < ctxAfterOld; i++ {
		out = append(out, " "+oldLines[i])
	}

	if len(out) > maxLines {
		omitted := len(out) - maxLines
		out = append(out[:maxLines], fmt.Sprintf("…（剩余 %d 行变更已省略）", omitted))
	}
	return strings.Join(out, "\n")
}

func previewMutatingToolDiff(vaultDir string, tc harnessToolCall) (diffStr string, summary string) {
	switch tc.Tool {
	case "edit_file":
		absPath, relSlash, err := resolveVaultSubPath(vaultDir, tc.Path)
		if err != nil {
			return "", fmt.Sprintf("修改文件 %s", tc.Path)
		}
		b, err := os.ReadFile(absPath)
		if err != nil || bytes.IndexByte(b, 0) >= 0 {
			return "", fmt.Sprintf("修改文件 %s", relSlash)
		}
		normContent := strings.ReplaceAll(string(b), "\r\n", "\n")
		normOld := strings.ReplaceAll(tc.OldText, "\r\n", "\n")
		normNew := strings.ReplaceAll(tc.NewText, "\r\n", "\n")
		if normOld == "" || !strings.Contains(normContent, normOld) {
			return "", fmt.Sprintf("修改文件 %s", relSlash)
		}
		var next string
		cnt := strings.Count(normContent, normOld)
		if tc.ReplaceAll {
			next = strings.ReplaceAll(normContent, normOld, normNew)
		} else {
			next = strings.Replace(normContent, normOld, normNew, 1)
			cnt = 1
		}
		return buildCompactUnifiedDiff(relSlash, normContent, next, maxUnifiedDiffLines),
			fmt.Sprintf("局部修改 %s（%d 处替换）", relSlash, cnt)

	case "write_file":
		absPath, relSlash, err := resolveVaultSubPath(vaultDir, tc.Path)
		if err != nil {
			return "", fmt.Sprintf("写入文件 %s", tc.Path)
		}
		before := ""
		existed := false
		if b, rErr := os.ReadFile(absPath); rErr == nil && bytes.IndexByte(b, 0) < 0 {
			before = string(b)
			existed = true
		}
		after := tc.Content
		if tc.Append {
			after = before + tc.Content
		}
		verb := "新建文件"
		if existed {
			if tc.Append {
				verb = "追加写入"
			} else {
				verb = "覆写文件"
			}
		}
		return buildCompactUnifiedDiff(relSlash, before, after, maxUnifiedDiffLines),
			fmt.Sprintf("%s %s（%d 字节）", verb, relSlash, len(tc.Content))

	case "run_command":
		return "", "在当前文章库目录执行本地命令"

	case "configure_mcp":
		act := firstStr(tc.Action, "upsert")
		return "", fmt.Sprintf("修改客户端 MCP 配置（%s %s）", act, firstStr(tc.ID, tc.Name))
	}
	return "", ""
}
