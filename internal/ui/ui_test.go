package appui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	core "github.com/X2ISPANDA/LittleBiDen/internal/app"
	"github.com/X2ISPANDA/LittleBiDen/internal/imagex"
	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/X2ISPANDA/LittleBiDen/internal/platform"
	"github.com/X2ISPANDA/LittleBiDen/internal/source"
	"github.com/X2ISPANDA/LittleBiDen/internal/store"
	vapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/desktop"
)

// uiTestNow 是测试注入的固定时间（本地时区）：导出日期为 2026.12.29，订阅刷新时间为 2026-12-29 10:00:00。
var uiTestNow = time.Date(2026, 12, 29, 10, 0, 0, 0, time.Local)

// uiFakePlatform 是平台层的测试替身：记录壁纸设置与打开的目录，不触碰真实系统。
type uiFakePlatform struct {
	mu           sync.Mutex
	current      string
	screenW      int
	screenH      int
	autostart    bool
	autostartErr error
	setErr       error
	openErr      error
	setCalls     []string
	setDims      [][2]int
	opened       []string
}

func newUIFakePlatform() *uiFakePlatform {
	return &uiFakePlatform{screenW: 1920, screenH: 1080}
}

func (p *uiFakePlatform) SetWallpaper(absPath string, imgW, imgH int) (platform.StyleDecision, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.setErr != nil {
		return platform.StyleDecision{}, p.setErr
	}
	p.setCalls = append(p.setCalls, absPath)
	p.setDims = append(p.setDims, [2]int{imgW, imgH})
	p.current = absPath
	return platform.DecideStyle(imgW, imgH, p.screenW, p.screenH), nil
}

func (p *uiFakePlatform) PlayAnimatedWallpaper(anim *imagex.Animation) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return nil
}

func (p *uiFakePlatform) StopAnimatedWallpaper() {}

func (p *uiFakePlatform) CurrentWallpaper() (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.current == "" {
		return "", false
	}
	return p.current, true
}

func (p *uiFakePlatform) ScreenSize() (int, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.screenW, p.screenH
}

func (p *uiFakePlatform) AutostartEnabled() (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.autostart, p.autostartErr
}

func (p *uiFakePlatform) SetAutostart(enabled bool, exePath string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.autostartErr != nil {
		return p.autostartErr
	}
	p.autostart = enabled
	return nil
}

func (p *uiFakePlatform) OpenFolder(path string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.openErr != nil {
		return p.openErr
	}
	p.opened = append(p.opened, path)
	return nil
}

func (p *uiFakePlatform) calls() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.setCalls...)
}

func (p *uiFakePlatform) setCurrent(path string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.current = path
}

// uiHarness 把真实的 Controller、App 和 viva Driver 连在一起，用 Driver 的输入驱动界面。
type uiHarness struct {
	t       *testing.T
	dir     string
	st      *store.Store
	plat    *uiFakePlatform
	fetcher *source.Fetcher
	ctl     *core.Controller
	app     *App
	drv     *vapp.Driver
	del     *vapp.Delivery

	mu            sync.Mutex
	sysAppearance vapp.Appearance
	openedURLs    []string
}

func newUIHarness(t *testing.T, prep func(dir string)) *uiHarness {
	return newUIHarnessWith(t, prep, nil)
}

// newUIHarnessWith 与 newUIHarness 相同，并允许在构造 App 前调整依赖
// （注入更新服务替身等）。
func newUIHarnessWith(t *testing.T, prep func(dir string), setup func(h *uiHarness, d *Deps)) *uiHarness {
	t.Helper()
	dir := t.TempDir()
	if prep != nil {
		prep(dir)
	}
	st := store.New(dir)
	st.SetClock(func() time.Time { return uiTestNow })
	plat := newUIFakePlatform()
	fetcher := source.NewFetcher()
	now := func() time.Time { return uiTestNow }
	ctl, err := core.New(core.Options{Store: st, Platform: plat, Fetcher: fetcher, Now: now, Seed: 1})
	if err != nil {
		t.Fatalf("controller: %v", err)
	}
	// 与 main.go 相同的接线：窗口自己的 Invalidator 与 Delivery，App 经
	// Invalidator.Invalidate 请求重绘，后台更新经 Delivery 投递并唤起重绘。
	inv := new(vapp.Invalidator)
	del := new(vapp.Delivery)
	h := &uiHarness{t: t, dir: dir, st: st, plat: plat, fetcher: fetcher, ctl: ctl, del: del, sysAppearance: vapp.AppearanceDark}
	deps := Deps{
		Controller: ctl,
		Platform:   plat,
		Fetcher:    fetcher,
		Delivery:   del,
		Invalidate: inv.Invalidate,
		Now:        now,
		SystemLang: func() string { return "zh-CN" },
		Version:    "0.1.4",
		Publisher:  "X2ISPANDA",
		ExecPath:   func() (string, error) { return `C:\littleBiden.exe`, nil },
		Logf:       func(string, ...any) {},
		SystemAppearance: func() vapp.Appearance {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.sysAppearance
		},
		OpenURL: func(target string) error {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.openedURLs = append(h.openedURLs, target)
			return nil
		},
	}
	if setup != nil {
		setup(h, &deps)
	}
	a := New(deps)
	h.app = a
	page := ui.NewPage(ui.PageConfig{View: a.Page, Theme: a.Theme()})
	drv, err := vapp.NewDriver(desktop.Configure(page, vapp.Config{
		Title:       a.TrayTooltip(),
		Width:       1100,
		Height:      840,
		MinWidth:    960,
		MinHeight:   680,
		Invalidator: inv,
		Delivery:    del,
	}), nil)
	if err != nil {
		ctl.Shutdown()
		t.Fatalf("driver: %v", err)
	}
	h.drv = drv
	t.Cleanup(func() {
		a.ShutdownUI()
		ctl.Shutdown()
		drv.Close()
	})
	return h
}

// setSystemAppearance 模拟系统深色/浅色切换并通知界面。
func (h *uiHarness) setSystemAppearance(app vapp.Appearance) {
	h.mu.Lock()
	h.sysAppearance = app
	h.mu.Unlock()
	h.app.OnSystemAppearanceChanged()
	h.paint()
}

func (h *uiHarness) openedURLsSnapshot() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.openedURLs...)
}

func (h *uiHarness) paint() {
	h.t.Helper()
	if err := h.drv.Paint(); err != nil {
		h.t.Fatalf("paint: %v", err)
	}
}

func (h *uiHarness) dump() string {
	snap := h.drv.Snapshot()
	var b strings.Builder
	fmt.Fprintf(&b, "snapshot %dx%d hits=%d texts=%d\n", snap.Width, snap.Height, len(snap.Hits), len(snap.Texts))
	for i, hit := range snap.Hits {
		fmt.Fprintf(&b,
			"  hit[%d] label=%q value=%q role=%s id=%v bounds=(%.0f,%.0f %.0fx%.0f) disabled=%v offscreen=%v isLabel=%v backdrop=%v block=%v container=%v presentational=%v moves=%v\n",
			i, hit.Label, hit.Value, hit.Role.String(), !hit.ID.IsZero(),
			hit.Bounds.X, hit.Bounds.Y, hit.Bounds.Width, hit.Bounds.Height,
			hit.Disabled, hit.Offscreen, hit.IsLabel, hit.Backdrop, hit.Block, hit.Container, hit.Presentational, hit.MovesWindow)
	}
	for _, tx := range snap.Texts {
		fmt.Fprintf(&b, "  text %q\n", tx.Value)
	}
	return b.String()
}

func uiUsableHit(h gfx.Hit) bool {
	return !h.IsLabel && !h.Backdrop && !h.Block && !h.Container && !h.Presentational && !h.MovesWindow && !h.ID.IsZero()
}

