package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/viral"
)

func seedPublisherAuth(s *Server, auth map[string]PublishPlatformAuth) {
	s.Publisher.mu.Lock()
	defer s.Publisher.mu.Unlock()
	s.Publisher.platformAuth = make(map[string]PublishPlatformAuth, len(auth))
	for k, v := range auth {
		s.Publisher.platformAuth[k] = v
	}
}

func TestViralAccountsAutoDetectDashboardReadsPlatformsAndIdentity(t *testing.T) {
	srv, cancel := setupTestServer(t, "")
	defer cancel()
	h := srv.Handler()

	seedPublisherAuth(srv, map[string]PublishPlatformAuth{
		"weixin": {
			Platform:        "weixin",
			IsAuthenticated: true,
			Username:        "手绘风实验室",
			UserID:          "gh_a1b2c3d4e5f6",
			Handle:          "gh_a1b2c3d4e5f6",
			Avatar:          "https://mmbiz.qpic.cn/avatar_wx.png",
		},
		"xiaohongshu": {
			Platform:        "xiaohongshu",
			IsAuthenticated: true,
			Username:        "手绘小博主",
			UserID:          "5f1234560000000001009999",
			Handle:          "handraw_xhs",
			Avatar:          "https://sns-avatar-qc.xhscdn.com/avatar_xhs.jpg",
			ProfileURL:      "https://www.xiaohongshu.com/user/profile/5f1234560000000001009999",
		},
		"x": {
			Platform:        "x",
			IsAuthenticated: true,
			Username:        "Yang Handraw",
			UserID:          "9988776655",
			Handle:          "@yang02010",
			Avatar:          "https://pbs.twimg.com/profile_images/1/pic_200x200.jpg",
			ProfileURL:      "https://x.com/yang02010",
		},
		"zhihu": {
			Platform:        "zhihu",
			IsAuthenticated: true,
			Username:        "知乎创作者",
		},
	})

	rr := doReq(t, h, srv.Token, http.MethodGet, "/api/viral/accounts/dashboard", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("dashboard failed: %d %s", rr.Code, rr.Body.String())
	}

	var resp struct {
		OK                   bool                      `json:"ok"`
		Platforms            []viralPlatformConnection `json:"platforms"`
		DetectedSelfAccounts []detectedSelfAccount     `json:"detectedSelfAccounts"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode dashboard: %v", err)
	}
	if !resp.OK {
		t.Fatalf("expected ok=true")
	}

	byID := map[string]viralPlatformConnection{}
	for _, p := range resp.Platforms {
		byID[p.ID] = p
	}
	wx := byID[viral.PlatformWechatArticle]
	if !wx.PublisherLogged || wx.PublisherUser != "手绘风实验室" || wx.PublisherUserID != "gh_a1b2c3d4e5f6" || wx.PublisherAvatar != "https://mmbiz.qpic.cn/avatar_wx.png" || wx.DetectedBound {
		t.Fatalf("unexpected wechat_article platform connection: %+v", wx)
	}
	xhs := byID[viral.PlatformXiaohongshu]
	if !xhs.PublisherLogged || xhs.PublisherUser != "手绘小博主" || xhs.PublisherUserID != "5f1234560000000001009999" || xhs.PublisherHandle != "handraw_xhs" || xhs.PublisherProfileURL == "" {
		t.Fatalf("unexpected xiaohongshu platform connection: %+v", xhs)
	}
	xp := byID[viral.PlatformXArticle]
	if !xp.PublisherLogged || xp.PublisherUser != "Yang Handraw" || xp.PublisherHandle != "@yang02010" || xp.PublisherUserID != "9988776655" || xp.PublisherProfileURL != "https://x.com/yang02010" {
		t.Fatalf("unexpected x_article platform connection: %+v", xp)
	}

	if len(resp.DetectedSelfAccounts) != 4 {
		t.Fatalf("expected 4 detectedSelfAccounts (weixin, xiaohongshu, x, zhihu), got %d: %+v", len(resp.DetectedSelfAccounts), resp.DetectedSelfAccounts)
	}
	detByKey := map[string]detectedSelfAccount{}
	for _, d := range resp.DetectedSelfAccounts {
		detByKey[d.PublisherKey] = d
	}
	if !detByKey["weixin"].Bindable || detByKey["weixin"].Platform != viral.PlatformWechatArticle || detByKey["weixin"].Bound {
		t.Fatalf("unexpected weixin detected entry: %+v", detByKey["weixin"])
	}
	if !detByKey["xiaohongshu"].Bindable || detByKey["xiaohongshu"].Platform != viral.PlatformXiaohongshu {
		t.Fatalf("unexpected xiaohongshu detected entry: %+v", detByKey["xiaohongshu"])
	}
	if !detByKey["x"].Bindable || detByKey["x"].Platform != viral.PlatformXArticle {
		t.Fatalf("unexpected x detected entry: %+v", detByKey["x"])
	}
	if detByKey["zhihu"].Bindable || detByKey["zhihu"].Platform != "zhihu" {
		t.Fatalf("expected zhihu bindable=false, got %+v", detByKey["zhihu"])
	}
}

func TestViralAccountsAutoDetectBindAllAndIdempotent(t *testing.T) {
	srv, cancel := setupTestServer(t, "")
	defer cancel()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Connect a mock publisher extension over WebSocket to verify checkAuthSync end-to-end.
	pubToken := settings.EnsurePublishToken()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/publisher/ws?token=" + pubToken
	ctx, wsCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer wsCancel()
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"chrome-extension://testautodetect"}},
	})
	if err != nil {
		t.Fatalf("dial publisher ws failed: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "done")

	if err := wsjson.Write(ctx, conn, map[string]any{"type": "hello", "version": "1.0.27"}); err != nil {
		t.Fatal(err)
	}
	var welcome map[string]any
	if err := wsjson.Read(ctx, conn, &welcome); err != nil || welcome["type"] != "welcome" {
		t.Fatalf("expected welcome, got err=%v msg=%#v", err, welcome)
	}

	// Background responder for check_auth frames.
	go func() {
		for {
			var msg map[string]any
			if err := wsjson.Read(ctx, conn, &msg); err != nil {
				return
			}
			if msg["type"] == "check_auth" {
				_ = wsjson.Write(ctx, conn, map[string]any{
					"type":      "auth_result",
					"requestId": msg["requestId"],
					"platforms": map[string]any{
						"weixin": map[string]any{
							"platform":        "weixin",
							"isAuthenticated": true,
							"username":        "手绘风官方号",
							"userId":          "gh_9876543210",
							"handle":          "gh_9876543210",
							"avatar":          "https://mmbiz.qpic.cn/wx.png",
						},
						"xiaohongshu": map[string]any{
							"platform":        "xiaohongshu",
							"isAuthenticated": true,
							"username":        "小红书创作者（已登录）",
						},
						"x": map[string]any{
							"platform":        "x",
							"isAuthenticated": true,
							"username":        "Handraw Official",
							"userId":          "11223344",
							"handle":          "@handraw_ai",
							"avatar":          "https://pbs.twimg.com/profile_images/2/a_200x200.jpg",
							"profileUrl":      "https://x.com/handraw_ai",
						},
						"toutiao": map[string]any{
							"platform":        "toutiao",
							"isAuthenticated": true,
							"username":        "头条号测试",
						},
					},
				})
			}
		}
	}()

	// 1st run: creates and binds WeChat MP (empty profileUrl), Xiaohongshu (placeholder), and X.
	rr1 := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/viral/accounts/auto-detect", map[string]any{})
	if rr1.Code != http.StatusOK {
		t.Fatalf("auto-detect #1 failed: %d %s", rr1.Code, rr1.Body.String())
	}
	var res1 struct {
		OK                bool                  `json:"ok"`
		PublisherOnline   bool                  `json:"publisherOnline"`
		Detected          []detectedSelfAccount `json:"detected"`
		BoundCount        int                   `json:"boundCount"`
		CreatedCount      int                   `json:"createdCount"`
		UpdatedCount      int                   `json:"updatedCount"`
		AlreadyBoundCount int                   `json:"alreadyBoundCount"`
		Message           string                `json:"message"`
	}
	if err := json.Unmarshal(rr1.Body.Bytes(), &res1); err != nil {
		t.Fatalf("decode auto-detect #1: %v", err)
	}
	if !res1.OK || !res1.PublisherOnline || res1.CreatedCount != 3 || res1.UpdatedCount != 0 || res1.AlreadyBoundCount != 0 || res1.BoundCount != 3 {
		t.Fatalf("unexpected auto-detect #1 counts: %+v", res1)
	}
	if len(res1.Detected) != 4 {
		t.Fatalf("expected 4 detected entries (3 bindable + toutiao), got %+v", res1.Detected)
	}

	accs := srv.viralRadar().ListAccounts()
	if len(accs) != 3 {
		t.Fatalf("expected 3 created self accounts, got %d: %+v", len(accs), accs)
	}
	for _, a := range accs {
		if !a.IsSelf {
			t.Fatalf("expected IsSelf=true on %+v", a)
		}
		if a.ProfileURL == "" {
			t.Fatalf("expected non-empty canonical ProfileURL on %+v", a)
		}
	}

	// 2nd run: 100% idempotent (createdCount=0, updatedCount=0, alreadyBoundCount=3, no duplicates).
	rr2 := doReq(t, srv.Handler(), srv.Token, http.MethodPost, "/api/viral/accounts/auto-detect", map[string]any{})
	if rr2.Code != http.StatusOK {
		t.Fatalf("auto-detect #2 failed: %d %s", rr2.Code, rr2.Body.String())
	}
	var res2 struct {
		BoundCount        int `json:"boundCount"`
		CreatedCount      int `json:"createdCount"`
		UpdatedCount      int `json:"updatedCount"`
		AlreadyBoundCount int `json:"alreadyBoundCount"`
	}
	_ = json.Unmarshal(rr2.Body.Bytes(), &res2)
	if res2.CreatedCount != 0 || res2.UpdatedCount != 0 || res2.AlreadyBoundCount != 3 || res2.BoundCount != 3 {
		t.Fatalf("expected idempotent re-run (created=0 updated=0 alreadyBound=3 bound=3), got %+v", res2)
	}
	if got := len(srv.viralRadar().ListAccounts()); got != 3 {
		t.Fatalf("expected still 3 accounts after idempotent re-run, got %d", got)
	}

	// Dashboard now reflects detectedBound=true & detectedAccountId for all 3 bindable platforms.
	rrDash := doReq(t, srv.Handler(), srv.Token, http.MethodGet, "/api/viral/accounts/dashboard", nil)
	var dash struct {
		Platforms []viralPlatformConnection `json:"platforms"`
	}
	_ = json.Unmarshal(rrDash.Body.Bytes(), &dash)
	boundPlats := 0
	for _, p := range dash.Platforms {
		if p.ID == viral.PlatformWechatArticle || p.ID == viral.PlatformXiaohongshu || p.ID == viral.PlatformXArticle {
			if !p.DetectedBound || p.DetectedAccountID == "" {
				t.Fatalf("expected DetectedBound=true & non-empty DetectedAccountID for %s, got %+v", p.ID, p)
			}
			boundPlats++
		}
	}
	if boundPlats != 3 {
		t.Fatalf("expected 3 bound platforms in dashboard, got %d", boundPlats)
	}
}

func TestViralAccountsAutoDetectPromotesExistingNonSelfAccountInPlace(t *testing.T) {
	srv, cancel := setupTestServer(t, "")
	defer cancel()
	h := srv.Handler()

	// Pre-populate an existing non-self X benchmark account via normal radar endpoint.
	rrAdd := doReq(t, h, srv.Token, http.MethodPost, "/api/viral/radar/accounts", map[string]any{
		"url": "https://x.com/yang02010",
	})
	if rrAdd.Code != http.StatusOK {
		t.Fatalf("add x account failed: %d %s", rrAdd.Code, rrAdd.Body.String())
	}
	before := srv.viralRadar().ListAccounts()
	if len(before) != 1 || before[0].IsSelf {
		t.Fatalf("expected 1 non-self account before auto-detect, got %+v", before)
	}
	origID := before[0].ID

	seedPublisherAuth(srv, map[string]PublishPlatformAuth{
		"x": {
			Platform:        "x",
			IsAuthenticated: true,
			Username:        "Yang Creator",
			UserID:          "77889900",
			Handle:          "@yang02010",
			Avatar:          "https://pbs.twimg.com/profile_images/9/me_200x200.jpg",
			ProfileURL:      "https://x.com/yang02010",
		},
	})

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/viral/accounts/auto-detect", map[string]any{
		"refresh": false,
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("auto-detect failed: %d %s", rr.Code, rr.Body.String())
	}
	var res struct {
		CreatedCount      int                   `json:"createdCount"`
		UpdatedCount      int                   `json:"updatedCount"`
		AlreadyBoundCount int                   `json:"alreadyBoundCount"`
		BoundCount        int                   `json:"boundCount"`
		Detected          []detectedSelfAccount `json:"detected"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &res)
	if res.CreatedCount != 0 || res.UpdatedCount != 1 || res.BoundCount != 1 {
		t.Fatalf("expected promotion in-place (created=0 updated=1 bound=1), got %+v", res)
	}
	if len(res.Detected) != 1 || !res.Detected[0].Bound || res.Detected[0].AccountID != origID {
		t.Fatalf("expected detected[0] bound to origID %s, got %+v", origID, res.Detected)
	}

	after := srv.viralRadar().ListAccounts()
	if len(after) != 1 {
		t.Fatalf("expected no duplicate account created, got %d", len(after))
	}
	if after[0].ID != origID || !after[0].IsSelf || after[0].Name != "Yang Creator" || after[0].Handle != "@yang02010" || after[0].AvatarURL != "https://pbs.twimg.com/profile_images/9/me_200x200.jpg" {
		t.Fatalf("expected account promoted & backfilled in-place, got %+v", after[0])
	}
}

