// Command littleBiden 是小壁登：一个用 viva 编写的 Windows 壁纸应用。
//
// main 只负责组装：解析命令行、保证单实例、打开数据目录与日志、创建平台层与控制器，
// 再把窗口、托盘和通知接到界面上。界面逻辑与后台工作分别位于 internal/ui 与 internal/app。
package main

import (
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	core "github.com/X2ISPANDA/LittleBiDen/internal/app"
	"github.com/X2ISPANDA/LittleBiDen/internal/logx"
	"github.com/X2ISPANDA/LittleBiDen/internal/platform/win"
	"github.com/X2ISPANDA/LittleBiDen/internal/source"
	"github.com/X2ISPANDA/LittleBiDen/internal/store"
	appui "github.com/X2ISPANDA/LittleBiDen/internal/ui"
	"github.com/X2ISPANDA/LittleBiDen/internal/updater"
	vapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/app/iconpng"
	"github.com/vivaui/viva/app/singleinstance"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/desktop"
)

//go:embed assets/icon.png
var iconPNG []byte

const (
	// appID 是单实例标识，也是默认数据目录名（%APPDATA%\littleBiden）。
	appID      = "littleBiden"
	appVersion = "0.1.3"
	publisher  = "X2ISPANDA"

	// iconLimit 是运行时保留的窗口/托盘图标边长（像素）；1024 的母图按面积缩小，
	// 512 及以上在桌面上显示都足够清晰。
	iconLimit = 256
)

// launchOpts 是启动参数。
type launchOpts struct {
	minimize bool   // 启动后最小化到托盘
	dataDir  string // 覆盖数据目录（--data-dir <路径>）
	debug    bool   // 日志同时输出到标准错误
}

// parseArgs 解析命令行参数；未知参数忽略，--data-dir 缺少取值时报错。
func parseArgs(args []string) (launchOpts, error) {
	var o launchOpts
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--minimize" || a == "-minimize" || a == "/minimize":
			o.minimize = true
		case a == "--debug" || a == "-debug" || a == "/debug":
			o.debug = true
		case a == "--data-dir" || a == "-data-dir":
			if i+1 >= len(args) || strings.TrimSpace(args[i+1]) == "" {
				return launchOpts{}, errors.New("--data-dir 需要一个路径参数")
			}
			i++
			o.dataDir = args[i]
		case strings.HasPrefix(a, "--data-dir=") || strings.HasPrefix(a, "-data-dir="):
			_, v, _ := strings.Cut(a, "=")
			if strings.TrimSpace(v) == "" {
				return launchOpts{}, errors.New("--data-dir 需要一个路径参数")
			}
			o.dataDir = v
		}
	}
	return o, nil
}

// defaultDataDir 返回默认数据目录：%APPDATA%\littleBiden。
func defaultDataDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(base) == "" {
		return "", errors.New("无法确定用户配置目录")
	}
	return filepath.Join(base, appID), nil
}

// loadWindowIcon 把内嵌的 1024 像素图标解码成运行时使用的窗口图标。
func loadWindowIcon() (vapp.WindowIcon, error) {
	return iconpng.DecodeFit(iconPNG, iconLimit)
}

