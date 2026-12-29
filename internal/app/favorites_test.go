package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/X2ISPANDA/LittleBiDen/internal/platform"
	"github.com/X2ISPANDA/LittleBiDen/internal/store"
)

func TestFavoriteSourceLabel(t *testing.T) {
	cases := []struct {
		name, group, want string
	}{
		{"", "风景", "-"},
		{"   ", "Default", "-"},
		{"A", "", "A"},
		{"A", "Default", "A"},
		{"A", " 风景 ", "A · 风景"},
	}
	for _, c := range cases {
		if got := favoriteSourceLabel(Wallpaper{Name: c.name, Group: c.group}); got != c.want {
			t.Errorf("favoriteSourceLabel(%q, %q) = %q, want %q", c.name, c.group, got, c.want)
		}
	}
}

func TestFavoriteAddFromCurrentAndFolders(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl

	// 没有当前壁纸时不能收藏。
	if _, err := ctrl.AddFavoriteFromCurrent(""); codedCode(err) != "favorite_source_missing" {
		t.Errorf("no current err = %v", err)
	}
	if len(ctrl.Favorites().Root) != 0 {
		t.Errorf("failed add must not record anything")
	}

	// 设置当前壁纸（300×200 PNG），分组为风景 → 来源标签 "示例源 · 风景"。
	imgPath := writeImage(t, t.TempDir(), "wall.png", 300, 200)
	if err := ctrl.SetWallpaperFromFile(imgPath, WallpaperMeta{Name: "示例源", Group: "风景"}); err != nil {
		t.Fatalf("SetWallpaperFromFile: %v", err)
	}
	orig, err := os.ReadFile(imgPath)
	if err != nil {
		t.Fatal(err)
	}
	favDir := filepath.Join(env.dir, "favorites")
	ts := strconv.FormatInt(env.clock.Now().Unix(), 10)
	before := len(eventsOf[FavoritesChanged](env.snapshot()))

	// 收藏到根目录：复制文件、记录时间与来源。
	first, err := ctrl.AddFavoriteFromCurrent("")
	if err != nil {
		t.Fatalf("AddFavoriteFromCurrent: %v", err)
	}
	if first.File != ts+".png" || first.Name != ts+".png" || first.Added != "2026-12-29 10:00:00" || first.Source != "示例源 · 风景" {
		t.Errorf("first favorite = %+v", first)
	}
	copied, err := os.ReadFile(filepath.Join(favDir, first.File))
	if err != nil || !bytes.Equal(copied, orig) {
		t.Errorf("favorite copy wrong: err=%v len=%d want=%d", err, len(copied), len(orig))
	}
	if got := len(eventsOf[FavoritesChanged](env.snapshot())); got != before+1 {
		t.Errorf("FavoritesChanged count = %d, want %d", got, before+1)
	}

	// 同一秒再次收藏：文件名追加 -2。
	second, err := ctrl.AddFavoriteFromCurrent("")
	if err != nil {
		t.Fatalf("second AddFavoriteFromCurrent: %v", err)
	}
	if second.File != ts+"-2.png" || second.Name != ts+"-2.png" || second.Source != "示例源 · 风景" {
		t.Errorf("second favorite = %+v", second)
	}
	disk, warns := store.New(env.dir).LoadFavorites()
	if len(warns) != 0 || len(disk.Root) != 2 || disk.Root[0].File != first.File || disk.Root[1].File != second.File || disk.Root[1].Source != "示例源 · 风景" {
		t.Errorf("persisted favorites = %+v warns=%v", disk, warns)
	}

	// 新建文件夹校验。
	if _, err := ctrl.CreateFavoriteFolder("", "  "); codedCode(err) != "folder_name_empty" {
		t.Errorf("empty folder name err = %v", err)
	}
	if _, err := ctrl.CreateFavoriteFolder("", "a/b"); codedCode(err) != "folder_name_invalid" {
		t.Errorf("slash folder name err = %v", err)
	}
	if _, err := ctrl.CreateFavoriteFolder("", ".."); codedCode(err) != "folder_name_invalid" {
		t.Errorf("dotdot folder name err = %v", err)
	}
	if _, err := ctrl.CreateFavoriteFolder("", "bad:name"); codedCode(err) != "folder_name_invalid" {
		t.Errorf("colon folder name err = %v", err)
	}
	if _, err := ctrl.CreateFavoriteFolder("不存在", "子"); codedCode(err) != "folder_not_found" {
		t.Errorf("missing parent err = %v", err)
	}

	full, err := ctrl.CreateFavoriteFolder("", " 自然 ")
	if err != nil || full != "自然" {
		t.Fatalf("CreateFavoriteFolder 自然 = %q, %v", full, err)
	}
	if _, err := ctrl.CreateFavoriteFolder("", "自然"); codedCode(err) != "folder_exists" {
		t.Errorf("dup folder err = %v", err)
	}
	sub, err := ctrl.CreateFavoriteFolder("自然", "夏季")
	if err != nil || sub != "自然/夏季" {
		t.Fatalf("CreateFavoriteFolder 自然/夏季 = %q, %v", sub, err)
	}
	if _, err := ctrl.CreateFavoriteFolder("自然/夏季", "高温"); err != nil {
		t.Fatalf("CreateFavoriteFolder nested: %v", err)
	}
	for _, rel := range []string{"自然", "自然/夏季", "自然/夏季/高温"} {
		info, err := os.Stat(filepath.Join(favDir, filepath.FromSlash(rel)))
		if err != nil || !info.IsDir() {
			t.Errorf("folder dir %s missing: %v", rel, err)
		}
	}

	// 收藏到子文件夹：记录带文件夹前缀的相对路径。
	inFolder, err := ctrl.AddFavoriteFromCurrent("自然/夏季")
	if err != nil {
		t.Fatalf("AddFavoriteFromCurrent(folder): %v", err)
	}
	if inFolder.File != "自然/夏季/"+ts+".png" || inFolder.Name != ts+".png" || inFolder.Source != "示例源 · 风景" {
		t.Errorf("folder favorite = %+v", inFolder)
	}
	if data, err := os.ReadFile(filepath.Join(favDir, "自然", "夏季", ts+".png")); err != nil || !bytes.Equal(data, orig) {
		t.Errorf("folder favorite copy wrong: err=%v", err)
	}
	if _, err := ctrl.AddFavoriteFromCurrent("不存在"); codedCode(err) != "folder_not_found" {
		t.Errorf("missing folder err = %v", err)
	}
	if _, err := ctrl.AddFavoriteFromCurrent("../evil"); codedCode(err) != "folder_name_invalid" {
		t.Errorf("traversal folder err = %v", err)
	}

	// 重新加载后文件夹与记录完整。
	disk, _ = store.New(env.dir).LoadFavorites()
	if len(disk.Folders["自然"]) != 0 || len(disk.Folders["自然/夏季"]) != 1 || disk.Folders["自然/夏季"][0].File != inFolder.File {
		t.Errorf("persisted folders wrong: %+v", disk.Folders)
	}
	if _, ok := disk.Folders["自然/夏季/高温"]; !ok {
		t.Errorf("nested folder missing after reload: %+v", disk.Folders)
	}
}

