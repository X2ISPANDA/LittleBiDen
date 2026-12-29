package app

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/X2ISPANDA/LittleBiDen/internal/imagex"
	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/X2ISPANDA/LittleBiDen/internal/platform"
	"github.com/X2ISPANDA/LittleBiDen/internal/store"
)

// ---- fakePlatform ----

type setCall struct {
	path string
	w, h int
}

type fakePlatform struct {
	mu         sync.Mutex
	current    string
	screenW    int
	screenH    int
	autostart  bool
	setErr     error
	setCalls   []setCall
	opened     []string
	openErr    error
	onSetHook  func(absPath string)
	setBlockCh chan struct{} // 非 nil 时 SetWallpaper 阻塞直到关闭
	playErr    error
	playCalls  []*imagex.Animation
	stopAnims  int
}

func newFakePlatform() *fakePlatform {
	return &fakePlatform{screenW: 1920, screenH: 1080}
}

func (p *fakePlatform) SetWallpaper(absPath string, imgW, imgH int) (platform.StyleDecision, error) {
	p.mu.Lock()
	hook := p.onSetHook
	block := p.setBlockCh
	p.mu.Unlock()
	if hook != nil {
		hook(absPath)
	}
	if block != nil {
		<-block
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.setErr != nil {
		return platform.StyleDecision{}, p.setErr
	}
	p.setCalls = append(p.setCalls, setCall{absPath, imgW, imgH})
	p.current = absPath
	return platform.DecideStyle(imgW, imgH, p.screenW, p.screenH), nil
}

func (p *fakePlatform) PlayAnimatedWallpaper(anim *imagex.Animation) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.playErr != nil {
		return p.playErr
	}
	p.playCalls = append(p.playCalls, anim)
	return nil
}

func (p *fakePlatform) StopAnimatedWallpaper() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopAnims++
}

func (p *fakePlatform) animations() []*imagex.Animation {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]*imagex.Animation(nil), p.playCalls...)
}

func (p *fakePlatform) animStops() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stopAnims
}

func (p *fakePlatform) CurrentWallpaper() (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.current == "" {
		return "", false
	}
	return p.current, true
}

func (p *fakePlatform) ScreenSize() (int, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.screenW, p.screenH
}

func (p *fakePlatform) AutostartEnabled() (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.autostart, nil
}

func (p *fakePlatform) SetAutostart(enabled bool, exePath string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.autostart = enabled
	return nil
}

func (p *fakePlatform) OpenFolder(path string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.openErr != nil {
		return p.openErr
	}
	p.opened = append(p.opened, path)
	return nil
}

func (p *fakePlatform) calls() []setCall {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]setCall(nil), p.setCalls...)
}

func (p *fakePlatform) setCurrent(path string) {
	p.mu.Lock()
	p.current = path
	p.mu.Unlock()
}

// ---- fakeAfter ----

type fakeTimer struct {
	d  time.Duration
	ch chan time.Time
}

type fakeAfter struct {
	mu   sync.Mutex
	reqs []fakeTimer
}

func (f *fakeAfter) After(d time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	f.mu.Lock()
	f.reqs = append(f.reqs, fakeTimer{d: d, ch: ch})
	f.mu.Unlock()
	return ch
}

func (f *fakeAfter) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.reqs)
}

func (f *fakeAfter) at(i int) fakeTimer {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reqs[i]
}

func (f *fakeAfter) last() fakeTimer {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reqs[len(f.reqs)-1]
}

// ---- clock ----

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) Set(t time.Time) {
	c.mu.Lock()
	c.t = t
	c.mu.Unlock()
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// ---- testEnv ----

type testEnv struct {
	t      *testing.T
	dir    string
	st     *store.Store
	plat   *fakePlatform
	clock  *testClock
	after  *fakeAfter
	ctrl   *Controller
	mu     sync.Mutex
	events []Event
	notes  []Notice
}

func newEnv(t *testing.T) *testEnv {
	t.Helper()
	return newEnvPrep(t, nil)
}

// newEnvPrep 在调用 New 之前先用 prep 准备数据目录（如预置数据文件）。
func newEnvPrep(t *testing.T, prep func(dir string)) *testEnv {
	t.Helper()
	env := &testEnv{t: t, dir: t.TempDir()}
	if prep != nil {
		prep(env.dir)
	}
	env.st = store.New(env.dir)
	env.clock = &testClock{t: time.Date(2026, 12, 29, 10, 0, 0, 0, time.Local)}
	env.st.SetClock(env.clock.Now)
	env.after = &fakeAfter{}
	env.plat = newFakePlatform()
	ctrl, err := New(Options{
		Store:    env.st,
		Platform: env.plat,
		Now:      env.clock.Now,
		After:    env.after.After,
		Seed:     1,
		Sink:     env.onEvent,
		Notifier: env.onNotice,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	env.ctrl = ctrl
	t.Cleanup(func() { ctrl.Shutdown() })
	return env
}

func (e *testEnv) onEvent(ev Event) {
	e.mu.Lock()
	e.events = append(e.events, ev)
	e.mu.Unlock()
}

func (e *testEnv) onNotice(n Notice) {
	e.mu.Lock()
	e.notes = append(e.notes, n)
	e.mu.Unlock()
}

func (e *testEnv) snapshot() []Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]Event(nil), e.events...)
}