// run 执行程序并返回退出码。
func run(args []string) int {
	opts, err := parseArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "小壁登:", err)
		return 2
	}

	// 单实例握手先于其它初始化：已有实例在运行时，本次启动的参数交给它后立即退出。
	var uiApp atomic.Pointer[appui.App]
	// pending 记录界面就绪之前到达的再次启动请求：0 无，1 显示主窗口，2 最小化到托盘。
	var pending atomic.Int32
	claim, primary, err := singleinstance.SingleInstance(appID, args, func(l singleinstance.Launch) {
		lo, perr := parseArgs(l.Args)
		if perr != nil {
			return
		}
		if a := uiApp.Load(); a != nil {
			a.DeliverLaunch(lo.minimize)
			return
		}
		if lo.minimize {
			pending.Store(2)
		} else {
			pending.Store(1)
		}
	})
	if err != nil {
		// 无法建立单实例声明时照常作为独立实例运行。
		fmt.Fprintln(os.Stderr, "小壁登: 单实例检查失败:", err)
	}
	if err == nil && !primary {
		return 0
	}
	defer claim.Close()

	dataDir := strings.TrimSpace(opts.dataDir)
	if dataDir == "" {
		d, derr := defaultDataDir()
		if derr != nil {
			fmt.Fprintln(os.Stderr, "小壁登: 无法确定数据目录:", derr)
			return 1
		}
		dataDir = d
	}
	if abs, aerr := filepath.Abs(dataDir); aerr == nil {
		dataDir = abs
	}
	st := store.New(dataDir)
	logger, rot, err := logx.Logger(st.LogDir())
	if err != nil {
		fmt.Fprintln(os.Stderr, "小壁登: 无法打开日志:", err)
		return 1
	}
	defer rot.Close()
	if opts.debug {
		logger.SetOutput(io.MultiWriter(rot, os.Stderr))
	}

	plat := win.New()
	fetcher := source.NewFetcher()
	var appPtr atomic.Pointer[vapp.Application]
	ctrl, err := core.New(core.Options{
		Store:    st,
		Platform: plat,
		Fetcher:  fetcher,
		Now:      time.Now,
		Logf:     logger.Printf,
		Notifier: func(n core.Notice) {
			application := appPtr.Load()
			a := uiApp.Load()
			if application == nil || a == nil {
				return
			}
			delivery := application.Delivery()
			if delivery == nil {
				return
			}
			if !delivery.Post(func() {
				title, body := a.NotificationText(n)
				if _, nerr := application.ShowNotification(vapp.Notification{Title: title, Body: body}, vapp.NotificationEvents{}); nerr != nil {
					logger.Printf("后台通知失败: %v", nerr)
				}
			}) {
				logger.Printf("后台通知被丢弃：事件循环不再接收更新")
			}
		},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "小壁登: 初始化失败:", err)
		return 1
	}
	defer ctrl.Shutdown()

	// 自动更新：读取 GitHub Releases 上带 Ed25519 签名的更新源，下载校验后
	// 原地替换程序并重启。网络客户端复用 fetcher.Client 以支持系统代理。
	var updaterSvc updater.Service
	updMgr, uerr := updater.New(updater.Options{
		Current:     appVersion,
		AppID:       appID,
		FeedURL:     updater.DefaultFeedURL,
		HTTP:        fetcher.Client,
		DownloadDir: filepath.Join(ctrl.DataDir(), "updates"),
		Args:        append([]string(nil), args...),
		Logf:        logger.Printf,
	})
	if uerr != nil {
		logger.Printf("自动更新不可用: %v", uerr)
	} else {
		updaterSvc = updMgr
	}

	icon, ierr := loadWindowIcon()
	if ierr != nil {
		logger.Printf("窗口图标加载失败: %v", ierr)
		icon = vapp.WindowIcon{}
	}

	runErr := vapp.RunApplication(func(application *vapp.Application) error {
		appPtr.Store(application)
		// 窗口自己的 Invalidator 与 Delivery：Invalidate 让非输入路径（点关闭 X、
		// 后台回调查询/测试进度等）也能立刻请求重绘；投递到窗口 Delivery 的更新
		// 会自动唤起重绘。两者都属于这一个窗口，不能共用 application.Delivery()。
		invalidator := new(vapp.Invalidator)
		delivery := new(vapp.Delivery)
		a := appui.New(appui.Deps{
			Controller:       ctrl,
			Platform:         plat,
			Fetcher:          fetcher,
			Delivery:         delivery,
			Invalidate:       invalidator.Invalidate,
			Now:              time.Now,
			Version:          appVersion,
			Publisher:        publisher,
			ExecPath:         os.Executable,
			Logf:             logger.Printf,
			SystemAppearance: vapp.SystemAppearance,
			OpenURL:          vapp.OpenURL,
			Updater:          updaterSvc,
		})
		uiApp.Store(a)
		if p := pending.Swap(0); p != 0 {
			a.DeliverLaunch(p == 2)
		}

		var stopAppearanceWatch func()
		// 启动后是否直接驻留托盘：命令行 --minimize（开机自启）或设置项。
		wantHidden := opts.minimize || ctrl.Settings().MinimizeOnStartup
		if wantHidden {
			// viva 创建窗口后一定会先显示并激活；在创建前装好线程级钩子，
			// 在 viva 画出第一帧之前用 DWM cloak 罩住主窗口，不再闪一下窗口。
			win.ArmHiddenStart()
		}
		window, werr := desktop.OpenWindow(application, vapp.Config{
			Title:          a.TrayTooltip(),
			Width:          1020,
			Height:         740,
			MinWidth:       960,
			MinHeight:      680,
			Icon:           icon,
			Invalidator:    invalidator,
			Delivery:       delivery,
			OnCloseRequest: func(allow func()) { a.RequestExit(allow) },
			OnClosed: func() {
				if stopAppearanceWatch != nil {
					stopAppearanceWatch()
				}
				a.ShutdownUI()
				ctrl.Shutdown()
			},
		}, ui.PageConfig{View: a.Page, Theme: a.Theme()})
		cloaked := win.DisarmHiddenStart()
		if werr != nil {
			win.ReleaseMainWindowCloak()
			uiApp.Store(nil)
			return werr
		}
		// 外观跟随系统：Windows 的深浅色切换经设置变更消息通知到这里。
		stopAppearanceWatch = vapp.WatchSystemAppearance(a.OnSystemAppearanceChanged)

		// showMain 统一显示/激活主窗口：先解除启动时的 DWM cloak（若还在），
		// 再让 viva 恢复并置前窗口；后台时请求系统提醒。
		showMain := func() {
			win.ReleaseMainWindowCloak()
			window.Show()
			if aerr := window.RequestAttention(); aerr != nil && !errors.Is(aerr, vapp.ErrUnsupported) {
				logger.Printf("请求窗口注意失败: %v", aerr)
			}
		}

		// 最小化到托盘与退出：由确认退出对话框和再次启动请求调用。
		a.SetActions(
			func() {
				window.Hide()
				if _, nerr := application.ShowNotification(vapp.Notification{
					Title: a.TrayTooltip(),
					Body:  a.BackgroundNotice(),
				}, vapp.NotificationEvents{OnActivate: showMain}); nerr != nil {
					logger.Printf("托盘提示通知失败: %v", nerr)
				}
			},
			func() {
				ctrl.Shutdown()
				application.Quit()
			},
			showMain,
		)

		// 托盘图标：左键（单击或双击）始终显示并激活主窗口；窗口已经在屏幕上时
		// 再点托盘图标会闪烁标题栏和任务栏按钮提醒窗口位置。右键菜单提供
		// 显示/隐藏/立即换一张/退出。
		_, serr := application.AddStatusItem(vapp.StatusItemConfig{
			Tooltip: a.TrayTooltip(),
			Icon:    icon.StatusIcon(32),
			OnClick: func(click vapp.StatusClick) {
				if click.Button != gfx.PointerButtonPrimary {
					return
				}
				alreadyOnScreen := !window.Hidden() && !window.Minimized()
				showMain()
				if alreadyOnScreen {
					win.FlashMainWindow()
				}
			},
			Menu: func() []vapp.MenuItem {
				show, hide, random, quit := a.TrayLabels()
				return []vapp.MenuItem{
					{Title: show, OnSelect: showMain, Disabled: !window.Hidden()},
					{Title: hide, OnSelect: window.Hide, Disabled: window.Hidden()},
					{Title: random, OnSelect: func() { ctrl.FetchRandom(core.ReasonTray) }},
					{Separator: true},
					{Title: quit, OnSelect: func() {
						ctrl.Shutdown()
						application.Quit()
					}},
				}
			},
		})
		trayOK := serr == nil
		if !trayOK {
			logger.Printf("托盘图标不可用: %v", serr)
		}
		a.SetTrayAvailable(trayOK)

		// 启动后在后台静默检查一次更新。
		a.AutoCheckUpdates()

		// 启动时最小化到托盘：仅当托盘可用，否则窗口保持可见。
		if trayOK && wantHidden {
			window.Hide()
			if cloaked {
				// 等事件循环把 Hide 的隐藏消息处理完，再解除 DWM cloak；
				// 此时窗口已经真正隐藏，解除后也不会出现在屏幕上。
				application.PostAfter(200*time.Millisecond, win.ReleaseMainWindowCloak)
			}
			// 设置项“启动时最小化到托盘”是用户主动启动，提示一下已转入后台；
			// 开机自启（--minimize）保持完全静默，不弹通知。
			if !opts.minimize {
				application.PostAfter(50*time.Millisecond, func() {
					if !window.Hidden() {
						return
					}
					if _, nerr := application.ShowNotification(vapp.Notification{
						Title: a.TrayTooltip(),
						Body:  a.BackgroundNotice(),
					}, vapp.NotificationEvents{OnActivate: showMain}); nerr != nil {
						logger.Printf("后台运行通知失败: %v", nerr)
					}
				})
			}
		} else if cloaked {
			// 托盘不可用：主窗口保持可见，立即解除 cloak 让窗口显示出来。
			win.ReleaseMainWindowCloak()
		}
		return nil
	})
	if runErr != nil {
		fmt.Fprintln(os.Stderr, "小壁登:", runErr)
		return 1
	}
	return 0
}

func main() {
	// 隐藏启动守卫是线程级 Windows 钩子，必须与创建窗口在同一 OS 线程；
	// 锁定主协程线程，保证 ArmHiddenStart 与 viva 的 OpenWindow 在同一线程。
	runtime.LockOSThread()
	os.Exit(run(os.Args[1:]))
}
