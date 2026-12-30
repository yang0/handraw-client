package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/applog"
	"github.com/yang0/handraw-client/internal/desktop"
	"github.com/yang0/handraw-client/internal/jobs"
	"github.com/yang0/handraw-client/internal/netutil"
	"github.com/yang0/handraw-client/internal/resources"
	"github.com/yang0/handraw-client/internal/secrets"
	"github.com/yang0/handraw-client/internal/server"
	"github.com/yang0/handraw-client/internal/settings"
	"github.com/yang0/handraw-client/internal/site"
	"github.com/yang0/handraw-client/internal/storagehealth"
	"github.com/yang0/handraw-client/internal/store"
	"github.com/yang0/handraw-client/internal/telemetry"
	"github.com/yang0/handraw-client/internal/updater"
	"github.com/yang0/handraw-client/web"
)

// Version is overridden at release build time via -ldflags "-X main.Version=v...".
var Version = "0.4.0-dev"

func main() {
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "version" {
		fmt.Println("handraw", Version)
		return
	}

	waitPID, args := desktop.ParseWaitPIDArgs(args)
	if waitPID > 0 {
		desktop.WaitForPIDExit(waitPID, 15*time.Second)
		// Allow the OS to finish releasing Wails' Windows single-instance
		// kernel mutex, storage.lock, and the old executable image handle (#591).
		time.Sleep(250 * time.Millisecond)
	}

	netutil.InstallDefaultTransport()
	updater.CleanupOld()

	// Registered first so it runs LAST (LIFO), keeping the hard-exit ceiling
	// armed across closeBackend(), cancel(), and logStore.Close() (#995).
	defer desktop.CancelShutdownWatchdog()

	logStore := applog.Install(appdir.Root())
	defer func() { _ = logStore.Close() }()
	exePath, _ := os.Executable()
	log.Printf("[boot] handraw %s (%s/%s) exe=%s data=%s", Version, runtime.GOOS, runtime.GOARCH, exePath, appdir.Root())

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	mode := "gui"
	deepLink := ""
	autoStart := false
	rest := []string{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == desktop.AutoStartArg {
			autoStart = true
			continue
		}
		if len(rest) == 0 && mode == "gui" && deepLink == "" {
			switch {
			case arg == "web":
				mode = "web"
				continue
			case arg == "gui":
				mode = "gui"
				continue
			case strings.HasPrefix(strings.ToLower(arg), "handraw://"):
				deepLink = arg
				continue
			}
		}
		rest = append(rest, arg)
	}

	srv, closeBackend, err := bootBackend(ctx, cancel, mode == "gui")
	if err != nil {
		log.Fatalf("手绘风初始化失败：%v", err)
	}
	updater.ReportStarted()
	desktop.SetBeforeForceExit(closeBackend)
	defer closeBackend()

	if mode == "web" {
		fs := flag.NewFlagSet("web", flag.ExitOnError)
		port := fs.Int("port", server.DefaultPort, "监听端口")
		noOpen := fs.Bool("no-open", false, "不自动打开浏览器")
		_ = fs.Parse(rest)

		srv.Host = desktop.WebHost()
		addr, err := srv.Listen(ctx, *port)
		if err != nil {
			log.Fatalf("启动服务失败：%v", err)
		}
		fmt.Printf("手绘风工作台 Web 模式已就绪：%s\n按 Ctrl+C 停止。\n", addr)
		if !*noOpen {
			_ = desktop.OpenBrowser(addr + "/")
		}
		<-ctx.Done()
		return
	}

	st := settings.Get()
	if st.HasPrivacyConsent() && st.LaunchAtLogin {
		go func() {
			if err := desktop.SetAutoStart(true); err != nil {
				log.Printf("同步开机自启设置失败：%v", err)
			}
		}()
	}
	go func(curVer, lastChecked string) {
		created, err := desktop.EnsureDesktopShortcutForVersion(curVer, lastChecked, func(ver string) error {
			_, err := settings.Update(func(s *settings.Settings) error {
				s.DesktopShortcutVersion = ver
				return nil
			})
			return err
		})
		if err != nil {
			log.Printf("检查桌面快捷方式失败：%v", err)
		} else if created {
			log.Printf("已自动创建桌面快捷方式（%s）", curVer)
		}
	}(Version, st.DesktopShortcutVersion)

	addr, err := srv.Listen(ctx, server.DefaultPort)
	if err != nil {
		log.Fatalf("启动本地服务失败：%v", err)
	}
	go func() {
		_, _ = srv.EnsureClipperExtension()
	}()
	showMain := !autoStart || !st.MinimizeToTray
	if err := desktop.Run(Version, srv, addr, showMain, deepLink); err != nil {
		log.Fatalf("桌面界面异常：%v", err)
	}
}