// hitWhere 从后往前查找最后一个匹配的可用命中（后声明的绘制在上层，优先命中）。
func (h *uiHarness) hitWhere(match func(gfx.Hit) bool, visibleOnly bool) (gfx.Hit, bool) {
	hits := h.drv.Snapshot().Hits
	for i := len(hits) - 1; i >= 0; i-- {
		hit := hits[i]
		if !uiUsableHit(hit) || !match(hit) {
			continue
		}
		if visibleOnly && (hit.Offscreen || hit.Bounds.Width <= 0 || hit.Bounds.Height <= 0) {
			continue
		}
		return hit, true
	}
	return gfx.Hit{}, false
}

func (h *uiHarness) hitMust(label string) gfx.Hit {
	h.t.Helper()
	hit, ok := h.hitWhere(func(x gfx.Hit) bool { return x.Label == label }, true)
	if !ok {
		h.t.Fatalf("no visible control named %q\n%s", label, h.dump())
	}
	return hit
}

func (h *uiHarness) hasHit(label string) bool {
	_, ok := h.hitWhere(func(x gfx.Hit) bool { return x.Label == label }, false)
	return ok
}

func (h *uiHarness) isDisabled(label string) bool {
	h.t.Helper()
	hit, ok := h.hitWhere(func(x gfx.Hit) bool { return x.Label == label }, false)
	if !ok {
		h.t.Fatalf("no control named %q\n%s", label, h.dump())
	}
	return hit.Disabled
}

func (h *uiHarness) clickHit(hit gfx.Hit) {
	b := hit.Bounds
	if err := h.drv.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
		h.t.Fatalf("click %q: %v", hit.Label, err)
	}
	h.paint()
}

func (h *uiHarness) click(label string) {
	h.t.Helper()
	hit := h.hitMust(label)
	if hit.Disabled {
		h.t.Fatalf("control %q is disabled\n%s", label, h.dump())
	}
	h.clickHit(hit)
}

func (h *uiHarness) doubleClick(label string) {
	h.t.Helper()
	hit := h.hitMust(label)
	b := hit.Bounds
	if err := h.drv.DoubleClick(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
		h.t.Fatalf("double click %q: %v", label, err)
	}
	h.paint()
}

func (h *uiHarness) rightClick(label string) {
	h.t.Helper()
	hit := h.hitMust(label)
	b := hit.Bounds
	if err := h.drv.ClickButton(b.X+b.Width/2, b.Y+b.Height/2, gfx.PointerButtonSecondary); err != nil {
		h.t.Fatalf("right click %q: %v", label, err)
	}
	h.paint()
}

func (h *uiHarness) clickCombo(label string) {
	h.t.Helper()
	hit, ok := h.hitWhere(func(x gfx.Hit) bool { return x.Role == gfx.RoleCombobox && x.Label == label }, true)
	if !ok {
		h.t.Fatalf("no combobox %q on screen\n%s", label, h.dump())
	}
	if hit.Disabled {
		h.t.Fatalf("combobox %q is disabled\n%s", label, h.dump())
	}
	h.clickHit(hit)
}

func (h *uiHarness) hasOption(label string) bool {
	_, ok := h.hitWhere(func(x gfx.Hit) bool { return x.Role == gfx.RoleOption && x.Label == label }, true)
	return ok
}

func (h *uiHarness) clickOption(label string) {
	h.t.Helper()
	hit, ok := h.hitWhere(func(x gfx.Hit) bool { return x.Role == gfx.RoleOption && x.Label == label }, true)
	if !ok {
		h.t.Fatalf("no option %q on screen\n%s", label, h.dump())
	}
	h.clickHit(hit)
}

// hasText 报告界面上是否绘制了包含 sub 的文字。换行（自动折行）会把一段文字拆成多个绘制片段，
// 因此除逐段匹配外还把所有片段拼接起来再匹配一次。
func (h *uiHarness) hasText(sub string) bool {
	var joined strings.Builder
	for _, tx := range h.drv.Snapshot().Texts {
		if strings.Contains(tx.Value, sub) {
			return true
		}
		joined.WriteString(tx.Value)
	}
	return strings.Contains(joined.String(), sub)
}

func (h *uiHarness) typeInto(label, text string) {
	h.t.Helper()
	h.click(label)
	if err := h.drv.Type(text); err != nil {
		h.t.Fatalf("type into %q: %v", label, err)
	}
	h.paint()
}

func (h *uiHarness) replaceText(label, text string) {
	h.t.Helper()
	h.click(label)
	if err := h.drv.SelectText(0, 1<<20); err != nil {
		h.t.Fatalf("select text in %q: %v", label, err)
	}
	if err := h.drv.Type(text); err != nil {
		h.t.Fatalf("replace text in %q: %v", label, err)
	}
	h.paint()
}

// wait 反复绘制并检查条件，直到异步后台任务（取图、订阅、测试）的结果回到界面。
func (h *uiHarness) wait(what string, cond func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		h.paint()
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("timed out waiting for %s\n%s", what, h.dump())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// scrollTo 用滚轮把指定控件滚入可视区域。滚动区域只会声明可视范围内的子元素，
// 因此控件暂时找不到时继续滚动，直到它被声明且完整落在窗口内。
func (h *uiHarness) scrollTo(label string) {
	h.t.Helper()
	for i := 0; i < 80; i++ {
		h.paint()
		snap := h.drv.Snapshot()
		hit, ok := h.hitWhere(func(x gfx.Hit) bool { return x.Label == label }, false)
		if ok && !hit.Offscreen && hit.Bounds.Width > 0 && hit.Bounds.Height > 0 &&
			hit.Bounds.Y >= 0 && hit.Bounds.Y+hit.Bounds.Height <= float32(snap.Height) {
			return
		}
		if err := h.drv.Scroll(gfx.ScrollEvent{X: 550, Y: 450, DeltaY: 240, Precise: true}); err != nil {
			h.t.Fatalf("scroll: %v", err)
		}
	}
	h.t.Fatalf("could not scroll %q into view\n%s", label, h.dump())
}

func uiSourceNamed(srcs []model.Source, name string) (model.Source, bool) {
	for _, s := range srcs {
		if s.Name == name {
			return s, true
		}
	}
	return model.Source{}, false
}

func uiPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8(40 + x%160),
				G: uint8(80 + y%120),
				B: uint8(120 + (x+y)%100),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func startUIServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv
}

func TestTabsThemeAndLanguage(t *testing.T) {
	h := newUIHarness(t, nil)
	h.wait("home tab initial state", func() bool {
		return h.hasText("还没有壁纸源") && h.hasText("添加自定义源，或一键订阅官方源。") && h.hasText("点击“获取壁纸”开始")
	})
	for _, label := range []string{"添加自定义源", "订阅官方源", "获取壁纸", "随机换一张", "使用当前壁纸", "加入收藏", "+ 添加", "导出为源包", "测试全部", "搜索源", "主页", "设置", "收藏"} {
		if !h.hasHit(label) {
			t.Fatalf("home tab is missing control %q\n%s", label, h.dump())
		}
	}
	if !h.isDisabled("加入收藏") {
		t.Fatal("加入收藏 must be disabled while there is no wallpaper")
	}
	if !h.isDisabled("导出为源包") {
		t.Fatal("导出为源包 must be disabled while there are no local sources")
	}
	if h.hasText("壁纸源订阅") {
		t.Fatal("settings content must not be painted on the home tab")
	}

	// 主题切换
	h.click("切换到浅色主题")
	h.wait("light theme applied", func() bool {
		return h.app.st.Theme == model.ThemeLight && h.hasHit("切换到深色主题")
	})
	h.click("切换到深色主题")
	h.wait("dark theme applied", func() bool {
		return h.app.st.Theme == model.ThemeDark && h.hasHit("切换到浅色主题")
	})

	// 设置页与语言切换
	h.click("设置")
	h.wait("settings tab shown", func() bool {
		return h.app.tab == TabSettings && h.hasText("壁纸源订阅") && h.hasText("一键订阅官方源")
	})
	h.scrollTo("语言")
	h.clickCombo("语言")
	h.wait("language options shown", func() bool {
		return h.hasOption("English") && h.hasOption("简体中文") && h.hasOption("繁體中文")
	})
	h.clickOption("English")
	h.wait("english applied", func() bool {
		return h.app.st.Language == model.LangEn && h.hasHit("Home") && h.hasHit("Settings") && h.hasHit("Favorites") &&
			h.hasText("Appearance") && h.hasText("Dark") && h.hasHit("Switch to light theme") && h.hasHit("Language")
	})
	h.scrollTo("Language")
	h.clickCombo("Language")
	h.wait("language options shown again", func() bool { return h.hasOption("简体中文") })
	h.clickOption("简体中文")
	h.wait("chinese applied", func() bool {
		return h.app.st.Language == model.LangZhCN && h.hasText("外观") && h.hasHit("主页") && h.hasHit("设置") && h.hasHit("收藏")
	})

	// 收藏页
	h.click("收藏")
	h.wait("favorites tab shown", func() bool {
		return h.app.tab == TabFavorites && h.hasText("还没有收藏") && h.hasText("在主页把喜欢的壁纸加入收藏。") &&
			h.hasText("选择一个收藏查看预览") && h.isDisabled("返回") && h.isDisabled("删除文件夹")
	})
	h.click("主页")
	h.wait("back on home tab", func() bool {
		return h.app.tab == TabHome && h.hasText("还没有壁纸源")
	})
}

