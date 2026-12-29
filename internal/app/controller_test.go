package app

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/X2ISPANDA/LittleBiDen/internal/imagex"
	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/X2ISPANDA/LittleBiDen/internal/platform"
	"github.com/X2ISPANDA/LittleBiDen/internal/store"
)

// ---- 事件等待辅助 ----

func (e *testEnv) waitDone(t *testing.T, n int) FetchDone {
	t.Helper()
	evs := e.waitFor(5*time.Second, "FetchDone", func(evs []Event) bool {
		return len(eventsOf[FetchDone](evs)) >= n
	})
	return eventsOf[FetchDone](evs)[n-1]
}

func (e *testEnv) waitFailure(t *testing.T, n int) FetchFailed {
	t.Helper()
	evs := e.waitFor(5*time.Second, "FetchFailed", func(evs []Event) bool {
		return len(eventsOf[FetchFailed](evs)) >= n
	})
	return eventsOf[FetchFailed](evs)[n-1]
}

func (e *testEnv) updateSettings(t *testing.T, fn func(*model.Settings)) {
	t.Helper()
	if err := e.ctrl.UpdateSettings(func(s *model.Settings) error {
		fn(s)
		return nil
	}); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
}

// newImageServer 启动一个测试服务器：
//
//	/api    → JSON {"data":{"url":"http://<host>/img.png"}}
//	/img.png → 640×360 PNG
//	/img.webp → 64×36 WebP
//	/img.gif  → 64×36 两帧动图 GIF
//	/other.png → 1080×1920 竖图 PNG
//	/fail   → 500
func newImageServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	landscape := pngData(t, 640, 360)
	portrait := pngData(t, 1080, 1920)
	webp := webpData(t)
	animGIF := gifData(t, 64, 36)
	mux := http.NewServeMux()
	mux.HandleFunc("/api", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"data":{"url":"http://%s/img.png"}}`, r.Host)
	})
	mux.HandleFunc("/img.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(landscape)
	})
	mux.HandleFunc("/img.webp", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/webp")
		_, _ = w.Write(webp)
	})
	mux.HandleFunc("/img.gif", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/gif")
		_, _ = w.Write(animGIF)
	})
	mux.HandleFunc("/other.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(portrait)
	})
	mux.HandleFunc("/fail", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, srv.URL
}

// tinyWebPBase64 是 64×36 的 WebP 测试图（Pillow 生成，渐变画面）。
const tinyWebPBase64 = "UklGRtQAAABXRUJQVlA4IMgAAAAQBwCdASpAACQAPmEmjEWwIiEapQEABgSzAMIA9wS+H7+A5FoPRMsAZoiKy0z+RkZMe9xHCmM2f5ld6LdFB1R8MAD+/eK9WxhXHS43g+//5m3UqiLfJYuqunFpzrFGb0VNfWZe7msMkFTTh7oLjWkwx1x06dqgytO1ukbGrhARLJ3BlZnOAbxB1mbt5tVTjtSw3nNTZLliQYsLHrYkaTiVZGtaPsE/l9cPlzxvXUlxeAEX3/+TtTQRzCtxuAIrw6mWnV7o8qAAAA=="

func webpData(t *testing.T) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(tinyWebPBase64)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// ---- 启动与默认数据 ----

func TestNewWritesDefaultFiles(t *testing.T) {
	env := newEnv(t)
	for _, name := range []string{store.FileSettings, store.FileSources, store.FileSubscriptions, store.FileFavorites} {
		raw, err := os.ReadFile(filepath.Join(env.dir, name))
		if err != nil {
			t.Fatalf("default file %s missing: %v", name, err)
		}
		if !bytes.HasSuffix(raw, []byte("\n")) {
			t.Errorf("%s must end with a newline: %q", name, raw)
		}
	}
	raw, _ := os.ReadFile(filepath.Join(env.dir, store.FileSettings))
	if !bytes.Contains(raw, []byte("\n  ")) {
		t.Errorf("settings.json must be 2-space indented: %q", raw)
	}
	if len(env.ctrl.Warnings()) != 0 {
		t.Errorf("fresh data dir must not warn: %v", env.ctrl.Warnings())
	}
	if got := env.ctrl.Settings(); got != model.DefaultSettings() {
		t.Errorf("settings = %+v, want defaults", got)
	}
	if len(env.ctrl.Sources()) != 0 || len(env.ctrl.Subscriptions()) != 0 {
		t.Errorf("fresh data dir must have no sources/subscriptions")
	}
	for _, d := range []string{env.ctrl.DataDir(), env.ctrl.LogDir(), env.ctrl.CacheDir()} {
		if info, err := os.Stat(d); err != nil || !info.IsDir() {
			t.Errorf("dir %s missing: %v", d, err)
		}
	}
}

func TestNewRestoresLastWallpaper(t *testing.T) {
	var curPath string
	env := newEnvPrep(t, func(d string) {
		wp := filepath.Join(d, "wallpapers")
		if err := os.MkdirAll(wp, 0o755); err != nil {
			t.Fatal(err)
		}
		curPath = writeImage(t, wp, "last.png", 320, 200)
		st := store.New(d)
		sw := model.DefaultSettings()
		sw.LastWallpaper = curPath
		sw.LastWallpaperName = "上次"
		sw.LastWallpaperGroup = "风景"
		sw.LastWallpaperDims = "320×200"
		if err := st.SaveSettings(sw); err != nil {
			t.Fatal(err)
		}
	})
	cur, ok := env.ctrl.CurrentWallpaper()
	if !ok || cur.Path != curPath || cur.Name != "上次" || cur.Group != "风景" || cur.Width != 320 || cur.Height != 200 || cur.Thumb != nil {
		t.Fatalf("restored wallpaper wrong: %+v ok=%v", cur, ok)
	}
	bm := env.ctrl.LoadLastPreview(160)
	if bm == nil || bm.Width != 160 || bm.Height != 100 {
		t.Fatalf("LoadLastPreview = %+v, want 160×100", bm)
	}
	if again := env.ctrl.LoadLastPreview(160); again != bm {
		t.Errorf("second LoadLastPreview should reuse cached thumbnail")
	}

	// 记录的文件已被删除：忽略上次壁纸，预览返回 nil。
	if err := os.Remove(curPath); err != nil {
		t.Fatal(err)
	}
	env2 := newEnvPrep(t, func(d string) {
		st := store.New(d)
		sw := model.DefaultSettings()
		sw.LastWallpaper = curPath
		sw.LastWallpaperDims = "320×200"
		if err := st.SaveSettings(sw); err != nil {
			t.Fatal(err)
		}
	})
	if c, ok := env2.ctrl.CurrentWallpaper(); ok {
		t.Errorf("missing last wallpaper file must be ignored: %+v", c)
	}
	if env2.ctrl.LoadLastPreview(100) != nil {
		t.Errorf("LoadLastPreview without current must be nil")
	}
}

func TestParseDimsAndStyleKey(t *testing.T) {
	cases := []struct {
		in   string
		w, h int
	}{
		{"1920×1080", 1920, 1080},
		{"640x360", 640, 360},
		{" 800 X 600 ", 800, 600},
		{"100*200", 100, 200},
		{"", 0, 0},
		{"abc", 0, 0},
		{"1×2×3", 0, 0},
		{"-1×5", 0, 0},
	}
	for _, c := range cases {
		w, h := ParseDims(c.in)
		if w != c.w || h != c.h {
			t.Errorf("ParseDims(%q) = %d,%d want %d,%d", c.in, w, h, c.w, c.h)
		}
	}
	keys := map[string]string{
		platform.StyleFill:    "style.fill",
		platform.StyleTile:    "style.tile",
		platform.StyleStretch: "style.stretch",
		"":                    "",
		"bogus":               "",
	}
	for style, want := range keys {
		if got := StyleKey(style); got != want {
			t.Errorf("StyleKey(%q) = %q want %q", style, got, want)
		}
	}
}

// ---- 取图选择与错误码 ----

func TestSelectionErrors(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl

	// 没有任何源。
	ctrl.FetchNow()
	if f := env.waitFailure(t, 1); f.Job != 0 || codedCode(f.Err) != "no_sources" || f.Reason != ReasonManual {
		t.Fatalf("no sources: %+v", f)
	}

	s1 := env.addLocal("风景一", "https://example.com/1.jpg", model.MethodDirect, "", "风景")
	env.addLocal("人物一", "https://example.com/2.jpg", model.MethodDirect, "", "人物")
	s3 := env.addLocal("风景二", "https://example.com/3.jpg", model.MethodDirect, "", "风景")
	if err := ctrl.ToggleSource(s3.ID, false); err != nil {
		t.Fatal(err)
	}

	setSel := func(id string) {
		env.updateSettings(t, func(s *model.Settings) {
			s.SourceMode = model.ModeSelected
			s.SelectedSourceID = id
		})
	}

	// 选中模式但未选择源。
	setSel("")
	ctrl.FetchNow()
	if f := env.waitFailure(t, 2); f.Job != 0 || codedCode(f.Err) != "no_source_selected" {
		t.Errorf("empty selection: %+v", f)
	}

	// 选中的源被禁用。
	setSel(s3.ID)
	ctrl.FetchNow()
	f := env.waitFailure(t, 3)
	if f.Job != 0 || codedCode(f.Err) != "source_disabled" {
		t.Errorf("disabled source: %+v", f)
	} else if ce := f.Err.(*model.CodedError); len(ce.Args) != 1 || ce.Args[0] != "风景二" {
		t.Errorf("source_disabled args = %v, want name", ce.Args)
	}

	// 选中的源不存在。
	setSel("local-nope")
	ctrl.FetchNow()
	if f := env.waitFailure(t, 4); f.Job != 0 || codedCode(f.Err) != "no_source_selected" {
		t.Errorf("unknown selection: %+v", f)
	}

	// 指定源为空。
	ctrl.FetchFromSource("")
	if f := env.waitFailure(t, 5); f.Job != 0 || codedCode(f.Err) != "no_source_selected" {
		t.Errorf("FetchFromSource empty: %+v", f)
	}

	// 分组模式：未选分组。
	env.updateSettings(t, func(s *model.Settings) {
		s.SourceMode = model.ModeGroup
		s.SelectedGroup = ""
	})
	ctrl.FetchNow()
	if f := env.waitFailure(t, 6); f.Job != 0 || codedCode(f.Err) != "group_not_selected" {
		t.Errorf("group not selected: %+v", f)
	}

	// 分组模式：分组不存在。
	env.updateSettings(t, func(s *model.Settings) { s.SelectedGroup = "不存在" })
	ctrl.FetchNow()
	f = env.waitFailure(t, 7)
	if f.Job != 0 || codedCode(f.Err) != "no_source_in_group" {
		t.Errorf("missing group: %+v", f)
	} else if ce := f.Err.(*model.CodedError); len(ce.Args) != 1 || ce.Args[0] != "不存在" {
		t.Errorf("no_source_in_group args = %v", ce.Args)
	}

	// 分组模式：分组成员全部被禁用。
	if err := ctrl.ToggleSource(s1.ID, false); err != nil {
		t.Fatal(err)
	}
	env.updateSettings(t, func(s *model.Settings) { s.SelectedGroup = "风景" })
	ctrl.FetchNow()
	f = env.waitFailure(t, 8)
	if f.Job != 0 || codedCode(f.Err) != "no_source_in_group" {
		t.Errorf("all disabled in group: %+v", f)
	} else if ce := f.Err.(*model.CodedError); len(ce.Args) != 1 || ce.Args[0] != "风景" {
		t.Errorf("no_source_in_group args = %v", ce.Args)
	}

	// 全部随机：禁用剩余源后没有可用源。
	s2key := ctrl.Sources()[1].Key()
	if err := ctrl.ToggleSource(s2key, false); err != nil {
		t.Fatal(err)
	}
	env.updateSettings(t, func(s *model.Settings) { s.SourceMode = model.ModeAll })
	ctrl.FetchNow()
	if f := env.waitFailure(t, 9); f.Job != 0 || codedCode(f.Err) != "no_enabled_source" {
		t.Errorf("no enabled source: %+v", f)
	}
	if ctrl.JobRunning() {
		t.Error("selection failures must not start a job")
	}
}

func TestSelectionNSFWHidden(t *testing.T) {
	env := newEnvPrep(t, func(dir string) {
		st := store.New(dir)
		if err := st.SaveSubscriptions([]model.Subscription{{
			ID:      "sub-n",
			Name:    "NSFW包",
			Version: "1",
			Enabled: map[string]bool{},
			Sources: []model.PackSource{{
				ID: "adult", Name: "成人", URL: "https://example.com/a.jpg", Method: model.MethodDirect, Group: "人物", NSFW: true,
			}},
		}}); err != nil {
			t.Fatal(err)
		}
	})
	ctrl := env.ctrl
	env.updateSettings(t, func(s *model.Settings) {
		s.SourceMode = model.ModeSelected
		s.SelectedSourceID = "sub-n/adult"
	})
	ctrl.FetchNow()
	if f := env.waitFailure(t, 1); f.Job != 0 || codedCode(f.Err) != "nsfw_hidden" {
		t.Fatalf("nsfw source with show_nsfw=false: %+v", f)
	}

	// 打开显示 NSFW 源后不再以 nsfw_hidden 拒绝，任务正常开始。
	env.updateSettings(t, func(s *model.Settings) { s.ShowNSFW = true })
	ctrl.FetchNow()
	env.waitFor(3*time.Second, "FetchStarted", func(evs []Event) bool {
		return len(eventsOf[FetchStarted](evs)) >= 1
	})
	ctrl.Shutdown() // 取消外网请求，避免测试依赖网络

	// 全部随机模式在只有 NSFW 源且未显示时 → no_enabled_source。
	env2 := newEnvPrep(t, func(dir string) {
		st := store.New(dir)
		if err := st.SaveSubscriptions([]model.Subscription{{
			ID:      "sub-n",
			Name:    "NSFW包",
			Version: "1",
			Enabled: map[string]bool{},
			Sources: []model.PackSource{{
				ID: "adult", Name: "成人", URL: "https://example.com/a.jpg", Method: model.MethodDirect, NSFW: true,
			}},
		}}); err != nil {
			t.Fatal(err)
		}
	})
	env2.updateSettings(t, func(s *model.Settings) { s.SourceMode = model.ModeAll })
	env2.ctrl.FetchNow()
	if f := env2.waitFailure(t, 1); codedCode(f.Err) != "no_enabled_source" {
		t.Errorf("only nsfw source hidden: %+v", f)
	}
}

// ---- 取图流水线 ----

func TestFetchPipelineSuccess(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl
	_, base := newImageServer(t)
	src := env.addLocal("风景源", base+"/api", model.MethodJSON, " data.url ", "风景")
	env.updateSettings(t, func(s *model.Settings) {
		s.SourceMode = model.ModeSelected
		s.SelectedSourceID = src.ID
	})

	before := len(env.snapshot())
	ctrl.FetchNow()
	done := env.waitDone(t, 1)
	evs := env.snapshot()[before:]

	starts := eventsOf[FetchStarted](evs)
	if len(starts) != 1 || starts[0].Job != 1 || starts[0].Reason != ReasonManual {
		t.Fatalf("FetchStarted events wrong: %+v", starts)
	}
	if _, ok := evs[0].(FetchStarted); !ok {
		t.Errorf("first event must be FetchStarted, got %s", describeEvents(evs[:1]))
	}
	if _, ok := evs[len(evs)-1].(FetchDone); !ok {
		t.Errorf("last event must be FetchDone, got %s", describeEvents(evs))
	}

	wp := done.Wallpaper
	if done.Job != 1 || done.Reason != ReasonManual {
		t.Errorf("FetchDone meta wrong: %+v", done)
	}
	if wp.Name != "风景源" || wp.Group != "风景" || wp.Width != 640 || wp.Height != 360 {
		t.Errorf("wallpaper info wrong: %+v", wp)
	}
	if wp.Style.Style != platform.StyleStretch {
		t.Errorf("640×360 小图应拉伸，got %+v", wp.Style)
	}
	if wp.Thumb == nil || wp.Thumb.Width == 0 || wp.Thumb.Height == 0 {
		t.Errorf("thumbnail missing: %+v", wp.Thumb)
	}
	if wp.SourceKey != src.ID || wp.Reason != ReasonManual || wp.IsCurrent {
		t.Errorf("wallpaper meta wrong: %+v", wp)
	}

	// 进度阶段与占比。
	progs := eventsOf[FetchProgress](evs)
	wantStages := []string{StageResolve, StageDownload, StagePrepare, StageApply, StageApply}
	if len(progs) != len(wantStages) {
		t.Fatalf("progress events = %d (%s), want %d", len(progs), describeEvents(evs), len(wantStages))
	}
	prev := 0.0
	for i, st := range wantStages {
		if progs[i].Stage != st || progs[i].Job != 1 || progs[i].Reason != ReasonManual {
			t.Errorf("progress[%d] = %+v, want stage %s", i, progs[i], st)
		}
		if progs[i].Fraction < prev {
			t.Errorf("progress fraction must be non-decreasing: %v", progs)
		}
		prev = progs[i].Fraction
	}
	if progs[len(progs)-1].Fraction != 1 {
		t.Errorf("final progress = %v, want 1", progs[len(progs)-1].Fraction)
	}

	// 文件保存到壁纸目录，内容为下载的 PNG；同一秒内再次取图文件名追加 -2。
	wantPath := filepath.Join(env.dir, "wallpapers", "wallpaper-20261229-100000.png")
	if wp.Path != wantPath {
		t.Errorf("wallpaper path = %q, want %q", wp.Path, wantPath)
	}
	if data, err := os.ReadFile(wp.Path); err != nil || !bytes.Equal(data, pngData(t, 640, 360)) {
		t.Errorf("saved wallpaper content mismatch: err=%v len=%d", err, len(data))
	}

	calls := env.plat.calls()
	if len(calls) != 1 || calls[0].path != wp.Path || calls[0].w != 640 || calls[0].h != 360 {
		t.Errorf("platform calls = %+v", calls)
	}

	// 持久化到 settings.json。
	sw, warns := store.New(env.dir).LoadSettings()
	if len(warns) != 0 {
		t.Errorf("reload warnings: %v", warns)
	}
	if sw.LastWallpaper != wp.Path || sw.LastWallpaperName != "风景源" || sw.LastWallpaperGroup != "风景" || sw.LastWallpaperDims != "640×360" {
		t.Errorf("persisted last wallpaper wrong: %+v", sw)
	}

	cur, ok := ctrl.CurrentWallpaper()
	if !ok || cur.Path != wp.Path || cur.Name != "风景源" || cur.Thumb == nil {
		t.Errorf("CurrentWallpaper = %+v ok=%v", cur, ok)
	}
	waitCond(t, time.Second, "job finished", func() bool { return !ctrl.JobRunning() })
	if bm := ctrl.LoadLastPreview(200); bm == nil {
		t.Errorf("LoadLastPreview after fetch must return a bitmap")
	}
	if len(env.noticeSnapshot()) != 0 {
		t.Errorf("manual fetch must not notify: %+v", env.noticeSnapshot())
	}

	// 第二次取图（同一秒）→ 文件名追加 -2，旧文件保留。
	ctrl.FetchNow()
	done2 := env.waitDone(t, 2)
	if done2.Job != 2 {
		t.Errorf("second job number = %d, want 2", done2.Job)
	}
	want2 := filepath.Join(env.dir, "wallpapers", "wallpaper-20261229-100000-2.png")
	if done2.Wallpaper.Path != want2 {
		t.Errorf("second wallpaper path = %q, want %q", done2.Wallpaper.Path, want2)
	}
	if _, err := os.Stat(wp.Path); err != nil {
		t.Errorf("first wallpaper file must be kept: %v", err)
	}
}

func TestFetchPipelineTranscodesWebP(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl
	_, base := newImageServer(t)
	src := env.addLocal("WebP源", base+"/img.webp", model.MethodDirect, "", "测试")
	env.updateSettings(t, func(s *model.Settings) {
		s.SourceMode = model.ModeSelected
		s.SelectedSourceID = src.ID
	})
	ctrl.FetchNow()
	done := env.waitDone(t, 1)
	wp := done.Wallpaper
	wantPath := filepath.Join(env.dir, "wallpapers", "wallpaper-20261229-100000.jpg")
	if wp.Path != wantPath {
		t.Fatalf("wallpaper path = %q, want %q", wp.Path, wantPath)
	}
	if wp.Width != 64 || wp.Height != 36 {
		t.Errorf("dims = %dx%d, want 64x36", wp.Width, wp.Height)
	}
	data, err := os.ReadFile(wp.Path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := imagex.Probe(data)
	if err != nil || info.Format != "jpeg" || info.Width != 64 || info.Height != 36 {
		t.Fatalf("saved file is not a transcoded jpeg: info=%+v err=%v", info, err)
	}
	calls := env.plat.calls()
	if len(calls) != 1 || calls[0].path != wp.Path || calls[0].w != 64 || calls[0].h != 36 {
		t.Errorf("platform calls = %+v", calls)
	}
	if wp.Thumb == nil || wp.Thumb.Width != 64 || wp.Thumb.Height != 36 {
		t.Errorf("thumbnail = %+v", wp.Thumb)
	}
}

// 动图 GIF 不能直接作为 Windows 桌面壁纸（系统只会停在首帧）：取图流水线把首帧转成
// JPEG 保存并设置为静态回退，同时把原始动图存入壁纸目录并交给动态壁纸层播放。
func TestFetchPipelineTranscodesGIFToStaticJPEG(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl
	_, base := newImageServer(t)
	src := env.addLocal("GIF源", base+"/img.gif", model.MethodDirect, "", "测试")
	env.updateSettings(t, func(s *model.Settings) {
		s.SourceMode = model.ModeSelected
		s.SelectedSourceID = src.ID
	})
	ctrl.FetchNow()
	done := env.waitDone(t, 1)
	wp := done.Wallpaper
	wantPath := filepath.Join(env.dir, "wallpapers", "wallpaper-20261229-100000.jpg")
	if wp.Path != wantPath {
		t.Fatalf("wallpaper path = %q, want %q", wp.Path, wantPath)
	}
	wantAnim := filepath.Join(env.dir, "wallpapers", "wallpaper-20261229-100000.gif")
	if wp.AnimationPath != wantAnim {
		t.Fatalf("animation path = %q, want %q", wp.AnimationPath, wantAnim)
	}
	if wp.Width != 64 || wp.Height != 36 {
		t.Errorf("dims = %dx%d, want 64x36", wp.Width, wp.Height)
	}
	data, err := os.ReadFile(wp.Path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := imagex.Probe(data)
	if err != nil || info.Format != "jpeg" || info.Width != 64 || info.Height != 36 {
		t.Fatalf("saved file is not a transcoded jpeg: info=%+v err=%v", info, err)
	}
	calls := env.plat.calls()
	if len(calls) != 1 || calls[0].path != wp.Path || calls[0].w != 64 || calls[0].h != 36 {
		t.Errorf("platform calls = %+v", calls)
	}
	if wp.Thumb == nil || wp.Thumb.Width != 64 || wp.Thumb.Height != 36 {
		t.Errorf("thumbnail = %+v", wp.Thumb)
	}
	// 原始动图被完整保存并交给动态壁纸层播放。
	animBytes, err := os.ReadFile(wantAnim)
	if err != nil {
		t.Fatalf("animation file: %v", err)
	}
	animInfo, err := imagex.Probe(animBytes)
	if err != nil || animInfo.Format != "gif" || animInfo.Width != 64 || animInfo.Height != 36 {
		t.Fatalf("saved animation is not the original gif: info=%+v err=%v", animInfo, err)
	}
	anims := env.plat.animations()
	if len(anims) != 1 || anims[0] == nil {
		t.Fatalf("PlayAnimatedWallpaper calls = %v, want 1", anims)
	}
	if anims[0].Width != 64 || anims[0].Height != 36 || len(anims[0].Frames) != 2 {
		t.Errorf("played animation = %dx%d %d frames, want 64x36 2 frames", anims[0].Width, anims[0].Height, len(anims[0].Frames))
	}
	if got := env.plat.animStops(); got != 0 {
		t.Errorf("StopAnimatedWallpaper calls = %d, want 0", got)
	}
	if sw := ctrl.Settings(); sw.LastWallpaperAnimation != wantAnim {
		t.Errorf("settings.LastWallpaperAnimation = %q, want %q", sw.LastWallpaperAnimation, wantAnim)
	}
	if cur, ok := ctrl.CurrentWallpaper(); !ok || cur.AnimationPath != wantAnim {
		t.Errorf("CurrentWallpaper = %+v ok=%v, want animation %q", cur, ok, wantAnim)
	}
}

func TestNeedsStaticTranscode(t *testing.T) {
	for _, f := range []string{"gif", "webp"} {
		if !needsStaticTranscode(f) {
			t.Errorf("needsStaticTranscode(%q) = false, want true", f)
		}
	}
	for _, f := range []string{"jpeg", "png", ""} {
		if needsStaticTranscode(f) {
			t.Errorf("needsStaticTranscode(%q) = true, want false", f)
		}
	}
}

func TestFetchPipelinePortraitAndJSONError(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl
	_, base := newImageServer(t)
	src := env.addLocal("竖图", base+"/other.png", model.MethodDirect, "", "组")
	env.updateSettings(t, func(s *model.Settings) { s.SelectedSourceID = src.ID })
	ctrl.FetchNow()
	done := env.waitDone(t, 1)
	if done.Wallpaper.Width != 1080 || done.Wallpaper.Height != 1920 {
		t.Errorf("dims = %dx%d", done.Wallpaper.Width, done.Wallpaper.Height)
	}
	if done.Wallpaper.Style.Style != platform.StyleTile || done.Wallpaper.Style.WallpaperStyle != "0" || done.Wallpaper.Style.TileWallpaper != "1" {
		t.Errorf("1080×1920 竖图应平铺，got %+v", done.Wallpaper.Style)
	}
	if filepath.Ext(done.Wallpaper.Path) != ".png" {
		t.Errorf("ext = %q", filepath.Ext(done.Wallpaper.Path))
	}

	// 下载失败：源指向 500 接口 → FetchFailed http_status，不留下文件。
	srv2 := env.addLocal("失败源", base+"/fail", model.MethodDirect, "", "组")
	ctrl.FetchFromSource(srv2.ID)
	f := env.waitFailure(t, 1)
	if f.Job != 2 || codedCode(f.Err) != "http_status" || f.Reason != ReasonManual {
		t.Errorf("http failure event = %+v", f)
	}
	entries, err := os.ReadDir(filepath.Join(env.dir, "wallpapers"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != filepath.Base(done.Wallpaper.Path) {
		t.Errorf("failed fetch must not leave files: %v", entries)
	}
	if cur, _ := ctrl.CurrentWallpaper(); cur.Path != done.Wallpaper.Path {
		t.Errorf("failed fetch must not change current wallpaper")
	}
}

func TestFetchCancelsStaleJob(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl
	fastPNG := pngData(t, 320, 240)
	mux := http.NewServeMux()
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-r.Context().Done()
	})
	mux.HandleFunc("/fast", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(fastPNG)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	slow := env.addLocal("慢源", srv.URL+"/slow", model.MethodDirect, "", "组")
	fast := env.addLocal("快源", srv.URL+"/fast", model.MethodDirect, "", "组")

	ctrl.FetchFromSource(slow.ID)
	env.waitFor(3*time.Second, "slow job downloading", func(evs []Event) bool {
		for _, p := range eventsOf[FetchProgress](evs) {
			if p.Job == 1 && p.Stage == StageDownload {
				return true
			}
		}
		return false
	})
	// 给慢任务一点时间真正发出请求并阻塞在读响应体。
	time.Sleep(60 * time.Millisecond)
	if !ctrl.JobRunning() {
		t.Fatalf("slow job should still be running")
	}

	ctrl.FetchFromSource(fast.ID)
	done := env.waitDone(t, 1)
	if done.Job != 2 || done.Wallpaper.Name != "快源" {
		t.Fatalf("expected fast job done, got %+v", done)
	}
	// 等一会儿确认慢任务的迟到结果被丢弃。
	time.Sleep(80 * time.Millisecond)
	evs := env.snapshot()
	if dones := eventsOf[FetchDone](evs); len(dones) != 1 {
		t.Errorf("expected exactly 1 FetchDone, got %d: %s", len(dones), describeEvents(evs))
	}
	if fails := eventsOf[FetchFailed](evs); len(fails) != 0 {
		t.Errorf("canceled stale job must not emit FetchFailed: %s", describeEvents(evs))
	}
	starts := eventsOf[FetchStarted](evs)
	if len(starts) != 2 || starts[0].Job != 1 || starts[1].Job != 2 {
		t.Fatalf("starts = %+v", starts)
	}
	// 任务 2 开始之后不得再出现任务 1 的任何事件。
	idx := -1
	for i, ev := range evs {
		if s, ok := ev.(FetchStarted); ok && s.Job == 2 {
			idx = i
			break
		}
	}
	for _, ev := range evs[idx+1:] {
		switch v := ev.(type) {
		case FetchProgress:
			if v.Job != 2 {
				t.Errorf("stale progress after job 2 started: %+v", v)
			}
		case FetchDone:
			if v.Job != 2 {
				t.Errorf("stale done after job 2 started: %+v", v)
			}
		case FetchFailed:
			t.Errorf("unexpected failure after job 2 started: %+v", v)
		}
	}
	waitCond(t, time.Second, "job idle", func() bool { return !ctrl.JobRunning() })
}

func TestFetchSetWallpaperFailureRemovesFile(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl
	_, base := newImageServer(t)
	src := env.addLocal("源", base+"/img.png", model.MethodDirect, "", "组")
	env.updateSettings(t, func(s *model.Settings) { s.SelectedSourceID = src.ID })
	env.plat.setErr = model.Err("wallpaper_set_failed", "boom")

	ctrl.FetchNow()
	f := env.waitFailure(t, 1)
	if f.Job != 1 || codedCode(f.Err) != "wallpaper_set_failed" {
		t.Fatalf("event = %+v", f)
	}
	entries, err := os.ReadDir(filepath.Join(env.dir, "wallpapers"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("failed apply must delete saved wallpaper: %v", entries)
	}
	if _, ok := ctrl.CurrentWallpaper(); ok {
		t.Errorf("failed apply must not set current wallpaper")
	}
	if sw := ctrl.Settings(); sw.LastWallpaper != "" {
		t.Errorf("failed apply must not persist last wallpaper: %+v", sw.LastWallpaper)
	}
	if len(env.plat.calls()) != 0 {
		t.Errorf("no successful platform call expected")
	}
}

// ---- 使用当前壁纸 / 本地文件设为壁纸 ----

func TestUseCurrentWallpaper(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl

	ctrl.UseCurrentWallpaperAsync()
	f := env.waitFailure(t, 1)
	if f.Job != 1 || codedCode(f.Err) != "no_current_wallpaper" || f.Reason != ReasonManual {
		t.Fatalf("no current wallpaper event = %+v", f)
	}

	dir := t.TempDir()
	img := writeImage(t, dir, "cur.png", 800, 600)
	env.plat.setCurrent(img)
	ctrl.UseCurrentWallpaperAsync()
	done := env.waitDone(t, 1)
	wp := done.Wallpaper
	if done.Job != 2 || !wp.IsCurrent || wp.Path != img || wp.Width != 800 || wp.Height != 600 || wp.Thumb == nil {
		t.Fatalf("use current result = %+v", done)
	}
	cur, ok := ctrl.CurrentWallpaper()
	if !ok || !cur.IsCurrent || cur.Path != img {
		t.Errorf("CurrentWallpaper = %+v ok=%v", cur, ok)
	}
	sw := ctrl.Settings()
	if sw.LastWallpaper != img || sw.LastWallpaperDims != "800×600" {
		t.Errorf("settings last wallpaper wrong: %+v", sw)
	}
	evs := env.snapshot()
	if starts := eventsOf[FetchStarted](evs); len(starts) != 2 || starts[1].Job != 2 {
		t.Errorf("FetchStarted for use-current wrong: %+v", starts)
	}

	// 当前壁纸文件已不存在。
	env.plat.setCurrent(filepath.Join(dir, "missing.png"))
	ctrl.UseCurrentWallpaperAsync()
	f = env.waitFailure(t, 2)
	if f.Job != 3 || codedCode(f.Err) != "no_current_wallpaper" {
		t.Errorf("missing current file event = %+v", f)
	}
}

func TestSetWallpaperFromFile(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl
	dir := t.TempDir()

	if err := ctrl.SetWallpaperFromFile(filepath.Join(dir, "nope.png"), WallpaperMeta{Name: "x"}); codedCode(err) != "file_not_found" {
		t.Errorf("missing file err = %v", err)
	}
	if err := ctrl.SetWallpaperFromFile("  ", WallpaperMeta{}); codedCode(err) != "file_not_found" {
		t.Errorf("empty path err = %v", err)
	}

	img := writeImage(t, dir, "fav.png", 300, 200)
	if err := ctrl.SetWallpaperFromFile(img, WallpaperMeta{Name: "收藏图", Group: "组", SourceKey: "k"}); err != nil {
		t.Fatalf("SetWallpaperFromFile: %v", err)
	}
	dones := eventsOf[FetchDone](env.snapshot())
	if len(dones) != 1 {
		t.Fatalf("expected 1 FetchDone, got %s", describeEvents(env.snapshot()))
	}
	d := dones[0]
	if d.Job != 0 || d.Wallpaper.Name != "收藏图" || d.Wallpaper.Group != "组" || d.Wallpaper.SourceKey != "k" ||
		d.Wallpaper.Path != img || d.Wallpaper.Width != 300 || d.Wallpaper.Height != 200 || d.Wallpaper.Thumb == nil {
		t.Errorf("FetchDone = %+v", d)
	}
	cur, ok := ctrl.CurrentWallpaper()
	if !ok || cur.Path != img || cur.Name != "收藏图" || cur.Group != "组" || cur.SourceKey != "k" {
		t.Errorf("CurrentWallpaper = %+v ok=%v", cur, ok)
	}
	if sw := ctrl.Settings(); sw.LastWallpaper != img || sw.LastWallpaperName != "收藏图" || sw.LastWallpaperDims != "300×200" {
		t.Errorf("settings not persisted: %+v", sw)
	}
	if calls := env.plat.calls(); len(calls) != 1 || calls[0].path != img || calls[0].w != 300 || calls[0].h != 200 {
		t.Errorf("platform calls = %+v", calls)
	}

	// 非图片文件。
	bad := filepath.Join(dir, "bad.png")
	if err := os.WriteFile(bad, []byte("not an image"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ctrl.SetWallpaperFromFile(bad, WallpaperMeta{}); codedCode(err) != "unsupported_image" {
		t.Errorf("bad image err = %v", err)
	}

	// 平台设置失败：透传错误且不更新上一次壁纸。
	env.plat.setErr = errors.New("boom")
	if err := ctrl.SetWallpaperFromFile(img, WallpaperMeta{Name: "新"}); err == nil {
		t.Errorf("platform failure must be returned")
	}
	if cur, _ := ctrl.CurrentWallpaper(); cur.Name != "收藏图" {
		t.Errorf("current changed despite failure: %+v", cur)
	}
}

// 收藏里的动图 GIF / WebP 设为壁纸时同样先取首帧转成 JPEG：转码文件写入壁纸目录，
// 收藏原文件保持不变；平台设置失败时清理新生成的转码文件。
func TestSetWallpaperFromFileTranscodesGIFAndWebP(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl
	srcDir := t.TempDir()

	gifPath := filepath.Join(srcDir, "fav.gif")
	gifBytes := gifData(t, 48, 30)
	if err := os.WriteFile(gifPath, gifBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ctrl.SetWallpaperFromFile(gifPath, WallpaperMeta{Name: "动图收藏"}); err != nil {
		t.Fatalf("SetWallpaperFromFile(gif): %v", err)
	}
	wantPath := filepath.Join(env.dir, "wallpapers", "wallpaper-20261229-100000.jpg")
	dones := eventsOf[FetchDone](env.snapshot())
	if len(dones) != 1 {
		t.Fatalf("expected 1 FetchDone, got %s", describeEvents(env.snapshot()))
	}
	d := dones[0]
	if d.Wallpaper.Path != wantPath || d.Wallpaper.AnimationPath != gifPath || d.Wallpaper.Name != "动图收藏" || d.Wallpaper.Width != 48 || d.Wallpaper.Height != 30 || d.Wallpaper.Thumb == nil {
		t.Errorf("FetchDone = %+v", d)
	}
	if anims := env.plat.animations(); len(anims) != 1 || anims[0].Width != 48 || len(anims[0].Frames) != 2 {
		t.Errorf("PlayAnimatedWallpaper calls = %v", anims)
	}
	if got := env.plat.animStops(); got != 0 {
		t.Errorf("StopAnimatedWallpaper calls = %d, want 0", got)
	}
	saved, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatal(err)
	}
	if info, ierr := imagex.Probe(saved); ierr != nil || info.Format != "jpeg" || info.Width != 48 || info.Height != 30 {
		t.Fatalf("saved file is not a transcoded jpeg: info=%+v err=%v", info, ierr)
	}
	if orig, _ := os.ReadFile(gifPath); !bytes.Equal(orig, gifBytes) {
		t.Errorf("favorite source gif was modified")
	}
	if cur, ok := ctrl.CurrentWallpaper(); !ok || cur.Path != wantPath || cur.AnimationPath != gifPath {
		t.Errorf("CurrentWallpaper = %+v ok=%v, want path %q animation %q", cur, ok, wantPath, gifPath)
	}
	if sw := ctrl.Settings(); sw.LastWallpaper != wantPath || sw.LastWallpaperAnimation != gifPath {
		t.Errorf("settings last wallpaper = %q animation = %q, want %q / %q", sw.LastWallpaper, sw.LastWallpaperAnimation, wantPath, gifPath)
	}
	calls := env.plat.calls()
	if len(calls) != 1 || calls[0].path != wantPath || calls[0].w != 48 || calls[0].h != 30 {
		t.Fatalf("platform calls = %+v", calls)
	}

	// WebP 收藏同样转码，不把 .webp 原样交给系统。
	webpPath := filepath.Join(srcDir, "fav.webp")
	if err := os.WriteFile(webpPath, webpData(t), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ctrl.SetWallpaperFromFile(webpPath, WallpaperMeta{Name: "WebP收藏"}); err != nil {
		t.Fatalf("SetWallpaperFromFile(webp): %v", err)
	}
	webpWant := filepath.Join(env.dir, "wallpapers", "wallpaper-20261229-100000-2.jpg")
	calls = env.plat.calls()
	if len(calls) != 2 || calls[1].path != webpWant || calls[1].w != 64 || calls[1].h != 36 {
		t.Fatalf("platform calls after webp = %+v, want %q", calls, webpWant)
	}
	webpSaved, err := os.ReadFile(webpWant)
	if err != nil {
		t.Fatal(err)
	}
	if info, ierr := imagex.Probe(webpSaved); ierr != nil || info.Format != "jpeg" {
		t.Fatalf("saved webp is not a transcoded jpeg: info=%+v err=%v", info, ierr)
	}
	// WebP 是静态壁纸：停止此前的动态壁纸层，且不再播放动画。
	if anims := env.plat.animations(); len(anims) != 1 {
		t.Errorf("PlayAnimatedWallpaper calls after webp = %d, want 1", len(anims))
	}
	if got := env.plat.animStops(); got != 1 {
		t.Errorf("StopAnimatedWallpaper calls after webp = %d, want 1", got)
	}
	if cur, _ := ctrl.CurrentWallpaper(); cur.AnimationPath != "" {
		t.Errorf("webp current AnimationPath = %q, want empty", cur.AnimationPath)
	}
	if sw := ctrl.Settings(); sw.LastWallpaperAnimation != "" {
		t.Errorf("settings.LastWallpaperAnimation after webp = %q, want empty", sw.LastWallpaperAnimation)
	}

	// 平台设置失败：返回错误并删除本次生成的转码文件，当前壁纸保持不变。
	env.plat.setErr = errors.New("boom")
	if err := ctrl.SetWallpaperFromFile(gifPath, WallpaperMeta{Name: "失败"}); err == nil {
		t.Fatalf("platform failure must be returned")
	}
	if _, serr := os.Stat(filepath.Join(env.dir, "wallpapers", "wallpaper-20261229-100000-3.jpg")); !os.IsNotExist(serr) {
		t.Errorf("transcoded file must be removed after platform failure, stat err = %v", serr)
	}
	if cur, _ := ctrl.CurrentWallpaper(); cur.Name != "WebP收藏" {
		t.Errorf("current changed despite failure: %+v", cur)
	}
}

// ---- 设置 ----

func TestUpdateSettingsResetAndPersist(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl

	// mutate 返回错误：不保存、不改内存、不发事件。
	boom := model.Err("dir_empty")
	if err := ctrl.UpdateSettings(func(s *model.Settings) error { s.Theme = model.ThemeLight; return boom }); err != boom {
		t.Errorf("mutate error not returned: %v", err)
	}
	if ctrl.Settings().Theme != model.ThemeSystem {
		t.Errorf("settings changed despite mutate error")
	}
	if len(eventsOf[SettingsChanged](env.snapshot())) != 0 {
		t.Errorf("SettingsChanged emitted on failure")
	}

	// 保存成功 → SettingsChanged + 自动更换计时启动。
	env.updateSettings(t, func(s *model.Settings) {
		s.Theme = model.ThemeLight
		s.Language = model.LangZhCN
		s.AutoEnable = true
		s.Interval = "30s"
		s.CacheCleanupDays = 3
	})
	if got := len(eventsOf[SettingsChanged](env.snapshot())); got != 1 {
		t.Errorf("SettingsChanged count = %d, want 1", got)
	}
	waitCond(t, time.Second, "timer armed", func() bool { return env.after.count() >= 1 })
	if d := env.after.last().d; d != 30*time.Second {
		t.Errorf("timer = %v, want 30s", d)
	}
	sw, warns := store.New(env.dir).LoadSettings()
	if len(warns) != 0 || sw.Theme != model.ThemeLight || sw.Language != model.LangZhCN || !sw.AutoEnable || sw.Interval != "30s" || sw.CacheCleanupDays != 3 {
		t.Errorf("persisted settings wrong: %+v warns=%v", sw, warns)
	}

	// 修改间隔 → 以新间隔重新计时。
	env.updateSettings(t, func(s *model.Settings) { s.Interval = "1h" })
	waitCond(t, time.Second, "timer re-armed with 1h", func() bool { return env.after.last().d == time.Hour })

	// 关闭自动更换 → 计时停止。
	env.updateSettings(t, func(s *model.Settings) { s.AutoEnable = false })
	time.Sleep(20 * time.Millisecond)
	n := env.after.count()
	time.Sleep(30 * time.Millisecond)
	if env.after.count() != n {
		t.Errorf("scheduler still arming timers after disable: %d -> %d", n, env.after.count())
	}

	// 非法值被规范化为默认。
	env.updateSettings(t, func(s *model.Settings) {
		s.Theme = "weird"
		s.Language = "fr"
		s.Interval = "7s"
		s.SourceMode = "x"
		s.AutoChangeNotify = "y"
		s.CacheCleanupDays = -1
	})
	got := ctrl.Settings()
	if got.Theme != model.ThemeSystem || got.Language != model.LangSystem || got.Interval != model.DefaultInterval ||
		got.SourceMode != model.ModeSelected || got.AutoChangeNotify != model.NotifyErrors || got.CacheCleanupDays != model.DefaultCacheCleanupDays {
		t.Errorf("normalize failed: %+v", got)
	}

	// ResetSettings 保留上一次壁纸，不影响源/订阅/收藏。
	src := env.addLocal("源", "https://example.com/a.jpg", model.MethodDirect, "", "风景")
	img := writeImage(t, env.dir, "keep.png", 100, 100)
	if err := ctrl.SetWallpaperFromFile(img, WallpaperMeta{Name: "上一张", Group: "风景"}); err != nil {
		t.Fatal(err)
	}
	env.updateSettings(t, func(s *model.Settings) {
		s.Theme = model.ThemeLight
		s.MinimizeOnStartup = true
		s.ShowNSFW = true
	})
	before := len(eventsOf[SettingsChanged](env.snapshot()))
	if err := ctrl.ResetSettings(); err != nil {
		t.Fatalf("ResetSettings: %v", err)
	}
	want := model.DefaultSettings()
	want.LastWallpaper = img
	want.LastWallpaperName = "上一张"
	want.LastWallpaperGroup = "风景"
	want.LastWallpaperDims = "100×100"
	if got := ctrl.Settings(); got != want {
		t.Errorf("reset settings = %+v, want %+v", got, want)
	}
	if len(ctrl.LocalSources()) != 1 || ctrl.LocalSources()[0].ID != src.ID {
		t.Errorf("ResetSettings must not touch local sources")
	}
	if len(eventsOf[SettingsChanged](env.snapshot())) != before+1 {
		t.Errorf("ResetSettings must emit SettingsChanged")
	}
	sw, _ = store.New(env.dir).LoadSettings()
	if sw.Theme != model.ThemeSystem || sw.LastWallpaper != img {
		t.Errorf("reset not persisted: %+v", sw)
	}
}

func TestCleanCacheKeepsCurrentWallpaper(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl
	wpDir := filepath.Join(env.dir, "wallpapers")
	cacheDir := filepath.Join(env.dir, "cache")

	cur := writeImage(t, wpDir, "wallpaper-cur.png", 100, 100)
	writeImage(t, wpDir, "old1.png", 50, 50)
	writeImage(t, wpDir, "old2.png", 50, 50)
	if err := os.WriteFile(filepath.Join(cacheDir, "c1.bin"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cacheDir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "sub", "x"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ctrl.SetWallpaperFromFile(cur, WallpaperMeta{Name: "当前"}); err != nil {
		t.Fatal(err)
	}

	n, err := ctrl.CleanCache()
	if err != nil {
		t.Fatalf("CleanCache: %v", err)
	}
	// cache: c1.bin + sub 目录 = 2；wallpapers: old1 + old2 = 2。
	if n != 4 {
		t.Errorf("CleanCache removed %d entries, want 4", n)
	}
	if _, err := os.Stat(cur); err != nil {
		t.Errorf("current wallpaper must be kept: %v", err)
	}
	entries, err := os.ReadDir(wpDir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "wallpaper-cur.png" {
		t.Errorf("wallpapers dir = %v err=%v", entries, err)
	}
	entries, err = os.ReadDir(cacheDir)
	if err != nil || len(entries) != 0 {
		t.Errorf("cache dir = %v err=%v, want empty", entries, err)
	}

	// 已清理过：再清理返回 0，且不报错。
	if n, err := ctrl.CleanCache(); err != nil || n != 0 {
		t.Errorf("second CleanCache = %d, %v; want 0, nil", n, err)
	}

	// cache 路径被文件占用 → clean_failed。
	if err := os.RemoveAll(cacheDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cacheDir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.CleanCache(); codedCode(err) != "clean_failed" {
		t.Errorf("CleanCache with broken cache dir = %v, want clean_failed", err)
	}
}

func TestStartupCleansOldCacheButKeepsCurrent(t *testing.T) {
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.Local)
	var dir, curPath string
	env := newEnvPrep(t, func(d string) {
		dir = d
		wpDir := filepath.Join(d, "wallpapers")
		cacheDir := filepath.Join(d, "cache")
		if err := os.MkdirAll(wpDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(cacheDir, 0o755); err != nil {
			t.Fatal(err)
		}
		curPath = writeImage(t, wpDir, "wallpaper-old-current.png", 100, 80)
		oldOther := writeImage(t, wpDir, "wallpaper-old-other.png", 50, 50)
		recent := writeImage(t, wpDir, "wallpaper-recent.png", 50, 50)
		oldCache := filepath.Join(cacheDir, "old.bin")
		recentCache := filepath.Join(cacheDir, "recent.bin")
		if err := os.WriteFile(oldCache, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(recentCache, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		oldT := now.Add(-8 * 24 * time.Hour)
		recentT := now.Add(-2 * 24 * time.Hour)
		for _, p := range []string{curPath, oldOther, oldCache} {
			if err := os.Chtimes(p, oldT, oldT); err != nil {
				t.Fatal(err)
			}
		}
		for _, p := range []string{recent, recentCache} {
			if err := os.Chtimes(p, recentT, recentT); err != nil {
				t.Fatal(err)
			}
		}
		st := store.New(d)
		sw := model.DefaultSettings()
		sw.LastWallpaper = curPath
		sw.LastWallpaperName = "旧但当前"
		sw.LastWallpaperDims = "100×80"
		if err := st.SaveSettings(sw); err != nil {
			t.Fatal(err)
		}
	})

	if _, err := os.Stat(curPath); err != nil {
		t.Errorf("current wallpaper removed by startup cleanup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "wallpapers", "wallpaper-old-other.png")); !os.IsNotExist(err) {
		t.Errorf("old wallpaper should be cleaned: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "wallpapers", "wallpaper-recent.png")); err != nil {
		t.Errorf("recent wallpaper removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "cache", "old.bin")); !os.IsNotExist(err) {
		t.Errorf("old cache should be cleaned: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "cache", "recent.bin")); err != nil {
		t.Errorf("recent cache removed: %v", err)
	}
	cur, ok := env.ctrl.CurrentWallpaper()
	if !ok || cur.Path != curPath || cur.Name != "旧但当前" || cur.Width != 100 || cur.Height != 80 {
		t.Errorf("restored current = %+v ok=%v", cur, ok)
	}
	if env.ctrl.LoadLastPreview(50) == nil {
		t.Errorf("LoadLastPreview must still work for the kept current wallpaper")
	}
}
