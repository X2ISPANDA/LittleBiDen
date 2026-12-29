package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/X2ISPANDA/LittleBiDen/internal/imagex"
	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/X2ISPANDA/LittleBiDen/internal/platform"
	"github.com/X2ISPANDA/LittleBiDen/internal/store"
	"github.com/vivaui/viva/gfx"
)

// WallpaperMeta 是从本地文件设为壁纸时的来源信息（收藏项等）。
type WallpaperMeta struct {
	Name      string
	Group     string
	SourceKey string
}

// FetchNow 按设置中的取图方式（当前选中源 / 指定分组随机 / 全部随机）发起一次取图。
func (c *Controller) FetchNow() {
	c.startJob(ReasonManual, c.selectByModeLocked)
}

// FetchFromSource 从指定源（源 Key）发起一次取图（手动原因）。
func (c *Controller) FetchFromSource(key string) {
	c.startJob(ReasonManual, func() (model.Source, error) { return c.selectByKeyLocked(key) })
}

// FetchRandom 从全部已启用源中随机取一条并取图；reason 为 ReasonTray 时结果总会以通知反馈。
func (c *Controller) FetchRandom(reason Reason) {
	c.startJob(reason, c.selectRandomLocked)
}

// selectByModeLocked 按当前设置选择源；调用方必须持有 c.mu。
func (c *Controller) selectByModeLocked() (model.Source, error) {
	sw := c.settings
	all := c.mergedLocked(sw)
	if len(all) == 0 {
		return model.Source{}, model.Err("no_sources")
	}
	switch sw.SourceMode {
	case model.ModeGroup:
		g := strings.TrimSpace(sw.SelectedGroup)
		if g == "" {
			return model.Source{}, model.Err("group_not_selected")
		}
		cands := make([]model.Source, 0, len(all))
		for _, s := range all {
			if s.Enabled && (sw.ShowNSFW || !s.NSFW) && s.Group == g {
				cands = append(cands, s)
			}
		}
		if len(cands) == 0 {
			return model.Source{}, model.Err("no_source_in_group", g)
		}
		return cands[c.rng.Intn(len(cands))], nil
	case model.ModeAll:
		return c.selectRandomLocked()
	default: // ModeSelected
		id := strings.TrimSpace(sw.SelectedSourceID)
		if id == "" {
			return model.Source{}, model.Err("no_source_selected")
		}
		return c.selectByKeyLocked(id)
	}
}

// selectByKeyLocked 按 Key 找到源并校验其可见、可用；调用方必须持有 c.mu。
func (c *Controller) selectByKeyLocked(key string) (model.Source, error) {
	sw := c.settings
	key = strings.TrimSpace(key)
	if key == "" {
		return model.Source{}, model.Err("no_source_selected")
	}
	for _, s := range c.mergedLocked(sw) {
		if s.Key() != key {
			continue
		}
		if !sw.ShowNSFW && s.NSFW {
			return model.Source{}, model.Err("nsfw_hidden")
		}
		if !s.Enabled {
			return model.Source{}, model.Err("source_disabled", s.Name)
		}
		return s, nil
	}
	return model.Source{}, model.Err("no_source_selected")
}

// selectRandomLocked 从全部已启用且可见的源中随机选一条；调用方必须持有 c.mu。
func (c *Controller) selectRandomLocked() (model.Source, error) {
	sw := c.settings
	all := c.mergedLocked(sw)
	if len(all) == 0 {
		return model.Source{}, model.Err("no_sources")
	}
	cands := make([]model.Source, 0, len(all))
	for _, s := range all {
		if s.Enabled && (sw.ShowNSFW || !s.NSFW) {
			cands = append(cands, s)
		}
	}
	if len(cands) == 0 {
		return model.Source{}, model.Err("no_enabled_source")
	}
	return cands[c.rng.Intn(len(cands))], nil
}

