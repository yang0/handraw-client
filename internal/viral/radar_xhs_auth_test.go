package viral

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/yang0/handraw-client/internal/store"
)

func newTestRadarService950(t *testing.T) (*RadarService, *[]map[string]any) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "radar-950.sqlite"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	var events []map[string]any
	svc := NewRadarService(db, nil, nil, nil, func(event string, payload any) {
		if m, ok := payload.(map[string]any); ok {
			cp := map[string]any{"_event": event}
			for k, v := range m {
				cp[k] = v
			}
			events = append(events, cp)
		}
	})
	return svc, &events
}

func seedTestRadarAccount950(t *testing.T, svc *RadarService, id, platform, status string) *RadarAccount {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339)
	acc := &RadarAccount{
		ID:        id,
		Platform:  platform,
		Engine:    RadarEngineExtension,
		Name:      "测试账号-" + id,
		Enabled:   true,
		Status:    status,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if status == RadarStatusOK {
		acc.LastCheckedAt = now
	}
	if err := svc.saveAccount(acc); err != nil {
		t.Fatalf("saveAccount %s: %v", id, err)
	}
	return acc
}

func TestRadarTransientNoNeedsLoginNoCircuitBreak_950(t *testing.T) {
	svc, _ := newTestRadarService950(t)
	seedTestRadarAccount950(t, svc, "acc_t1", PlatformXiaohongshu, RadarStatusOK)

	// Hit 1: explicit transient -> 10m backoff, no needs_login, no platform pause.
	before1 := time.Now().UTC()
	if _, err := svc.IngestWorkerReport(RadarWorkerReport{
		AccountID: "acc_t1",
		Status:    RadarStatusTransient,
		Error:     "SPA hydration timeout",
	}); err != nil {
		t.Fatalf("ingest transient 1: %v", err)
	}
	acc, err := svc.GetAccount("acc_t1")
	if err != nil {
		t.Fatalf("get acc: %v", err)
	}
	if acc.Status != RadarStatusTransient {
		t.Fatalf("expected status %q, got %q", RadarStatusTransient, acc.Status)
	}
	if svc.IsPlatformRiskControlPaused(PlatformXiaohongshu) {
		t.Fatalf("transient must NOT trigger platform circuit breaker")
	}
	nxt1, err := time.Parse(time.RFC3339, acc.NextCheckAt)
	if err != nil {
		t.Fatalf("parse NextCheckAt 1: %v", err)
	}
	if d := nxt1.Sub(before1); d < 9*time.Minute || d > 12*time.Minute {
		t.Fatalf("expected ~10m backoff on hit 1, got %v", d)
	}
	cfg := svc.GetSettings()
	if isAccountDue(acc, cfg, before1.Add(5*time.Minute)) {
		t.Fatalf("transient account should not be due before backoff expires")
	}
	if !isAccountDue(acc, cfg, nxt1.Add(1*time.Second)) {
		t.Fatalf("transient account MUST become due after backoff expires")
	}

	// Hit 2: legacy needs_login carrying 404 is normalized to transient -> 30m backoff.
	before2 := time.Now().UTC()
	if _, err := svc.IngestWorkerReport(RadarWorkerReport{
		AccountID: "acc_t1",
		Status:    RadarStatusNeedsLogin,
		Error:     "页面打开 404 未找到",
	}); err != nil {
		t.Fatalf("ingest legacy 404: %v", err)
	}
	acc, _ = svc.GetAccount("acc_t1")
	if acc.Status != RadarStatusTransient {
		t.Fatalf("expected legacy 404 needs_login normalized to transient, got %q", acc.Status)
	}
	nxt2, _ := time.Parse(time.RFC3339, acc.NextCheckAt)
	if d := nxt2.Sub(before2); d < 28*time.Minute || d > 32*time.Minute {
		t.Fatalf("expected ~30m backoff on hit 2, got %v", d)
	}

	// Hit 3: legacy error carrying timeout is normalized to transient -> 2h backoff.
	before3 := time.Now().UTC()
	if _, err := svc.IngestWorkerReport(RadarWorkerReport{
		AccountID: "acc_t1",
		Status:    RadarStatusError,
		Error:     "页面超时未渲染",
	}); err != nil {
		t.Fatalf("ingest legacy timeout: %v", err)
	}
	acc, _ = svc.GetAccount("acc_t1")
	if acc.Status != RadarStatusTransient {
		t.Fatalf("expected legacy timeout error normalized to transient, got %q", acc.Status)
	}
	nxt3, _ := time.Parse(time.RFC3339, acc.NextCheckAt)
	if d := nxt3.Sub(before3); d < 118*time.Minute || d > 122*time.Minute {
		t.Fatalf("expected ~2h backoff on hit 3, got %v", d)
	}
	if svc.IsPlatformRiskControlPaused(PlatformXiaohongshu) {
		t.Fatalf("repeated transient errors must NOT trigger platform circuit breaker")
	}

	// OK resets streak back to 10m.
	if _, err := svc.IngestWorkerReport(RadarWorkerReport{
		AccountID: "acc_t1",
		Status:    RadarStatusOK,
		Unchanged: true,
	}); err != nil {
		t.Fatalf("ingest ok: %v", err)
	}
	before4 := time.Now().UTC()
	if _, err := svc.IngestWorkerReport(RadarWorkerReport{
		AccountID: "acc_t1",
		Status:    RadarStatusTransient,
		Error:     "not_ready",
	}); err != nil {
		t.Fatalf("ingest transient after reset: %v", err)
	}
	acc, _ = svc.GetAccount("acc_t1")
	nxt4, _ := time.Parse(time.RFC3339, acc.NextCheckAt)
	if d := nxt4.Sub(before4); d < 9*time.Minute || d > 12*time.Minute {
		t.Fatalf("expected backoff reset to ~10m after ok, got %v", d)
	}
}