func TestViralAccountsAutoDetectSinglePlatformFilter(t *testing.T) {
	srv, cancel := setupTestServer(t, "")
	defer cancel()
	h := srv.Handler()

	seedPublisherAuth(srv, map[string]PublishPlatformAuth{
		"weixin": {
			Platform:        "weixin",
			IsAuthenticated: true,
			Username:        "我的公众号",
			UserID:          "gh_single01",
			Handle:          "gh_single01",
		},
		"xiaohongshu": {
			Platform:        "xiaohongshu",
			IsAuthenticated: true,
			Username:        "我的小红书",
			UserID:          "5f1234560000000001007777",
		},
		"x": {
			Platform:        "x",
			IsAuthenticated: true,
			Username:        "My X",
			UserID:          "554433",
			Handle:          "@my_x",
			ProfileURL:      "https://x.com/my_x",
		},
	})

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/viral/accounts/auto-detect", map[string]any{
		"refresh":  false,
		"platform": "x_article",
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("single-platform auto-detect failed: %d %s", rr.Code, rr.Body.String())
	}
	var res struct {
		CreatedCount int                   `json:"createdCount"`
		BoundCount   int                   `json:"boundCount"`
		Detected     []detectedSelfAccount `json:"detected"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &res)
	if res.CreatedCount != 1 || res.BoundCount != 1 {
		t.Fatalf("expected only 1 created/bound account for x_article, got %+v", res)
	}

	accs := srv.viralRadar().ListAccounts()
	if len(accs) != 1 || accs[0].Platform != viral.PlatformXArticle || !accs[0].IsSelf {
		t.Fatalf("expected only x_article account created, got %+v", accs)
	}
	for _, d := range res.Detected {
		if d.Platform == viral.PlatformXArticle && !d.Bound {
			t.Fatalf("expected x_article bound=true, got %+v", d)
		}
		if d.Platform != viral.PlatformXArticle && d.Bound {
			t.Fatalf("expected other platform %s to remain unbound, got %+v", d.Platform, d)
		}
	}
}

func TestViralAccountsAutoDetectPlaceholderDoesNotOverwriteRealName(t *testing.T) {
	srv, cancel := setupTestServer(t, "")
	defer cancel()
	h := srv.Handler()

	// Create an existing Xiaohongshu self-account with a real name.
	existing := &viral.RadarAccount{
		ID:             "ra_xhs_real001",
		Platform:       viral.PlatformXiaohongshu,
		Engine:         viral.RadarEngineExtension,
		ProfileURL:     "https://www.xiaohongshu.com/user/profile/5f1234560000000001008888",
		PlatformUserID: "5f1234560000000001008888",
		Name:           "阿橘的手绘笔记",
		Handle:         "aju_draw",
		Enabled:        true,
		Status:         viral.RadarStatusOK,
		IsSelf:         true,
	}
	if err := srv.saveViralRadarAccount(existing); err != nil {
		t.Fatalf("seed existing account failed: %v", err)
	}

	// Publisher adapter fell back to generic placeholder username without userId.
	seedPublisherAuth(srv, map[string]PublishPlatformAuth{
		"xiaohongshu": {
			Platform:        "xiaohongshu",
			IsAuthenticated: true,
			Username:        "小红书创作者（已登录）",
		},
	})

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/viral/accounts/auto-detect", map[string]any{
		"refresh": false,
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("auto-detect failed: %d %s", rr.Code, rr.Body.String())
	}
	var res struct {
		CreatedCount      int `json:"createdCount"`
		UpdatedCount      int `json:"updatedCount"`
		AlreadyBoundCount int `json:"alreadyBoundCount"`
		BoundCount        int `json:"boundCount"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &res)
	if res.CreatedCount != 0 || res.UpdatedCount != 0 || res.AlreadyBoundCount != 1 || res.BoundCount != 1 {
		t.Fatalf("expected existing real self-account matched without overwrite, got %+v", res)
	}

	got, err := srv.viralRadar().GetAccount(existing.ID)
	if err != nil {
		t.Fatalf("GetAccount failed: %v", err)
	}
	if got.Name != "阿橘的手绘笔记" {
		t.Fatalf("real account name was overwritten by placeholder: got %q", got.Name)
	}

	// Also verify promoting a non-self account matched by userId preserves its real name when username is placeholder.
	nonSelf := &viral.RadarAccount{
		ID:             "ra_xhs_real002",
		Platform:       viral.PlatformXiaohongshu,
		Engine:         viral.RadarEngineExtension,
		ProfileURL:     "https://www.xiaohongshu.com/user/profile/5f1234560000000001009991",
		PlatformUserID: "5f1234560000000001009991",
		Name:           "插画师阿白",
		Enabled:        true,
		Status:         viral.RadarStatusOK,
		IsSelf:         false,
	}
	if err := srv.saveViralRadarAccount(nonSelf); err != nil {
		t.Fatalf("seed non-self account failed: %v", err)
	}
	seedPublisherAuth(srv, map[string]PublishPlatformAuth{
		"xiaohongshu": {
			Platform:        "xiaohongshu",
			IsAuthenticated: true,
			UserID:          "5f1234560000000001009991",
			Username:        "小红书创作者（已登录）",
		},
	})
	rr2 := doReq(t, h, srv.Token, http.MethodPost, "/api/viral/accounts/auto-detect", map[string]any{
		"refresh": false,
	})
	if rr2.Code != http.StatusOK {
		t.Fatalf("auto-detect #2 failed: %d %s", rr2.Code, rr2.Body.String())
	}
	got2, err := srv.viralRadar().GetAccount(nonSelf.ID)
	if err != nil {
		t.Fatalf("GetAccount #2 failed: %v", err)
	}
	if !got2.IsSelf || got2.Name != "插画师阿白" {
		t.Fatalf("expected IsSelf=true and preserved real name '插画师阿白', got %+v", got2)
	}
}

