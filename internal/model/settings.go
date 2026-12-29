package model

import "time"

// 主题、语言、取图模式与通知级别的合法取值。
const (
	ThemeSystem = "system"
	ThemeDark   = "dark"
	ThemeLight  = "light"

	LangSystem = "system"
	LangZhCN   = "zh-CN"
	LangZhTW   = "zh-TW"
	LangEn     = "en"

	ModeSelected = "selected"
	ModeGroup    = "group"
	ModeAll      = "all"

	NotifyOff    = "off"
	NotifyErrors = "errors"
	NotifyAll    = "all"
)

// IntervalOption 是一档自动更换间隔。
type IntervalOption struct {
	Value string
	Dur   time.Duration
}

// Intervals 是设置页提供的 12 档间隔（顺序即界面顺序）。
var Intervals = []IntervalOption{
	{"30s", 30 * time.Second},
	{"1m", time.Minute},
	{"5m", 5 * time.Minute},
	{"10m", 10 * time.Minute},
	{"15m", 15 * time.Minute},
	{"30m", 30 * time.Minute},
	{"1h", time.Hour},
	{"2h", 2 * time.Hour},
	{"6h", 6 * time.Hour},
	{"12h", 12 * time.Hour},
	{"24h", 24 * time.Hour},
}

// DefaultInterval 是默认间隔。
const DefaultInterval = "2h"

// IntervalDuration 返回间隔值对应的时长；未知值返回 0。
func IntervalDuration(v string) time.Duration {
	for _, o := range Intervals {
		if o.Value == v {
			return o.Dur
		}
	}
	return 0
}

// IntervalValues 返回所有间隔值。
func IntervalValues() []string {
	out := make([]string, len(Intervals))
	for i, o := range Intervals {
		out[i] = o.Value
	}
	return out
}

// DefaultCacheCleanupDays 是默认缓存保留天数。
const DefaultCacheCleanupDays = 7

// Settings 是 settings.json 的内容。
// WallpaperDir / FavoritesDir 为空字符串时表示使用默认值（<数据目录>/wallpapers、<数据目录>/favorites）。
type Settings struct {
	SchemaVersion          int    `json:"schema_version"`
	Theme                  string `json:"theme"`
	Language               string `json:"language"`
	AutoEnable             bool   `json:"auto_enable"`
	Interval               string `json:"interval"`
	SourceMode             string `json:"source_mode"`
	SelectedGroup          string `json:"selected_group"`
	SelectedSourceID       string `json:"selected_source_id"`
	MinimizeOnStartup      bool   `json:"minimize_on_startup"`
	WallpaperDir           string `json:"wallpaper_dir"`
	FavoritesDir           string `json:"favorites_dir"`
	CacheCleanupDays       int    `json:"cache_cleanup_days"`
	ShowNSFW               bool   `json:"show_nsfw"`
	AutoChangeNotify       string `json:"auto_change_notify"`
	LastWallpaper          string `json:"last_wallpaper"`
	LastWallpaperName      string `json:"last_wallpaper_name"`
	LastWallpaperGroup     string `json:"last_wallpaper_group"`
	LastWallpaperDims      string `json:"last_wallpaper_dimensions"`
	LastWallpaperAnimation string `json:"last_wallpaper_animation"`
}

// DefaultSettings 返回全新安装时的默认设置。
func DefaultSettings() Settings {
	return Settings{
		SchemaVersion:    SchemaVersionV1,
		Theme:            ThemeSystem,
		Language:         LangSystem,
		AutoEnable:       false,
		Interval:         DefaultInterval,
		SourceMode:       ModeSelected,
		AutoChangeNotify: NotifyErrors,
		CacheCleanupDays: DefaultCacheCleanupDays,
	}
}

// Normalize 把非法或缺失的字段修正为合法默认值（不修改无法判断的路径类字段）。
func (s *Settings) Normalize() {
	if s.SchemaVersion <= 0 {
		s.SchemaVersion = SchemaVersionV1
	}
	switch s.Theme {
	case ThemeSystem, ThemeDark, ThemeLight:
	default:
		s.Theme = ThemeSystem
	}
	switch s.Language {
	case LangSystem, LangZhCN, LangZhTW, LangEn:
	default:
		s.Language = LangSystem
	}
	if IntervalDuration(s.Interval) <= 0 {
		s.Interval = DefaultInterval
	}
	switch s.SourceMode {
	case ModeSelected, ModeGroup, ModeAll:
	default:
		s.SourceMode = ModeSelected
	}
	switch s.AutoChangeNotify {
	case NotifyOff, NotifyErrors, NotifyAll:
	default:
		s.AutoChangeNotify = NotifyErrors
	}
	if s.CacheCleanupDays <= 0 {
		s.CacheCleanupDays = DefaultCacheCleanupDays
	}
}