func TestRadarRiskControlExponentialBackoffAndTightBreaker_950(t *testing.T) {
	// Broad words must NOT trip circuit breaker on status="error".
	for _, benign := range []string{"HTTP 403 forbidden", "需要验证邮箱地址", "更新频率较低"} {
		if shouldTripCircuitBreaker(RadarStatusError, benign) {
			t.Fatalf("expected shouldTripCircuitBreaker(error, %q) == false", benign)
		}
	}
	// Explicit risk-control signals MUST trip.
	for _, sig := range []string{"risk_control", "captcha", "滑块", "300011", "300012", "461", "429", "412", "访问过于频繁", "操作过于频繁", "rate limit", "200013", "200003"} {
		if !shouldTripCircuitBreaker(RadarStatusError, "err: "+sig) {
			t.Fatalf("expected shouldTripCircuitBreaker(error, %q) == true", sig)
		}
	}
	if shouldTripCircuitBreaker(RadarStatusNeedsLogin, "未登录") {
		t.Fatalf("needs_login must NOT trip risk_control circuit breaker")
	}

	svc, _ := newTestRadarService950(t)
	seedTestRadarAccount950(t, svc, "acc_r1", PlatformXiaohongshu, RadarStatusOK)

	// Hit 1 -> >= 240m
	t1 := time.Now().UTC()
	if _, err := svc.IngestWorkerReport(RadarWorkerReport{
		AccountID: "acc_r1",
		Status:    RadarStatusError,
		Error:     "接口返回 300011 访问过于频繁",
	}); err != nil {
		t.Fatalf("ingest risk 1: %v", err)
	}
	acc, _ := svc.GetAccount("acc_r1")
	if acc.Status != RadarStatusRiskControl {
		t.Fatalf("expected risk_control, got %q", acc.Status)
	}
	pg1 := svc.Stats().PlatformGuards[PlatformXiaohongshu]
	if pg1 == nil || pg1.PausedUntil == "" || pg1.PauseKind != RadarStatusRiskControl {
		t.Fatalf("expected active risk_control guard, got %+v", pg1)
	}
	p1, _ := time.Parse(time.RFC3339, pg1.PausedUntil)
	if d := p1.Sub(t1); d < 238*time.Minute {
		t.Fatalf("expected hit 1 break >= 240m, got %v", d)
	}

	// Hit 2 -> >= 480m
	t2 := time.Now().UTC()
	if _, err := svc.IngestWorkerReport(RadarWorkerReport{
		AccountID: "acc_r1",
		Status:    RadarStatusRiskControl,
		Error:     "出现滑块 captcha",
	}); err != nil {
		t.Fatalf("ingest risk 2: %v", err)
	}
	pg2 := svc.Stats().PlatformGuards[PlatformXiaohongshu]
	p2, _ := time.Parse(time.RFC3339, pg2.PausedUntil)
	if d := p2.Sub(t2); d < 478*time.Minute {
		t.Fatalf("expected hit 2 break >= 480m, got %v", d)
	}

	// Hit 3 -> >= 1440m
	t3 := time.Now().UTC()
	if _, err := svc.IngestWorkerReport(RadarWorkerReport{
		AccountID: "acc_r1",
		Status:    RadarStatusRiskControl,
		Error:     "HTTP 461",
	}); err != nil {
		t.Fatalf("ingest risk 3: %v", err)
	}
	pg3 := svc.Stats().PlatformGuards[PlatformXiaohongshu]
	p3, _ := time.Parse(time.RFC3339, pg3.PausedUntil)
	if d := p3.Sub(t3); d < 1438*time.Minute {
		t.Fatalf("expected hit 3 break >= 1440m, got %v", d)
	}

	// OK clears streak and guard.
	if _, err := svc.IngestWorkerReport(RadarWorkerReport{
		AccountID: "acc_r1",
		Status:    RadarStatusOK,
		Unchanged: true,
	}); err != nil {
		t.Fatalf("ingest ok: %v", err)
	}
	if svc.IsPlatformRiskControlPaused(PlatformXiaohongshu) {
		t.Fatalf("expected ok report to clear active pause")
	}
	t4 := time.Now().UTC()
	if _, err := svc.IngestWorkerReport(RadarWorkerReport{
		AccountID: "acc_r1",
		Status:    RadarStatusRiskControl,
		Error:     "429",
	}); err != nil {
		t.Fatalf("ingest risk after ok reset: %v", err)
	}
	pg4 := svc.Stats().PlatformGuards[PlatformXiaohongshu]
	p4, _ := time.Parse(time.RFC3339, pg4.PausedUntil)
	if d := p4.Sub(t4); d < 238*time.Minute || d > 245*time.Minute {
		t.Fatalf("expected risk streak reset to ~240m after ok, got %v", d)
	}
}

