// Package store 负责数据目录下的 JSON 文件读写：UTF-8、2 空格缩进、原子写入、
// 损坏文件备份（*.bak-<时间>）并回退默认值。
package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
)

// 数据文件名。
const (
	FileSettings      = "settings.json"
	FileSources       = "sources.json"
	FileSubscriptions = "subscriptions.json"
	FileFavorites     = "favorites.json"
)

// Store 绑定一个数据目录。
type Store struct {
	dir string
	now func() time.Time
}

// New 创建绑定 dir 的 Store（不创建目录）。
func New(dir string) *Store {
	return &Store{dir: filepath.Clean(dir), now: time.Now}
}

// SetClock 注入时钟（测试用）。
func (s *Store) SetClock(now func() time.Time) {
	if now != nil {
		s.now = now
	}
}

// Dir 返回数据目录。
func (s *Store) Dir() string { return s.dir }

// LogDir 返回日志目录。
func (s *Store) LogDir() string { return filepath.Join(s.dir, "logs") }

// CacheDir 返回临时缓存目录。
func (s *Store) CacheDir() string { return filepath.Join(s.dir, "cache") }

// EnsureDirs 创建数据目录下的基础目录：根、cache、logs。
func (s *Store) EnsureDirs() error {
	for _, d := range []string{s.dir, s.CacheDir(), s.LogDir()} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return model.Err("dir_create_failed", d).WithFallback("create %s: %v", d, err)
		}
	}
	return nil
}

// EnsureDirWritable 确保目录可以被创建并写入一个临时文件。
func EnsureDirWritable(dir string) *model.CodedError {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return model.Err("dir_empty")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return model.Err("dir_create_failed", dir).WithFallback("create %s: %v", dir, err)
	}
	f, err := os.CreateTemp(dir, ".write-test-*")
	if err != nil {
		return model.Err("dir_not_writable", dir).WithFallback("write %s: %v", dir, err)
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return nil
}

// MarshalJSON 以 UTF-8、2 空格缩进、不转义 HTML 字符、末尾换行的方式序列化。
func MarshalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// WriteFileAtomic 写临时文件 → Sync → Close → 原子替换目标文件。
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return model.Err("write_failed", path).WithFallback("mkdir %s: %v", dir, err)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return model.Err("write_failed", path).WithFallback("temp %s: %v", path, err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return model.Err("write_failed", path).WithFallback("write %s: %v", path, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return model.Err("write_failed", path).WithFallback("sync %s: %v", path, err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return model.Err("write_failed", path).WithFallback("close %s: %v", path, err)
	}
	_ = os.Chmod(tmpName, perm)
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return model.Err("write_failed", path).WithFallback("rename %s: %v", path, err)
	}
	return nil
}

// loadJSON 读取 name 对应文件到 dst；文件不存在时调用 def 且无警告；
// 内容损坏时把原文件改名为 *.bak-<时间>，调用 def，并返回一条警告。
func (s *Store) loadJSON(name string, dst any, def func()) []*model.CodedError {
	path := filepath.Join(s.dir, name)
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			def()
			return nil
		}
		def()
		return []*model.CodedError{model.Err("store_read_failed", name).WithFallback("read %s: %v", path, err)}
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		// 空文件视为损坏。
		return []*model.CodedError{s.backupCorrupt(path, name, fmt.Errorf("empty file"))}
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		def()
		return []*model.CodedError{s.backupCorrupt(path, name, err)}
	}
	return nil
}

func (s *Store) backupCorrupt(path, name string, cause error) *model.CodedError {
	bak := path + ".bak-" + s.now().Format("20060102-150405")
	if err := os.Rename(path, bak); err != nil {
		return model.Err("store_corrupt", name).WithFallback("corrupt %s (%v); backup failed: %v", name, cause, err)
	}
	return model.Err("store_corrupt", name, bak).WithFallback("corrupt %s (%v); backed up to %s", name, cause, bak)
}

// LoadSettings 读取设置，缺失时返回默认值并规范化。
func (s *Store) LoadSettings() (model.Settings, []*model.CodedError) {
	var st model.Settings
	warns := s.loadJSON(FileSettings, &st, func() { st = model.DefaultSettings() })
	st.SchemaVersion = model.SchemaVersionV1
	st.Normalize()
	return st, warns
}

// SaveSettings 原子保存设置（自动规范 schema 版本）。
func (s *Store) SaveSettings(st model.Settings) error {
	st.SchemaVersion = model.SchemaVersionV1
	st.Normalize()
	data, err := MarshalJSON(st)
	if err != nil {
		return model.Err("write_failed", FileSettings).WithFallback("marshal settings: %v", err)
	}
	return WriteFileAtomic(filepath.Join(s.dir, FileSettings), data, 0o644)
}

func normalizeSource(src *model.Source) {
	src.ID = strings.TrimSpace(src.ID)
	src.Name = strings.TrimSpace(src.Name)
	src.URL = strings.TrimSpace(src.URL)
	src.JSONPath = strings.TrimSpace(src.JSONPath)
	src.Group = strings.TrimSpace(src.Group)
	if src.Group == "" {
		src.Group = model.DefaultGroup
	}
	if !model.ValidMethod(src.Method) {
		src.Method = model.MethodDirect
	}
	if src.Method != model.MethodJSON {
		src.JSONPath = ""
	}
	src.Origin = ""
	src.OriginName = ""
}

