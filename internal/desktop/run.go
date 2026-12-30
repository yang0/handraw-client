//go:build !nogui

package desktop

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/yang0/handraw-client/internal/appdir"
	"github.com/yang0/handraw-client/internal/server"
	"github.com/yang0/handraw-client/internal/settings"
)

//go:embed icon.png
var appIcon []byte

//go:embed tray.png
var trayIcon []byte

type desktopHost struct {
	app              *application.App
	srv              *server.Server
	main             *application.WebviewWindow
	quick            *application.WebviewWindow
	mainHWND         atomic.Uintptr
	quickHWND        atomic.Uintptr
	tray             *application.SystemTray
	hotkeys          *hotkeyManager
	quitting         atomic.Bool
	quitOnce         sync.Once
	quitGuard        *shutdownWatchdog
	ready            chan struct{}
	readyOnce        sync.Once
	mainMinW         int
	mainMinH         int
	mainShown        atomic.Bool
	pendingMaximize  atomic.Bool
	boundsMu         sync.Mutex
	lastNormalBounds windowRect
	lastMaximized    bool
	boundsSaveTimer  *time.Timer
}

func (h *desktopHost) cacheWindowHWND(dst *atomic.Uintptr, win *application.WebviewWindow) {
	if win == nil || dst == nil {
		return
	}
	if hwnd := uintptr(win.NativeWindow()); hwnd != 0 {
		dst.Store(hwnd)
	}
}

func (h *desktopHost) hideNativeWindowsAsync() {
	hideWindowAsync(h.mainHWND.Load())
	hideWindowAsync(h.quickHWND.Load())
}

func (h *desktopHost) whenReady(fn func()) {
	go func() {
		<-h.ready
		fn()
	}()
}

func (h *desktopHost) OpenURL(url string) error {
	if err := h.app.Browser.OpenURL(url); err == nil {
		return nil
	}
	return OpenBrowser(url)
}

func (h *desktopHost) OpenPath(path string) error  { return OpenFolder(path) }
func (h *desktopHost) CopyImage(path string) error { return CopyImageFile(path) }
func (h *desktopHost) CopyFile(path string) error  { return CopyFileOS(path) }
func (h *desktopHost) StartFileDrag(path string) (bool, error) {
	if runtime.GOOS == "windows" && h.app != nil {
		type dragRes struct {
			ok  bool
			err error
		}
		res := application.InvokeSyncWithResult(func() dragRes {
			ok, err := StartFileDragOS(path)
			return dragRes{ok: ok, err: err}
		})
		return res.ok, res.err
	}
	return StartFileDragOS(path)
}
func (h *desktopHost) PickDirectory() (string, error) {
	if h.app != nil {
		res, err := h.app.Dialog.OpenFile().
			CanChooseDirectories(true).
			CanChooseFiles(false).
			CanCreateDirectories(true).
			SetTitle("选择文件夹").
			PromptForSingleSelection()
		if err == nil {
			return strings.TrimSpace(res), nil
		}
		// Do not re-open a second fallback dialog if the user simply canceled.
		if strings.Contains(strings.ToLower(err.Error()), "cancel") {
			return "", nil
		}
	}
	return PickDirectoryOS()
}
func (h *desktopHost) SaveFile(defaultName, dir string) (string, error) {
	if h.app != nil {
		dlg := h.app.Dialog.SaveFile().
			CanCreateDirectories(true).
			SetButtonText("保存")
		if strings.TrimSpace(defaultName) != "" {
			dlg.SetFilename(strings.TrimSpace(defaultName))
		}
		if strings.TrimSpace(dir) != "" {
			if st, err := os.Stat(strings.TrimSpace(dir)); err == nil && st.IsDir() {
				dlg.SetDirectory(strings.TrimSpace(dir))
			}
		}
		if h.main != nil {
			dlg.AttachToWindow(h.main)
		}
		res, err := dlg.PromptForSingleSelection()
		if err == nil {
			return strings.TrimSpace(res), nil
		}
		if strings.Contains(strings.ToLower(err.Error()), "cancel") {
			return "", nil
		}
	}
	return SaveFileOS(defaultName, dir)
}
func (h *desktopHost) CopyText(text string) error {
	if application.InvokeSyncWithResult(func() bool { return h.app.Clipboard.SetText(text) }) {
		return nil
	}
	return CopyTextOS(text)
}