func TestSourceCRUDAndFilter(t *testing.T) {
	pngBytes := uiPNG(t, 64, 36)
	srv := startUIServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ok.png" {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
			return
		}
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	h := newUIHarness(t, nil)

	// 单条添加第一条源
	h.click("添加自定义源")
	h.wait("add source dialog opens", func() bool {
		return h.app.dlg.addSource.open && h.hasHit("单条添加") && h.hasHit("名称") && h.hasHit("URL") && h.hasHit("解析方式")
	})
	h.typeInto("名称", "风景源")
	h.typeInto("URL", srv.URL+"/ok.png")
	h.typeInto("分组", "风景")
	h.wait("single form filled", func() bool {
		d := h.app.dlg.addSource
		return d.name == "风景源" && d.url == srv.URL+"/ok.png" && d.group == "风景"
	})
	h.click("添加")
	h.wait("first source added", func() bool {
		return len(h.ctl.LocalSources()) == 1 && !h.app.dlg.addSource.open &&
			h.hasText("已添加 1 条源") && h.hasHit("风景源") && h.hasText("风景 · 直链")
	})

	// 再添加一条（人物分组）
	h.click("+ 添加")
	h.wait("add dialog opens again", func() bool { return h.app.dlg.addSource.open })
	h.typeInto("名称", "人物源")
	h.typeInto("URL", srv.URL+"/fail.png")
	h.typeInto("分组", "人物")
	h.wait("second form filled", func() bool { return h.app.dlg.addSource.name == "人物源" && h.app.dlg.addSource.group == "人物" })
	h.click("添加")
	h.wait("second source added", func() bool {
		return len(h.ctl.LocalSources()) == 2 && !h.app.dlg.addSource.open && h.hasHit("人物源")
	})

	// 空表单被拒绝：显示错误，不关闭对话框
	h.click("+ 添加")
	h.wait("add dialog opens for error case", func() bool { return h.app.dlg.addSource.open })
	h.click("添加")
	h.wait("empty name rejected", func() bool {
		return h.app.dlg.addSource.err != nil && h.hasText("名称不能为空") && len(h.ctl.LocalSources()) == 2
	})
	h.click("取消")
	h.wait("dialog closed after cancel", func() bool { return !h.app.dlg.addSource.open })

	// 复选框启用/禁用
	h.click("启用 人物源")
	h.wait("人物源 disabled", func() bool {
		s, ok := uiSourceNamed(h.ctl.Sources(), "人物源")
		return ok && !s.Enabled
	})
	h.click("启用 人物源")
	h.wait("人物源 enabled again", func() bool {
		s, ok := uiSourceNamed(h.ctl.Sources(), "人物源")
		return ok && s.Enabled
	})

	// 搜索
	h.typeInto("搜索源", "风景")
	h.wait("search filters list", func() bool {
		return h.app.home.query == "风景" && h.hasHit("风景源") && !h.hasHit("人物源")
	})
	h.click("清除")
	h.wait("search cleared", func() bool {
		return h.app.home.query == "" && h.hasHit("风景源") && h.hasHit("人物源")
	})

	// 分组筛选
	h.clickCombo("分组")
	h.wait("group options open", func() bool { return h.hasOption("人物") && h.hasOption("全部分组") && h.hasOption("风景") })
	h.clickOption("人物")
	h.wait("group filter applied", func() bool {
		return h.app.home.filterGroup == "人物" && h.hasHit("人物源") && !h.hasHit("风景源")
	})
	h.clickCombo("分组")
	h.wait("group options open again", func() bool { return h.hasOption("全部分组") })
	h.clickOption("全部分组")
	h.wait("group filter cleared", func() bool {
		return h.app.home.filterGroup == "" && h.hasHit("风景源") && h.hasHit("人物源")
	})

	// 选中并编辑
	src1, ok := uiSourceNamed(h.ctl.Sources(), "风景源")
	if !ok {
		t.Fatal("风景源 not found in sources")
	}
	h.click("风景源")
	h.wait("source selected", func() bool {
		return h.app.st.SelectedSourceID == src1.Key() && !h.isDisabled("编辑")
	})
	h.click("编辑")
	h.wait("edit dialog opens", func() bool {
		return h.app.dlg.editSource.open && h.hasHit("保存") && h.hasHit("测试") && h.hasHit("解析方式")
	})
	h.replaceText("名称", "山水源")
	h.wait("edit name changed", func() bool { return h.app.dlg.editSource.name == "山水源" })
	h.click("保存")
	h.wait("source renamed", func() bool {
		_, renamed := uiSourceNamed(h.ctl.LocalSources(), "山水源")
		return renamed && !h.app.dlg.editSource.open && h.hasText("源已保存") && h.hasHit("山水源") && !h.hasHit("风景源")
	})

	// 测试全部：成功
	h.click("测试全部")
	h.wait("test all passes", func() bool {
		return h.app.dlg.test.open && !h.app.dlg.test.running &&
			h.hasText("完成！✅ 1 成功，❌ 0 失败") && h.hasText("✅ 山水源")
	})
	h.click("关闭")
	h.wait("test dialog closed", func() bool { return !h.app.dlg.test.open })

	// 测试全部：失败
	h.click("人物源")
	h.wait("人物源 selected", func() bool {
		s, ok := uiSourceNamed(h.ctl.Sources(), "人物源")
		return ok && h.app.st.SelectedSourceID == s.Key() && h.app.home.selected[s.Key()] && !h.app.home.selected[src1.Key()]
	})
	h.click("测试全部")
	h.wait("test all reports failure", func() bool {
		return h.app.dlg.test.open && !h.app.dlg.test.running &&
			h.hasText("完成！✅ 0 成功，❌ 1 失败") && h.hasText("❌ 人物源") && h.hasText("服务器返回 HTTP 500")
	})
	h.click("关闭")
	h.wait("test dialog closed again", func() bool { return !h.app.dlg.test.open })

	// 删除（先取消，再确认）
	h.click("删除")
	h.wait("delete confirm shown", func() bool {
		return h.app.dlg.confirm.open && h.hasText("删除源") &&
			h.hasText("确定要删除源“人物源”吗？此操作不可恢复。") && h.hasHit("取消")
	})
	h.click("取消")
	h.wait("delete confirm cancelled", func() bool {
		return !h.app.dlg.confirm.open && h.hasHit("人物源") && len(h.ctl.LocalSources()) == 2
	})
	h.click("删除")
	h.wait("delete confirm shown again", func() bool { return h.app.dlg.confirm.open })
	h.click("删除")
	h.wait("人物源 deleted", func() bool {
		return len(h.ctl.LocalSources()) == 1 && !h.app.dlg.confirm.open && !h.hasHit("人物源") && h.hasHit("山水源")
	})
}