func bootBackend(ctx context.Context, cancel context.CancelFunc, gui bool) (*server.Server, func(), error) {
	db, release, err := openStorage(gui)
	if err != nil {
		return nil, nil, err
	}
	if report := storagehealth.Inspect(appdir.Root(), settings.Get().WorksDir, Version, db); report.Failed {
		log.Print(report.Text)
	}
	userPackDir := appdir.Resources()
	bundledDir := findBundledPack(userPackDir)
	if bundledDir != "" {
		_ = updater.InstallBundled(bundledDir, userPackDir)
	}
	if resources.ShouldUpgradeBuiltin(userPackDir) {
		if err := resources.EnsureBuiltin(userPackDir); err != nil {
			log.Printf("升级内置参考资源包失败：%v", err)
		}
	}
	locateCandidates := []string{
		os.Getenv("HANDRAW_PACK_DIR"),
		userPackDir,
		bundledDir,
	}
	if packDir, err := resources.Locate(locateCandidates...); err == nil {
		if pack, lErr := resources.Load(packDir); lErr == nil {
			resources.SetCurrent(pack)
		} else {
			log.Printf("加载本地资源包 %s 失败：%v", packDir, lErr)
		}
	}
	if resources.Current() == nil {
		if err := resources.EnsureBuiltin(userPackDir); err != nil {
			log.Printf("释放内置参考资源包失败：%v", err)
		} else if pack, lErr := resources.Load(userPackDir); lErr == nil {
			resources.SetCurrent(pack)
		} else {
			log.Printf("加载内置参考资源包失败：%v", lErr)
		}
	}

	sc := site.New(Version)
	upd := updater.New(Version, appdir.Updates())
	tel := telemetry.New(Version)
	tel.Enabled = func() bool {
		st := settings.Get()
		return st.HasPrivacyConsent() && !st.TelemetryDisabled
	}
	tel.SiteBase = func() string { return settings.Get().SiteBase }
	tel.AnonID = settings.EnsureTelemetryID
	tel.Token = func() string {
		tok, _ := secrets.Get(secrets.SiteToken)
		return tok
	}
	srv := newServer(db, sc, upd, userPackDir, bundledDir)
	srv.Telemetry = tel

	var jm *jobs.Manager
	jm = jobs.New(db, sc, func(ev jobs.Event) {
		srv.Emit("job", ev)
		if ev.Type == "run" {
			srv.Emit("run", ev)
			if ev.Status == "done" || ev.Status == "partial" || ev.Status == "failed" {
				if ev.Status == "done" || ev.Status == "partial" {
					go srv.MaybeScheduleRunAutoShare(ev.RunID)
				}
				go func(runID, st string) {
					run, err := db.GetRun(runID)
					if err != nil {
						return
					}
					mode := "byok"
					if strings.HasPrefix(strings.ToLower(strings.TrimSpace(run.Model)), "site:") || strings.EqualFold(strings.TrimSpace(run.Source), "site") {
						mode = "site"
					}
					imgs, _ := db.Images(runID)
					cnt := len(imgs)
					if cnt <= 0 {
						cnt = 1
					}
					tel.Track("client_generate_done", map[string]any{
						"providerMode": mode,
						"ok":           st == "done" || st == "partial",
						"count":        cnt,
					})
					if st == "failed" {
						for _, im := range imgs {
							msg := strings.TrimSpace(im.Error)
							if msg != "" && !isExpectedJobBusinessError(msg) && !isExpectedByokUpstreamError(mode, msg) {
								tel.ReportError(telemetry.ErrorReport{
									Category: "job_tech_fail",
									Severity: "error",
									Source:   "backend",
									Route:    "generate:" + mode,
									Message:  msg,
								})
								break
							}
						}
					}
				}(ev.RunID, ev.Status)
			}
		}
	})
	jm.PluginProviders = srv.CommunityProviders
	srv.Jobs = jm
	jm.Start(ctx, jobs.DefaultWorkers)

	upd.OnChange = func(st updater.Status) {
		srv.Emit("update", st)
	}
	upd.OnDownloadError = func(ver string, err error) {
		if err == nil {
			return
		}
		if strings.Contains(err.Error(), "未内置更新公钥") {
			return
		}
		tel.ReportError(telemetry.ErrorReport{
			Category: "updater_download",
			Severity: "error",
			Source:   "backend",
			Route:    "updater:" + strings.TrimPrefix(strings.TrimSpace(ver), "v"),
			Message:  err.Error(),
		})
	}
	upd.Mode = func() string {
		st := settings.Get()
		if !st.HasPrivacyConsent() {
			return updater.AutoModeOff
		}
		// Auto-check and silent background update is a built-in fixed capability (#198).
		return updater.AutoModeAuto
	}
	upd.IsBusy = func() bool {
		return jm.Active() > 0
	}
	upd.BucketKey = settings.EnsureTelemetryID
	upd.LoadStaged()
	go upd.AutoLoop(ctx, updater.DefaultPollInterval)
	crashPath := filepath.Join(appdir.Root(), "crash-last.log")
	tel.ReportPreviousCrash(crashPath)
	_ = telemetry.SetupCrashOutput(crashPath)
	go tel.Start(ctx)

	closeBackend := newBackendCloser(
		cancel,
		func() {
			if applied, aErr := upd.ApplyIfReady(); aErr != nil {
				log.Printf("退出自动应用更新失败：%v", aErr)
				tel.ReportError(telemetry.ErrorReport{
					Category: "updater_apply",
					Source:   "backend",
					Message:  aErr.Error(),
				})
			} else if applied {
				log.Printf("已在退出时自动应用新版本，下次启动将生效")
			}
		},
		tel.Flush,
		func() {
			if srv.DSH != nil {
				srv.DSH.StopWithTimeout(shutdownDSHStopTimeout)
			}
		},
		func() { _ = db.Close() },
		release,
	)
	return srv, closeBackend, nil
}

