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
	sample := novelFormatSample(scanNovelLines(book.String()))
	if strings.Count(sample, "\n") != 32 || !strings.Contains(sample, "★1★") || !strings.Contains(sample, "★5000★") || strings.Contains(sample, "正文") {
		t.Fatal(sample)
	}
	for _, text := range []string{"只有一行", "甲\n乙\n丙", strings.Repeat("短句\n", 35), strings.Repeat(strings.Repeat("长", 47)+"\n", 500)} {
		size := 0
		for _, line := range strings.Split(novelFormatSample(scanNovelLines(text)), "\n") {
			_, v, _ := strings.Cut(line, ": ")
			size += utf8.RuneCountInString(v)
		}
		if size > 1024 || size > utf8.RuneCountInString(strings.ReplaceAll(text, "\n", ""))/5 {
			t.Fatal(size)
		}
	}
}