func appRectToWindowRect(r application.Rect) windowRect {
	return windowRect{X: r.X, Y: r.Y, Width: r.Width, Height: r.Height}
}

func (h *desktopHost) captureMainBounds() {
	if h.main == nil || !h.mainShown.Load() {
		return
	}
	if h.main.IsMinimised() || h.main.IsFullscreen() {
		return
	}
	if h.main.IsMaximised() {
		h.boundsMu.Lock()
		h.lastMaximized = true
		h.boundsMu.Unlock()
		return
	}
	cur := appRectToWindowRect(h.main.Bounds())
	if cur.Width < minAllowedWidth || cur.Height < minAllowedHeight {
		return
	}
	h.boundsMu.Lock()
	h.lastNormalBounds = cur
	h.lastMaximized = false
	h.boundsMu.Unlock()
}

func (h *desktopHost) flushSavedMainBounds() {
	h.boundsMu.Lock()
	if h.boundsSaveTimer != nil {
		h.boundsSaveTimer.Stop()
		h.boundsSaveTimer = nil
	}
	norm := h.lastNormalBounds
	maxed := h.lastMaximized
	h.boundsMu.Unlock()

	if norm.Width < minAllowedWidth || norm.Height < minAllowedHeight {
		return
	}
	want := &settings.WindowBounds{
		X:         norm.X,
		Y:         norm.Y,
		Width:     norm.Width,
		Height:    norm.Height,
		Maximized: maxed,
	}
	cur := settings.Get().MainWindow
	if cur != nil && *cur == *want {
		return
	}
	_, _ = settings.Update(func(st *settings.Settings) error {
		st.MainWindow = want
		return nil
	})
}

func (h *desktopHost) scheduleSaveMainBounds() {
	h.captureMainBounds()
	h.boundsMu.Lock()
	if h.boundsSaveTimer != nil {
		h.boundsSaveTimer.Stop()
	}
	h.boundsSaveTimer = time.AfterFunc(400*time.Millisecond, h.flushSavedMainBounds)
	h.boundsMu.Unlock()
}

func (h *desktopHost) clampMainToScreen() {
	if h.main == nil || h.main.IsMaximised() || h.main.IsFullscreen() || h.main.IsMinimised() {
		return
	}
	var scr *application.Screen
	if s, err := h.main.GetScreen(); err == nil && s != nil {
		scr = s
	} else if h.app != nil && h.app.Screen != nil {
		scr = h.app.Screen.GetPrimary()
	}
	if scr == nil || scr.WorkArea.Width <= 0 || scr.WorkArea.Height <= 0 {
		return
	}
	work := appRectToWindowRect(scr.WorkArea)
	ideal := computeMainWindowLayout(work)
	if ideal.MinWidth != h.mainMinW || ideal.MinHeight != h.mainMinH {
		h.mainMinW = ideal.MinWidth
		h.mainMinH = ideal.MinHeight
		h.main.SetMinSize(ideal.MinWidth, ideal.MinHeight)
	}
	cur := appRectToWindowRect(h.main.Bounds())
	if cur.Width <= 0 || cur.Height <= 0 {
		return
	}
	if clamped, changed := clampWindowRectToWorkArea(cur, work, ideal.MinWidth, ideal.MinHeight); changed {
		h.main.SetBounds(application.Rect{
			X:      clamped.X,
			Y:      clamped.Y,
			Width:  clamped.Width,
			Height: clamped.Height,
		})
	}
}

