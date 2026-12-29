// Package app 是小壁登的核心控制器：持有模型状态（设置、本地源、订阅、收藏、上次壁纸），
// 执行取图流水线、自动更换调度、订阅刷新、收藏与导出等后台工作，并通过事件把结果交给界面层。
//
// 并发约定：
//   - 所有模型状态由 c.mu 保护，任何方法都不会在持有 c.mu 时调用 Sink / Notifier；
//   - 取图事件带递增的任务号 Job，只有最新任务的事件会被送出（旧任务被取消后其迟到结果被丢弃）；
//   - Sink 由控制器串行调用（持有内部的串行锁），Sink 内不要同步调用控制器方法——
//     界面层应通过 Delivery.Post 把事件转到窗口线程再处理。
package app

import (
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/X2ISPANDA/LittleBiDen/internal/imagex"
	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/X2ISPANDA/LittleBiDen/internal/platform"
	"github.com/X2ISPANDA/LittleBiDen/internal/source"
	"github.com/X2ISPANDA/LittleBiDen/internal/store"
	"github.com/vivaui/viva/gfx"
)

// Reason 说明一次取图/换壁纸是由什么触发的。
type Reason string

const (
	ReasonManual    Reason = "manual"    // 主页按钮、使用当前壁纸、收藏设为壁纸
	ReasonScheduled Reason = "scheduled" // 自动更换定时触发
	ReasonTray      Reason = "tray"      // 托盘"立即换一张"
)

// 取图进度阶段。
const (
	StageResolve  = "resolve"  // 解析源地址
	StageDownload = "download" // 下载图片
	StagePrepare  = "prepare"  // 读取尺寸并生成预览
	StageApply    = "apply"    // 设置桌面壁纸
)

// Wallpaper 描述"上一次壁纸"（当前预览）的完整信息。
type Wallpaper struct {
	Path          string
	AnimationPath string // 正在播放的动态壁纸源 GIF 路径；空表示静态壁纸
	Name          string // 来源名；空表示来源未知（如"使用当前壁纸"）
	Group         string // 来源分组
	Width         int
	Height        int
	Style         platform.StyleDecision
	Thumb         *gfx.Bitmap // 预览缩略图（可能为 nil）
	SourceKey     string      // 源的 Key；未知为空
	Reason        Reason
	IsCurrent     bool // 来自"使用当前壁纸"
}

// Event 是控制器发给界面层的事件（均为值类型）。
type Event interface{ isEvent() }

// FetchStarted 表示一次取图任务开始（界面进入加载态）。
type FetchStarted struct {
	Job    uint64
	Reason Reason
}

func (FetchStarted) isEvent() {}

// FetchProgress 是取图进度（Fraction 0..1）。
type FetchProgress struct {
	Job      uint64
	Stage    string
	Fraction float64
	Reason   Reason
}

func (FetchProgress) isEvent() {}

// FetchDone 表示取图成功且已设置桌面壁纸（或收藏/当前壁纸已载入）。
type FetchDone struct {
	Job       uint64
	Wallpaper Wallpaper
	Reason    Reason
}

func (FetchDone) isEvent() {}

// FetchFailed 表示取图失败；Job 为 0 表示尚未开始任务就失败（如未选择源）。
type FetchFailed struct {
	Job    uint64
	Err    error
	Reason Reason
}

func (FetchFailed) isEvent() {}

// SourcesChanged 表示源列表发生变化（新增/编辑/删除/启停/复制）。
type SourcesChanged struct{}

func (SourcesChanged) isEvent() {}

// SubscriptionsChanged 表示订阅列表或其中源发生变化（不含刷新完成，刷新完成用 SubscriptionDone）。
type SubscriptionsChanged struct{}

func (SubscriptionsChanged) isEvent() {}

// SettingsChanged 表示设置已保存（界面应重新读取 Settings()）。
type SettingsChanged struct{}

func (SettingsChanged) isEvent() {}

// FavoritesChanged 表示收藏集合或收藏文件发生变化。
type FavoritesChanged struct{}

func (FavoritesChanged) isEvent() {}