func (e *testEnv) noticeSnapshot() []Notice {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]Notice(nil), e.notes...)
}

// waitFor 轮询等待 cond(events) 为真；超时则测试失败并打印已收到的事件。
func (e *testEnv) waitFor(timeout time.Duration, what string, cond func(evs []Event) bool) []Event {
	e.t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		evs := e.snapshot()
		if cond(evs) {
			return evs
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("timed out waiting for %s; events=%s", what, describeEvents(evs))
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// waitCond 轮询等待任意条件。
func waitCond(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func eventsOf[T Event](evs []Event) []T {
	var out []T
	for _, ev := range evs {
		if v, ok := ev.(T); ok {
			out = append(out, v)
		}
	}
	return out
}

func describeEvents(evs []Event) string {
	var b bytes.Buffer
	for _, ev := range evs {
		switch v := ev.(type) {
		case FetchStarted:
			b.WriteString(" started(job=" + itoa(v.Job) + ")")
		case FetchProgress:
			b.WriteString(" progress(job=" + itoa(v.Job) + "," + v.Stage + ")")
		case FetchDone:
			b.WriteString(" done(job=" + itoa(v.Job) + "," + v.Wallpaper.Name + ")")
		case FetchFailed:
			b.WriteString(" failed(job=" + itoa(v.Job) + "," + errString(v.Err) + ")")
		case SubscriptionDone:
			b.WriteString(" subdone(" + string(v.Result.Op) + "," + v.Result.ID + "," + errString(v.Result.Err) + ")")
		case SourcesChanged:
			b.WriteString(" sourcesChanged")
		case SubscriptionsChanged:
			b.WriteString(" subsChanged")
		case SettingsChanged:
			b.WriteString(" settingsChanged")
		case FavoritesChanged:
			b.WriteString(" favoritesChanged")
		}
	}
	return "[" + b.String() + " ]"
}

func itoa(n uint64) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func errString(err error) string {
	if err == nil {
		return "<nil>"
	}
	if ce, ok := err.(*model.CodedError); ok {
		return ce.Code
	}
	return err.Error()
}

func codedCode(err error) string {
	if err == nil {
		return ""
	}
	if ce, ok := err.(*model.CodedError); ok {
		return ce.Code
	}
	return "?"
}

// ---- image helpers ----

func pngData(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 7), G: uint8(y * 5), B: 120, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// gifData 构造一张 w×h、两帧的动图 GIF：首帧纯红、次帧纯蓝。
func gifData(t *testing.T, w, h int) []byte {
	t.Helper()
	pal := color.Palette{color.RGBA{R: 255, A: 255}, color.RGBA{B: 255, A: 255}}
	first := image.NewPaletted(image.Rect(0, 0, w, h), pal)
	second := image.NewPaletted(image.Rect(0, 0, w, h), pal)
	for i := range second.Pix {
		second.Pix[i] = 1
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, &gif.GIF{
		Image: []*image.Paletted{first, second},
		Delay: []int{5, 5},
	}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// writeImage 在 dir 下写一张 PNG 图片并返回路径。
func writeImage(t *testing.T, dir, name string, w, h int) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, pngData(t, w, h), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// addLocal 通过控制器添加一条本地源并返回它。
func (e *testEnv) addLocal(name, rawURL string, method model.Method, jsonPath, group string) model.Source {
	e.t.Helper()
	src, err := e.ctrl.AddLocalSource(name, rawURL, method, jsonPath, group, false)
	if err != nil {
		e.t.Fatalf("AddLocalSource(%s): %v", name, err)
	}
	return src
}