func (h *desktopHost) ShowMain() {
	h.whenReady(func() {
		application.InvokeSync(func() {
			if h.main == nil {
				return
			}
			if h.main.IsMinimised() {
				h.main.UnMinimise()
			}
			ensureMainWindowChrome(h.main)
			wantMax := h.pendingMaximize.Swap(false)
			if !wantMax {
				h.clampMainToScreen()
			}
			h.main.Show()
			h.cacheWindowHWND(&h.mainHWND, h.main)
			ensureMainWindowChrome(h.main)
			if wantMax {
				h.main.Maximise()
			} else {
				h.clampMainToScreen()
			}
			h.main.Focus()
			h.mainShown.Store(true)
			h.captureMainBounds()
		})
	})
}

func (h *desktopHost) HideQuick() {
	application.InvokeSync(func() {
		if h.quick != nil {
			h.quick.Hide()
		}
	})
}

func (h *desktopHost) ToggleQuick() {
	h.whenReady(func() {
		application.InvokeSync(func() {
			if h.quick == nil {
				return
			}
			if h.quick.IsVisible() {
				h.quick.Hide()
				return
			}
			h.quick.Center()
			h.quick.Show()
			h.cacheWindowHWND(&h.quickHWND, h.quick)
			h.quick.Focus()
		})
	})
}

func (h *desktopHost) SetHotkey(spec string) error {
	if h.hotkeys == nil {
		return nil
	}
	return h.hotkeys.Set(spec)
}

func (h *desktopHost) SetAutoStart(enabled bool) error {
	return SetAutoStart(enabled)
}

func (h *desktopHost) Notify(title, message string) error {
	return NotifyOS(title, message)
}

func (h *desktopHost) Restart() {
	// Hide windows immediately via async Win32 call so the UI vanishes even if
	// AV/SmartScreen delays CreateProcessW on the newly swapped executable (#995).
	h.hideNativeWindowsAsync()
	h.flushSavedMainBounds()
	exe, err := os.Executable()
	if err == nil {
		if rErr := startDetachedRelaunch(exe, os.Getpid()); rErr != nil {
			log.Printf("[restart] relaunch failed: %v", rErr)
		}
	}
	h.Quit()
}

func (h *desktopHost) Quit() {
	// Work around Wails v3.0.0-beta.24 leaving visible HWNDs un-pumped on Quit()
	// by hiding cached native windows asynchronously before tearing down (#995).
	h.hideNativeWindowsAsync()
	h.quitOnce.Do(func() {
		h.quitting.Store(true)
		h.flushSavedMainBounds()
		if h.quitGuard != nil {
			h.quitGuard.Arm()
		}
		if h.app != nil {
			// Run Wails Quit asynchronously so callers (including tray/UI hooks)
			// never deadlock if Wails v3 cleanup stalls on Windows (#591).
			go h.app.Quit()
		}
	})
}