func TestLocalSourceNSFWFlow(t *testing.T) {
	h := newUIHarness(t, nil)

	// 添加本地源时可直接标记 NSFW；默认隐藏，并在主页给出提示与快捷开关。
	h.click("添加自定义源")
	h.wait("add dialog opens with nsfw switch", func() bool {
		return h.app.dlg.addSource.open && h.hasHit("标记为 NSFW") && h.hasText("NSFW 源默认隐藏")
	})
	h.typeInto("名称", "私密源")
	h.typeInto("URL", "https://example.com/nsfw.jpg")
	h.click("标记为 NSFW")
	h.wait("nsfw switch on in add dialog", func() bool { return h.app.dlg.addSource.nsfw })
	h.click("添加")
	h.wait("nsfw source added and hidden", func() bool {
		s, ok := uiSourceNamed(h.ctl.LocalSources(), "私密源")
		return ok && s.NSFW && len(h.ctl.LocalSources()) == 1 && !h.app.dlg.addSource.open &&
			!h.hasHit("私密源") && h.hasText("已隐藏 1 个 NSFW 源") &&
			h.hasHit("显示 NSFW 源") && h.hasText("所有源都被标记为 NSFW，已隐藏")
	})

	// 主页提示条一键显示 / 隐藏。
	h.click("显示 NSFW 源")
	h.wait("show nsfw from home banner", func() bool {
		return h.app.st.ShowNSFW && h.hasHit("私密源") &&
			h.hasText("正在显示 1 个 NSFW 源") && h.hasHit("隐藏 NSFW 源")
	})
	h.click("隐藏 NSFW 源")
	h.wait("hide nsfw from home banner", func() bool {
		return !h.app.st.ShowNSFW && !h.hasHit("私密源") &&
			h.hasHit("显示 NSFW 源") && h.hasText("已隐藏 1 个 NSFW 源")
	})
	h.click("显示 NSFW 源")
	h.wait("shown again", func() bool { return h.app.st.ShowNSFW && h.hasHit("私密源") })

	// 右键菜单快捷取消 / 添加 NSFW 标记。
	h.rightClick("私密源")
	h.wait("context menu shows unmark", func() bool { return h.hasHit("取消 NSFW 标记") && h.hasHit("编辑") })
	h.click("取消 NSFW 标记")
	h.wait("mark removed from context menu", func() bool {
		s, ok := uiSourceNamed(h.ctl.LocalSources(), "私密源")
		return ok && !s.NSFW && !h.hasHit("取消 NSFW 标记") && !h.hasHit("隐藏 NSFW 源")
	})
	h.rightClick("私密源")
	h.wait("context menu shows mark", func() bool { return h.hasHit("标记为 NSFW") })
	h.click("标记为 NSFW")
	h.wait("marked from context menu while shown", func() bool {
		s, ok := uiSourceNamed(h.ctl.LocalSources(), "私密源")
		return ok && s.NSFW && h.hasHit("私密源") && h.hasText("正在显示 1 个 NSFW 源") && h.hasText("源已保存")
	})

	// 编辑对话框：开关带入当前状态，可取消 NSFW 标记。
	h.click("私密源")
	h.wait("source selected", func() bool { return !h.isDisabled("编辑") })
	h.click("编辑")
	h.wait("edit dialog with nsfw switch on", func() bool {
		return h.app.dlg.editSource.open && h.app.dlg.editSource.nsfw && h.hasHit("标记为 NSFW") && h.hasHit("保存")
	})
	h.click("标记为 NSFW")
	h.wait("nsfw switch off in edit dialog", func() bool { return !h.app.dlg.editSource.nsfw })
	h.click("保存")
	h.wait("edit cleared nsfw", func() bool {
		s, ok := uiSourceNamed(h.ctl.LocalSources(), "私密源")
		return ok && !s.NSFW && !h.app.dlg.editSource.open && h.hasText("源已保存") &&
			h.hasHit("私密源") && !h.hasHit("隐藏 NSFW 源")
	})

	// 批量导入也可以整体标记为 NSFW。
	h.click("+ 添加")
	h.wait("add dialog opens for batch", func() bool { return h.app.dlg.addSource.open })
	h.click("批量导入")
	h.wait("batch mode with nsfw switch", func() bool {
		return h.app.dlg.addSource.mode == 1 && h.hasHit("标记为 NSFW")
	})
	h.typeInto("名称模板", "批量{num}")
	h.typeInto("URL 模板", "https://example.com/b{num}.jpg")
	h.click("+ 添加变量")
	h.wait("batch var row added", func() bool { return len(h.app.dlg.addSource.batch.vars) == 1 })
	h.typeInto("变量名", "num")
	h.typeInto("取值（逗号或换行分隔）", "1, 2")
	h.click("标记为 NSFW")
	h.wait("batch nsfw preview", func() bool {
		b := h.app.dlg.addSource.batch
		return b.nsfw && h.hasText("将生成 2 条源")
	})
	h.click("添加")
	h.wait("batch nsfw sources added", func() bool {
		if h.app.dlg.addSource.open || len(h.ctl.LocalSources()) != 3 || !h.hasText("已添加 2 条源") {
			return false
		}
		nsfwCount := 0
		for _, s := range h.ctl.LocalSources() {
			if s.NSFW {
				nsfwCount++
			}
		}
		return nsfwCount == 2 && h.hasHit("批量1") && h.hasHit("批量2") &&
			h.hasText("正在显示 2 个 NSFW 源") && h.hasHit("隐藏 NSFW 源")
	})
}

func TestBatchImportDialog(t *testing.T) {
	h := newUIHarness(t, nil)
	h.click("添加自定义源")
	h.wait("add dialog opens", func() bool { return h.app.dlg.addSource.open && h.hasHit("单条添加") })
	h.click("批量导入")
	h.wait("batch mode shown", func() bool {
		return h.app.dlg.addSource.mode == 1 && h.hasHit("名称模板") && h.hasHit("URL 模板") &&
			h.hasHit("+ 添加变量") && h.hasHit("写入变量") && h.hasText("填写模板与变量后在此预览")
	})
	h.typeInto("名称模板", "图{num}")
	h.typeInto("URL 模板", "https://example.com/img/{num}.png")
	h.wait("templates filled", func() bool {
		b := h.app.dlg.addSource.batch
		return b.nameTpl == "图{num}" && b.urlTpl == "https://example.com/img/{num}.png"
	})
	h.click("+ 添加变量")
	h.wait("var row added", func() bool {
		return len(h.app.dlg.addSource.batch.vars) == 1 && h.hasHit("变量名") && h.hasHit("取值（逗号或换行分隔）")
	})
	h.typeInto("变量名", "num")
	h.typeInto("取值（逗号或换行分隔）", "1, 2, 3")
	h.wait("var filled and preview shown", func() bool {
		b := h.app.dlg.addSource.batch
		return b.vars[0].name == "num" && b.vars[0].values == "1, 2, 3" &&
			h.hasText("将生成 3 条源，显示前 3 条") &&
			h.hasText("图1：https://example.com/img/1.png") &&
			h.hasText("图3：https://example.com/img/3.png")
	})

	// 取值辅助：从粘贴的 JSON 提取取值写入变量
	h.clickCombo("写入变量")
	h.wait("target options open", func() bool { return h.hasOption("num") })
	h.clickOption("num")
	h.wait("target chosen", func() bool { return h.app.dlg.addSource.batch.helperTarget == "num" })
	h.typeInto("数组 JSON 路径", "items")
	h.typeInto("提取字段", "u")
	h.typeInto("粘贴 JSON", `{"items":[{"u":"a"},{"u":"b"},{"u":"c"}]}`)
	h.wait("helper inputs filled", func() bool {
		b := h.app.dlg.addSource.batch
		return b.helperPath == "items" && b.helperField == "u" && strings.Contains(b.helperJSON, `"items"`)
	})
	h.click("提取并写入")
	h.wait("helper applied", func() bool {
		b := h.app.dlg.addSource.batch
		return b.vars[0].values == "a, b, c" && h.hasText("已提取 3 个值并写入变量 num") &&
			h.hasText("图a：https://example.com/img/a.png")
	})

	h.click("添加")
	h.wait("batch sources added", func() bool {
		return len(h.ctl.LocalSources()) == 3 && !h.app.dlg.addSource.open && h.hasText("已添加 3 条源") &&
			h.hasHit("图a") && h.hasHit("图b") && h.hasHit("图c")
	})
}

