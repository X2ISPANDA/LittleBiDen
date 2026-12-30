// Package appui 实现小壁登的 viva 界面：左侧导航（主页、收藏、设置）与各类对话框。
// 状态全部保存在 App 中；每次绘制都从 App 的状态重新声明整页。
package appui

import (
	"os"
	"strconv"
	"strings"
	"time"

	core "github.com/X2ISPANDA/LittleBiDen/internal/app"
	"github.com/X2ISPANDA/LittleBiDen/internal/i18n"
	"github.com/X2ISPANDA/LittleBiDen/internal/imagex"
	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/X2ISPANDA/LittleBiDen/internal/platform"
	"github.com/X2ISPANDA/LittleBiDen/internal/source"
	"github.com/X2ISPANDA/LittleBiDen/internal/updater"
	vapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// Tab 是主导航里的三个页面。
type Tab int

const (
	TabHome Tab = iota
	TabSettings
	TabFavorites
)

// Actions 是界面回调宿主（main）提供的动作；任何字段都可能为 nil。
type Actions struct {
	HideToTray func()
	Quit       func()
	ShowWindow func()
}

// Deps 是构造界面所需的依赖。除 Controller 外均可省略（测试与默认值）。
type Deps struct {
	Controller *core.Controller
	Platform   platform.Controller
	Fetcher    *source.Fetcher
	Delivery   *vapp.Delivery
	// Invalidate 请求窗口重绘（通常是 vapp.Invalidator.Invalidate），可在任意
	// goroutine 调用；没有输入事件时改动了界面状态后必须调用它。
	Invalidate func()
	Now        func() time.Time
	SystemLang func() string
	Version    string
	Publisher  string
	ExecPath   func() (string, error)
	Logf       func(string, ...any)
	// SystemAppearance 返回系统当前的外观（深色/浅色/未知），默认 vapp.SystemAppearance。
	SystemAppearance func() vapp.Appearance
	// OpenURL 在系统浏览器中打开外部链接，默认 vapp.OpenURL。
	OpenURL func(string) error
	// Updater 是自动更新服务；为 nil 时更新卡片只展示不可操作状态。
	Updater updater.Service
}

type homeState struct {
	query, filterGroup string
	selected           map[string]bool
	subBusy            bool
}

type settingsState struct {
	subInput      string
	subBusy       bool
	subRefreshing map[string]bool
	// textSel 让设置页的说明文字可被鼠标选中并复制（含官方源仓库地址等）。
	textSel ui.TextSelectionState
}

type favState struct {
	curFolder      string
	selectedItems  map[string]bool
	selectedFolder string
	previewFile    string
	previewBmp     *gfx.Bitmap
	previewMiss    bool
	previewKey     string
}

// App 是界面模型：页面函数只读它，交互时修改它。
type App struct {
	ctl        *core.Controller
	plat       platform.Controller
	fetcher    *source.Fetcher
	deliver    *vapp.Delivery
	invalidate func()
	now        func() time.Time
	sysLang    func() string
	execPath   func() (string, error)
	logf       func(string, ...any)
	version    string
	publisher  string
	actions    Actions

	updater          updater.Service
	openURL          func(string) error
	systemAppearance func() vapp.Appearance
	upd              updateState

	trayAvailable bool
	theme         gfx.Theme
	lang          i18n.Lang
	tab           Tab
	toaster       ui.Toaster

	st             model.Settings
	autostart      bool
	autostartKnown bool
	autostartErr   error
	wallDraft      string
	favDraft       string
	daysDraft      string

	sources []model.Source
	subs    []model.Subscription
	favs    model.Favorites

	home homeState
	set  settingsState
	fav  favState
	dlg  dialogs

	cur           core.Wallpaper
	hasCur        bool
	preview       *gfx.Bitmap
	fetching      bool
	fetchStage    string
	fetchFraction float64
}

func systemLanguage() string {
	if langs := vapp.PreferredLanguages(); len(langs) > 0 {
		return langs[0]
	}
	return "en"
}

// New 构造界面并读取初始状态。
func New(d Deps) *App {
	a := &App{
		ctl:        d.Controller,
		plat:       d.Platform,
		fetcher:    d.Fetcher,
		deliver:    d.Delivery,
		invalidate: d.Invalidate,
		now:        d.Now,
		sysLang:    d.SystemLang,
		execPath:   d.ExecPath,
		logf:       d.Logf,
		version:    d.Version,
		publisher:  d.Publisher,
		theme:      gfx.DarkTheme(),
		lang:       i18n.ZhCN,

		updater:          d.Updater,
		openURL:          d.OpenURL,
		systemAppearance: d.SystemAppearance,
	}
	if a.openURL == nil {
		a.openURL = vapp.OpenURL
	}
	if a.systemAppearance == nil {
		a.systemAppearance = vapp.SystemAppearance
	}
	if a.now == nil {
		a.now = time.Now
	}
	if a.sysLang == nil {
		a.sysLang = systemLanguage
	}
	if a.execPath == nil {
		a.execPath = os.Executable
	}
	if a.logf == nil {
		a.logf = func(string, ...any) {}
	}
	if a.fetcher == nil {
		a.fetcher = source.NewFetcher()
	}
	if a.version == "" {
		a.version = "0.1.2"
	}
	if a.publisher == "" {
		a.publisher = "X2ISPANDA"
	}
	a.home.selected = map[string]bool{}
	a.set.subRefreshing = map[string]bool{}
	a.fav.selectedItems = map[string]bool{}
	a.reloadSettings(true)
	a.reloadSources()
	a.reloadSubs()
	a.reloadFavorites()
	a.loadCurrent()
	if a.plat != nil {
		a.refreshAutostart()
	}
	if a.ctl != nil {
		a.ctl.SetSink(a.handleEvent)
		for _, w := range a.ctl.Warnings() {
			a.toast(a.t("app.name"), a.lang.ErrorText(w), ui.ToastWarning)
		}
	}
	return a
}

// Theme 返回当前主题（传给 ui.PageConfig）。
func (a *App) Theme() *gfx.Theme { return &a.theme }

// Lang 返回当前生效的界面语言。
func (a *App) Lang() i18n.Lang { return a.lang }

// t 翻译界面文案。
func (a *App) t(key string, args ...any) string { return a.lang.T(key, args...) }

// SetActions 设置宿主动作（托盘/退出）。
func (a *App) SetActions(hideToTray, quit, show func()) {
	a.actions = Actions{HideToTray: hideToTray, Quit: quit, ShowWindow: show}
}

// SetTrayAvailable 设置托盘是否可用（决定关闭时是否提供"最小化到托盘"）。
func (a *App) SetTrayAvailable(ok bool) {
	a.trayAvailable = ok
	a.requestRedraw()
}

// requestRedraw 请求窗口重绘。viva 只在有输入事件、Invalidate 或动画时绘制，
// 因此不是由点击/按键引发、也不是经窗口 Delivery 投递的界面状态改动，改完
// 必须调用它，否则窗口空闲时会一直停在上一次的画面。
func (a *App) requestRedraw() {
	if a.invalidate != nil {
		a.invalidate()
	}
}

// RequestExit 响应窗口关闭请求：弹出三选一确认框，用户选择后经 allow 放行。
// 点标题栏关闭按钮不会带来任何输入事件，所以这里设置完状态要主动请求重绘。
func (a *App) RequestExit(allow func()) {
	a.dlg.exit = exitDialog{open: true, allow: allow}
	a.requestRedraw()
}

// DeliverLaunch 把第二实例的启动请求投递到窗口线程。
func (a *App) DeliverLaunch(minimize bool) {
	a.deliverPost(func() { a.HandleLaunch(minimize) })
}

// HandleLaunch 处理第二实例的启动请求：显示主窗口（带 --minimize 且托盘可用时留在托盘）。
func (a *App) HandleLaunch(minimize bool) {
	if minimize && a.trayAvailable {
		if a.actions.HideToTray != nil {
			a.actions.HideToTray()
		}
		return
	}
	if a.actions.ShowWindow != nil {
		a.actions.ShowWindow()
	}
}

// TrayTooltip 返回托盘图标提示文字（应用名）。
func (a *App) TrayTooltip() string { return a.t("app.name") }

// TrayLabels 返回托盘的四个菜单文案。
func (a *App) TrayLabels() (show, hide, random, quit string) {
	return a.t("tray.show"), a.t("tray.hide"), a.t("tray.random"), a.t("tray.quit")
}

// NotificationText 把控制器通知转换成系统通知的标题与正文。
func (a *App) NotificationText(n core.Notice) (title, body string) {
	title = a.t("app.name")
	if n.Success {
		name := strings.TrimSpace(n.Wallpaper.Name)
		if name == "" {
			return title, a.t("notify.wallpaperChangedNoName")
		}
		return title, a.t("notify.wallpaperChanged", name)
	}
	return title, a.t("notify.changeFailed", a.lang.ErrorText(n.Err))
}

// BackgroundNotice 返回"后台运行"提示的正文。
func (a *App) BackgroundNotice() string { return a.t("notify.background") }

// AlreadyRunningNotice 返回"已在运行"提示的正文。
func (a *App) AlreadyRunningNotice() string { return a.t("notify.alreadyRunning") }

// ShutdownUI 在应用退出时取消仍在进行的界面异步任务。
func (a *App) ShutdownUI() {
	if a.dlg.test.cancel != nil {
		a.dlg.test.cancel()
		a.dlg.test.cancel = nil
	}
	a.dlg.test.running = false
	a.stopUpdate()
}

func (a *App) refreshAutostart() {
	if a.plat == nil {
		return
	}
	a.autostart, a.autostartErr = a.plat.AutostartEnabled()
	a.autostartKnown = a.autostartErr == nil
}

func (a *App) reloadSettings(resetDraft bool) {
	old := a.st
	if a.ctl != nil {
		a.st = a.ctl.Settings()
	} else {
		a.st = model.DefaultSettings()
	}
	if resetDraft || old.WallpaperDir != a.st.WallpaperDir || old.FavoritesDir != a.st.FavoritesDir || old.CacheCleanupDays != a.st.CacheCleanupDays {
		a.resetDrafts()
	}
	a.applyAppearance()
}

func (a *App) resetDrafts() {
	dataDir := ""
	if a.ctl != nil {
		dataDir = a.ctl.DataDir()
	}
	a.wallDraft = model.WallpaperDir(a.st, dataDir)
	a.favDraft = model.FavoritesDir(a.st, dataDir)
	a.daysDraft = strconv.Itoa(a.st.CacheCleanupDays)
}

// effectiveDark 报告当前生效的外观是否为深色：显式选择深色/浅色时按设置，
// 跟随系统时读取系统外观（系统未表态时按深色处理）。
func (a *App) effectiveDark() bool {
	switch a.st.Theme {
	case model.ThemeLight:
		return false
	case model.ThemeDark:
		return true
	}
	if a.systemAppearance != nil && a.systemAppearance() == vapp.AppearanceLight {
		return false
	}
	return true
}

// OnSystemAppearanceChanged 在系统深色/浅色切换时由 vapp.WatchSystemAppearance 调用
// （事件循环线程）。只有外观设置为“跟随系统”时才需要切换主题并重绘。
func (a *App) OnSystemAppearanceChanged() {
	if a.st.Theme != model.ThemeSystem {
		return
	}
	a.applyAppearance()
	a.requestRedraw()
}

func (a *App) applyAppearance() {
	if a.effectiveDark() {
		a.theme = gfx.DarkTheme()
	} else {
		a.theme = gfx.LightTheme()
	}
	// 让系统绘制的部分（窗口按钮、原生菜单与对话框）与当前主题一致；
	// 跟随系统时交还给系统。
	switch a.st.Theme {
	case model.ThemeLight:
		vapp.SetNativeAppearance(vapp.AppearanceLight)
	case model.ThemeDark:
		vapp.SetNativeAppearance(vapp.AppearanceDark)
	default:
		vapp.SetNativeAppearance(vapp.AppearanceUnknown)
	}
	sys := ""
	if a.sysLang != nil {
		sys = a.sysLang()
	}
	a.lang = i18n.Resolve(sys, a.st.Language)
}

func (a *App) reloadSources() {
	if a.ctl == nil {
		a.sources = nil
		return
	}
	a.sources = a.ctl.Sources()
	valid := make(map[string]bool, len(a.sources))
	groups := map[string]bool{}
	for _, s := range a.sources {
		valid[s.Key()] = true
		g := s.Group
		if g == "" {
			g = model.DefaultGroup
		}
		groups[g] = true
	}
	for k := range a.home.selected {
		if !valid[k] {
			delete(a.home.selected, k)
		}
	}
	if a.home.filterGroup != "" && !groups[a.home.filterGroup] {
		a.home.filterGroup = ""
	}
}

func (a *App) reloadSubs() {
	if a.ctl == nil {
		a.subs = nil
		return
	}
	a.subs = a.ctl.Subscriptions()
	live := map[string]bool{}
	for _, s := range a.subs {
		live[s.ID] = true
	}
	for id := range a.set.subRefreshing {
		if !live[id] {
			delete(a.set.subRefreshing, id)
		}
	}
}

func (a *App) reloadFavorites() {
	if a.ctl == nil {
		a.favs = model.DefaultFavorites()
	} else {
		a.favs = a.ctl.Favorites()
	}
	f := &a.fav
	for f.curFolder != "" {
		if _, ok := a.favs.Folders[f.curFolder]; ok {
			break
		}
		f.curFolder = parentFolder(f.curFolder)
	}
	if f.selectedFolder != "" {
		if _, ok := a.favs.Folders[f.selectedFolder]; !ok {
			f.selectedFolder = ""
		}
	}
	items := a.favItems()
	liveFiles := map[string]bool{}
	for _, it := range items {
		liveFiles[it.File] = true
	}
	for file := range f.selectedItems {
		if !liveFiles[file] {
			delete(f.selectedItems, file)
		}
	}
	if f.previewFile != "" && !liveFiles[f.previewFile] {
		f.previewFile = ""
		f.previewBmp = nil
		f.previewMiss = false
		f.previewKey = ""
	}
}

// favItems 返回当前文件夹中的收藏项。
func (a *App) favItems() []model.Favorite {
	if a.fav.curFolder == "" {
		return a.favs.Root
	}
	return a.favs.Folders[a.fav.curFolder]
}

func (a *App) loadCurrent() {
	if a.ctl == nil {
		return
	}
	a.cur, a.hasCur = a.ctl.CurrentWallpaper()
	if bmp := a.ctl.LoadLastPreview(imagex.DefaultMaxEdge); bmp != nil {
		a.preview = bmp
	}
}

func (a *App) applyWallpaper(wp core.Wallpaper) {
	a.cur = wp
	a.hasCur = true
	if wp.Thumb != nil {
		a.preview = wp.Thumb
	}
}

// wallpaperLabel 组合当前壁纸的一行描述：名称（分组）· 尺寸 · 填充方式。
func (a *App) wallpaperLabel(wp core.Wallpaper) string {
	parts := []string{}
	name := wp.Name
	if name == "" || wp.IsCurrent {
		name = a.t("home.info.currentWallpaper")
	} else if wp.Group != "" && wp.Group != model.DefaultGroup {
		name = a.t("home.info.nameWithGroup", name, wp.Group)
	}
	if name != "" {
		parts = append(parts, name)
	}
	if wp.Width > 0 && wp.Height > 0 {
		parts = append(parts, model.FormatDims(wp.Width, wp.Height))
	}
	if key := core.StyleKey(wp.Style.Style); key != "" {
		parts = append(parts, a.t(key))
	}
	return strings.Join(parts, " · ")
}

func (a *App) handleEvent(ev core.Event) {
	if a.deliver != nil {
		if !a.deliver.Post(func() { a.onEvent(ev) }) {
			a.logf("ui event dropped: delivery is not accepting updates (%T)", ev)
		}
		return
	}
	a.onEvent(ev)
}

func (a *App) onEvent(ev core.Event) {
	switch e := ev.(type) {
	case core.FetchStarted:
		a.fetching = true
		a.fetchStage = core.StageResolve
		a.fetchFraction = 0
	case core.FetchProgress:
		a.fetching = true
		if e.Stage != "" {
			a.fetchStage = e.Stage
		}
		a.fetchFraction = e.Fraction
	case core.FetchDone:
		a.fetching = false
		a.fetchFraction = 1
		a.applyWallpaper(e.Wallpaper)
		if e.Wallpaper.IsCurrent {
			a.toast(a.t("toast.useCurrentOk"), "", ui.ToastSuccess)
		} else if e.Reason == core.ReasonManual && e.Job != 0 {
			a.toast(a.t("toast.fetchOk"), a.wallpaperLabel(e.Wallpaper), ui.ToastSuccess)
		}
	case core.FetchFailed:
		a.fetching = false
		if e.Reason == core.ReasonManual {
			a.toast(a.t("toast.fetchFailed"), a.lang.ErrorText(e.Err), ui.ToastError)
		}
	case core.SourcesChanged:
		a.reloadSources()
	case core.SubscriptionsChanged:
		a.reloadSubs()
		a.reloadSources()
	case core.SubscriptionDone:
		a.reloadSubs()
		a.reloadSources()
		a.onSubDone(e.Result)
	case core.SettingsChanged:
		a.reloadSettings(false)
	case core.FavoritesChanged:
		a.reloadFavorites()
	}
}

func (a *App) onSubDone(res core.SubResult) {
	delete(a.set.subRefreshing, res.ID)
	a.set.subBusy = false
	a.home.subBusy = false
	if res.Err != nil {
		if res.Op == core.SubOpAdd && errorCode(res.Err) == "sub_exists" {
			a.toast(a.t("toast.subExists"), "", ui.ToastInfo)
			return
		}
		title := a.t("toast.subFailedRefresh")
		if res.Op == core.SubOpAdd {
			title = a.t("toast.subFailedAdd")
		}
		a.toast(title, a.lang.ErrorText(res.Err), ui.ToastError)
		return
	}
	switch {
	case res.Op == core.SubOpAdd:
		a.toast(a.t("toast.subAdded", res.Name, res.Total), "", ui.ToastSuccess)
	case res.HasUpdate:
		a.toast(a.t("toast.subRefreshedUpdate", res.Name, res.OldVersion, res.Version), "", ui.ToastSuccess)
	default:
		a.toast(a.t("toast.subRefreshed", res.Name, res.Version), "", ui.ToastSuccess)
	}
	if res.Added > 0 || res.Removed > 0 {
		a.toast(a.t("toast.subChangeSummary", res.Added, res.Removed), "", ui.ToastInfo)
	}
	if len(res.Warnings) > 0 {
		a.toast(a.t("toast.subWarnings", len(res.Warnings)), "", ui.ToastWarning)
	}
}

// Page 是整页的绘制函数，传给 ui.PageConfig.View。
func (a *App) Page() {
	ui.Column().Fill().Background(a.theme.Background).Children(func() {
		ui.Row().Grow(1).FillWidth().Children(func() {
			a.navRail()
			ui.Column().Grow(1).FillHeight().Pad(20).Children(func() {
				switch a.tab {
				case TabSettings:
					a.settingsTab()
				case TabFavorites:
					a.favoritesTab()
				default:
					a.homeTab()
				}
			})
		})
		a.renderDialogs()
		ui.Toasts(&a.toaster)
	})
}

// navRail 是左侧竖向导航栏：顶部品牌、三个页面入口，底部是外观切换。
func (a *App) navRail() {
	ui.Column().Width(184).FillHeight().Pad(14).Gap(4).Background(a.theme.Muted).Children(func() {
		ui.Column().Gap(0).PadSides(8, 6, 14, 6).Children(func() {
			ui.Text(a.t("app.name")).FontSize(20).Bold()
			ui.Text("v" + a.version).Muted().Small()
			if a.upd.available != nil {
				ui.Text(a.t("nav.updateAvailable", "v"+a.upd.available.Version)).Color(a.theme.Success).Small().Ellipsis()
			}
		})
		a.navItem(TabHome, "home")
		a.navItem(TabFavorites, "favorites")
		a.navItem(TabSettings, "settings")
		ui.Spacer()
		themeLabel := a.t("app.theme.toLight")
		if !a.effectiveDark() {
			themeLabel = a.t("app.theme.toDark")
		}
		row := ui.Row().
			FillWidth().
			Items(ui.Center).
			PadSides(10, 12, 10, 12).
			Radius(8).
			Background(a.theme.Muted).
			HitWith(ui.ID(), themeLabel, gfx.HitOptions{})
		row.Children(func() {
			ui.Text(themeLabel).Muted().Small().Ellipsis()
		})
		if row.Clicked() {
			a.toggleTheme()
		}
	})
}

// navItem 绘制一个导航入口；当前页面以主题主色填充。
func (a *App) navItem(tab Tab, key string) {
	label := a.tabLabel(tab)
	active := a.tab == tab
	bg := a.theme.Muted
	if active {
		bg = a.theme.Primary
	}
	ui.Key("nav:" + key)
	row := ui.Row().
		FillWidth().
		Items(ui.Center).
		PadSides(10, 12, 10, 12).
		Radius(8).
		Background(bg).
		HitWith(ui.ID(), label, gfx.HitOptions{Selected: active})
	row.Children(func() {
		if active {
			ui.Text(label).Bold().Color(a.theme.PrimaryForeground).Ellipsis()
		} else {
			ui.Text(label).Ellipsis()
		}
	})
	if row.Clicked() && a.tab != tab {
		a.tab = tab
		a.onTabChanged()
	}
}

func (a *App) toggleTheme() {
	if a.ctl == nil {
		return
	}
	// 按当前生效的外观翻转：跟随系统且系统为深色时，第一次点击切到浅色。
	next := model.ThemeDark
	if a.effectiveDark() {
		next = model.ThemeLight
	}
	if err := a.ctl.UpdateSettings(func(st *model.Settings) error {
		st.Theme = next
		return nil
	}); err != nil {
		a.toastErr(a.t("toast.saveFailed"), err)
	}
}

func (a *App) tabLabel(t Tab) string {
	switch t {
	case TabSettings:
		return a.t("tab.settings")
	case TabFavorites:
		return a.t("tab.favorites")
	default:
		return a.t("tab.home")
	}
}

func (a *App) onTabChanged() {
	switch a.tab {
	case TabSettings:
		a.refreshAutostart()
	case TabFavorites:
		a.ensureFavPreview()
	}
}

func (a *App) renderDialogs() {
	if a.dlg.addSource.open {
		a.addSourceModal()
	}
	if a.dlg.editSource.open {
		a.editSourceModal()
	}
	if a.dlg.export.open {
		a.exportModal()
	}
	if a.dlg.test.open {
		a.testModal()
	}
	if a.dlg.addFav.open {
		a.addFavModal()
	}
	if a.dlg.newFolder.open {
		a.newFolderModal()
	}
	if a.dlg.subSources.open {
		a.subSourcesModal()
	}
	if a.dlg.subWarnings.open {
		a.subWarningsModal()
	}
	if a.dlg.confirm.open {
		a.confirmModal()
	}
	if a.dlg.exit.open {
		a.exitModal()
	}
}
