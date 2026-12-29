package app

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/X2ISPANDA/LittleBiDen/internal/imagex"
	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/X2ISPANDA/LittleBiDen/internal/store"
)

const favTimeLayout = "2006-01-02 15:04:05"

// favoritesDirLocked 返回当前生效的收藏根目录。
func (c *Controller) favoritesDirLocked() string {
	return model.FavoritesDir(c.settings, c.st.Dir())
}

// favoriteSourceLabel 组合收藏项的来源描述：未知返回 "-"。
func favoriteSourceLabel(wp Wallpaper) string {
	name := strings.TrimSpace(wp.Name)
	group := strings.TrimSpace(wp.Group)
	if name == "" {
		return "-"
	}
	if group != "" && group != model.DefaultGroup {
		return name + " · " + group
	}
	return name
}

// favoriteExt 取图片文件的扩展名（优先按内容识别，退化用原文件扩展名，再退化 ".img"）。
func favoriteExt(data []byte, srcPath string) string {
	if f := imagex.DetectFormat(data, ""); f != "" {
		return imagex.Ext(f)
	}
	if ext := strings.ToLower(filepath.Ext(srcPath)); ext != "" && len(ext) <= 6 {
		return ext
	}
	return ".img"
}

// uniqueFavoriteFile 在 dir 下生成不重名的时间戳文件名：<unix>.<ext>，同秒重复时追加 -2、-3…
func uniqueFavoriteFile(dir string, t time.Time, ext string) string {
	base := strconv.FormatInt(t.Unix(), 10)
	name := base + ext
	if !fileExists(filepath.Join(dir, name)) {
		return name
	}
	for i := 2; i < 1000; i++ {
		name = base + "-" + strconv.Itoa(i) + ext
		if !fileExists(filepath.Join(dir, name)) {
			return name
		}
	}
	return base + "-" + strconv.FormatInt(t.UnixNano(), 10) + ext
}