func TestExportSourcePackDialog(t *testing.T) {
	h := newUIHarness(t, nil)
	if _, err := h.ctl.AddLocalSource("导出一", "https://example.com/e1.jpg", model.MethodDirect, "", "风景", false); err != nil {
		t.Fatalf("seed source 1: %v", err)
	}
	if _, err := h.ctl.AddLocalSource("导出二", "https://example.com/e2.jpg", model.MethodDirect, "", "", true); err != nil {
		t.Fatalf("seed source 2: %v", err)
	}
	if err := h.ctl.UpdateSettings(func(st *model.Settings) error { st.ShowNSFW = true; return nil }); err != nil {
		t.Fatalf("show nsfw: %v", err)
	}
	h.wait("seeded sources shown", func() bool { return h.app.st.ShowNSFW && h.hasHit("导出一") && h.hasHit("导出二") })
	h.click("导出为源包")
	h.wait("export dialog opens", func() bool {
		return h.app.dlg.export.open && h.hasHit("包 ID") && h.hasHit("导出…")
	})
	d := h.app.dlg.export
	if d.id != "my-sources" || d.name != "我的壁纸源" || d.version != "2026.12.29" || d.license != "CC0-1.0" {
		t.Fatalf("unexpected export defaults: %+v", d)
	}
	for _, want := range []string{"选择要导出的本地源", "包信息"} {
		if !h.hasText(want) {
			t.Fatalf("export dialog does not show %q\n%s", want, h.dump())
		}
	}
	for _, label := range []string{"全选", "全不选", "导出…", "取消", "包 ID", "版本", "名称", "描述（选填）", "主页（选填）", "许可证（选填）", "导出一", "导出二"} {
		if !h.hasHit(label) {
			t.Fatalf("export dialog has no control %q\n%s", label, h.dump())
		}
	}

	// 勾选与包信息校验
	h.click("全不选")
	h.wait("no selection disables export", func() bool {
		return h.isDisabled("导出…") && h.hasText("没有勾选任何可导出的本地源")
	})
	h.click("全选")
	h.wait("select all enables export", func() bool { return !h.isDisabled("导出…") })
	h.replaceText("包 ID", "x")
	h.wait("bad pack id reported", func() bool {
		return h.isDisabled("导出…") && h.hasText("包 ID 无效（2–64 个小写字母、数字、- 或 _）")
	})
	h.replaceText("包 ID", "my-sources")
	h.wait("pack id fixed", func() bool { return !h.isDisabled("导出…") })
	h.replaceText("主页（选填）", "notaurl")
	h.wait("bad homepage reported", func() bool {
		return h.isDisabled("导出…") && h.hasText("主页必须是 http/https 地址")
	})
	h.replaceText("主页（选填）", "https://example.com")
	h.wait("homepage fixed", func() bool { return !h.isDisabled("导出…") })

	// 另存为被取消：对话框保持打开
	if err := h.drv.QueueSaveFile("", vapp.ErrCanceled); err != nil {
		t.Fatalf("queue cancel: %v", err)
	}
	h.click("导出…")
	h.wait("cancel keeps export dialog open", func() bool {
		return h.app.dlg.export.open && !h.hasText("已导出源包")
	})

	// 另存为成功
	out := filepath.Join(t.TempDir(), "pack.json")
	if err := h.drv.QueueSaveFile(out, nil); err != nil {
		t.Fatalf("queue save path: %v", err)
	}
	h.click("导出…")
	h.wait("export finished", func() bool {
		return !h.app.dlg.export.open && h.hasText("已导出源包") && h.hasText("已保存到")
	})
	opts, ok := h.drv.LastSaveFileRequest()
	if !ok {
		t.Fatal("no save-file request recorded")
	}
	if opts.Title != "导出为源包" || opts.SuggestedName != "pack.json" || opts.DefaultExtension != "json" ||
		len(opts.Filters) != 1 || opts.Filters[0].Name != "JSON 文件" || opts.Filters[0].Pattern != "*.json" {
		t.Fatalf("unexpected save-file options: %+v", opts)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read exported pack: %v", err)
	}
	var sp model.SourcePack
	if err := json.Unmarshal(raw, &sp); err != nil {
		t.Fatalf("exported pack is not valid JSON: %v\n%s", err, raw)
	}
	if sp.SchemaVersion != 1 || sp.ID != "my-sources" || sp.Name != "我的壁纸源" || sp.Version != "2026.12.29" ||
		sp.License != "CC0-1.0" || len(sp.Sources) != 2 {
		t.Fatalf("unexpected exported pack: %+v", sp)
	}
	if sp.Sources[0].Name != "导出一" || sp.Sources[0].Group != "风景" || sp.Sources[0].URL != "https://example.com/e1.jpg" ||
		sp.Sources[0].Method != model.MethodDirect {
		t.Fatalf("unexpected exported source 0: %+v", sp.Sources[0])
	}
	if sp.Sources[1].Name != "导出二" || sp.Sources[1].Group != model.DefaultGroup || sp.Sources[1].URL != "https://example.com/e2.jpg" || !sp.Sources[1].NSFW {
		t.Fatalf("unexpected exported source 1: %+v", sp.Sources[1])
	}
	if sp.Sources[0].NSFW {
		t.Fatalf("unexpected exported source 0 nsfw: %+v", sp.Sources[0])
	}
	if strings.Contains(string(raw), `"enabled"`) {
		t.Fatalf("exported pack must not contain enabled: %s", raw)
	}
	if !strings.Contains(string(raw), `"nsfw": true`) || strings.Count(string(raw), `"nsfw"`) != 1 {
		t.Fatalf("exported pack must keep the NSFW mark: %s", raw)
	}
}

const uiImportPackJSON = `{
  "schema_version": 1,
  "id": "demo-pack",
  "name": "演示包",
  "version": "1.2.0",
  "description": "本地导入测试",
  "license": "CC0-1.0",
  "sources": [
    {
      "id": "lake",
      "name": "湖光",
      "url": "https://example.com/lake.png",
      "method": "direct",
      "group": "风景",
      "tags": ["湖", "山"],
      "description": "湖光山色"
    },
    {
      "id": "api",
      "name": "接口源",
      "url": "https://example.com/api.json",
      "method": "json",
      "json_path": "data.url",
      "group": "随机"
    },
    {
      "id": "bad",
      "name": "坏条目",
      "method": "direct"
    }
  ]
}`