// LoadSources 读取本地自定义源。sources.json 是 JSON 数组。
func (s *Store) LoadSources() ([]model.Source, []*model.CodedError) {
	var list []model.Source
	warns := s.loadJSON(FileSources, &list, func() { list = []model.Source{} })
	if list == nil {
		list = []model.Source{}
	}
	for i := range list {
		normalizeSource(&list[i])
	}
	return list, warns
}

// SaveSources 原子保存本地自定义源（不修改传入切片中的元素）。
func (s *Store) SaveSources(list []model.Source) error {
	if list == nil {
		list = []model.Source{}
	}
	cp := make([]model.Source, len(list))
	for i := range list {
		cp[i] = list[i]
		cp[i].Origin = ""
		cp[i].OriginName = ""
	}
	data, err := MarshalJSON(cp)
	if err != nil {
		return model.Err("write_failed", FileSources).WithFallback("marshal sources: %v", err)
	}
	return WriteFileAtomic(filepath.Join(s.dir, FileSources), data, 0o644)
}

// LoadSubscriptions 读取订阅缓存。
func (s *Store) LoadSubscriptions() ([]model.Subscription, []*model.CodedError) {
	var list []model.Subscription
	warns := s.loadJSON(FileSubscriptions, &list, func() { list = []model.Subscription{} })
	if list == nil {
		list = []model.Subscription{}
	}
	for i := range list {
		if list[i].Enabled == nil {
			list[i].Enabled = map[string]bool{}
		}
		if list[i].Sources == nil {
			list[i].Sources = []model.PackSource{}
		}
	}
	return list, warns
}

// SaveSubscriptions 原子保存订阅缓存（不修改传入切片中的元素：HasUpdate 等运行期字段不落盘）。
func (s *Store) SaveSubscriptions(list []model.Subscription) error {
	if list == nil {
		list = []model.Subscription{}
	}
	cp := make([]model.Subscription, len(list))
	for i := range list {
		cp[i] = list[i]
		cp[i].HasUpdate = false
		if cp[i].Enabled == nil {
			cp[i].Enabled = map[string]bool{}
		}
		if cp[i].Sources == nil {
			cp[i].Sources = []model.PackSource{}
		}
	}
	data, err := MarshalJSON(cp)
	if err != nil {
		return model.Err("write_failed", FileSubscriptions).WithFallback("marshal subscriptions: %v", err)
	}
	return WriteFileAtomic(filepath.Join(s.dir, FileSubscriptions), data, 0o644)
}

// LoadFavorites 读取收藏索引。
func (s *Store) LoadFavorites() (model.Favorites, []*model.CodedError) {
	var fav model.Favorites
	warns := s.loadJSON(FileFavorites, &fav, func() { fav = model.DefaultFavorites() })
	fav.Normalize()
	return fav, warns
}

// SaveFavorites 原子保存收藏索引。
func (s *Store) SaveFavorites(fav model.Favorites) error {
	fav.Normalize()
	data, err := MarshalJSON(fav)
	if err != nil {
		return model.Err("write_failed", FileFavorites).WithFallback("marshal favorites: %v", err)
	}
	return WriteFileAtomic(filepath.Join(s.dir, FileFavorites), data, 0o644)
}

// readDirIfExists 读取目录项；目录不存在时返回 (nil, nil)。
// 路径存在但不是目录（例如被同名文件占用）时返回错误，而不是当作不存在。
func readDirIfExists(dir string) ([]os.DirEntry, error) {
	entries, err := os.ReadDir(dir)
	if err == nil {
		return entries, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		if info, serr := os.Stat(dir); serr == nil && !info.IsDir() {
			return nil, fmt.Errorf("%s is not a directory", dir)
		}
		return nil, nil
	}
	return nil, err
}

// CleanDir 删除 dir 下修改时间早于 cutoff 的文件，永不删除 keepAbs 中任一文件。
// 返回删除的文件数。目录不存在时返回 0。
func CleanDir(dir string, cutoff time.Time, keepAbs ...string) (int, error) {
	entries, err := readDirIfExists(dir)
	if err != nil {
		return 0, err
	}
	keep := normalizeKeepPaths(keepAbs)
	removed := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		full := filepath.Join(dir, e.Name())
		if isKeptPath(full, keep) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			if err := os.Remove(full); err == nil {
				removed++
			}
		}
	}
	return removed, nil
}

// ClearDir 删除 dir 下除 keepAbs 中任一文件以外的所有文件与子目录（用于"清理缓存"）。
func ClearDir(dir string, keepAbs ...string) (int, error) {
	entries, err := readDirIfExists(dir)
	if err != nil {
		return 0, err
	}
	keep := normalizeKeepPaths(keepAbs)
	removed := 0
	for _, e := range entries {
		full := filepath.Join(dir, e.Name())
		if isKeptPath(full, keep) {
			continue
		}
		if err := os.RemoveAll(full); err == nil {
			removed++
		}
	}
	return removed, nil
}

func normalizeKeepPaths(paths []string) map[string]bool {
	keep := make(map[string]bool, len(paths))
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		keep[strings.ToLower(filepath.Clean(p))] = true
	}
	return keep
}

func isKeptPath(full string, keep map[string]bool) bool {
	return len(keep) > 0 && keep[strings.ToLower(filepath.Clean(full))]
}
