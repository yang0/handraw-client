package server

import "testing"

func TestValidatePublishablePrompts797(t *testing.T) {
	badWorks := []string{
		"",
		"   ",
		"手绘风创作",
		"手绘风创作 【画风：FA-001 】",
		"生图",
	}
	for _, p := range badWorks {
		if ok, _ := validatePublishableWorkPrompt(p); ok {
			t.Fatalf("expected bad work prompt rejected: %q", p)
		}
	}
	if ok, reason := validatePublishableWorkPrompt("秋日暖阳手绘水彩咖啡馆插画"); !ok {
		t.Fatalf("expected valid work prompt accepted, got %q", reason)
	}

	badInsps := []string{
		"",
		"生图",
		"好在哪里？",
		"收藏到 new",
		"帮我生成三视图",
		"@Alexvhyn 是的呢",
		"多点橙橙 https://t.co/BRbyABZPJR",
		"查看 Handraw 社区精选 AI 手绘作品、实测成图、配方与讨论。",
		"@ShamsAmin56 Definitely, it's a really great platform.",
		"@xaiwind 必须得审美过关\n\n@huoshan007 哥，你谦虚了\n\n@morganxu45 是的呢",
		"@AIwithkhan Thanks\n\n@ChillaiKalan__ Thanks man\n\n@ayzalnooor24521 Thanks",
	}
	for _, p := range badInsps {
		if ok, _ := validatePublishableInspirationPrompt(p); ok {
			t.Fatalf("expected invalid inspiration prompt rejected: %q", p)
		}
	}

	goodInsps := []string{
		"食物 x 饮料 x 宣传海报 x 像素解体视觉效果 x 美学",
		"将我的照片变成可爱的 3D 动画肖像，身穿超大号黑色高领毛衣，柔和哑光 3D 质感，鼠尾草绿背景",
		"Chase scene: a wanderer and Jinyiwei (Ming imperial guards) running across rooftops, bamboo scaffolds, and a bell tower.",
	}
	for _, p := range goodInsps {
		if ok, reason := validatePublishableInspirationPrompt(p); !ok {
			t.Fatalf("expected valid inspiration prompt accepted: %q (reason=%q)", p, reason)
		}
	}
}