// startJob 选择源并启动一次取图任务：取消旧任务、分配新任务号、发出 FetchStarted。
// 选择源失败时不打断正在进行的任务，只发出 Job=0 的 FetchFailed。
func (c *Controller) startJob(reason Reason, selectFn func() (model.Source, error)) {
	c.emitMu.Lock()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		c.emitMu.Unlock()
		return
	}
	src, selErr := selectFn()
	if selErr != nil {
		sink := c.sink
		c.mu.Unlock()
		if sink != nil {
			sink(FetchFailed{Job: 0, Err: selErr, Reason: reason})
		}
		c.emitMu.Unlock()
		c.afterFetch(reason, Wallpaper{}, selErr)
		return
	}
	c.jobSeq++
	job := c.jobSeq
	if c.jobCancel != nil {
		c.jobCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.jobCancel = cancel
	c.jobRunning = true
	c.jobReason = reason
	sink := c.sink
	c.mu.Unlock()
	if sink != nil {
		sink(FetchStarted{Job: job, Reason: reason})
	}
	c.emitMu.Unlock()
	go c.runPipeline(ctx, job, src, reason)
}

// runPipeline 执行取图流水线并把最终结果交付给界面。
func (c *Controller) runPipeline(ctx context.Context, job uint64, src model.Source, reason Reason) {
	wp, err := c.pipeline(ctx, job, src, reason)
	c.finishJob(job, wp, err, reason)
}

// progress 发送进度事件；任务已过期或已关闭时返回 false。
func (c *Controller) progress(job uint64, stage string, fraction float64, reason Reason) bool {
	return c.emitJob(job, FetchProgress{Job: job, Stage: stage, Fraction: fraction, Reason: reason})
}

// needsStaticTranscode 报告图片格式在设为桌面壁纸前是否需要转为静态 JPEG：
// WebP 不保证所有系统都能直接用作壁纸；GIF 等动图会被 Windows 桌面壁纸停在
// 首帧（或显示异常），而系统壁纸本身不支持播放动画，因此统一取首帧编码为 JPEG，
// 作为静态壁纸（也是动态壁纸层不可用或应用退出后的回退）。多帧 GIF 另由动态壁纸层播放。
func needsStaticTranscode(format string) bool {
	return format == "webp" || format == "gif"
}

// decodeAnimatedGIF 把数据解码为多帧 GIF 动画；不是 GIF、解码失败或只有一帧时返回 nil。
func (c *Controller) decodeAnimatedGIF(data []byte, format string) *imagex.Animation {
	if format != "gif" {
		return nil
	}
	anim, err := imagex.DecodeGIFAnimation(data)
	if err != nil {
		c.logf("decode gif animation: %v", err)
		return nil
	}
	if len(anim.Frames) <= 1 {
		return nil
	}
	return anim
}