func TestRadarNeedsLoginNoCircuitBreakAndResume_950(t *testing.T) {
	svc, _ := newTestRadarService950(t)
	seedTestRadarAccount950(t, svc, "acc_login", PlatformXiaohongshu, RadarStatusOK)
	seedTestRadarAccount950(t, svc, "acc_risk", PlatformXiaohongshu, RadarStatusRiskControl)

	if _, err := svc.IngestWorkerReport(RadarWorkerReport{
		AccountID: "acc_login",
		Status:    RadarStatusNeedsLogin,
		Error:     "游客态，请先登录",
	}); err != nil {
		t.Fatalf("ingest needs_login: %v", err)
	}
	accLogin, _ := svc.GetAccount("acc_login")
	if accLogin.Status != RadarStatusNeedsLogin {
		t.Fatalf("expected needs_login, got %q", accLogin.Status)
	}
	if svc.IsPlatformRiskControlPaused(PlatformXiaohongshu) {
		t.Fatalf("needs_login must NOT trigger 4h platform circuit breaker")
	}

	svc.ResumePlatformGuard(PlatformXiaohongshu)
	accLoginAfter, _ := svc.GetAccount("acc_login")
	if accLoginAfter.Status != RadarStatusIdle || accLoginAfter.LastError != "" {
		t.Fatalf("expected ResumePlatformGuard to reset needs_login to idle, got status=%q err=%q", accLoginAfter.Status, accLoginAfter.LastError)
	}
	accRiskAfter, _ := svc.GetAccount("acc_risk")
	if accRiskAfter.Status != RadarStatusRiskControl {
		t.Fatalf("expected ResumePlatformGuard to preserve explicit risk_control account status, got %q", accRiskAfter.Status)
	}
}