func TestImportPackFile(t *testing.T) {
	h := newUIHarness(t, nil)
	h.wait("home starts empty", func() bool {
		return h.hasText("还没有壁纸源") && h.hasHit("导入源包文件…") && h.hasHit("导入源包…")
	})

	// 主页工具条的"导入源包…"直接打开添加源对话框的导入模式：未选文件时不能导入。
	h.click("导入源包…")
	h.wait("pack mode opens", func() bool {
		return h.app.dlg.addSource.open && h.app.dlg.addSource.mode == 2 &&
			h.hasHit("导入源包文件") && h.hasHit("选择源包文件…") && h.isDisabled("导入")
	})

	// 取消文件选择：保持原状，不报错。
	if err := h.drv.QueueOpenFiles(nil, vapp.ErrCanceled); err != nil {
		t.Fatalf("queue cancel: %v", err)
	}
	h.click("选择源包文件…")
	h.wait("cancel keeps dialog open", func() bool {
		imp := h.app.dlg.addSource.imp
		return h.app.dlg.addSource.open && imp.path == "" && imp.err == nil && imp.pack == nil && h.isDisabled("导入")
	})

	// 选择合法的源包文件：显示摘要、被跳过的条目与源预览。
	packPath := filepath.Join(t.TempDir(), "pack.json")
	if err := os.WriteFile(packPath, []byte(uiImportPackJSON), 0o644); err != nil {
		t.Fatalf("write pack: %v", err)
	}
	if err := h.drv.QueueOpenFiles([]string{packPath}, nil); err != nil {
		t.Fatalf("queue pack path: %v", err)
	}
	h.click("选择源包文件…")
	h.wait("pack preview shown", func() bool {
		imp := h.app.dlg.addSource.imp
		return imp.pack != nil && len(imp.issues) == 1 &&
			h.hasText("源包：演示包 · 版本 1.2.0 · 2 条可用源") &&
			h.hasText("将导入以下源") &&
			h.hasText("湖光：https://example.com/lake.png") &&
			h.hasText("接口源：https://example.com/api.json") &&
			h.hasText("第 3 条源（bad）缺少 URL") &&
			h.hasHit("导入 2 条源") && !h.isDisabled("导入 2 条源")
	})
	opts, ok := h.drv.LastOpenFilesRequest()
	if !ok {
		t.Fatal("no open-file request recorded")
	}
	if opts.Title != "选择源包文件" || opts.AllowMultiple || len(opts.Filters) != 1 ||
		opts.Filters[0].Name != "JSON 文件" || opts.Filters[0].Pattern != "*.json" {
		t.Fatalf("unexpected open-file options: %+v", opts)
	}

	// 导入：新增两条本地源，保留分组/解析方式/标签/说明，并提示跳过的条目。
	h.click("导入 2 条源")
	h.wait("pack imported", func() bool {
		return !h.app.dlg.addSource.open && len(h.ctl.LocalSources()) == 2 &&
			h.hasText("已从源包“演示包”导入 2 条源") && h.hasText("1 条无效条目已跳过") &&
			h.hasHit("湖光") && h.hasHit("接口源") && h.hasText("风景 · 直链")
	})
	lake, ok := uiSourceNamed(h.ctl.LocalSources(), "湖光")
	if !ok {
		t.Fatalf("imported source 湖光 missing: %+v", h.ctl.LocalSources())
	}
	if !lake.Local() || !model.IsLocalID(lake.ID) || lake.ID == "lake" || !lake.Enabled {
		t.Fatalf("imported source should get a fresh local id and be enabled: %+v", lake)
	}
	if lake.URL != "https://example.com/lake.png" || lake.Method != model.MethodDirect ||
		lake.Group != "风景" || len(lake.Tags) != 2 || lake.Tags[0] != "湖" || lake.Description != "湖光山色" {
		t.Fatalf("imported source fields lost: %+v", lake)
	}
	apiSrc, ok := uiSourceNamed(h.ctl.LocalSources(), "接口源")
	if !ok || apiSrc.Method != model.MethodJSON || apiSrc.JSONPath != "data.url" || apiSrc.Group != "随机" {
		t.Fatalf("json source not imported correctly: %+v", apiSrc)
	}

	// 从"添加源"对话框的第三个模式进入，选择损坏的 JSON：显示错误并禁用导入。
	badPath := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(badPath, []byte("{not json"), 0o644); err != nil {
		t.Fatalf("write bad pack: %v", err)
	}
	h.click("+ 添加")
	h.wait("add dialog reopens", func() bool {
		return h.app.dlg.addSource.open && h.app.dlg.addSource.mode == 0 && h.hasHit("单条添加")
	})
	h.click("导入源包文件")
	h.wait("pack mode chosen", func() bool {
		return h.app.dlg.addSource.mode == 2 && h.hasHit("选择源包文件…")
	})
	if err := h.drv.QueueOpenFiles([]string{badPath}, nil); err != nil {
		t.Fatalf("queue bad path: %v", err)
	}
	h.click("选择源包文件…")
	h.wait("bad pack rejected", func() bool {
		imp := h.app.dlg.addSource.imp
		return imp.pack == nil && imp.err != nil &&
			h.hasText("源包不是有效的 JSON") && h.hasHit("重新选择…") && h.isDisabled("导入")
	})
	h.click("取消")
	h.wait("cancel closes dialog", func() bool {
		return !h.app.dlg.addSource.open && len(h.ctl.LocalSources()) == 2 && h.hasHit("湖光")
	})
}

func TestFetchWallpaperHomePage(t *testing.T) {
	pngOK := uiPNG(t, 800, 1600)
	gate := make(chan struct{})
	var gateOnce sync.Once
	openGate := func() { gateOnce.Do(func() { close(gate) }) }
	srv := startUIServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ok.png" {
			<-gate
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngOK)
			return
		}
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	// 先注册的后清理：保证门闩在 srv.Close（更早注册的清理）之前打开，避免阻塞的处理器挂住关闭。
	t.Cleanup(openGate)
	h := newUIHarness(t, nil)

	src, err := h.ctl.AddLocalSource("测试源", srv.URL+"/ok.png", model.MethodDirect, "", "风景", false)
	if err != nil {
		t.Fatalf("add source: %v", err)
	}
	h.wait("source row shown", func() bool { return h.hasHit("测试源") })
	h.click("测试源")
	h.wait("source selected", func() bool { return h.app.st.SelectedSourceID == src.Key() })
	h.click("获取壁纸")
	h.wait("fetch in progress", func() bool {
		return h.app.fetching && h.hasText("解析源地址") && len(h.plat.calls()) == 0
	})
	openGate()
	h.wait("fetch finished", func() bool {
		return len(h.plat.calls()) == 1 && !h.app.fetching &&
			h.hasText("壁纸已更换") && h.hasText("测试源（风景） · 800×1600 · 平铺")
	})
	calls := h.plat.calls()
	if _, err := os.Stat(calls[0]); err != nil {
		t.Fatalf("wallpaper file missing: %v", err)
	}
	if !h.app.hasCur || h.app.cur.Name != "测试源" || h.app.cur.Width != 800 || h.app.cur.Height != 1600 ||
		h.app.cur.Style.Style != platform.StyleTile || h.app.cur.Thumb == nil {
		t.Fatalf("unexpected current wallpaper: %+v", h.app.cur)
	}
	if h.isDisabled("加入收藏") {
		t.Fatal("加入收藏 should be enabled once a wallpaper exists")
	}

	// 失败：HTTP 500
	bad, err := h.ctl.AddLocalSource("坏源", srv.URL+"/fail.png", model.MethodDirect, "", "", false)
	if err != nil {
		t.Fatalf("add bad source: %v", err)
	}
	h.wait("bad source row shown", func() bool { return h.hasHit("坏源") })
	h.click("坏源")
	h.wait("bad source selected", func() bool { return h.app.st.SelectedSourceID == bad.Key() })
	h.click("获取壁纸")
	h.wait("failed fetch reported", func() bool {
		return !h.app.fetching && len(h.plat.calls()) == 1 &&
			h.hasText("获取壁纸失败") && h.hasText("服务器返回 HTTP 500")
	})

	// 随机换一张：只在已启用源中选择
	if err := h.ctl.ToggleSource(bad.Key(), false); err != nil {
		t.Fatalf("disable bad source: %v", err)
	}
	h.wait("bad source disabled", func() bool {
		s, ok := uiSourceNamed(h.ctl.Sources(), "坏源")
		return ok && !s.Enabled
	})
	h.click("测试源")
	h.wait("good source selected again", func() bool {
		return h.app.st.SelectedSourceID == src.Key() && !h.app.fetching
	})
	h.click("随机换一张")
	h.wait("random fetch finished", func() bool {
		return len(h.plat.calls()) == 2 && !h.app.fetching && h.app.cur.SourceKey == src.Key() &&
			h.hasText("壁纸已更换")
	})

	// 使用当前壁纸：只读取，不重新设置壁纸
	curPath := filepath.Join(t.TempDir(), "cur.png")
	if err := os.WriteFile(curPath, uiPNG(t, 640, 360), 0o600); err != nil {
		t.Fatalf("write current wallpaper: %v", err)
	}
	h.plat.setCurrent(curPath)
	h.click("使用当前壁纸")
	h.wait("current wallpaper loaded", func() bool {
		return h.app.cur.IsCurrent && h.app.cur.Path == curPath && h.hasText("已读取当前壁纸") &&
			h.hasText("当前桌面壁纸 · 640×360")
	})
	if len(h.plat.calls()) != 2 {
		t.Fatalf("使用当前壁纸 must not set the wallpaper again, calls=%v", h.plat.calls())
	}
	if h.app.cur.Thumb == nil {
		t.Fatal("current wallpaper preview not generated")
	}
}

