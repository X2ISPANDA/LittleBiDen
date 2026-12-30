package appui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/X2ISPANDA/LittleBiDen/internal/pack"
	"github.com/X2ISPANDA/LittleBiDen/internal/updater"
	vapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/keymap"
	"github.com/vivaui/viva/update"
)

// uiFakeUpdater 是 updater.Service 的测试替身：检查与安装的具体行为由测试注入。
type uiFakeUpdater struct {
	mu           sync.Mutex
	checkCalls   int
	installCalls int
	checkFn      func(ctx context.Context) (*updater.Release, error)
	installFn    func(ctx context.Context, rel *updater.Release, quit func(), progress func(updater.Progress)) error
}

func (f *uiFakeUpdater) Check(ctx context.Context) (*updater.Release, error) {
	f.mu.Lock()
	f.checkCalls++
	fn := f.checkFn
	f.mu.Unlock()
	if fn == nil {
		return nil, nil
	}
	return fn(ctx)
}

func (f *uiFakeUpdater) InstallUpdate(ctx context.Context, rel *updater.Release, quit func(), progress func(updater.Progress)) error {
	f.mu.Lock()
	f.installCalls++
	fn := f.installFn
	f.mu.Unlock()
	if fn == nil {
		return errors.New("fake updater: no install function")
	}
	return fn(ctx, rel, quit, progress)
}