// Notice 是需要以系统通知反馈给用户的结果（自动更换/托盘立即换一张）。
type Notice struct {
	Success   bool
	Reason    Reason
	Wallpaper Wallpaper
	Err       error
}

// Notifier 由 main 注入，把 Notice 转成系统通知；可为 nil。
type Notifier func(Notice)

// Options 是构造 Controller 的依赖。Store 与 Platform 必填。
type Options struct {
	Store    *store.Store
	Platform platform.Controller
	Fetcher  *source.Fetcher // 为 nil 时使用 source.NewFetcher()
	Now      func() time.Time
	After    func(time.Duration) <-chan time.Time // 调度器计时（测试可注入）
	Seed     int64                                // 随机数种子；0 表示用当前时间
	Logf     func(format string, args ...any)
	Sink     func(Event) // 可随后用 SetSink 替换
	Notifier Notifier    // 可随后用 SetNotifier 替换
}

// Controller 是应用核心控制器；可被多个 goroutine 并发调用。
type Controller struct {
	mu     sync.Mutex
	emitMu sync.Mutex // 串行化事件发送，保证任务切换与事件顺序一致

	st      *store.Store
	plat    platform.Controller
	fetcher *source.Fetcher
	now     func() time.Time
	after   func(time.Duration) <-chan time.Time
	rng     *rand.Rand
	logf    func(format string, args ...any)

	settings  model.Settings
	local     []model.Source
	subs      []model.Subscription
	favorites model.Favorites
	current   *Wallpaper
	loadWarns []*model.CodedError
	sink      func(Event)
	notifier  Notifier
	closed    bool

	jobSeq     uint64
	jobRunning bool
	jobCancel  func()
	jobReason  Reason

	sched *scheduler
}

// New 加载数据目录并初始化控制器；数据文件缺失或损坏回退后会把默认值写回磁盘。
func New(opts Options) (*Controller, error) {
	if opts.Store == nil || opts.Platform == nil {
		return nil, errors.New("app: Options.Store and Options.Platform are required")
	}
	c := &Controller{
		st:       opts.Store,
		plat:     opts.Platform,
		fetcher:  opts.Fetcher,
		now:      opts.Now,
		after:    opts.After,
		sink:     opts.Sink,
		notifier: opts.Notifier,
		logf:     opts.Logf,
	}
	if c.fetcher == nil {
		c.fetcher = source.NewFetcher()
	}
	if c.now == nil {
		c.now = time.Now
	}
	if c.after == nil {
		c.after = time.After
	}
	if c.logf == nil {
		c.logf = func(string, ...any) {}
	}
	seed := opts.Seed
	if seed == 0 {
		seed = c.now().UnixNano()
	}
	c.rng = rand.New(rand.NewSource(seed))

	if err := c.st.EnsureDirs(); err != nil {
		return nil, err
	}
	sw, w1 := c.st.LoadSettings()
	ls, w2 := c.st.LoadSources()
	subs, w3 := c.st.LoadSubscriptions()
	fav, w4 := c.st.LoadFavorites()
	c.settings = sw
	c.local = ls
	c.subs = subs
	c.favorites = fav
	for _, list := range [][]*model.CodedError{w1, w2, w3, w4} {
		c.loadWarns = append(c.loadWarns, list...)
	}
	for _, w := range c.loadWarns {
		c.logf("data warning: %v", w)
	}
	// 首次启动（文件缺失）或损坏回退后：把默认值落盘。
	if err := c.st.SaveSettings(c.settings); err != nil {
		c.logf("save default settings: %v", err)
	}
	if err := c.st.SaveSources(c.local); err != nil {
		c.logf("save default sources: %v", err)
	}
	if err := c.st.SaveSubscriptions(c.subs); err != nil {
		c.logf("save default subscriptions: %v", err)
	}
	if err := c.st.SaveFavorites(c.favorites); err != nil {
		c.logf("save default favorites: %v", err)
	}
	// 启动恢复：上一次壁纸文件仍存在时载入其信息（缩略图随后由 LoadLastPreview 生成）。
	if p := strings.TrimSpace(c.settings.LastWallpaper); p != "" {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			w, h := ParseDims(c.settings.LastWallpaperDims)
			c.current = &Wallpaper{
				Path:   p,
				Name:   c.settings.LastWallpaperName,
				Group:  c.settings.LastWallpaperGroup,
				Width:  w,
				Height: h,
			}
		}
	}
	c.restoreAnimatedWallpaper()
	c.sched = newScheduler(c.after, c.scheduledTick)
	c.applySchedule()
	c.cleanupOldCache()
	return c, nil
}