const uiSubPackV1 = `{
  "schema_version": 1,
  "id": "demo-pack",
  "name": "示例源包",
  "version": "1.0.0",
  "sources": [
    {"id": "s1", "name": "订阅源甲", "url": "https://example.com/a.jpg", "method": "direct", "group": "风景"},
    {"id": "s2", "name": "订阅源乙", "url": "https://example.com/b.jpg", "method": "direct", "nsfw": true}
  ]
}`

const uiSubPackV2 = `{
  "schema_version": 1,
  "id": "demo-pack",
  "name": "示例源包",
  "version": "1.1.0",
  "sources": [
    {"id": "s1", "name": "订阅源甲", "url": "https://example.com/a.jpg", "method": "direct", "group": "风景"},
    {"id": "bad", "name": "坏条目"},
    {"id": "s2", "name": "订阅源乙", "url": "https://example.com/b.jpg", "method": "direct", "nsfw": true}
  ]
}`

func TestSubscriptionFlow(t *testing.T) {
	var mu sync.Mutex
	body := uiSubPackV1
	etag := `"v1"`
	srv := startUIServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/pack.json" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		b, tag := body, etag
		mu.Unlock()
		if r.Header.Get("If-None-Match") == tag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", tag)
		_, _ = io.WriteString(w, b)
	})
	h := newUIHarness(t, nil)

	h.click("设置")
	h.wait("settings tab shown", func() bool { return h.app.tab == TabSettings && h.hasText("壁纸源订阅") })
	h.typeInto("订阅地址", srv.URL+"/pack.json")
	h.wait("subscription url typed", func() bool {
		return h.app.set.subInput == srv.URL+"/pack.json" && !h.isDisabled("添加订阅")
	})
	h.click("添加订阅")
	h.wait("subscription added", func() bool {
		return len(h.ctl.Subscriptions()) == 1 && h.hasText("已添加订阅：示例源包（2 个源）") &&
			h.hasText("示例源包") && h.hasText("版本 1.0.0 · 2 个源 · 上次刷新 2026-12-29 10:00:00") &&
			h.hasText("状态正常")
	})

	// 查看订阅源
	h.click("查看源")
	h.wait("sub sources dialog opens", func() bool {
		return h.app.dlg.subSources.open && h.hasText("订阅源：示例源包") && h.hasText("版本 1.0.0 · 2 个源") &&
			h.hasText("风景 · 直链") && h.hasText("Default · 直链") && h.hasText("NSFW")
	})
	h.click("关闭")
	h.wait("sub sources dialog closed", func() bool { return !h.app.dlg.subSources.open })

	// 源包更新：新版本 + 一条被跳过的坏条目
	mu.Lock()
	body = uiSubPackV2
	etag = `"v2"`
	mu.Unlock()
	h.click("刷新")
	h.wait("refresh finds new version", func() bool {
		return h.hasText("查看校验结果（1）") && h.hasText("有更新") &&
			h.hasText("订阅发现新版本：示例源包（1.0.0 → 1.1.0）") &&
			h.hasText("1 条校验警告，可点“查看校验结果”了解详情")
	})
	h.click("查看校验结果（1）")
	h.wait("warnings dialog opens", func() bool {
		return h.app.dlg.subWarnings.open && h.hasText("校验结果：示例源包") && h.hasText("共 2 个有效源") &&
			h.hasText("第 2 条源（bad）缺少 URL")
	})
	h.click("关闭")
	h.wait("warnings dialog closed", func() bool { return !h.app.dlg.subWarnings.open })

	// 再刷新：304，保持当前版本
	h.click("刷新")
	h.wait("refresh without changes", func() bool {
		return h.hasText("已刷新订阅：示例源包（版本 1.1.0）") && h.hasText("状态正常")
	})

	// 主页：默认隐藏 NSFW 源
	h.click("主页")
	h.wait("subscription sources on home", func() bool {
		return h.app.tab == TabHome && h.hasHit("订阅源甲") && !h.hasHit("订阅源乙") &&
			h.hasText("风景 · 订阅：示例源包")
	})

	// 设置里打开"显示 NSFW 源"
	h.click("设置")
	h.wait("settings tab shown again", func() bool { return h.app.tab == TabSettings && h.hasText("壁纸源订阅") })
	h.scrollTo("显示 NSFW 源")
	h.click("显示 NSFW 源")
	h.wait("nsfw switch on", func() bool { return h.app.st.ShowNSFW })
	h.click("主页")
	h.wait("nsfw source visible", func() bool {
		return h.app.tab == TabHome && h.hasHit("订阅源乙") && h.hasText("NSFW") &&
			h.hasText("Default · 订阅：示例源包")
	})

	// 订阅源只读：主页删除只提示、不弹确认框
	subSrc, ok := uiSourceNamed(h.ctl.Sources(), "订阅源甲")
	if !ok {
		t.Fatal("订阅源甲 missing from merged sources")
	}
	h.click("订阅源甲")
	h.wait("subscription source selected", func() bool {
		return h.app.home.selected[subSrc.Key()] && !h.isDisabled("删除")
	})
	h.click("删除")
	h.wait("readonly delete rejected", func() bool {
		return h.hasText("订阅源为只读，无法删除") && !h.app.dlg.confirm.open && len(h.ctl.Sources()) > 0
	})

	// 在设置页删除订阅
	h.click("设置")
	h.wait("settings tab shown for delete", func() bool { return h.app.tab == TabSettings && h.hasText("壁纸源订阅") })
	h.scrollTo("删除")
	h.click("删除")
	h.wait("delete subscription confirm shown", func() bool {
		return h.app.dlg.confirm.open && h.hasText("删除订阅") &&
			h.hasText("确定要删除订阅“示例源包”吗？仅移除本地缓存，不影响源包本身；删除后不会自动恢复。")
	})
	h.click("删除")
	h.wait("subscription removed", func() bool {
		return len(h.ctl.Subscriptions()) == 0 && !h.app.dlg.confirm.open &&
			h.hasText("已删除订阅") && h.hasText("还没有订阅任何源包")
	})
}