func TestRadarAuthHeartbeat_950(t *testing.T) {
	svc, events := newTestRadarService950(t)
	seedTestRadarAccount950(t, svc, "acc_nl1", PlatformXiaohongshu, RadarStatusNeedsLogin)
	accNL := seedTestRadarAccount950(t, svc, "acc_nl2", PlatformXiaohongshu, RadarStatusNeedsLogin)
	accNL.LastCheckedAt = time.Now().UTC().Add(-1 * time.Hour).Format(time.RFC3339)
	accNL.LastError = "游客态"
	_ = svc.saveAccount(accNL)
	seedTestRadarAccount950(t, svc, "acc_rc1", PlatformXiaohongshu, RadarStatusRiskControl)

	// 1. guest=true ignored
	if cleared, _, err := svc.HandleAuthHeartbeat(RadarAuthHeartbeat{
		Platform: PlatformXiaohongshu, Authenticated: true, Guest: true, Source: "passive_tab",
	}); err != nil || cleared != 0 {
		t.Fatalf("expected guest heartbeat ignored, cleared=%d err=%v", cleared, err)
	}
	// 2. captcha=true ignored
	if cleared, _, err := svc.HandleAuthHeartbeat(RadarAuthHeartbeat{
		Platform: PlatformXiaohongshu, Authenticated: true, Captcha: true, Source: "passive_tab",
	}); err != nil || cleared != 0 {
		t.Fatalf("expected captcha heartbeat ignored, cleared=%d err=%v", cleared, err)
	}
	// 3. authenticated=false ignored
	if cleared, _, err := svc.HandleAuthHeartbeat(RadarAuthHeartbeat{
		Platform: PlatformXiaohongshu, Authenticated: false, Source: "passive_tab",
	}); err != nil || cleared != 0 {
		t.Fatalf("expected unauthenticated heartbeat ignored, cleared=%d err=%v", cleared, err)
	}

	// Trip active risk_control guard before sending real auth heartbeat.
	now := time.Now().UTC()
	svc.mu.Lock()
	rec := svc.loadGuard()
	rec.PausedUntil[PlatformXiaohongshu] = now.Add(4 * time.Hour).Unix()
	rec.PauseKind[PlatformXiaohongshu] = RadarStatusRiskControl
	rec.PauseReason[PlatformXiaohongshu] = "滑块验证"
	svc.saveGuard(rec)
	svc.mu.Unlock()

	// 4. Real authenticated heartbeat clears needs_login without lifting active risk_control guard or bursting immediately.
	cleared, guardActive, err := svc.HandleAuthHeartbeat(RadarAuthHeartbeat{
		Platform:      PlatformXiaohongshu,
		Authenticated: true,
		Guest:         false,
		Captcha:       false,
		Source:        "passive_tab",
	})
	if err != nil {
		t.Fatalf("HandleAuthHeartbeat error: %v", err)
	}
	if cleared != 2 {
		t.Fatalf("expected 2 needs_login accounts cleared, got %d", cleared)
	}
	if !guardActive || !svc.IsPlatformRiskControlPaused(PlatformXiaohongshu) {
		t.Fatalf("auth heartbeat must NOT lift active risk_control circuit breaker")
	}
	a1, _ := svc.GetAccount("acc_nl1")
	if a1.Status != RadarStatusIdle || a1.LastError != "" {
		t.Fatalf("expected never-checked account restored to idle, got status=%q err=%q", a1.Status, a1.LastError)
	}
	a2, _ := svc.GetAccount("acc_nl2")
	if a2.Status != RadarStatusOK || a2.LastError != "" {
		t.Fatalf("expected previously checked account restored to ok, got status=%q err=%q", a2.Status, a2.LastError)
	}
	if a2.NextCheckAt == "" {
		t.Fatalf("expected future NextCheckAt set to avoid immediate burst")
	}
	nxt, _ := time.Parse(time.RFC3339, a2.NextCheckAt)
	if !nxt.After(now.Add(1 * time.Hour)) {
		t.Fatalf("expected NextCheckAt pushed into future to avoid burst, got %s", a2.NextCheckAt)
	}
	rc, _ := svc.GetAccount("acc_rc1")
	if rc.Status != RadarStatusRiskControl {
		t.Fatalf("auth heartbeat must NOT clear risk_control account status, got %q", rc.Status)
	}
	foundEmit := false
	for _, ev := range *events {
		if ev["_event"] == "viral_radar" && ev["action"] == "auth_recovered" && ev["cleared"] == 2 {
			foundEmit = true
		}
	}
	if !foundEmit {
		t.Fatalf("expected viral_radar auth_recovered event emitted, got %+v", *events)
	}
}