// AddFavoriteFromCurrent 把"上一次壁纸"复制到收藏目录（根目录或指定文件夹）并记录；返回新增的收藏项。
// folder 为空表示根目录；非空时必须是已存在的收藏文件夹。
func (c *Controller) AddFavoriteFromCurrent(folder string) (model.Favorite, error) {
	folder = model.FolderPath(folder)
	if err := model.ValidateFolderPath(folder); err != nil {
		return model.Favorite{}, err
	}
	c.mu.Lock()
	wp := Wallpaper{}
	hasCur := false
	if c.current != nil {
		wp = *c.current
		hasCur = true
	}
	if folder != "" {
		if _, ok := c.favorites.Folders[folder]; !ok {
			c.mu.Unlock()
			return model.Favorite{}, model.Err("folder_not_found")
		}
	}
	favDir := c.favoritesDirLocked()
	c.mu.Unlock()

	if !hasCur || strings.TrimSpace(wp.Path) == "" {
		return model.Favorite{}, model.Err("favorite_source_missing")
	}
	srcPath := wp.Path
	// 动态壁纸收藏原始 GIF（保留动画），而不是桌面静态回退的 JPEG 首帧。
	if ap := strings.TrimSpace(wp.AnimationPath); ap != "" && fileExists(ap) {
		srcPath = ap
	}
	if !fileExists(srcPath) {
		return model.Favorite{}, model.Err("favorite_source_missing")
	}
	data, err := os.ReadFile(srcPath)
	if err != nil {
		return model.Favorite{}, model.Err("favorite_source_missing").WithFallback("%v", err)
	}
	destDir := favDir
	if folder != "" {
		destDir = filepath.Join(favDir, filepath.FromSlash(folder))
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return model.Favorite{}, model.Err("mkdir_failed", destDir).WithFallback("%v", err)
	}
	now := c.now()
	ext := favoriteExt(data, srcPath)
	fileName := uniqueFavoriteFile(destDir, now, ext)
	destPath := filepath.Join(destDir, fileName)
	if err := store.WriteFileAtomic(destPath, data, 0o644); err != nil {
		return model.Favorite{}, model.Err("copy_failed", fileName).WithFallback("%v", err)
	}
	rel := fileName
	if folder != "" {
		rel = folder + "/" + fileName
	}
	fav := model.Favorite{
		File:   rel,
		Name:   fileName,
		Added:  now.Format(favTimeLayout),
		Source: favoriteSourceLabel(wp),
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	next := cloneFavorites(c.favorites)
	if folder == "" {
		next.Root = append(next.Root, fav)
	} else {
		next.Folders[folder] = append(next.Folders[folder], fav)
	}
	old := c.favorites
	c.favorites = next
	if err := c.st.SaveFavorites(c.favorites); err != nil {
		c.favorites = old
		_ = os.Remove(destPath)
		return model.Favorite{}, err
	}
	c.emitLocked(FavoritesChanged{})
	return fav, nil
}

// RemoveFavorites 删除指定文件夹（""=根目录）下的若干收藏项：删除记录并删除收藏目录中的副本文件。
// files 为收藏项记录的 File 字段（含文件夹前缀的相对路径）。
func (c *Controller) RemoveFavorites(folder string, files []string) error {
	folder = model.FolderPath(folder)
	if err := model.ValidateFolderPath(folder); err != nil {
		return err
	}
	drop := make(map[string]bool, len(files))
	for _, f := range files {
		rel, cerr := model.FavoriteRelPath(f)
		if cerr != nil {
			return cerr
		}
		drop[rel] = true
	}
	if len(drop) == 0 {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	favDir := c.favoritesDirLocked()
	next := cloneFavorites(c.favorites)
	var removed []string
	if folder == "" {
		kept := make([]model.Favorite, 0, len(next.Root))
		for _, it := range next.Root {
			if drop[it.File] {
				removed = append(removed, it.File)
				continue
			}
			kept = append(kept, it)
		}
		next.Root = kept
	} else {
		list, ok := next.Folders[folder]
		if !ok {
			return model.Err("folder_not_found")
		}
		kept := make([]model.Favorite, 0, len(list))
		for _, it := range list {
			if drop[it.File] {
				removed = append(removed, it.File)
				continue
			}
			kept = append(kept, it)
		}
		next.Folders[folder] = kept
	}
	if len(removed) == 0 {
		return nil
	}
	old := c.favorites
	c.favorites = next
	if err := c.st.SaveFavorites(c.favorites); err != nil {
		c.favorites = old
		return err
	}
	for _, rel := range removed {
		if _, cerr := model.FavoriteRelPath(rel); cerr != nil {
			continue
		}
		p := filepath.Join(favDir, filepath.FromSlash(rel))
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			c.logf("remove favorite file %s: %v", rel, err)
		}
	}
	c.emitLocked(FavoritesChanged{})
	return nil
}

// CreateFavoriteFolder 在 parent（""=根）下新建收藏文件夹，返回完整相对路径（如 "自然/夏季"）。
func (c *Controller) CreateFavoriteFolder(parent, name string) (string, error) {
	name = strings.TrimSpace(name)
	if cerr := model.ValidateFolderName(name); cerr != nil {
		return "", cerr
	}
	parent = model.FolderPath(parent)
	if cerr := model.ValidateFolderPath(parent); cerr != nil {
		return "", cerr
	}
	full := name
	if parent != "" {
		full = parent + "/" + name
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if parent != "" {
		if _, ok := c.favorites.Folders[parent]; !ok {
			return "", model.Err("folder_not_found")
		}
	}
	if _, exists := c.favorites.Folders[full]; exists {
		return "", model.Err("folder_exists")
	}
	favDir := c.favoritesDirLocked()
	dirPath := filepath.Join(favDir, filepath.FromSlash(full))
	if err := os.MkdirAll(dirPath, 0o755); err != nil {
		return "", model.Err("mkdir_failed", full).WithFallback("%v", err)
	}
	old := c.favorites
	next := cloneFavorites(c.favorites)
	next.Folders[full] = []model.Favorite{}
	c.favorites = next
	if err := c.st.SaveFavorites(c.favorites); err != nil {
		c.favorites = old
		return "", err
	}
	c.emitLocked(FavoritesChanged{})
	return full, nil
}

// DeleteFavoriteFolder 删除一个收藏文件夹及其全部子文件夹，连带删除其中的副本文件与记录。
func (c *Controller) DeleteFavoriteFolder(folder string) error {
	folder = model.FolderPath(folder)
	if folder == "" {
		return model.Err("folder_not_found")
	}
	if cerr := model.ValidateFolderPath(folder); cerr != nil {
		return cerr
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.favorites.Folders[folder]; !ok {
		return model.Err("folder_not_found")
	}
	old := c.favorites
	next := cloneFavorites(c.favorites)
	prefix := folder + "/"
	for k := range next.Folders {
		if k == folder || strings.HasPrefix(k, prefix) {
			delete(next.Folders, k)
		}
	}
	c.favorites = next
	if err := c.st.SaveFavorites(c.favorites); err != nil {
		c.favorites = old
		return err
	}
	favDir := c.favoritesDirLocked()
	dirPath := filepath.Join(favDir, filepath.FromSlash(folder))
	if err := os.RemoveAll(dirPath); err != nil {
		c.logf("remove favorite folder %s: %v", folder, err)
		c.emitLocked(FavoritesChanged{})
		return model.Err("delete_failed", folder).WithFallback("%v", err)
	}
	c.emitLocked(FavoritesChanged{})
	return nil
}

// SetFavoriteAsWallpaper 把收藏文件夹（""=根）中的某个文件设为桌面壁纸并更新"上一次壁纸"。
func (c *Controller) SetFavoriteAsWallpaper(folder, file string) error {
	folder = model.FolderPath(folder)
	if cerr := model.ValidateFolderPath(folder); cerr != nil {
		return cerr
	}
	rel, cerr := model.FavoriteRelPath(file)
	if cerr != nil {
		return cerr
	}
	c.mu.Lock()
	var list []model.Favorite
	if folder == "" {
		list = c.favorites.Root
	} else {
		list = c.favorites.Folders[folder]
	}
	var entry *model.Favorite
	for i := range list {
		if list[i].File == rel {
			cp := list[i]
			entry = &cp
			break
		}
	}
	favDir := c.favoritesDirLocked()
	c.mu.Unlock()
	if entry == nil {
		return model.Err("favorite_not_found")
	}
	abs := filepath.Join(favDir, filepath.FromSlash(rel))
	if !fileExists(abs) {
		return model.Err("favorite_file_missing")
	}
	name := strings.TrimSpace(entry.Source)
	if name == "" || name == "-" {
		name = entry.Name
	}
	return c.SetWallpaperFromFile(abs, WallpaperMeta{Name: name})
}