// Run starts the Wails v3 desktop application backed by the local API server.
func Run(version string, srv *server.Server, addr string, showMain bool, deepLink string) error {
	go func() {
		if err := registerScheme(); err != nil {
			log.Println("handraw:// register:", err)
		}
	}()

	h := &desktopHost{
		srv:   srv,
		ready: make(chan struct{}),
	}
	h.quitGuard = newShutdownWatchdog(
		quitForceTimeout,
		forceCleanupBudget,
		hardExitTimeout,
		runBeforeForceExit,
		os.Exit,
	)
	setActiveShutdownWatchdog(h.quitGuard)
	h.hotkeys = newHotkeyManager(h.ToggleQuick)
	srv.Host = h

	var singleInst *application.SingleInstanceOptions
	if runtime.GOOS != "darwin" {
		sum := sha256.Sum256([]byte(appdir.Root()))
		singleInst = &application.SingleInstanceOptions{
			UniqueID: "com.handrawstyle.client." + hex.EncodeToString(sum[:6]),
			OnSecondInstanceLaunch: func(d application.SecondInstanceData) {
				for _, arg := range d.Args[min(1, len(d.Args)):] {
					if strings.HasPrefix(strings.ToLower(arg), "handraw://") {
						srv.HandleDeepLink(arg)
						return
					}
				}
				h.ShowMain()
			},
		}
	}

	h.app = application.New(application.Options{
		Name:           "手绘风生图工作台",
		Description:    "本地优先的手绘风格创作台 " + version,
		Icon:           appIcon,
		Assets:         application.AssetOptions{Handler: srv.Handler()},
		SingleInstance: singleInst,
		Mac: application.MacOptions{
			ActivationPolicy: application.ActivationPolicyRegular,
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
		Windows: application.WindowsOptions{
			DisableQuitOnLastWindowClosed: true,
			WebviewUserDataPath:           filepath.Join(appdir.Root(), "webview2"),
		},
		Linux: application.LinuxOptions{
			DisableQuitOnLastWindowClosed: true,
			ProgramName:                   "handraw",
		},
		OnShutdown: func() {
			h.quitting.Store(true)
			h.hideNativeWindowsAsync()
			if h.quitGuard != nil {
				h.quitGuard.Arm()
			}
			h.flushSavedMainBounds()
			h.hotkeys.Stop()
		},
		ErrorHandler: func(err error) { log.Println("handraw:", err) },
	})

	if !checkWebView2(h.app) {
		return nil
	}

	h.app.Event.RegisterApplicationEventHook(events.Mac.ApplicationShouldHandleReopen, func(e *application.ApplicationEvent) {
		h.ShowMain()
		e.Cancel()
	})

	var primaryWork windowRect
	if prim := h.app.Screen.GetPrimary(); prim != nil {
		primaryWork = appRectToWindowRect(prim.WorkArea)
	}
	var allWorks []windowRect
	for _, scr := range h.app.Screen.GetAll() {
		if scr != nil && scr.WorkArea.Width > 0 && scr.WorkArea.Height > 0 {
			allWorks = append(allWorks, appRectToWindowRect(scr.WorkArea))
		}
	}
	savedWin := settings.Get().MainWindow
	mainLayout, startMax := resolveMainWindowLayout(savedWin, allWorks, primaryWork)
	h.mainMinW = mainLayout.MinWidth
	h.mainMinH = mainLayout.MinHeight
	h.lastNormalBounds = windowRect{
		X:      mainLayout.X,
		Y:      mainLayout.Y,
		Width:  mainLayout.Width,
		Height: mainLayout.Height,
	}
	h.lastMaximized = startMax
	if startMax {
		h.pendingMaximize.Store(true)
	}

	winTitle := "手绘风生图工作台"
	if v := strings.TrimSpace(version); v != "" {
		if !strings.HasPrefix(strings.ToLower(v), "v") {
			v = "v" + v
		}
		winTitle = winTitle + " " + v
	}

	mainOpts := application.WebviewWindowOptions{
		Name:             "main",
		Title:            winTitle,
		URL:              addr + "/",
		Width:            mainLayout.Width,
		Height:           mainLayout.Height,
		MinWidth:         mainLayout.MinWidth,
		MinHeight:        mainLayout.MinHeight,
		Hidden:           true,
		BackgroundColour: application.NewRGBA(246, 243, 236, 255),
	}
	if mainLayout.Centered {
		mainOpts.InitialPosition = application.WindowCentered
	} else {
		mainOpts.InitialPosition = application.WindowXY
		mainOpts.X = mainLayout.X
		mainOpts.Y = mainLayout.Y
	}
	h.main = h.app.Window.NewWithOptions(mainOpts)
	ensureMainWindowChrome(h.main)
	h.main.OnWindowEvent(events.Common.WindowShow, func(*application.WindowEvent) {
		h.cacheWindowHWND(&h.mainHWND, h.main)
	})

	onBoundsChange := func(*application.WindowEvent) {
		h.scheduleSaveMainBounds()
	}
	h.main.OnWindowEvent(events.Common.WindowDidMove, onBoundsChange)
	h.main.OnWindowEvent(events.Common.WindowDidResize, onBoundsChange)
	h.main.OnWindowEvent(events.Common.WindowMaximise, onBoundsChange)
	h.main.OnWindowEvent(events.Common.WindowUnMaximise, onBoundsChange)
	h.main.OnWindowEvent(events.Common.WindowRestore, onBoundsChange)

	h.main.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if h.quitting.Load() {
			return
		}
		h.captureMainBounds()
		h.flushSavedMainBounds()
		if !settings.Get().MinimizeToTray {
			return
		}
		h.main.Hide()
		e.Cancel()
	})

	qOpts := application.WebviewWindowOptions{
		Name:            "quick",
		Title:           "手绘风 · 快门",
		URL:             addr + "/quick.html",
		Width:           580,
		Height:          280,
		Hidden:          true,
		Frameless:       true,
		AlwaysOnTop:     true,
		DisableResize:   true,
		HideOnEscape:    true,
		HideOnFocusLost: true,
		Windows:         application.WindowsWindow{HiddenOnTaskbar: true},
		Mac: application.MacWindow{
			Backdrop:     application.MacBackdropTranslucent,
			CornerRadius: 12,
			CollectionBehavior: application.MacWindowCollectionBehaviorCanJoinAllSpaces |
				application.MacWindowCollectionBehaviorFullScreenAuxiliary,
			WindowClass:      application.MacWindowClassPanel,
			PanelPreferences: application.MacPanelPreferences{NonActivating: true},
		},
	}
	if runtime.GOOS == "windows" {
		qOpts.MinimiseButtonState = application.ButtonHidden
		qOpts.MaximiseButtonState = application.ButtonHidden
		qOpts.CloseButtonState = application.ButtonHidden
	}
	h.quick = h.app.Window.NewWithOptions(qOpts)
	h.quick.OnWindowEvent(events.Common.WindowShow, func(*application.WindowEvent) {
		h.cacheWindowHWND(&h.quickHWND, h.quick)
	})

	menu := h.app.NewMenu()
	menu.Add("打开主工作台").OnClick(func(*application.Context) { h.ShowMain() })
	menu.Add("唤起快门窗").OnClick(func(*application.Context) { h.ToggleQuick() })
	menu.AddSeparator()
	menu.Add("退出").OnClick(func(*application.Context) {
		h.Quit()
	})

	h.tray = h.app.SystemTray.New()
	h.tray.SetTooltip("手绘风生图工作台")
	h.tray.SetIcon(trayIcon)
	h.tray.SetMenu(menu)
	h.tray.OnClick(func() { h.ShowMain() })

	markReady := func() { h.readyOnce.Do(func() { close(h.ready) }) }
	if runtime.GOOS == "windows" {
		h.main.OnWindowEvent(events.Windows.WebViewNavigationCompleted, func(*application.WindowEvent) { markReady() })
		if !showMain {
			h.app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) { markReady() })
		}
	} else {
		h.app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) { markReady() })
	}

	if st := settings.Get(); st.QuickShotEnabled && st.QuickShotHotkey != "" {
		if err := h.SetHotkey(st.QuickShotHotkey); err != nil {
			log.Println("handraw hotkey:", err)
		}
	}

	if showMain {
		h.ShowMain()
	}
	if deepLink != "" {
		h.whenReady(func() { srv.HandleDeepLink(deepLink) })
	}
	h.app.Event.OnApplicationEvent(events.Common.ApplicationLaunchedWithUrl, func(e *application.ApplicationEvent) {
		u := e.Context().URL()
		if strings.HasPrefix(strings.ToLower(u), "handraw://") {
			srv.HandleDeepLink(u)
		}
	})

	err := h.app.Run()
	// Cancel only the soft Wails-hang timer; keep the hard-exit ceiling armed
	// across post-Run defer cleanup until main() finishes cleanly (#995).
	h.quitGuard.MarkRunReturned()
	return err
}