// restoreAnimatedWallpaper 在启动时恢复上次的动态壁纸：重新解码 GIF 并让平台层开始播放。
// 动画文件缺失或已不是多帧 GIF 时清除记录；平台播放失败时保留记录以便下次重试。
func (c *Controller) restoreAnimatedWallpaper() {
	animPath := strings.TrimSpace(c.settings.LastWallpaperAnimation)
	if c.current == nil {
		if animPath != "" {
			c.settings.LastWallpaperAnimation = ""
			if err := c.st.SaveSettings(c.settings); err != nil {
				c.logf("save settings: %v", err)
			}
		}
		return
	}
	if animPath == "" {
		return
	}
	data, err := os.ReadFile(animPath)
	if err != nil {
		c.logf("restore animated wallpaper: %v", err)
		c.clearAnimationRecordLocked()
		return
	}
	anim, err := imagex.DecodeGIFAnimation(data)
	if err != nil || len(anim.Frames) <= 1 {
		if err != nil {
			c.logf("restore animated wallpaper: %v", err)
		}
		c.clearAnimationRecordLocked()
		return
	}
	if err := c.plat.PlayAnimatedWallpaper(anim); err != nil {
		c.logf("restore animated wallpaper: %v", err)
		return
	}
	c.current.AnimationPath = animPath
}

// clearAnimationRecordLocked 清除 settings 中的动态壁纸记录并落盘（New 期间单线程调用）。
func (c *Controller) clearAnimationRecordLocked() {
	c.settings.LastWallpaperAnimation = ""
	if err := c.st.SaveSettings(c.settings); err != nil {
		c.logf("save settings: %v", err)
	}
}

// sameWallpaperPath 判断两个路径是否指向同一文件路径（Windows 不区分大小写）。
func sameWallpaperPath(a, b string) bool {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if a == "" || b == "" {
		return false
	}
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

// ParseDims 解析 "宽×高" 文本；非法返回 0, 0。
func ParseDims(s string) (int, int) {
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == '×' || r == 'x' || r == 'X' || r == '*' })
	if len(parts) != 2 {
		return 0, 0
	}
	w, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	h, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || w < 0 || h < 0 {
		return 0, 0
	}
	return w, h
}

// SetSink 替换事件接收函数（应在开始取图前设置）。
func (c *Controller) SetSink(fn func(Event)) {
	c.mu.Lock()
	c.sink = fn
	c.mu.Unlock()
}

// SetNotifier 替换系统通知回调。
func (c *Controller) SetNotifier(fn Notifier) {
	c.mu.Lock()
	c.notifier = fn
	c.mu.Unlock()
}

// Warnings 返回启动加载数据时产生的警告（损坏备份等），供界面首次提示。
func (c *Controller) Warnings() []*model.CodedError {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]*model.CodedError(nil), c.loadWarns...)
}

// DataDir 返回数据目录。
func (c *Controller) DataDir() string { return c.st.Dir() }

// LogDir 返回日志目录。
func (c *Controller) LogDir() string { return c.st.LogDir() }

// CacheDir 返回临时缓存目录。
func (c *Controller) CacheDir() string { return c.st.CacheDir() }

// Settings 返回当前设置的副本。
func (c *Controller) Settings() model.Settings {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.settings
}

// LocalSources 返回本地自定义源（"我的源"）的副本。
func (c *Controller) LocalSources() []model.Source {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]model.Source(nil), c.local...)
}

// Sources 返回合并视图：本地自定义源在前，其后按订阅顺序列出各订阅的源（带 Origin/OriginName 与本地启用状态）。
func (c *Controller) Sources() []model.Source {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.mergedLocked(c.settings)
}

