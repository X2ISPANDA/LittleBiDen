package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/X2ISPANDA/LittleBiDen/internal/imagex"
	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/X2ISPANDA/LittleBiDen/internal/store"
)

// 取到静态图片后，之前正在播放的动态壁纸层应被停止。
func TestFetchPipelineStaticStopsAnimation(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl
	_, base := newImageServer(t)
	gifSrc := env.addLocal("GIF源", base+"/img.gif", model.MethodDirect, "", "测试")
	pngSrc := env.addLocal("PNG源", base+"/img.png", model.MethodDirect, "", "测试")

	env.updateSettings(t, func(s *model.Settings) {
		s.SourceMode = model.ModeSelected
		s.SelectedSourceID = gifSrc.ID
	})
	ctrl.FetchNow()
	first := env.waitDone(t, 1)
	if first.Wallpaper.AnimationPath == "" {
		t.Fatalf("gif fetch did not start animation: %+v", first.Wallpaper)
	}
	if len(env.plat.animations()) != 1 || env.plat.animStops() != 0 {
		t.Fatalf("after gif: animations=%d stops=%d", len(env.plat.animations()), env.plat.animStops())
	}

	env.updateSettings(t, func(s *model.Settings) { s.SelectedSourceID = pngSrc.ID })
	ctrl.FetchNow()
	second := env.waitDone(t, 2)
	if second.Wallpaper.AnimationPath != "" {
		t.Errorf("png wallpaper AnimationPath = %q, want empty", second.Wallpaper.AnimationPath)
	}
	if len(env.plat.animations()) != 1 {
		t.Errorf("PlayAnimatedWallpaper calls = %d, want 1", len(env.plat.animations()))
	}
	if got := env.plat.animStops(); got != 1 {
		t.Errorf("StopAnimatedWallpaper calls = %d, want 1", got)
	}
	if sw := ctrl.Settings(); sw.LastWallpaperAnimation != "" {
		t.Errorf("settings.LastWallpaperAnimation = %q, want empty", sw.LastWallpaperAnimation)
	}
	if cur, _ := ctrl.CurrentWallpaper(); cur.AnimationPath != "" {
		t.Errorf("current AnimationPath = %q, want empty", cur.AnimationPath)
	}
}

