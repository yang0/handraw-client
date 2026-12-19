package server

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestArticleNovelFormatSample(t *testing.T) {
	var book strings.Builder
	for i := 1; i <= 5000; i++ {
		fmt.Fprintf(&book, "★%d★\n%s\n", i, strings.Repeat("正文。", 100))
	}
	sample, _ := novelFormatSample(scanNovelLines(book.String()), false)
	if strings.Count(sample, "\n") != 32 || !strings.Contains(sample, "★1★") || !strings.Contains(sample, "★5000★") || strings.Contains(sample, "正文") {
		t.Fatal(sample)
	}
	for _, text := range []string{"只有一行", "甲\n乙\n丙", strings.Repeat("短句\n", 35), strings.Repeat(strings.Repeat("长", 47)+"\n", 500)} {
		size := 0
		sample, _ := novelFormatSample(scanNovelLines(text), false)
		for _, line := range strings.Split(sample, "\n") {
			_, v, _ := strings.Cut(line, ": ")
			size += utf8.RuneCountInString(v)
		}
		if size > 1024 || size > utf8.RuneCountInString(strings.ReplaceAll(text, "\n", ""))/5 {
			t.Fatal(size)
		}
	}
}

func TestArticleNovelAICompatibility(t *testing.T) {
	body := strings.Repeat("这是一段小说正文。", 110)
	text := "Scene 01\n" + body + "\nSCENE 02\n" + body
	spans := scanNovelLines(text)
	sample, complete := novelFormatSample(spans, true)
	if !strings.Contains(sample, "L2: 这是一段") || complete[2] {
		t.Fatal(sample)
	}
	for _, raw := range []string{
		`{"strategy":"regex","regex":"(?i)^scene [0-9]+"}`,
		`{"strategy":"REGEX","regex":"(?i)scene [0-9]+"}`,
		`{"strategy":"explicit_lines","breaks":[{"line":1},{"line":3}]}`,
	} {
		res := applyNovelFormat(raw, text, spans, 3000, true, complete)
		if res.ChapterCount != 2 || res.Chapters[1].ByteStart != strings.Index(text, "SCENE 02") {
			t.Fatalf("%s: %s %d", raw, res.Strategy, res.ChapterCount)
		}
	}
	for _, raw := range []string{`{"strategy":"regex","regex":".+"}`, `{"strategy":"explicit_lines","breaks":[{"line":1},{"line":2}]}`} {
		if res := applyNovelFormat(raw, text, spans, 3000, true, complete); len(res.Warnings) == 0 {
			t.Fatal(raw)
		}
	}
	sample, _ = novelFormatSample(scanNovelLines(body+"\n"+body), true)
	if sample == "" || strings.Contains(sample, body) {
		t.Fatal("missing or excessive context")
	}
}