func TestDeepFetchSkipsRiskControlPausedPlatform_950(t *testing.T) {
	svc, _ := newTestRadarService950(t)
	now := time.Now().UTC().Format(time.RFC3339)

	xhsPost := &RadarPost{
		ID: "rp_xhs_df", AccountID: "acc_xhs", Platform: PlatformXiaohongshu,
		Title: "小红书笔记", SourceURL: "https://www.xiaohongshu.com/explore/abc?xsec_token=tok",
		PublishedAt: now, FetchedAt: now,
	}
	dyPost := &RadarPost{
		ID: "rp_dy_df", AccountID: "acc_dy", Platform: PlatformDouyin,
		Title: "抖音视频", SourceURL: "https://www.douyin.com/video/12345",
		PublishedAt: now, FetchedAt: now,
	}
	if err := svc.savePost(xhsPost); err != nil {
		t.Fatalf("save xhs post: %v", err)
	}
	if err := svc.savePost(dyPost); err != nil {
		t.Fatalf("save dy post: %v", err)
	}

	// Pause Xiaohongshu with active risk_control circuit breaker.
	svc.mu.Lock()
	rec := svc.loadGuard()
	rec.PausedUntil[PlatformXiaohongshu] = time.Now().UTC().Add(4 * time.Hour).Unix()
	rec.PauseKind[PlatformXiaohongshu] = RadarStatusRiskControl
	rec.PauseReason[PlatformXiaohongshu] = "300011 滑块验证"
	svc.saveGuard(rec)
	svc.mu.Unlock()

	if _, _, err := svc.StartDeepFetch(xhsPost.ID, true); err != nil {
		t.Fatalf("StartDeepFetch xhs: %v", err)
	}
	if task := svc.NextDeepFetchWorkerTask("1.4.0"); task != nil {
		t.Fatalf("expected NextDeepFetchWorkerTask to skip risk_control paused XHS job, got %+v", task)
	}

	// Non-paused platform (Douyin) must still be leased normally.
	if _, _, err := svc.StartDeepFetch(dyPost.ID, true); err != nil {
		t.Fatalf("StartDeepFetch dy: %v", err)
	}
	task := svc.NextDeepFetchWorkerTask("1.4.0")
	if task == nil || task.Platform != PlatformDouyin {
		t.Fatalf("expected Douyin deep-fetch task leased, got %+v", task)
	}
	// Release Douyin lease.
	svc.deepFetchMu.Lock()
	delete(svc.deepFetchLeases, task.JobID)
	svc.deepFetchMu.Unlock()

	// After resuming XHS guard, GuardResumedAt advances and the XHS deep-fetch job can be leased.
	svc.ResumePlatformGuard(PlatformXiaohongshu)
	if resumed := svc.GuardResumedAt(); resumed[PlatformXiaohongshu] <= 0 {
		t.Fatalf("expected GuardResumedAt[xiaohongshu] > 0 after ResumePlatformGuard, got %+v", resumed)
	}
	task2 := svc.NextDeepFetchWorkerTask("1.4.0")
	if task2 == nil || task2.Platform != PlatformXiaohongshu {
		t.Fatalf("expected XHS deep-fetch task leased after guard resume, got %+v", task2)
	}
}