// 动态壁纸层启动失败时回退为静态首帧壁纸：删除动图副本、清除动画记录，取图本身仍成功。
func TestPlayAnimatedWallpaperFailureFallsBackToStatic(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl
	env.plat.playErr = errors.New("no desktop layer")
	_, base := newImageServer(t)
	src := env.addLocal("GIF源", base+"/img.gif", model.MethodDirect, "", "测试")
	env.updateSettings(t, func(s *model.Settings) { s.SelectedSourceID = src.ID })
	ctrl.FetchNow()
	done := env.waitDone(t, 1)
	wp := done.Wallpaper
	if wp.AnimationPath != "" {
		t.Errorf("AnimationPath = %q, want empty after play failure", wp.AnimationPath)
	}
	if _, err := os.Stat(wp.Path); err != nil {
		t.Errorf("static fallback file missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(env.dir, "wallpapers", "wallpaper-20261229-100000.gif")); !os.IsNotExist(err) {
		t.Errorf("animation copy should be removed after play failure, stat err = %v", err)
	}
	if len(env.plat.animations()) != 0 {
		t.Errorf("successful plays = %d, want 0", len(env.plat.animations()))
	}
	if env.plat.animStops() == 0 {
		t.Errorf("StopAnimatedWallpaper should be called after play failure")
	}
	if sw := ctrl.Settings(); sw.LastWallpaperAnimation != "" {
		t.Errorf("settings.LastWallpaperAnimation = %q, want empty", sw.LastWallpaperAnimation)
	}
}

// 收藏"上一次壁纸"时，动态壁纸收藏原始 GIF（而不是静态首帧 JPEG）；再把该收藏设为壁纸会重新播放动画。
func TestAddFavoriteFromAnimatedWallpaperKeepsGIF(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl
	_, base := newImageServer(t)
	src := env.addLocal("GIF源", base+"/img.gif", model.MethodDirect, "", "测试")
	env.updateSettings(t, func(s *model.Settings) { s.SelectedSourceID = src.ID })
	ctrl.FetchNow()
	wp := env.waitDone(t, 1).Wallpaper
	gifBytes, err := os.ReadFile(wp.AnimationPath)
	if err != nil {
		t.Fatal(err)
	}

	fav, err := ctrl.AddFavoriteFromCurrent("")
	if err != nil {
		t.Fatalf("AddFavoriteFromCurrent: %v", err)
	}
	if !strings.HasSuffix(strings.ToLower(fav.File), ".gif") {
		t.Fatalf("favorite file = %q, want .gif", fav.File)
	}
	favDir := model.FavoritesDir(ctrl.Settings(), ctrl.DataDir())
	favAbs := filepath.Join(favDir, filepath.FromSlash(fav.File))
	got, err := os.ReadFile(favAbs)
	if err != nil {
		t.Fatalf("read favorite: %v", err)
	}
	if !bytes.Equal(got, gifBytes) {
		t.Errorf("favorite copy is not the original animation gif")
	}

	if err := ctrl.SetFavoriteAsWallpaper("", fav.File); err != nil {
		t.Fatalf("SetFavoriteAsWallpaper: %v", err)
	}
	anims := env.plat.animations()
	if len(anims) != 2 {
		t.Fatalf("PlayAnimatedWallpaper calls = %d, want 2", len(anims))
	}
	if anims[1].Width != 64 || len(anims[1].Frames) != 2 {
		t.Errorf("replayed animation = %dx%d %d frames", anims[1].Width, anims[1].Height, len(anims[1].Frames))
	}
	cur, _ := ctrl.CurrentWallpaper()
	if cur.AnimationPath != favAbs {
		t.Errorf("current AnimationPath = %q, want favorite %q", cur.AnimationPath, favAbs)
	}
	if env.plat.animStops() != 0 {
		t.Errorf("StopAnimatedWallpaper calls = %d, want 0", env.plat.animStops())
	}
}

// 启动时根据 settings 中的 LastWallpaperAnimation 恢复动态壁纸播放。
func TestNewRestoresAnimatedWallpaper(t *testing.T) {
	gifBytes := gifData(t, 48, 30)
	var dir string
	env := newEnvPrep(t, func(d string) {
		dir = d
		wpDir := filepath.Join(d, "wallpapers")
		if err := os.MkdirAll(wpDir, 0o755); err != nil {
			t.Fatal(err)
		}
		staticPath := filepath.Join(wpDir, "wallpaper-static.jpg")
		if err := os.WriteFile(staticPath, mustJPEG(t, gifBytes), 0o644); err != nil {
			t.Fatal(err)
		}
		animPath := filepath.Join(wpDir, "wallpaper-anim.gif")
		if err := os.WriteFile(animPath, gifBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		st := store.New(d)
		if err := st.SaveSettings(model.Settings{
			LastWallpaper:          staticPath,
			LastWallpaperName:      "动图源",
			LastWallpaperGroup:     "测试",
			LastWallpaperDims:      "48×30",
			LastWallpaperAnimation: animPath,
		}); err != nil {
			t.Fatal(err)
		}
	})
	cur, ok := env.ctrl.CurrentWallpaper()
	if !ok {
		t.Fatalf("current wallpaper not restored")
	}
	wantAnim := filepath.Join(dir, "wallpapers", "wallpaper-anim.gif")
	if cur.AnimationPath != wantAnim || cur.Name != "动图源" {
		t.Errorf("restored current = %+v, want animation %q", cur, wantAnim)
	}
	anims := env.plat.animations()
	if len(anims) != 1 || anims[0].Width != 48 || len(anims[0].Frames) != 2 {
		t.Fatalf("restored PlayAnimatedWallpaper calls = %v", anims)
	}
	if sw := env.ctrl.Settings(); sw.LastWallpaperAnimation != wantAnim {
		t.Errorf("settings.LastWallpaperAnimation = %q, want %q", sw.LastWallpaperAnimation, wantAnim)
	}
}

// 动画文件缺失或损坏时，启动清除 LastWallpaperAnimation，不调用播放接口。
func TestNewClearsMissingAnimationRecord(t *testing.T) {
	var dir string
	env := newEnvPrep(t, func(d string) {
		dir = d
		wpDir := filepath.Join(d, "wallpapers")
		if err := os.MkdirAll(wpDir, 0o755); err != nil {
			t.Fatal(err)
		}
		staticPath := filepath.Join(wpDir, "wallpaper-static.png")
		if err := os.WriteFile(staticPath, pngData(t, 20, 20), 0o644); err != nil {
			t.Fatal(err)
		}
		st := store.New(d)
		if err := st.SaveSettings(model.Settings{
			LastWallpaper:          staticPath,
			LastWallpaperAnimation: filepath.Join(wpDir, "missing.gif"),
		}); err != nil {
			t.Fatal(err)
		}
	})
	cur, ok := env.ctrl.CurrentWallpaper()
	if !ok || cur.AnimationPath != "" {
		t.Errorf("restored current = %+v ok=%v, want static without animation", cur, ok)
	}
	if len(env.plat.animations()) != 0 {
		t.Errorf("unexpected PlayAnimatedWallpaper calls: %d", len(env.plat.animations()))
	}
	if sw := env.ctrl.Settings(); sw.LastWallpaperAnimation != "" {
		t.Errorf("settings.LastWallpaperAnimation = %q, want empty", sw.LastWallpaperAnimation)
	}
	saved, _ := store.New(dir).LoadSettings()
	if saved.LastWallpaperAnimation != "" {
		t.Errorf("persisted LastWallpaperAnimation = %q, want empty", saved.LastWallpaperAnimation)
	}
}

// 应用关闭时停止动态壁纸层；重复 Shutdown 不应重复停止。
func TestShutdownStopsAnimatedWallpaper(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl
	_, base := newImageServer(t)
	src := env.addLocal("GIF源", base+"/img.gif", model.MethodDirect, "", "测试")
	env.updateSettings(t, func(s *model.Settings) { s.SelectedSourceID = src.ID })
	ctrl.FetchNow()
	env.waitDone(t, 1)
	if env.plat.animStops() != 0 {
		t.Fatalf("stops before Shutdown = %d, want 0", env.plat.animStops())
	}
	ctrl.Shutdown()
	if got := env.plat.animStops(); got != 1 {
		t.Errorf("stops after Shutdown = %d, want 1", got)
	}
	ctrl.Shutdown()
	if got := env.plat.animStops(); got != 1 {
		t.Errorf("stops after second Shutdown = %d, want 1", got)
	}
}

// "使用当前壁纸"：若当前桌面壁纸正是我们的静态回退图，保留动态壁纸；换成外部图片则停止动态壁纸。
func TestUseCurrentWallpaperKeepsOrStopsAnimation(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl
	_, base := newImageServer(t)
	src := env.addLocal("GIF源", base+"/img.gif", model.MethodDirect, "", "测试")
	env.updateSettings(t, func(s *model.Settings) { s.SelectedSourceID = src.ID })
	ctrl.FetchNow()
	wp := env.waitDone(t, 1).Wallpaper
	if wp.AnimationPath == "" {
		t.Fatalf("gif fetch did not start animation")
	}

	ctrl.UseCurrentWallpaperAsync()
	cur := env.waitDone(t, 2).Wallpaper
	if !cur.IsCurrent || cur.Path != wp.Path || cur.AnimationPath != wp.AnimationPath {
		t.Errorf("use current = %+v, want current static %q with animation %q", cur, wp.Path, wp.AnimationPath)
	}
	if env.plat.animStops() != 0 {
		t.Errorf("animation stopped while current wallpaper is still ours")
	}

	other := writeImage(t, filepath.Join(env.dir, "external"), "other.png", 20, 20)
	env.plat.setCurrent(other)
	ctrl.UseCurrentWallpaperAsync()
	cur2 := env.waitDone(t, 3).Wallpaper
	if !cur2.IsCurrent || cur2.Path != other || cur2.AnimationPath != "" {
		t.Errorf("use external current = %+v, want %q without animation", cur2, other)
	}
	if env.plat.animStops() != 1 {
		t.Errorf("stops = %d, want 1 after switching to external wallpaper", env.plat.animStops())
	}
}

// 清理缓存必须同时保留当前静态壁纸与其动态壁纸源文件。
func TestCleanCacheKeepsAnimatedWallpaperFiles(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl
	_, base := newImageServer(t)
	src := env.addLocal("GIF源", base+"/img.gif", model.MethodDirect, "", "测试")
	env.updateSettings(t, func(s *model.Settings) { s.SelectedSourceID = src.ID })
	ctrl.FetchNow()
	wp := env.waitDone(t, 1).Wallpaper
	wpDir := filepath.Join(env.dir, "wallpapers")
	extra := filepath.Join(wpDir, "stale.bin")
	if err := os.WriteFile(extra, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	cacheExtra := filepath.Join(ctrl.CacheDir(), "stale-cache.bin")
	if err := os.WriteFile(cacheExtra, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.CleanCache(); err != nil {
		t.Fatalf("CleanCache: %v", err)
	}
	for _, keep := range []string{wp.Path, wp.AnimationPath} {
		if _, err := os.Stat(keep); err != nil {
			t.Errorf("current wallpaper file %q removed by CleanCache: %v", keep, err)
		}
	}
	if _, err := os.Stat(extra); !os.IsNotExist(err) {
		t.Errorf("stale wallpaper file not removed")
	}
	if _, err := os.Stat(cacheExtra); !os.IsNotExist(err) {
		t.Errorf("stale cache file not removed")
	}

	// 重置设置保留"上一次壁纸"及其动态壁纸记录。
	if err := ctrl.ResetSettings(); err != nil {
		t.Fatalf("ResetSettings: %v", err)
	}
	if sw := ctrl.Settings(); sw.LastWallpaperAnimation != wp.AnimationPath {
		t.Errorf("ResetSettings dropped LastWallpaperAnimation: %q, want %q", sw.LastWallpaperAnimation, wp.AnimationPath)
	}
}

// mustJPEG 把给定图片数据的首帧转为 JPEG（测试准备静态回退文件用）。
func mustJPEG(t *testing.T, data []byte) []byte {
	t.Helper()
	jpg, err := imagex.ToJPEG(data)
	if err != nil {
		t.Fatalf("ToJPEG: %v", err)
	}
	return jpg
}
