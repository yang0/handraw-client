package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPromoStoryWithoutVisuals(t *testing.T) {
	_, sample, ok := strings.Cut(novelRewriteFormatInstructions("promo_script"), "格式示例：")
	if !ok {
		t.Fatal("missing promo example")
	}
	script := parseNovelScript(sample, 1)
	if len(script.pages) != 1 {
		t.Fatal("unreadable promo example")
	}
	var spoken []string
	for _, cue := range script.pages[0] {
		if cue.kind != "音效字" {
			spoken = append(spoken, cue.text)
		}
	}
	// Read only the words a listener hears, without actor labels or screen directions.
	story := strings.Join(spoken, "\n")
	rest := story
	for _, beat := range []string{
		"今天下午五点", "社区服务中心", "助学金申请", "三号窗口", "办事员", "超时了", "学费",
		"手写回执", "四点五十二分", "系统里没", "收件记录", "打印机就响了",
		"另一个办事员", "后台查到", "十六点五十二分", "走出社区服务中心", "本人撤回", "谁替我撤的",
	} {
		_, rest, ok = strings.Cut(rest, beat)
		if !ok {
			t.Fatalf("missing spoken beat %q in order:\n%s", beat, story)
		}
	}
	if strings.Contains(story, "办事员：") || strings.Contains(story, "[画面]") || strings.Contains(story, "滋啦") {
		t.Fatalf("visual or sound metadata read aloud: %s", story)
	}
	if tail := promoSpokenTail(sample); !strings.HasSuffix(tail, "谁替我撤的？") || len([]rune(tail)) > 120 {
		t.Fatalf("handoff lost the cliffhanger: %s", tail)
	}
}

func TestFirstPersonStoryRewriteRequest(t *testing.T) {
	srv, _ := setupTestServer(t, "http://127.0.0.1:1")
	dir := t.TempDir()
	orig := filepath.Join(dir, novelStudioOriginalsDir)
	if err := os.MkdirAll(orig, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(orig, "1.md"), []byte("雨夜，阿姐拉着我离开码头，末班船已经开了。"), 0644); err != nil {
		t.Fatal(err)
	}
	const answer = "## 场1 外 · 码头 · 雨夜\n人物：\n林云（我；蓝衣）\n场景：雨幕低垂。\n[画面] 阿姐拽住林云的袖口。\n[SFX] 呜！\n[旁白] 那天夜里，我冒雨赶到码头，阿姐一把拽住我。\n阿姐：别追了，末班船已经开了。"
	model := registerMockBatchTextProvider(t, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Stream   bool
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		var sys string
		for _, msg := range req.Messages {
			if msg.Role == "system" {
				sys += msg.Content
			}
		}
		for _, rule := range []string{"交稿前只读旁白和对白", "去掉说话人标签", "转场要有来由", "禁止为补背景虚构细节", "画面只作辅助", "画面必须服务于旁白和对白", "只有对白时", "同镜有旁白和对白时", "保留口播"} {
			if !strings.Contains(sys, rule) {
				t.Errorf("missing %q from provider request", rule)
			}
		}
		if strings.Index(sys, novelSpokenVisualGuide) < strings.Index(sys, "交稿前只读旁白和对白") {
			t.Error("visual check must follow the final spoken story check")
		}
		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			data, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]string{"content": answer}}}})
			fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", data)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": answer}}}})
	})
	for _, stream := range []bool{false, true} {
		opts := singleRewriteOpts{projAbs: dir, adaptation: "推文", sourceKey: "1.md", modelRef: model,
			preloadedRec: &NovelAdaptationRecipe{Preset: "first_person_hook", DeAI: true, KeepDialogues: true}, charsLoaded: true}
		if stream {
			opts.onDelta = func(string) {}
		}
		body, tail, _, err := srv.executeSingleNovelRewriteOpts(context.Background(), opts)
		if err != nil || !strings.Contains(body, "[画面]") || tail != "那天夜里，我冒雨赶到码头，阿姐一把拽住我。 别追了，末班船已经开了。" {
			t.Fatalf("stream=%v err=%v body=%q tail=%q", stream, err, body, tail)
		}
	}
}