func TestFavoriteSetWallpaperRemoveAndDelete(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl
	favDir := filepath.Join(env.dir, "favorites")

	imgPath := writeImage(t, t.TempDir(), "w.png", 300, 200)
	if err := ctrl.SetWallpaperFromFile(imgPath, WallpaperMeta{Name: "源A"}); err != nil {
		t.Fatalf("SetWallpaperFromFile: %v", err)
	}
	rootFav, err := ctrl.AddFavoriteFromCurrent("")
	if err != nil {
		t.Fatal(err)
	}
	if rootFav.Source != "源A" {
		t.Errorf("root favorite source = %q, want 源A (Default group hidden)", rootFav.Source)
	}
	secondRoot, err := ctrl.AddFavoriteFromCurrent("")
	if err != nil {
		t.Fatal(err)
	}
	if firstRoot := rootFav.File; secondRoot.File == firstRoot || secondRoot.File != strings.TrimSuffix(firstRoot, ".png")+"-2.png" {
		t.Errorf("same-second root favorites = %q, %q", firstRoot, secondRoot.File)
	}
	if _, err := ctrl.CreateFavoriteFolder("", "自然"); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.CreateFavoriteFolder("自然", "夏季"); err != nil {
		t.Fatal(err)
	}
	childFav, err := ctrl.AddFavoriteFromCurrent("自然/夏季")
	if err != nil {
		t.Fatal(err)
	}
	parentFav, err := ctrl.AddFavoriteFromCurrent("自然")
	if err != nil {
		t.Fatal(err)
	}

	// --- 设为壁纸 ---
	target := filepath.Join(favDir, filepath.FromSlash(childFav.File))
	beforeDone := len(eventsOf[FetchDone](env.snapshot()))
	if err := ctrl.SetFavoriteAsWallpaper("自然/夏季", childFav.File); err != nil {
		t.Fatalf("SetFavoriteAsWallpaper: %v", err)
	}
	dones := eventsOf[FetchDone](env.snapshot())
	if len(dones) != beforeDone+1 {
		t.Fatalf("FetchDone count = %d, want %d", len(dones), beforeDone+1)
	}
	done := dones[len(dones)-1]
	if done.Job != 0 || done.Reason != ReasonManual || done.Wallpaper.Path != target || done.Wallpaper.Name != "源A" ||
		done.Wallpaper.Width != 300 || done.Wallpaper.Height != 200 || done.Wallpaper.Thumb == nil || done.Wallpaper.Style.Style != platform.StyleStretch {
		t.Errorf("favorite FetchDone = %+v", done)
	}
	cur, ok := ctrl.CurrentWallpaper()
	if !ok || cur.Path != target || cur.Name != "源A" {
		t.Errorf("current after favorite = %+v ok=%v", cur, ok)
	}
	calls := env.plat.calls()
	if len(calls) != 2 || calls[1].path != target || calls[1].w != 300 || calls[1].h != 200 {
		t.Errorf("platform calls = %+v", calls)
	}
	sv := ctrl.Settings()
	if sv.LastWallpaper != target || sv.LastWallpaperName != "源A" || sv.LastWallpaperGroup != "" || sv.LastWallpaperDims != "300×200" {
		t.Errorf("persisted last wallpaper = %+v", sv)
	}

	// 记录不存在 / 不在该文件夹 / 文件被删。
	if err := ctrl.SetFavoriteAsWallpaper("", "missing.png"); codedCode(err) != "favorite_not_found" {
		t.Errorf("missing entry err = %v", err)
	}
	if err := ctrl.SetFavoriteAsWallpaper("自然", childFav.File); codedCode(err) != "favorite_not_found" {
		t.Errorf("entry in wrong folder err = %v", err)
	}
	if err := ctrl.SetFavoriteAsWallpaper("不存在", childFav.File); codedCode(err) != "favorite_not_found" {
		t.Errorf("missing folder err = %v", err)
	}
	if err := ctrl.SetFavoriteAsWallpaper("", "../x.png"); codedCode(err) != "favorite_path_invalid" {
		t.Errorf("traversal err = %v", err)
	}
	childAbs := filepath.Join(favDir, filepath.FromSlash(childFav.File))
	if err := os.Remove(childAbs); err != nil {
		t.Fatal(err)
	}
	if err := ctrl.SetFavoriteAsWallpaper("自然/夏季", childFav.File); codedCode(err) != "favorite_file_missing" {
		t.Errorf("missing file err = %v", err)
	}
	// 恢复该文件，供后续文件夹删除检查。
	if err := store.WriteFileAtomic(childAbs, mustRead(t, imgPath), 0o644); err != nil {
		t.Fatal(err)
	}

	// --- 删除收藏项 ---
	if err := ctrl.RemoveFavorites("", nil); err != nil {
		t.Errorf("RemoveFavorites(nil) = %v", err)
	}
	if err := ctrl.RemoveFavorites("", []string{"../evil"}); codedCode(err) != "favorite_path_invalid" {
		t.Errorf("remove traversal err = %v", err)
	}
	if err := ctrl.RemoveFavorites("不存在", []string{rootFav.File}); codedCode(err) != "folder_not_found" {
		t.Errorf("remove missing folder err = %v", err)
	}
	before := len(eventsOf[FavoritesChanged](env.snapshot()))
	rootAbs := filepath.Join(favDir, rootFav.File)
	if err := ctrl.RemoveFavorites("", []string{rootFav.File}); err != nil {
		t.Fatalf("RemoveFavorites: %v", err)
	}
	if len(eventsOf[FavoritesChanged](env.snapshot())) != before+1 {
		t.Errorf("RemoveFavorites must emit FavoritesChanged once")
	}
	if _, err := os.Stat(rootAbs); !os.IsNotExist(err) {
		t.Errorf("removed favorite file still exists: %v", err)
	}
	favs := ctrl.Favorites()
	if len(favs.Root) != 1 || favs.Root[0].File != secondRoot.File {
		t.Errorf("root after remove = %+v, want only %q", favs.Root, secondRoot.File)
	}
	if len(favs.Folders["自然"]) != 1 || len(favs.Folders["自然/夏季"]) != 1 {
		t.Errorf("remove from root must not touch folders: %+v", favs.Folders)
	}
	// 再次删除同一项：无操作、不发事件。
	before = len(eventsOf[FavoritesChanged](env.snapshot()))
	if err := ctrl.RemoveFavorites("", []string{rootFav.File}); err != nil {
		t.Errorf("second remove = %v", err)
	}
	if len(eventsOf[FavoritesChanged](env.snapshot())) != before {
		t.Errorf("no-op remove must not emit FavoritesChanged")
	}

	// 文件夹内删除单项。
	parentAbs := filepath.Join(favDir, filepath.FromSlash(parentFav.File))
	if err := ctrl.RemoveFavorites("自然", []string{parentFav.File}); err != nil {
		t.Fatalf("RemoveFavorites(folder): %v", err)
	}
	if _, err := os.Stat(parentAbs); !os.IsNotExist(err) {
		t.Errorf("removed folder favorite file still exists: %v", err)
	}
	if len(ctrl.Favorites().Folders["自然"]) != 0 || len(ctrl.Favorites().Folders["自然/夏季"]) != 1 {
		t.Errorf("folders after remove = %+v", ctrl.Favorites().Folders)
	}

	// --- 删除文件夹（含子文件夹与文件） ---
	if err := ctrl.DeleteFavoriteFolder(""); codedCode(err) != "folder_not_found" {
		t.Errorf("delete root err = %v", err)
	}
	if err := ctrl.DeleteFavoriteFolder("不存在"); codedCode(err) != "folder_not_found" {
		t.Errorf("delete missing folder err = %v", err)
	}
	before = len(eventsOf[FavoritesChanged](env.snapshot()))
	if err := ctrl.DeleteFavoriteFolder("自然"); err != nil {
		t.Fatalf("DeleteFavoriteFolder: %v", err)
	}
	if len(eventsOf[FavoritesChanged](env.snapshot())) != before+1 {
		t.Errorf("DeleteFavoriteFolder must emit FavoritesChanged once")
	}
	favs = ctrl.Favorites()
	if _, ok := favs.Folders["自然"]; ok {
		t.Errorf("folder 自然 still recorded")
	}
	if _, ok := favs.Folders["自然/夏季"]; ok {
		t.Errorf("child folder 自然/夏季 still recorded")
	}
	if _, ok := favs.Folders["自然/夏季/高温"]; ok {
		t.Errorf("grandchild folder still recorded")
	}
	if _, err := os.Stat(filepath.Join(favDir, "自然")); !os.IsNotExist(err) {
		t.Errorf("folder dir still exists: %v", err)
	}
	disk, warns := store.New(env.dir).LoadFavorites()
	if len(warns) != 0 || len(disk.Root) != 1 || len(disk.Folders) != 0 {
		t.Errorf("persisted favorites after delete = %+v warns=%v", disk, warns)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