func TestFavoritesFlow(t *testing.T) {
	h := newUIHarness(t, nil)
	curPath := filepath.Join(t.TempDir(), "cur.png")
	if err := os.WriteFile(curPath, uiPNG(t, 320, 240), 0o600); err != nil {
		t.Fatalf("write wallpaper: %v", err)
	}
	if err := h.ctl.SetWallpaperFromFile(curPath, core.WallpaperMeta{Name: "当前图"}); err != nil {
		t.Fatalf("set wallpaper: %v", err)
	}
	h.wait("current wallpaper shown", func() bool {
		return h.app.hasCur && h.hasText("当前图 · 320×240 · 拉伸") && !h.isDisabled("加入收藏")
	})

	// 加入收藏：新建文件夹"风景"，再加入
	h.click("加入收藏")
	h.wait("add favorite dialog opens", func() bool {
		return h.app.dlg.addFav.open && h.hasHit("目标文件夹") && h.hasHit("+ 新建文件夹") && h.hasHit("添加")
	})
	h.click("+ 新建文件夹")
	h.wait("new folder dialog opens", func() bool {
		return h.app.dlg.newFolder.open && !h.app.dlg.addFav.open && h.hasHit("文件夹名称") && h.hasHit("创建")
	})
	h.typeInto("文件夹名称", "风景")
	h.wait("folder name typed", func() bool { return h.app.dlg.newFolder.name == "风景" })
	h.click("创建")
	h.wait("folder created and add dialog back", func() bool {
		return !h.app.dlg.newFolder.open && h.app.dlg.addFav.open && h.app.dlg.addFav.folder == "风景" &&
			h.hasText("已创建文件夹：风景") && len(h.ctl.Favorites().Folders) == 1
	})
	h.click("添加")
	h.wait("favorite added", func() bool {
		return !h.app.dlg.addFav.open && h.hasText("已加入收藏（风景）") && len(h.ctl.Favorites().Folders["风景"]) == 1
	})

	// 收藏页：进入文件夹、预览
	h.click("收藏")
	h.wait("favorites tab shown", func() bool {
		return h.app.tab == TabFavorites && h.hasHit("风景") && h.hasText("选择一个收藏查看预览") &&
			h.isDisabled("返回") && h.isDisabled("删除文件夹")
	})
	h.doubleClick("风景")
	h.wait("entered folder", func() bool { return h.app.fav.curFolder == "风景" && !h.isDisabled("返回") })
	favs := h.ctl.Favorites().Folders["风景"]
	if len(favs) != 1 {
		t.Fatalf("expected 1 favorite in 风景, got %d", len(favs))
	}
	fav := favs[0]
	h.click(fav.Name)
	h.wait("favorite selected and previewed", func() bool {
		f := h.app.fav
		return f.previewFile == fav.File && f.previewBmp != nil && !f.previewMiss
	})
	for _, want := range []string{"名称", "添加时间", "位置", "来源", "当前图", "2026-12-29 10:00:00", fav.Name} {
		if !h.hasText(want) {
			t.Fatalf("favorite preview does not show %q\n%s", want, h.dump())
		}
	}

	// 返回再进入
	h.click("返回")
	h.wait("back to root", func() bool {
		return h.app.fav.curFolder == "" && h.app.fav.previewFile == "" && h.isDisabled("返回") && h.hasHit("风景")
	})
	h.doubleClick("风景")
	h.wait("entered folder again", func() bool { return h.app.fav.curFolder == "风景" })

	// 右键：设为壁纸
	before := len(h.plat.calls())
	h.rightClick(fav.Name)
	h.wait("context menu shown", func() bool { return h.hasHit("设为壁纸") && h.hasHit("删除") })
	h.click("设为壁纸")
	h.wait("favorite set as wallpaper", func() bool {
		return h.hasText("已设为桌面壁纸") && len(h.plat.calls()) == before+1 && !h.hasHit("设为壁纸")
	})

	// 右键：删除收藏
	h.rightClick(fav.Name)
	h.wait("context menu shown again", func() bool { return h.hasHit("删除") && h.hasHit("设为壁纸") })
	h.click("删除")
	h.wait("delete favorite confirm shown", func() bool {
		return h.app.dlg.confirm.open && h.hasText("删除收藏") &&
			h.hasText("确定要删除收藏“"+fav.Name+"”吗？收藏目录中的副本文件也会被删除。")
	})
	h.click("删除")
	h.wait("favorite deleted", func() bool {
		return len(h.ctl.Favorites().Folders["风景"]) == 0 && !h.app.dlg.confirm.open &&
			h.hasText("这个文件夹是空的") && h.app.fav.previewFile == ""
	})

	// 删除空文件夹
	h.click("返回")
	h.wait("back to root again", func() bool { return h.app.fav.curFolder == "" && h.isDisabled("返回") })
	h.click("风景")
	h.wait("folder selected", func() bool {
		return h.app.fav.selectedFolder == "风景" && !h.isDisabled("删除文件夹")
	})
	h.click("删除文件夹")
	h.wait("delete folder confirm shown", func() bool {
		return h.app.dlg.confirm.open && h.hasText("删除文件夹") &&
			h.hasText("确定要删除文件夹“风景”吗？其中的 0 个收藏及子文件夹会被一并删除（含副本文件）。")
	})
	h.click("删除")
	h.wait("folder deleted", func() bool {
		return len(h.ctl.Favorites().Folders) == 0 && !h.app.dlg.confirm.open &&
			h.hasText("还没有收藏") && h.hasText("在主页把喜欢的壁纸加入收藏。")
	})
}

func TestExitConfirmDialog(t *testing.T) {
	h := newUIHarness(t, nil)
	hidden, quit, allowCalls := 0, 0, 0
	h.app.SetTrayAvailable(true)
	h.app.SetActions(func() { hidden++ }, func() { quit++ }, func() {})

	h.app.RequestExit(func() { allowCalls++ })
	h.wait("exit dialog shown", func() bool {
		return h.app.dlg.exit.open && h.hasText("确认退出") && h.hasText("要最小化到托盘，还是完全退出？") &&
			h.hasHit("最小化到托盘") && h.hasHit("退出程序") && h.hasHit("取消")
	})
	h.click("取消")
	h.wait("cancel keeps running", func() bool {
		return !h.app.dlg.exit.open && allowCalls == 0 && hidden == 0 && quit == 0
	})

	h.app.RequestExit(func() { allowCalls++ })
	h.wait("exit dialog shown again", func() bool { return h.app.dlg.exit.open && h.hasHit("最小化到托盘") })
	h.click("最小化到托盘")
	h.wait("minimize hides window", func() bool {
		return !h.app.dlg.exit.open && hidden == 1 && allowCalls == 0 && quit == 0
	})

	h.app.RequestExit(func() { allowCalls++ })
	h.wait("exit dialog shown for quit", func() bool { return h.app.dlg.exit.open && h.hasHit("退出程序") })
	h.click("退出程序")
	h.wait("quit runs", func() bool { return quit == 1 && allowCalls == 1 && !h.app.dlg.exit.open })

	// 没有托盘时不提供"最小化到托盘"
	h.app.SetTrayAvailable(false)
	h.app.RequestExit(func() { allowCalls++ })
	h.wait("exit dialog without tray", func() bool {
		return h.app.dlg.exit.open && !h.hasHit("最小化到托盘") && h.hasHit("退出程序") && h.hasHit("取消")
	})
	h.click("取消")
	h.wait("exit dialog cancelled without tray", func() bool { return !h.app.dlg.exit.open && allowCalls == 1 })
}

// 点标题栏的关闭按钮（X）只会走 OnCloseRequest → RequestExit，不带任何输入事件。
// viva 的窗口空闲时不绘制，所以 RequestExit 必须自己请求重绘：这里只用 Pump
// （只在收到唤醒时才重绘，不同于总能重绘的 paint）来验证下一帧就出现确认框。
func TestRequestExitSchedulesRepaintWithoutInput(t *testing.T) {
	h := newUIHarness(t, nil)
	h.paint()
	if err := h.drv.Pump(); err != nil {
		t.Fatalf("pump: %v", err)
	}
	if h.hasText("确认退出") {
		t.Fatalf("dialog shown before RequestExit\n%s", h.dump())
	}

	h.app.RequestExit(func() {})
	if err := h.drv.Pump(); err != nil {
		t.Fatalf("pump: %v", err)
	}
	if !h.hasText("确认退出") || !h.hasHit("退出程序") || !h.hasHit("取消") {
		t.Fatalf("RequestExit 没有请求重绘：空闲窗口的下一帧里没有退出确认框\n%s", h.dump())
	}
}

// 后台 goroutine 经窗口 Delivery 投递的更新（取图进度/完成、源测试结果、第二
// 实例唤醒等）也必须让空闲窗口自己重绘，而不是等下一次鼠标或键盘事件。
func TestWindowDeliveryPostSchedulesRepaint(t *testing.T) {
	h := newUIHarness(t, nil)
	h.paint()
	if err := h.drv.Pump(); err != nil {
		t.Fatalf("pump: %v", err)
	}
	if h.hasText("壁纸源订阅") {
		t.Fatalf("settings content shown before delivery post\n%s", h.dump())
	}

	h.app.deliverPost(func() { h.app.tab = TabSettings })
	if err := h.drv.Pump(); err != nil {
		t.Fatalf("pump: %v", err)
	}
	if !h.hasText("壁纸源订阅") {
		t.Fatalf("Delivery 投递的界面更新没有触发重绘\n%s", h.dump())
	}
}