// pipeline 依次完成：解析源地址 → 下载图片 → 读取尺寸并生成预览 → 设置桌面壁纸。
func (c *Controller) pipeline(ctx context.Context, job uint64, src model.Source, reason Reason) (Wallpaper, error) {
	canceled := model.Err("canceled")

	if !c.progress(job, StageResolve, 0.05, reason) {
		return Wallpaper{}, canceled
	}
	imgURL, err := c.fetcher.Resolve(ctx, src)
	if err != nil {
		return Wallpaper{}, err
	}
	if !c.progress(job, StageDownload, 0.35, reason) {
		return Wallpaper{}, canceled
	}
	dl, err := c.fetcher.Download(ctx, imgURL)
	if err != nil {
		return Wallpaper{}, err
	}
	if !c.progress(job, StagePrepare, 0.65, reason) {
		return Wallpaper{}, canceled
	}
	info, err := imagex.Probe(dl.Data)
	if err != nil {
		return Wallpaper{}, err
	}
	thumb, err := imagex.Thumbnail(dl.Data, imagex.DefaultMaxEdge)
	if err != nil {
		return Wallpaper{}, err
	}

	// WebP 不保证能被 Windows 桌面壁纸直接使用（部分系统缺少 WebP 扩展），
	// GIF 会被 Windows 桌面壁纸停在首帧；两者在保存前都取首帧转为 JPEG。
	// 多帧 GIF 同时保留原始动图文件，由桌面动态壁纸层播放。
	format := imagex.DetectFormat(dl.Data, dl.ContentType)
	anim := c.decodeAnimatedGIF(dl.Data, format)
	data := dl.Data
	if needsStaticTranscode(format) {
		jpg, jerr := imagex.ToJPEG(dl.Data)
		if jerr != nil {
			return Wallpaper{}, jerr
		}
		data = jpg
		format = "jpeg"
	}

	// 保存为持久文件（壁纸缓存目录）。
	c.mu.Lock()
	dir := model.WallpaperDir(c.settings, c.st.Dir())
	showNSFW := c.settings.ShowNSFW
	c.mu.Unlock()
	if !showNSFW && src.NSFW {
		// 任务排队期间用户关闭了"显示 NSFW 源"。
		return Wallpaper{}, model.Err("nsfw_hidden")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Wallpaper{}, model.Err("dir_create_failed", dir).WithFallback("%v", err)
	}
	ext := imagex.Ext(format)
	path := uniqueWallpaperPath(dir, c.now(), ext)
	if err := store.WriteFileAtomic(path, data, 0o644); err != nil {
		return Wallpaper{}, err
	}
	animPath := ""
	if anim != nil {
		animPath = uniqueWallpaperPath(dir, c.now(), ".gif")
		if werr := store.WriteFileAtomic(animPath, dl.Data, 0o644); werr != nil {
			c.logf("save animated wallpaper: %v", werr)
			anim = nil
			animPath = ""
		}
	}

	if !c.progress(job, StageApply, 0.85, reason) {
		_ = os.Remove(path)
		if animPath != "" {
			_ = os.Remove(animPath)
		}
		return Wallpaper{}, canceled
	}
	dec, err := c.plat.SetWallpaper(path, info.Width, info.Height)
	if err != nil {
		_ = os.Remove(path)
		if animPath != "" {
			_ = os.Remove(animPath)
		}
		return Wallpaper{}, err
	}
	activeAnim := ""
	if anim != nil {
		if perr := c.plat.PlayAnimatedWallpaper(anim); perr != nil {
			c.logf("play animated wallpaper: %v", perr)
			c.plat.StopAnimatedWallpaper()
			if animPath != "" {
				_ = os.Remove(animPath)
			}
		} else {
			activeAnim = animPath
		}
	} else {
		c.plat.StopAnimatedWallpaper()
	}
	wp := Wallpaper{
		Path:          path,
		AnimationPath: activeAnim,
		Name:          src.Name,
		Group:         src.Group,
		Width:         info.Width,
		Height:        info.Height,
		Style:         dec,
		Thumb:         thumb,
		SourceKey:     src.Key(),
		Reason:        reason,
	}
	if err := c.commitWallpaper(wp); err != nil {
		return Wallpaper{}, err
	}
	c.progress(job, StageApply, 1, reason)
	return wp, nil
}

// uniqueWallpaperPath 生成壁纸目录下不重名的文件名：wallpaper-YYYYMMDD-HHMMSS.<ext>，冲突时追加 -2、-3…
func uniqueWallpaperPath(dir string, t time.Time, ext string) string {
	base := "wallpaper-" + t.Format("20060102-150405")
	p := filepath.Join(dir, base+ext)
	if !fileExists(p) {
		return p
	}
	for i := 2; i < 1000; i++ {
		p = filepath.Join(dir, fmt.Sprintf("%s-%d%s", base, i, ext))
		if !fileExists(p) {
			return p
		}
	}
	return filepath.Join(dir, fmt.Sprintf("%s-%d%s", base, t.Nanosecond(), ext))
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

// commitWallpaper 把 wp 记为"上一次壁纸"并持久化到 settings.json。
func (c *Controller) commitWallpaper(wp Wallpaper) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.settings.LastWallpaper = wp.Path
	c.settings.LastWallpaperName = wp.Name
	c.settings.LastWallpaperGroup = wp.Group
	c.settings.LastWallpaperDims = model.FormatDims(wp.Width, wp.Height)
	c.settings.LastWallpaperAnimation = wp.AnimationPath
	w := wp
	c.current = &w
	return c.st.SaveSettings(c.settings)
}