func (c *Controller) mergedLocked(sw model.Settings) []model.Source {
	total := len(c.local)
	for _, sub := range c.subs {
		total += len(sub.Sources)
	}
	out := make([]model.Source, 0, total)
	for _, s := range c.local {
		out = append(out, s)
	}
	for _, sub := range c.subs {
		for _, ps := range sub.Sources {
			out = append(out, model.Source{
				ID:          ps.ID,
				Name:        ps.Name,
				URL:         ps.URL,
				Method:      ps.Method,
				JSONPath:    ps.JSONPath,
				Group:       ps.Group,
				Tags:        ps.Tags,
				NSFW:        ps.NSFW,
				Enabled:     sub.SourceEnabled(ps.ID),
				Origin:      sub.ID,
				OriginName:  sub.Name,
				Description: ps.Description,
			})
		}
	}
	return out
}

// Subscriptions 返回订阅列表的深拷贝。
func (c *Controller) Subscriptions() []model.Subscription {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]model.Subscription, len(c.subs))
	for i := range c.subs {
		out[i] = cloneSubscription(c.subs[i])
	}
	return out
}

func cloneSubscription(s model.Subscription) model.Subscription {
	out := s
	out.Enabled = make(map[string]bool, len(s.Enabled))
	for k, v := range s.Enabled {
		out.Enabled[k] = v
	}
	out.Sources = append([]model.PackSource(nil), s.Sources...)
	out.Warnings = append([]model.Issue(nil), s.Warnings...)
	out.LastErrArgs = append([]string(nil), s.LastErrArgs...)
	return out
}

// Favorites 返回收藏集合的深拷贝。
func (c *Controller) Favorites() model.Favorites {
	c.mu.Lock()
	defer c.mu.Unlock()
	return cloneFavorites(c.favorites)
}

func cloneFavorites(f model.Favorites) model.Favorites {
	out := model.Favorites{
		SchemaVersion: f.SchemaVersion,
		Root:          append([]model.Favorite(nil), f.Root...),
		Folders:       make(map[string][]model.Favorite, len(f.Folders)),
	}
	if out.Root == nil {
		out.Root = []model.Favorite{}
	}
	for k, v := range f.Folders {
		out.Folders[k] = append([]model.Favorite(nil), v...)
		if out.Folders[k] == nil {
			out.Folders[k] = []model.Favorite{}
		}
	}
	return out
}

// CurrentWallpaper 返回"上一次壁纸"的信息；没有时 ok=false。
func (c *Controller) CurrentWallpaper() (Wallpaper, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.current == nil {
		return Wallpaper{}, false
	}
	return *c.current, true
}

// JobRunning 报告当前是否有取图任务在进行。
func (c *Controller) JobRunning() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.jobRunning
}

// emit 串行发送事件（关闭后丢弃）。
func (c *Controller) emit(ev Event) {
	c.emitMu.Lock()
	defer c.emitMu.Unlock()
	c.mu.Lock()
	closed := c.closed
	sink := c.sink
	c.mu.Unlock()
	if closed || sink == nil {
		return
	}
	sink(ev)
}

// emitJob 仅当 job 仍是当前最新任务时发送进度事件；返回是否送出。
func (c *Controller) emitJob(job uint64, ev Event) bool {
	c.emitMu.Lock()
	defer c.emitMu.Unlock()
	c.mu.Lock()
	ok := !c.closed && c.jobSeq == job
	sink := c.sink
	c.mu.Unlock()
	if !ok || sink == nil {
		return false
	}
	sink(ev)
	return true
}