const (
	shutdownTelemetryFlushTimeout = 400 * time.Millisecond
	shutdownDSHStopTimeout        = 500 * time.Millisecond
)

// newBackendCloser builds an idempotent shutdown callback that cancels ctx
// FIRST (stopping the HTTP server, SSE hub, jobs, and background workers before
// SQLite closes) and bounds telemetry flush and DSH teardown (#995).
func newBackendCloser(
	cancel context.CancelFunc,
	applyUpdate func(),
	flushTelemetry func(context.Context),
	stopDSH func(),
	closeDB func(),
	releaseLock func(),
) func() {
	var closeOnce sync.Once
	return func() {
		closeOnce.Do(func() {
			if cancel != nil {
				cancel()
			}
			if applyUpdate != nil {
				applyUpdate()
			}
			if flushTelemetry != nil {
				fctx, fcancel := context.WithTimeout(context.Background(), shutdownTelemetryFlushTimeout)
				flushTelemetry(fctx)
				fcancel()
			}
			if stopDSH != nil {
				stopDSH()
			}
			if closeDB != nil {
				closeDB()
			}
			if releaseLock != nil {
				releaseLock()
			}
		})
	}
}

func newServer(db *store.DB, sc *site.Client, upd *updater.Updater, packDir, bundledDir string) *server.Server {
	srv := server.New(Version)
	srv.DB = db
	srv.Site = sc
	srv.Updater = upd
	srv.Web = web.FS
	srv.PackDir = packDir
	srv.Bundled = bundledDir
	srv.RegisterBuiltins()
	srv.EnsureAssetKitsMigrated()
	return srv
}

func isExpectedJobBusinessError(msg string) bool {
	low := strings.ToLower(strings.TrimSpace(msg))
	for _, kw := range []string{
		"余额不足", "insufficient_cash", "充值", "额度", "登录", "login_required",
		"安全过滤", "安全策略", "防护限制", "违反了", "内容审核", "敏感", "违规", "不合规",
		"content policy", "policy violation", "safety", "prohibited", "moderation",
		"已取消", "canceled", "cancelled", "context canceled",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// isExpectedByokUpstreamError filters third-party custom gateway auth/quota/503
// outages so user-configured BYOK backend outages do not emit client job_tech_fail
// alerts while still displaying the full error message on the image card (#414).
func isExpectedByokUpstreamError(mode, msg string) bool {
	if mode != "byok" {
		return false
	}
	low := strings.ToLower(strings.TrimSpace(msg))
	for _, kw := range []string{
		"接口返回 401", "接口返回 403", "接口返回 429", "接口返回 503",
		"service unavailable", "rate limit", "too many requests",
		"unauthorized", "forbidden", "invalid api key", "invalid_api_key",
		"password_verify_failed", "鉴权失败", "授权未完成",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func findBundledPack(userPackDir string) string {
	candidates := []string{}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, "resources"),
			filepath.Join(exeDir, "..", "Resources", "resources"),
		)
	}
	if cwd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(cwd, "resources"))
	}
	// Note: Do not auto-load open-source ../handraw-style or ~/.handraw-style/client-resources
	// into the client pack; open-source Skill is maintained independently from client+web (#212).
	// When Windows data dir moved off C: (#125), seed from any previously downloaded
	// %APPDATA%\handraw-client\resources pack so styles/layouts/colors/tones appear immediately.
	if appdata := strings.TrimSpace(os.Getenv("APPDATA")); appdata != "" {
		legacyRes := filepath.Join(appdata, appdir.AppName, "resources")
		if !strings.EqualFold(filepath.Clean(legacyRes), filepath.Clean(userPackDir)) {
			candidates = append(candidates, legacyRes)
		}
	}
	for _, c := range candidates {
		if resources.IsLegacyDateManifestDir(c) {
			continue
		}
		if st, err := os.Stat(filepath.Join(c, "references", "styles.json")); err == nil && !st.IsDir() {
			return c
		}
	}
	return ""
}