// finishJob 结束最新任务并发送 FetchDone / FetchFailed；过期任务的结果被静默丢弃。
func (c *Controller) finishJob(job uint64, wp Wallpaper, err error, reason Reason) {
	c.emitMu.Lock()
	c.mu.Lock()
	if c.closed || c.jobSeq != job {
		c.mu.Unlock()
		c.emitMu.Unlock()
		return
	}
	c.jobRunning = false
	c.jobCancel = nil
	sink := c.sink
	c.mu.Unlock()
	if err != nil {
		if sink != nil {
			sink(FetchFailed{Job: job, Err: err, Reason: reason})
		}
	} else {
		if sink != nil {
			sink(FetchDone{Job: job, Wallpaper: wp, Reason: reason})
		}
	}
	c.emitMu.Unlock()
	if errors.Is(err, context.Canceled) {
		// 主动取消（退出等）不通知。
		return
	}
	c.afterFetch(reason, wp, err)
}

// afterFetch 按触发原因与"自动更换通知"设置决定是否发出系统通知。
func (c *Controller) afterFetch(reason Reason, wp Wallpaper, err error) {
	if reason == ReasonManual {
		return
	}
	c.mu.Lock()
	mode := c.settings.AutoChangeNotify
	notifier := c.notifier
	closed := c.closed
	c.mu.Unlock()
	if closed || notifier == nil {
		return
	}
	notify := false
	switch reason {
	case ReasonTray:
		notify = true
	case ReasonScheduled:
		switch mode {
		case model.NotifyAll:
			notify = true
		case model.NotifyErrors:
			notify = err != nil
		default:
			notify = false
		}
	}
	if !notify {
		return
	}
	notifier(Notice{Success: err == nil, Reason: reason, Wallpaper: wp, Err: err})
}

// UseCurrentWallpaperAsync 读取 Windows 当前桌面壁纸文件，设为"上一次壁纸"并生成预览。
// 成功时发出 FetchDone（Wallpaper.IsCurrent=true）；找不到时发出 FetchFailed（no_current_wallpaper）。
func (c *Controller) UseCurrentWallpaperAsync() {
	c.emitMu.Lock()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		c.emitMu.Unlock()
		return
	}
	c.jobSeq++
	job := c.jobSeq
	if c.jobCancel != nil {
		c.jobCancel()
	}
	c.jobCancel = nil
	c.jobRunning = true
	sink := c.sink
	c.mu.Unlock()
	if sink != nil {
		sink(FetchStarted{Job: job, Reason: ReasonManual})
	}
	c.emitMu.Unlock()
	go func() {
		wp, err := c.loadCurrentWallpaper()
		c.finishJob(job, wp, err, ReasonManual)
	}()
}

func (c *Controller) loadCurrentWallpaper() (Wallpaper, error) {
	p, ok := c.plat.CurrentWallpaper()
	if !ok || strings.TrimSpace(p) == "" {
		return Wallpaper{}, model.Err("no_current_wallpaper")
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return Wallpaper{}, model.Err("no_current_wallpaper")
	}
	info, err := imagex.Probe(data)
	if err != nil {
		return Wallpaper{}, err
	}
	thumb, err := imagex.Thumbnail(data, imagex.DefaultMaxEdge)
	if err != nil {
		return Wallpaper{}, err
	}
	wp := Wallpaper{
		Path:          p,
		AnimationPath: "",
		Width:         info.Width,
		Height:        info.Height,
		Thumb:         thumb,
		IsCurrent:     true,
		Reason:        ReasonManual,
	}
	// 若当前桌面壁纸就是我们上次设置的静态回退图，保留正在播放的动态壁纸层。
	c.mu.Lock()
	lastPath := c.settings.LastWallpaper
	lastAnim := strings.TrimSpace(c.settings.LastWallpaperAnimation)
	c.mu.Unlock()
	if lastAnim != "" && sameWallpaperPath(p, lastPath) && fileExists(lastAnim) {
		wp.AnimationPath = lastAnim
	} else {
		c.plat.StopAnimatedWallpaper()
	}
	if err := c.commitWallpaper(wp); err != nil {
		return Wallpaper{}, err
	}
	return wp, nil
}