// UpdateSettings 在副本上执行 mutate 并保存；校验/保存失败时不改动当前设置。
// 保存成功后按需重排自动更换计时并发出 SettingsChanged。
func (c *Controller) UpdateSettings(mutate func(*model.Settings) error) error {
	c.mu.Lock()
	old := c.settings
	next := old
	if err := mutate(&next); err != nil {
		c.mu.Unlock()
		return err
	}
	next.SchemaVersion = model.SchemaVersionV1
	next.Normalize()
	c.settings = next
	if err := c.st.SaveSettings(c.settings); err != nil {
		c.settings = old
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()
	c.applySchedule()
	c.emit(SettingsChanged{})
	return nil
}

// ResetSettings 恢复默认设置（保留"上一次壁纸"记录，不影响源、订阅与收藏）。
func (c *Controller) ResetSettings() error {
	c.mu.Lock()
	old := c.settings
	next := model.DefaultSettings()
	next.LastWallpaper = old.LastWallpaper
	next.LastWallpaperName = old.LastWallpaperName
	next.LastWallpaperGroup = old.LastWallpaperGroup
	next.LastWallpaperDims = old.LastWallpaperDims
	next.LastWallpaperAnimation = old.LastWallpaperAnimation
	c.settings = next
	if err := c.st.SaveSettings(c.settings); err != nil {
		c.settings = old
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()
	c.applySchedule()
	c.emit(SettingsChanged{})
	return nil
}

// CleanCache 清理临时缓存目录与壁纸缓存目录中除当前壁纸外的全部文件，返回删除的条目数。
func (c *Controller) CleanCache() (int, error) {
	c.mu.Lock()
	wpDir := model.WallpaperDir(c.settings, c.st.Dir())
	var keep []string
	if c.current != nil {
		keep = []string{c.current.Path, c.current.AnimationPath}
	}
	cacheDir := c.st.CacheDir()
	c.mu.Unlock()
	total := 0
	n, err := store.ClearDir(cacheDir, "")
	total += n
	if err != nil {
		return total, model.Err("clean_failed", err.Error()).WithFallback("%v", err)
	}
	n, err = store.ClearDir(wpDir, keep...)
	total += n
	if err != nil {
		return total, model.Err("clean_failed", err.Error()).WithFallback("%v", err)
	}
	// 重建目录，保证后续写入可用。
	_ = os.MkdirAll(cacheDir, 0o755)
	_ = os.MkdirAll(wpDir, 0o755)
	return total, nil
}

// cleanupOldCache 按"缓存保留天数"清理壁纸目录与缓存目录中的旧文件（永不删除当前壁纸）。
func (c *Controller) cleanupOldCache() {
	c.mu.Lock()
	days := c.settings.CacheCleanupDays
	if days <= 0 {
		days = model.DefaultCacheCleanupDays
	}
	wpDir := model.WallpaperDir(c.settings, c.st.Dir())
	var keep []string
	if c.current != nil {
		keep = []string{c.current.Path, c.current.AnimationPath}
	}
	cacheDir := c.st.CacheDir()
	c.mu.Unlock()
	cutoff := c.now().Add(-time.Duration(days) * 24 * time.Hour)
	if n, err := store.CleanDir(wpDir, cutoff, keep...); err != nil {
		c.logf("clean old wallpapers: %v", err)
	} else if n > 0 {
		c.logf("cleaned %d old wallpaper file(s)", n)
	}
	if _, err := store.CleanDir(cacheDir, cutoff, ""); err != nil {
		c.logf("clean cache: %v", err)
	}
}

// applySchedule 根据当前设置启动或停止自动更换计时。
func (c *Controller) applySchedule() {
	c.mu.Lock()
	on := c.settings.AutoEnable
	d := model.IntervalDuration(c.settings.Interval)
	sched := c.sched
	closed := c.closed
	c.mu.Unlock()
	if sched == nil || closed {
		return
	}
	if on && d > 0 {
		sched.Start(d)
	} else {
		sched.Stop()
	}
}

// scheduledTick 由调度器在到点时调用：若上一次取图尚未结束则跳过本次。
func (c *Controller) scheduledTick() {
	c.mu.Lock()
	running := c.jobRunning
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return
	}
	if running {
		c.logf("scheduled change skipped: previous fetch is still running")
		return
	}
	c.startJob(ReasonScheduled, c.selectByModeLocked)
}

// Shutdown 停止计时、取消进行中的任务；此后不再发出任何事件，所有取图调用被忽略。
func (c *Controller) Shutdown() {
	c.emitMu.Lock()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		c.emitMu.Unlock()
		return
	}
	c.closed = true
	cancel := c.jobCancel
	c.jobCancel = nil
	c.jobRunning = false
	sched := c.sched
	c.mu.Unlock()
	c.emitMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if sched != nil {
		sched.Stop()
	}
	c.plat.StopAnimatedWallpaper()
}
