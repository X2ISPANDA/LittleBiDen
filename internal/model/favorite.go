package model

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Favorite 是一条收藏记录。File 为相对收藏目录的路径（根下为 "<文件名>"，文件夹内为 "<文件夹>/<文件名>"）。
type Favorite struct {
	File   string `json:"file"`
	Name   string `json:"name"`
	Added  string `json:"added"`
	Source string `json:"source"`
}

// Favorites 是 favorites.json 的内容。
type Favorites struct {
	SchemaVersion int                   `json:"schema_version"`
	Root          []Favorite            `json:"root"`
	Folders       map[string][]Favorite `json:"folders"`
}

// DefaultFavorites 返回空的收藏集合。
func DefaultFavorites() Favorites {
	return Favorites{SchemaVersion: SchemaVersionV1, Root: []Favorite{}, Folders: map[string][]Favorite{}}
}

// Normalize 保证集合非空且字段合法。
func (f *Favorites) Normalize() {
	if f.SchemaVersion <= 0 {
		f.SchemaVersion = SchemaVersionV1
	}
	if f.Root == nil {
		f.Root = []Favorite{}
	}
	if f.Folders == nil {
		f.Folders = map[string][]Favorite{}
	}
	for k, v := range f.Folders {
		if v == nil {
			f.Folders[k] = []Favorite{}
		}
		_ = k
	}
}

// FolderPath 规范化文件夹相对路径（"/" 分隔，去掉多余斜杠与首尾空白）。
func FolderPath(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	p = strings.Trim(p, "/")
	if p == "" {
		return ""
	}
	parts := strings.Split(p, "/")
	out := parts[:0]
	for _, s := range parts {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		out = append(out, s)
	}
	return strings.Join(out, "/")
}

// FolderDisplay 返回文件夹路径的显示文本；根目录返回空字符串。
func FolderDisplay(p string) string { return FolderPath(p) }

// ValidateFolderName 校验单个文件夹名：非空、≤60 字符、不含路径分隔符与 Windows 非法字符、不是 . 或 ..。
func ValidateFolderName(name string) *CodedError {
	name = strings.TrimSpace(name)
	if name == "" {
		return Err("folder_name_empty")
	}
	if len([]rune(name)) > 60 {
		return Err("folder_name_too_long")
	}
	if name == "." || name == ".." {
		return Err("folder_name_invalid")
	}
	if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return Err("folder_name_invalid")
	}
	for _, r := range name {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return Err("folder_name_invalid")
		}
		if r < 0x20 {
			return Err("folder_name_invalid")
		}
	}
	return nil
}

// ValidateFolderPath 校验一个已存在的（或待创建的）相对文件夹路径的每一段。
func ValidateFolderPath(p string) *CodedError {
	p = FolderPath(p)
	if p == "" {
		return nil
	}
	for _, seg := range strings.Split(p, "/") {
		if err := ValidateFolderName(seg); err != nil {
			return err
		}
	}
	return nil
}

// FavoriteRelPath 校验收藏项的相对文件路径（不含 ..、绝对路径、盘符），返回规范化后的路径。
func FavoriteRelPath(rel string) (string, *CodedError) {
	r := strings.ReplaceAll(strings.TrimSpace(rel), "\\", "/")
	r = strings.Trim(r, "/")
	if r == "" {
		return "", Err("favorite_path_invalid")
	}
	if strings.Contains(r, ":") {
		return "", Err("favorite_path_invalid")
	}
	for _, seg := range strings.Split(r, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", Err("favorite_path_invalid")
		}
	}
	return r, nil
}

// WallpaperDir 返回实际使用的壁纸缓存目录。
func WallpaperDir(s Settings, dataDir string) string {
	if strings.TrimSpace(s.WallpaperDir) != "" {
		return filepath.Clean(s.WallpaperDir)
	}
	return filepath.Join(dataDir, "wallpapers")
}

// FavoritesDir 返回实际使用的收藏目录。
func FavoritesDir(s Settings, dataDir string) string {
	if strings.TrimSpace(s.FavoritesDir) != "" {
		return filepath.Clean(s.FavoritesDir)
	}
	return filepath.Join(dataDir, "favorites")
}

// FormatDims 返回 "宽×高" 文本。
func FormatDims(w, h int) string {
	return fmt.Sprintf("%d×%d", w, h)
}