// SetWallpaperFromFile 把本地文件设为桌面壁纸并更新"上一次壁纸"（收藏"设为壁纸"使用）。
// 同步执行并发出 FetchDone（Job=0，不影响进行中的取图任务）。
func (c *Controller) SetWallpaperFromFile(path string, meta WallpaperMeta) error {
	path = strings.TrimSpace(path)
	if path == "" || !fileExists(path) {
		return model.Err("file_not_found", filepath.Base(path))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return model.Err("file_not_found", filepath.Base(path)).WithFallback("%v", err)
	}
	info, err := imagex.Probe(data)
	if err != nil {
		return err
	}
	thumb, err := imagex.Thumbnail(data, imagex.DefaultMaxEdge)
	if err != nil {
		return err
	}
	// GIF/WebP 不能直接可靠地作为 Windows 桌面壁纸（GIF 会停在首帧）：先取首帧
	// 转为 JPEG 写入壁纸目录，再设置转码后的文件；收藏里的原文件保持不变。
	// 多帧 GIF 另由动态壁纸层播放原动图。
	format := imagex.DetectFormat(data, "")
	anim := c.decodeAnimatedGIF(data, format)
	wallpaperPath := path
	if needsStaticTranscode(format) {
		jpg, jerr := imagex.ToJPEG(data)
		if jerr != nil {
			return jerr
		}
		c.mu.Lock()
		dir := model.WallpaperDir(c.settings, c.st.Dir())
		c.mu.Unlock()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return model.Err("dir_create_failed", dir).WithFallback("%v", err)
		}
		wallpaperPath = uniqueWallpaperPath(dir, c.now(), imagex.Ext("jpeg"))
		if err := store.WriteFileAtomic(wallpaperPath, jpg, 0o644); err != nil {
			return err
		}
	}
	dec, err := c.plat.SetWallpaper(wallpaperPath, info.Width, info.Height)
	if err != nil {
		if wallpaperPath != path {
			_ = os.Remove(wallpaperPath)
		}
		return err
	}
	activeAnim := ""
	if anim != nil {
		if perr := c.plat.PlayAnimatedWallpaper(anim); perr != nil {
			c.logf("play animated wallpaper: %v", perr)
			c.plat.StopAnimatedWallpaper()
		} else {
			activeAnim = path
		}
	} else {
		c.plat.StopAnimatedWallpaper()
	}
	wp := Wallpaper{
		Path:          wallpaperPath,
		AnimationPath: activeAnim,
		Name:          meta.Name,
		Group:         meta.Group,
		Width:         info.Width,
		Height:        info.Height,
		Style:         dec,
		Thumb:         thumb,
		SourceKey:     meta.SourceKey,
		Reason:        ReasonManual,
	}
	if err := c.commitWallpaper(wp); err != nil {
		return err
	}
	c.emit(FetchDone{Job: 0, Wallpaper: wp, Reason: ReasonManual})
	return nil
}

// LoadLastPreview 为"上一次壁纸"生成（或返回已缓存的）缩略图；失败或没有上一次壁纸时返回 nil。
func (c *Controller) LoadLastPreview(maxEdge int) *gfx.Bitmap {
	c.mu.Lock()
	if c.current == nil {
		c.mu.Unlock()
		return nil
	}
	p := c.current.Path
	if c.current.Thumb != nil {
		t := c.current.Thumb
		c.mu.Unlock()
		return t
	}
	c.mu.Unlock()
	data, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	thumb, err := imagex.Thumbnail(data, maxEdge)
	if err != nil {
		return nil
	}
	c.mu.Lock()
	if c.current != nil && c.current.Path == p {
		c.current.Thumb = thumb
	}
	c.mu.Unlock()
	return thumb
}

// StyleName 返回样式标识对应的界面文案 key（style.fill / style.tile / style.stretch）。
func StyleKey(style string) string {
	switch style {
	case platform.StyleFill:
		return "style.fill"
	case platform.StyleTile:
		return "style.tile"
	case platform.StyleStretch:
		return "style.stretch"
	default:
		return ""
	}
}