func (f *uiFakeUpdater) setCheck(fn func(ctx context.Context) (*updater.Release, error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checkFn = fn
}

func (f *uiFakeUpdater) setInstall(fn func(ctx context.Context, rel *updater.Release, quit func(), progress func(updater.Progress)) error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.installFn = fn
}

func (f *uiFakeUpdater) calls() (checks, installs int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.checkCalls, f.installCalls
}

func TestThemeFollowsSystemAndAppearanceCard(t *testing.T) {
	h := newUIHarness(t, nil)
	h.wait("home ready", func() bool { return h.hasHit("设置") })
	dark, light := gfx.DarkTheme(), gfx.LightTheme()

	// 默认主题是“跟随系统”；测试环境系统外观为深色，所以界面是深色。
	if h.app.st.Theme != model.ThemeSystem {
		t.Fatalf("default theme = %q, want system", h.app.st.Theme)
	}
	if h.app.theme.Background != dark.Background || !h.app.effectiveDark() {
		t.Fatalf("system dark should render dark theme")
	}
	if !h.hasHit("切换到浅色主题") {
		t.Fatalf("nav toggle should offer switching to light while dark\n%s", h.dump())
	}

	// 系统切到浅色：跟随系统时界面立刻变浅，导航按钮随之变化。
	h.setSystemAppearance(vapp.AppearanceLight)
	if h.app.theme.Background != light.Background || h.app.effectiveDark() {
		t.Fatalf("system light should render light theme")
	}
	if !h.hasHit("切换到深色主题") {
		t.Fatalf("nav toggle should offer switching to dark while light\n%s", h.dump())
	}
	// 系统未表态时按深色处理。
	h.setSystemAppearance(vapp.AppearanceUnknown)
	if h.app.theme.Background != dark.Background || !h.app.effectiveDark() {
		t.Fatalf("unknown system appearance should fall back to dark")
	}
	h.setSystemAppearance(vapp.AppearanceDark)

	// 设置页：外观与语言是两张独立卡片，外观有“跟随系统/深色/浅色”三个选项。
	h.click("设置")
	h.wait("settings shown", func() bool {
		return h.app.tab == TabSettings && h.hasText("壁纸源订阅")
	})
	h.scrollTo("深色")
	h.wait("appearance card visible", func() bool {
		return h.hasHit("跟随系统") && h.hasHit("深色") && h.hasHit("浅色") && h.hasText("外观") &&
			h.hasText("跟随系统时，界面会随 Windows 的深色/浅色模式自动切换。")
	})
	h.scrollTo("语言")
	h.wait("language card is separate", func() bool {
		return h.hasHit("语言") && h.hasText("语言") && h.hasText("界面语言，默认跟随系统语言。") && !h.hasText("外观与语言")
	})

	// 切到显式浅色：界面变浅，且系统切到深色也不再跟随。
	h.click("浅色")
	h.wait("explicit light applied", func() bool {
		return h.app.st.Theme == model.ThemeLight && h.app.theme.Background == light.Background && h.hasHit("切换到深色主题")
	})
	h.setSystemAppearance(vapp.AppearanceDark)
	if h.app.theme.Background != light.Background {
		t.Fatalf("explicit light theme must not follow the system")
	}
	// 切到显式深色：界面变深，系统切到浅色也不跟随。
	h.scrollTo("深色")
	h.click("深色")
	h.wait("explicit dark applied", func() bool {
		return h.app.st.Theme == model.ThemeDark && h.app.theme.Background == dark.Background && h.hasHit("切换到浅色主题")
	})
	h.setSystemAppearance(vapp.AppearanceLight)
	if h.app.theme.Background != dark.Background {
		t.Fatalf("explicit dark theme must not follow the system")
	}
	// 切回“跟随系统”：立即按当前系统外观（浅色）显示。
	h.scrollTo("跟随系统")
	h.click("跟随系统")
	h.wait("follow system reapplied", func() bool {
		return h.app.st.Theme == model.ThemeSystem && h.app.theme.Background == light.Background && h.hasHit("切换到深色主题")
	})
}

func TestLanguageCardFollowSystemLanguage(t *testing.T) {
	h := newUIHarness(t, nil)
	h.click("设置")
	h.wait("settings shown", func() bool { return h.app.tab == TabSettings })
	h.scrollTo("语言")
	h.clickCombo("语言")
	h.wait("language options shown", func() bool {
		return h.hasOption("跟随系统语言") && h.hasOption("简体中文") && h.hasOption("繁體中文") && h.hasOption("English")
	})
	h.clickOption("English")
	h.wait("english applied", func() bool {
		return h.app.st.Language == model.LangEn && h.hasText("Appearance") && h.hasText("Language") &&
			h.hasHit("Follow system") && h.hasText("When following the system, the interface switches with Windows dark/light mode automatically.") &&
			h.hasHit("Language")
	})
	h.scrollTo("Language")
	h.clickCombo("Language")
	h.wait("language options shown in english", func() bool { return h.hasOption("Follow system language") && h.hasOption("简体中文") })
	h.clickOption("简体中文")
	h.wait("chinese applied", func() bool {
		return h.app.st.Language == model.LangZhCN && h.hasText("外观") && h.hasText("语言") && !h.hasText("Appearance")
	})
	// 选择“跟随系统语言”会回到系统语言（测试系统语言为 zh-CN）。
	h.scrollTo("语言")
	h.clickCombo("语言")
	h.wait("options shown again", func() bool { return h.hasOption("跟随系统语言") })
	h.clickOption("跟随系统语言")
	h.wait("follow system language saved", func() bool {
		return h.app.st.Language == model.LangSystem && h.app.lang == "zh-CN"
	})
}

func TestAutoChangeNotifyOptionInAutoCard(t *testing.T) {
	h := newUIHarness(t, nil)
	h.click("设置")
	h.wait("settings shown", func() bool { return h.app.tab == TabSettings })

	// 通知选项已移到“自动更换”卡片，并带有直白说明与完整选项文案。
	h.scrollTo("自动更换通知")
	h.wait("notify option and description shown", func() bool {
		return h.hasText("仅失败时通知") &&
			h.hasText("定时自动更换壁纸后，用 Windows 系统通知告知结果；在托盘点“立即换一张”时总会提示。")
	})
	h.clickCombo("自动更换通知")
	h.wait("notify options shown", func() bool {
		return h.hasOption("不通知") && h.hasOption("仅失败时通知") && h.hasOption("每次更换都通知")
	})
	h.clickOption("每次更换都通知")
	h.wait("notify all saved", func() bool {
		return h.app.st.AutoChangeNotify == model.NotifyAll && h.hasText("每次更换都通知")
	})

	h.scrollTo("自动更换通知")
	h.clickCombo("自动更换通知")
	h.wait("notify options shown again", func() bool { return h.hasOption("不通知") })
	h.clickOption("不通知")
	h.wait("notify off saved", func() bool {
		return h.app.st.AutoChangeNotify == model.NotifyOff && h.hasText("不通知")
	})
}

func TestSettingsLinksForDocAndAuthor(t *testing.T) {
	h := newUIHarness(t, nil)
	h.click("设置")
	h.wait("settings shown", func() bool { return h.app.tab == TabSettings })
	h.scrollTo("《源包规范》")
	h.click("《源包规范》")
	h.wait("doc link opened", func() bool {
		urls := h.openedURLsSnapshot()
		return len(urls) == 1 && urls[0] == "https://github.com/X2ISPANDA/LittleBiDen/blob/main/docs/source-pack-format.md"
	})

	h.scrollTo("X2ISPANDA")
	if !h.hasText("作者") || h.hasText("发布者") {
		t.Fatalf("about card should say 作者 instead of 发布者\n%s", h.dump())
	}
	h.click("X2ISPANDA")
	h.wait("author link opened", func() bool {
		urls := h.openedURLsSnapshot()
		return len(urls) == 2 && urls[1] == "https://github.com/X2ISPANDA"
	})
}

func TestSettingsCopyOfficialRepoURLAndSelectableText(t *testing.T) {
	h := newUIHarness(t, nil)
	h.click("设置")
	h.wait("settings shown", func() bool { return h.app.tab == TabSettings })
	if !h.hasText(pack.OfficialRepoURL) {
		t.Fatalf("subscription card should show the official repository URL\n%s", h.dump())
	}

	// 一键复制按钮：把官方源仓库地址写入剪贴板并给出提示。
	h.drv.SetClipboard("")
	h.click("复制仓库地址")
	if got := h.drv.Clipboard(); got != pack.OfficialRepoURL {
		t.Fatalf("clipboard after copy button = %q, want %q", got, pack.OfficialRepoURL)
	}
	h.wait("copied toast shown", func() bool { return h.hasText("已复制到剪贴板") })

	// 设置页的非控件文字可通过 TextSelectionArea 选中并复制。
	var target *gfx.Text
	for i := range h.drv.Snapshot().Texts {
		tx := h.drv.Snapshot().Texts[i]
		if strings.Contains(tx.Value, "官方源仓库") && tx.Bounds.Width > 0 && tx.Bounds.Height > 0 {
			target = &tx
			break
		}
	}
	if target == nil {
		t.Fatalf("official repository description text not painted\n%s", h.dump())
	}
	if err := h.drv.Click(target.Bounds.X+target.Bounds.Width/2, target.Bounds.Y+target.Bounds.Height/2); err != nil {
		t.Fatalf("click selectable description: %v", err)
	}
	h.paint()
	if handled, err := h.drv.ShortcutChord(keymap.Primary, 'a'); err != nil || !handled {
		t.Fatalf("select all in settings area: handled=%v err=%v", handled, err)
	}
	h.paint()
	h.drv.SetClipboard("")
	if handled, err := h.drv.ShortcutChord(keymap.Primary, 'c'); err != nil || !handled {
		t.Fatalf("copy selection in settings area: handled=%v err=%v", handled, err)
	}
	h.paint()
	if got := h.drv.Clipboard(); !strings.Contains(got, pack.OfficialRepoURL) {
		t.Fatalf("copied settings text = %q, want it to contain %q", got, pack.OfficialRepoURL)
	}
}

func TestUpdateCardCheckStatesAndInstallFailure(t *testing.T) {
	fake := &uiFakeUpdater{}
	gate := make(chan struct{})
	fake.setCheck(func(ctx context.Context) (*updater.Release, error) {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return nil, nil
	})
	h := newUIHarnessWith(t, nil, func(h *uiHarness, d *Deps) { d.Updater = fake })
	h.click("设置")
	h.wait("settings shown", func() bool { return h.app.tab == TabSettings })
	h.scrollTo("检查更新")
	if !h.hasText("当前版本 v0.1.2") {
		t.Fatalf("update card should show the current version\n%s", h.dump())
	}

	// 检查中：显示“正在检查更新…”，按钮转圈且不可点击（可见时处于禁用态，滚出视口时没有可点击的命中）。
	h.click("检查更新")
	h.wait("checking state shown", func() bool {
		return h.app.upd.checking && h.hasText("正在检查更新…") &&
			(!h.hasHit("检查更新") || h.isDisabled("检查更新"))
	})
	close(gate)
	h.wait("up to date shown", func() bool {
		return !h.app.upd.checking && h.app.upd.checked && h.app.upd.available == nil && h.app.upd.lastErr == nil &&
			h.hasText("已是最新版本") && !h.isDisabled("检查更新")
	})

	// 手动检查失败：卡片显示对应错误，不再显示“已是最新版本”。
	fake.setCheck(func(ctx context.Context) (*updater.Release, error) {
		return nil, fmt.Errorf("updater: check: %w", update.ErrSignature)
	})
	h.scrollTo("检查更新")
	h.click("检查更新")
	h.wait("signature error shown", func() bool {
		return !h.app.upd.checking && h.app.upd.lastErr != nil &&
			h.hasText("更新签名校验失败，已拒绝此次更新。") && !h.hasText("已是最新版本")
	})

	// 发现新版本：显示版本号与“下载并安装”按钮。
	rel := &updater.Release{Version: "9.9.9", Size: 1000}
	fake.setCheck(func(ctx context.Context) (*updater.Release, error) { return rel, nil })
	h.scrollTo("检查更新")
	h.click("检查更新")
	h.wait("update available shown", func() bool {
		return !h.app.upd.checking && h.app.upd.available == rel && h.app.upd.lastErr == nil &&
			h.hasText("发现新版本 v9.9.9") && h.hasHit("下载并安装") && !h.hasText("更新签名校验失败")
	})

	// 安装失败（目录不可写）：显示可读原因，保留“下载并安装”以便重试。
	fake.setInstall(func(ctx context.Context, got *updater.Release, quit func(), progress func(updater.Progress)) error {
		progress(updater.Progress{Stage: updater.StageDownload, Done: 100, Total: 1000})
		return fmt.Errorf("updater: install: %w", update.ErrNotWritable)
	})
	h.scrollTo("下载并安装")
	h.click("下载并安装")
	h.wait("not writable error shown", func() bool {
		return h.app.upd.phase == "" && h.app.upd.lastErr != nil &&
			h.hasText("程序所在目录不可写，无法自动安装。请手动下载新版本。") && h.hasHit("下载并安装")
	})
	if checks, installs := fake.calls(); checks != 3 || installs != 1 {
		t.Fatalf("updater calls = (%d checks, %d installs), want (3, 1)", checks, installs)
	}
}

func TestUpdateDownloadStagesCancelAndInstall(t *testing.T) {
	rel := &updater.Release{Version: "9.9.9", Size: 1000}
	fake := &uiFakeUpdater{}
	fake.setCheck(func(ctx context.Context) (*updater.Release, error) { return rel, nil })

	continueDownload := make(chan struct{})
	continueExtract := make(chan struct{})
	continueInstall := make(chan struct{})
	downloadStarted := make(chan struct{})
	canceled := make(chan struct{})
	var starts atomic.Int32
	fake.setInstall(func(ctx context.Context, got *updater.Release, quit func(), progress func(updater.Progress)) error {
		starts.Add(1)
		progress(updater.Progress{Stage: updater.StageDownload, Done: 400, Total: 1000})
		if starts.Load() == 1 {
			close(downloadStarted)
			<-ctx.Done()
			close(canceled)
			return ctx.Err()
		}
		select {
		case <-continueDownload:
		case <-ctx.Done():
			return ctx.Err()
		}
		progress(updater.Progress{Stage: updater.StageExtract})
		select {
		case <-continueExtract:
		case <-ctx.Done():
			return ctx.Err()
		}
		progress(updater.Progress{Stage: updater.StageInstall, Step: "replace"})
		select {
		case <-continueInstall:
		case <-ctx.Done():
			return ctx.Err()
		}
		quit()
		return nil
	})

	h := newUIHarnessWith(t, nil, func(h *uiHarness, d *Deps) { d.Updater = fake })
	var quitCalls atomic.Int32
	h.app.SetActions(func() {}, func() { quitCalls.Add(1) }, func() {})
	h.click("设置")
	h.wait("settings shown", func() bool { return h.app.tab == TabSettings })
	h.scrollTo("检查更新")
	h.click("检查更新")
	h.wait("update available shown", func() bool {
		return h.app.upd.available == rel && !h.app.upd.checking && h.hasText("发现新版本 v9.9.9")
	})

	// 第一次安装：下载到 40% 时取消，状态复位且不显示错误。
	h.scrollTo("下载并安装")
	h.click("下载并安装")
	<-downloadStarted
	h.wait("download progress shown", func() bool {
		return h.app.upd.phase == updater.StageDownload && h.hasText("正在下载更新… 40%") && h.hasHit("取消") && h.isDisabled("检查更新")
	})
	h.scrollTo("取消")
	h.click("取消")
	<-canceled
	h.wait("cancel resets state", func() bool {
		return h.app.upd.phase == "" && h.app.upd.lastErr == nil && !h.hasHit("取消") &&
			h.hasHit("下载并安装") && !h.hasText("正在下载更新")
	})
	if quitCalls.Load() != 0 {
		t.Fatalf("quit called on canceled update")
	}

	// 第二次安装：依次经过下载、解压、安装三个阶段，最后调用退出动作。
	h.scrollTo("下载并安装")
	h.click("下载并安装")
	h.wait("download progress shown again", func() bool {
		return h.app.upd.phase == updater.StageDownload && h.hasText("正在下载更新… 40%")
	})
	close(continueDownload)
	h.wait("extracting shown", func() bool {
		return h.app.upd.phase == updater.StageExtract && h.hasText("正在解压更新…") && !h.hasHit("取消")
	})
	close(continueExtract)
	h.wait("installing shown", func() bool {
		return h.app.upd.phase == updater.StageInstall && h.hasText("正在安装更新，程序即将退出并重新启动…")
	})
	close(continueInstall)
	h.wait("quit called", func() bool { return quitCalls.Load() == 1 })
	if _, installs := fake.calls(); installs != 2 {
		t.Fatalf("install calls = %d, want 2", installs)
	}
}

func TestAutoCheckUpdatesNotifiesAndIsSilentOnFailure(t *testing.T) {
	// 没有更新服务时启动检查是安全的空操作。
	plain := newUIHarness(t, nil)
	plain.app.AutoCheckUpdates()
	plain.paint()

	rel := &updater.Release{Version: "9.9.9", Size: 1000}
	fake := &uiFakeUpdater{}
	fake.setCheck(func(ctx context.Context) (*updater.Release, error) { return rel, nil })
	h := newUIHarnessWith(t, nil, func(h *uiHarness, d *Deps) { d.Updater = fake })
	h.app.AutoCheckUpdates()
	h.wait("auto check found update", func() bool {
		return h.app.upd.available == rel && !h.app.upd.checking && h.app.upd.checked &&
			h.hasText("新版本 v9.9.9 已发布，可在设置中下载并安装。")
	})
	if checks, _ := fake.calls(); checks != 1 {
		t.Fatalf("auto check calls = %d, want 1", checks)
	}

	// 启动时的静默检查失败只写日志，不把错误显示到界面。
	fail := &uiFakeUpdater{}
	fail.setCheck(func(ctx context.Context) (*updater.Release, error) {
		return nil, fmt.Errorf("updater: check: %w", update.ErrSignature)
	})
	h2 := newUIHarnessWith(t, nil, func(h *uiHarness, d *Deps) { d.Updater = fail })
	h2.app.AutoCheckUpdates()
	h2.wait("silent failure done", func() bool {
		checks, _ := fail.calls()
		return checks == 1 && !h2.app.upd.checking
	})
	h2.paint()
	if h2.app.upd.lastErr != nil || h2.app.upd.available != nil {
		t.Fatalf("silent check should not surface an error: %+v", h2.app.upd)
	}
	if h2.hasText("更新签名校验失败") || h2.hasText("发现新版本") {
		t.Fatalf("silent failure should not paint an error or update notice\n%s", h2.dump())
	}
}

func TestUpdateErrorTextMappings(t *testing.T) {
	h := newUIHarness(t, nil)
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, ""},
		{"signature", fmt.Errorf("updater: check: %w", update.ErrSignature), "更新签名校验失败，已拒绝此次更新。"},
		{"checksum", fmt.Errorf("updater: download: %w", update.ErrChecksum), "更新包校验失败（大小或哈希不匹配）。"},
		{"size", fmt.Errorf("updater: download: %w", update.ErrSize), "更新包校验失败（大小或哈希不匹配）。"},
		{"tooLarge", fmt.Errorf("updater: download: %w", update.ErrTooLarge), "更新包校验失败（大小或哈希不匹配）。"},
		{"expired", fmt.Errorf("updater: check: %w", update.ErrExpired), "更新源已过期，请稍后再试。"},
		{"insecure", fmt.Errorf("updater: check: %w", update.ErrInsecureURL), "更新地址不安全（必须使用 HTTPS）。"},
		{"noAsset", fmt.Errorf("updater: check: %w", update.ErrNoAsset), "当前版本没有可用的更新包。"},
		{"unsupportedAsset", fmt.Errorf("updater: install: %w", updater.ErrUnsupportedAsset), "当前版本没有可用的更新包。"},
		{"notWritable", fmt.Errorf("updater: install: %w", update.ErrNotWritable), "程序所在目录不可写，无法自动安装。请手动下载新版本。"},
		{"unsafe", fmt.Errorf("updater: extract: %w", update.ErrUnsafeArchive), "更新包内容不安全或不受信任，已拒绝安装。"},
		{"untrusted", fmt.Errorf("updater: install: %w", update.ErrUntrusted), "更新包内容不安全或不受信任，已拒绝安装。"},
		{"manifest", fmt.Errorf("updater: install: %w", update.ErrManifest), "更新源内容无效。"},
		{"network", errors.New("dial tcp: connection refused"), "无法连接更新服务器，请检查网络后重试。"},
		{"interrupted", fmt.Errorf("updater: download: %w", update.ErrInterrupted), "无法连接更新服务器，请检查网络后重试。"},
	}
	for _, tc := range cases {
		if got := h.app.updateErrorText(tc.err); got != tc.want {
			t.Errorf("%s: updateErrorText = %q, want %q", tc.name, got, tc.want)
		}
	}
}