func TestDeepFetchResultHandlesRiskControlAndTransient_950(t *testing.T) {
	svc, _ := newTestRadarService950(t)
	now := time.Now().UTC().Format(time.RFC3339)

	p1 := &RadarPost{
		ID: "df_risk_1", AccountID: "acc_xhs_r", Platform: PlatformXiaohongshu,
		Title: "风控测试", SourceURL: "https://www.xiaohongshu.com/explore/aaa",
		PublishedAt: now, FetchedAt: now,
	}
	p2 := &RadarPost{
		ID: "df_trans_1", AccountID: "acc_xhs_r", Platform: PlatformXiaohongshu,
		Title: "瞬态测试", SourceURL: "https://www.xiaohongshu.com/explore/bbb",
		PublishedAt: now, FetchedAt: now,
	}
	if err := svc.savePost(p1); err != nil {
		t.Fatal(err)
	}
	if err := svc.savePost(p2); err != nil {
		t.Fatal(err)
	}

	// 1. Transient must NOT mark done (FullFetchedAt stays empty) and must NOT trip platform circuit breaker.
	jTrans, _, err := svc.StartDeepFetch(p2.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ReportDeepFetchWorkerResult(DeepFetchWorkerReport{
		JobID: jTrans.ID, Status: RadarStatusTransient, Error: "page timeout",
	}); err != nil {
		t.Fatal(err)
	}
	gotJ2, _ := svc.GetDeepFetchJob(jTrans.ID)
	if gotJ2 == nil || gotJ2.Status != DeepFetchStatusError {
		t.Fatalf("expected transient job status=error, got %+v", gotJ2)
	}
	gotP2, _ := svc.GetPost(p2.ID)
	if gotP2.FullFetchedAt != "" {
		t.Fatalf("transient must NOT set FullFetchedAt, got %q", gotP2.FullFetchedAt)
	}
	if svc.IsPlatformRiskControlPaused(PlatformXiaohongshu) {
		t.Fatalf("transient must NOT trip XHS risk_control circuit breaker")
	}

	// 2. Risk control must NOT mark done AND must trip platform risk_control circuit breaker.
	jRisk, _, err := svc.StartDeepFetch(p1.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ReportDeepFetchWorkerResult(DeepFetchWorkerReport{
		JobID: jRisk.ID, Status: RadarStatusRiskControl, Error: "300011 安全验证",
	}); err != nil {
		t.Fatal(err)
	}
	gotJ1, _ := svc.GetDeepFetchJob(jRisk.ID)
	if gotJ1 == nil || gotJ1.Status != DeepFetchStatusError {
		t.Fatalf("expected risk_control job status=error, got %+v", gotJ1)
	}
	gotP1, _ := svc.GetPost(p1.ID)
	if gotP1.FullFetchedAt != "" {
		t.Fatalf("risk_control must NOT set FullFetchedAt, got %q", gotP1.FullFetchedAt)
	}
	if !svc.IsPlatformRiskControlPaused(PlatformXiaohongshu) {
		t.Fatalf("risk_control deep-fetch report MUST trip XHS risk_control circuit breaker")
	}
}