func TestViralAccountsAutoDetectSecondAccountEmptyUserIDDoesNotOverwrite(t *testing.T) {
	srv, cancel := setupTestServer(t, "")
	defer cancel()
	h := srv.Handler()

	// Seed an existing real WeChat MP self-account.
	first := &viral.RadarAccount{
		ID:             "ra_wx_first01",
		Platform:       viral.PlatformWechatArticle,
		Engine:         viral.RadarEngineCloud,
		ProfileURL:     "https://mp.weixin.qq.com/#handraw_self=gh_first001",
		PlatformUserID: "gh_first001",
		Name:           "主号画室",
		Handle:         "gh_first001",
		Enabled:        true,
		Status:         viral.RadarStatusIdle,
		IsSelf:         true,
	}
	if err := srv.saveViralRadarAccount(first); err != nil {
		t.Fatalf("seed first wechat account failed: %v", err)
	}

	// Detect a second distinct WeChat MP account with empty UserID and a different real name/handle.
	seedPublisherAuth(srv, map[string]PublishPlatformAuth{
		"weixin": {
			Platform:        "weixin",
			IsAuthenticated: true,
			Username:        "副号灵感集",
			UserID:          "",
			Handle:          "gh_second002",
			Avatar:          "https://mmbiz.qpic.cn/second.png",
		},
	})

	rr := doReq(t, h, srv.Token, http.MethodPost, "/api/viral/accounts/auto-detect", map[string]any{
		"refresh": false,
	})
	if rr.Code != http.StatusOK {
		t.Fatalf("auto-detect failed: %d %s", rr.Code, rr.Body.String())
	}
	var res struct {
		CreatedCount      int `json:"createdCount"`
		UpdatedCount      int `json:"updatedCount"`
		AlreadyBoundCount int `json:"alreadyBoundCount"`
		BoundCount        int `json:"boundCount"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &res)
	if res.CreatedCount != 1 || res.UpdatedCount != 0 || res.BoundCount != 1 {
		t.Fatalf("expected new self-account created instead of overwriting first account, got %+v", res)
	}

	accs := srv.viralRadar().ListAccounts()
	if len(accs) != 2 {
		t.Fatalf("expected 2 distinct self-accounts on wechat_article, got %d: %+v", len(accs), accs)
	}
	gotFirst, err := srv.viralRadar().GetAccount(first.ID)
	if err != nil {
		t.Fatalf("GetAccount first failed: %v", err)
	}
	if gotFirst.Name != "主号画室" || gotFirst.Handle != "gh_first001" {
		t.Fatalf("first self-account was overwritten: %+v", gotFirst)
	}

	// Verify WeChat CloudParams backfill when promoting an existing non-self WeChat account matched by name.
	existingWx := &viral.RadarAccount{
		ID:             "ra_wx_promote01",
		Platform:       viral.PlatformWechatArticle,
		Engine:         viral.RadarEngineExtension,
		ProfileURL:     "https://mp.weixin.qq.com/#handraw_wx=promo",
		PlatformUserID: "name:手绘科普局",
		Name:           "手绘科普局",
		Enabled:        true,
		Status:         viral.RadarStatusIdle,
		IsSelf:         false,
	}
	if err := srv.saveViralRadarAccount(existingWx); err != nil {
		t.Fatalf("seed non-self wechat account failed: %v", err)
	}
	seedPublisherAuth(srv, map[string]PublishPlatformAuth{
		"weixin": {
			Platform:        "weixin",
			IsAuthenticated: true,
			Username:        "手绘科普局",
			UserID:          "gh_promo999",
			Handle:          "gh_promo999",
			Avatar:          "https://mmbiz.qpic.cn/promo.png",
		},
	})
	rrPromo := doReq(t, h, srv.Token, http.MethodPost, "/api/viral/accounts/auto-detect", map[string]any{
		"refresh": false,
	})
	if rrPromo.Code != http.StatusOK {
		t.Fatalf("promote wechat auto-detect failed: %d %s", rrPromo.Code, rrPromo.Body.String())
	}
	gotPromo, err := srv.viralRadar().GetAccount(existingWx.ID)
	if err != nil {
		t.Fatalf("GetAccount promoted wechat failed: %v", err)
	}
	if !gotPromo.IsSelf || gotPromo.PlatformUserID != "gh_promo999" || gotPromo.CloudParams["wxId"] != "gh_promo999" || gotPromo.CloudParams["account"] != "gh_promo999" || gotPromo.CloudParams["name"] != "手绘科普局" {
		t.Fatalf("expected WeChat CloudParams backfilled on promote, got %+v", gotPromo)
	}
}
