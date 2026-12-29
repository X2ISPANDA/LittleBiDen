package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
)

func fixedClock(t time.Time) func() time.Time { return func() time.Time { return t } }

func TestMissingFilesReturnDefaultsWithoutWarnings(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if err := s.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}
	for _, d := range []string{dir, s.CacheDir(), s.LogDir()} {
		if info, err := os.Stat(d); err != nil || !info.IsDir() {
			t.Fatalf("expected dir %s to exist: %v", d, err)
		}
	}
	st, w := s.LoadSettings()
	if len(w) != 0 {
		t.Fatalf("unexpected warnings: %v", w)
	}
	if st.Interval != model.DefaultInterval || st.Theme != model.ThemeSystem || st.ShowNSFW || st.AutoEnable || st.AutoChangeNotify != model.NotifyErrors || st.SourceMode != model.ModeSelected {
		t.Fatalf("unexpected defaults: %+v", st)
	}
	srcs, w := s.LoadSources()
	if len(w) != 0 || len(srcs) != 0 || srcs == nil {
		t.Fatalf("sources defaults: %v %v", srcs, w)
	}
	subs, w := s.LoadSubscriptions()
	if len(w) != 0 || len(subs) != 0 || subs == nil {
		t.Fatalf("subscriptions defaults: %v %v", subs, w)
	}
	fav, w := s.LoadFavorites()
	if len(w) != 0 || fav.Root == nil || fav.Folders == nil {
		t.Fatalf("favorites defaults: %+v %v", fav, w)
	}
}

func TestCorruptFileIsBackedUpAndDefaultsUsed(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	s.SetClock(fixedClock(time.Date(2026, 12, 29, 10, 5, 0, 0, time.UTC)))
	if err := os.WriteFile(filepath.Join(dir, FileSettings), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, warns := s.LoadSettings()
	if len(warns) != 1 || warns[0].Code != "store_corrupt" {
		t.Fatalf("expected one store_corrupt warning, got %v", warns)
	}
	if st.Interval != model.DefaultInterval {
		t.Fatalf("expected defaults, got %+v", st)
	}
	bak := filepath.Join(dir, FileSettings+".bak-20261229-100500")
	if raw, err := os.ReadFile(bak); err != nil || string(raw) != "{not json" {
		t.Fatalf("backup missing or wrong: %v %q", err, raw)
	}
	if _, err := os.Stat(filepath.Join(dir, FileSettings)); !os.IsNotExist(err) {
		t.Fatalf("corrupt original should have been renamed, stat err = %v", err)
	}
}

func TestEmptyFileTreatedAsCorrupt(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	s.SetClock(fixedClock(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)))
	if err := os.WriteFile(filepath.Join(dir, FileSources), []byte("  \n"), 0o644); err != nil {
		t.Fatal(err)
	}
	list, warns := s.LoadSources()
	if len(warns) != 1 || warns[0].Code != "store_corrupt" || list == nil || len(list) != 0 {
		t.Fatalf("got list=%v warns=%v", list, warns)
	}
	if _, err := os.Stat(filepath.Join(dir, FileSources+".bak-20260102-030405")); err != nil {
		t.Fatalf("backup missing: %v", err)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if err := s.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	st := model.DefaultSettings()
	st.Theme = model.ThemeLight
	st.Language = model.LangZhTW
	st.Interval = "1h"
	st.ShowNSFW = true
	st.LastWallpaper = `C:\pic\a b.jpg`
	if err := s.SaveSettings(st); err != nil {
		t.Fatal(err)
	}
	got, warns := s.LoadSettings()
	if len(warns) != 0 || got.Theme != model.ThemeLight || got.Interval != "1h" || !got.ShowNSFW || got.LastWallpaper != st.LastWallpaper || got.Language != model.LangZhTW {
		t.Fatalf("settings round trip failed: %+v warns=%v", got, warns)
	}

	srcs := []model.Source{{ID: "local-abc123", Name: "A", URL: "https://example.com/a", Method: model.MethodDirect, Group: "G", Enabled: true, Origin: "should-be-stripped"}}
	if err := s.SaveSources(srcs); err != nil {
		t.Fatal(err)
	}
	loaded, _ := s.LoadSources()
	if len(loaded) != 1 || loaded[0].Origin != "" || loaded[0].ID != "local-abc123" || loaded[0].Group != "G" {
		t.Fatalf("sources round trip: %+v", loaded)
	}

	subs := []model.Subscription{{
		ID: "p1", InputURL: "https://github.com/o/r", RawURL: "https://raw.githubusercontent.com/o/r/HEAD/pack.json",
		Name: "Pack", Version: "1", FetchedAt: "2026-12-29 10:00:00",
		Enabled:   map[string]bool{"a": false},
		Sources:   []model.PackSource{{ID: "a", Name: "A", URL: "https://example.com/a", Method: model.MethodDirect, Group: model.DefaultGroup}},
		HasUpdate: true,
	}}
	if err := s.SaveSubscriptions(subs); err != nil {
		t.Fatal(err)
	}
	gotSubs, _ := s.LoadSubscriptions()
	if len(gotSubs) != 1 || gotSubs[0].ID != "p1" || gotSubs[0].SourceEnabled("a") || !gotSubs[0].SourceEnabled("b") || gotSubs[0].HasUpdate {
		t.Fatalf("subscriptions round trip: %+v", gotSubs)
	}

	fav := model.DefaultFavorites()
	fav.Root = []model.Favorite{{File: "1.jpg", Name: "1.jpg", Added: "2026-12-29 10:00:00", Source: "X"}}
	fav.Folders["自然"] = []model.Favorite{{File: "自然/2.png", Name: "2.png", Added: "2026-12-29 10:01:00", Source: "-"}}
	if err := s.SaveFavorites(fav); err != nil {
		t.Fatal(err)
	}
	gotFav, _ := s.LoadFavorites()
	if len(gotFav.Root) != 1 || len(gotFav.Folders["自然"]) != 1 || gotFav.Root[0].Source != "X" {
		t.Fatalf("favorites round trip: %+v", gotFav)
	}

	// 文件是 2 空格缩进、UTF-8、末尾换行。
	raw, err := os.ReadFile(filepath.Join(dir, FileSettings))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "\n  \"theme\"") || !strings.HasSuffix(string(raw), "\n") {
		t.Fatalf("unexpected JSON formatting: %q", string(raw))
	}
}

func TestWriteFileAtomicReplacesAndCleansTemp(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sub", "file.json")
	if err := WriteFileAtomic(p, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(p, []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(p)
	if err != nil || string(raw) != "two" {
		t.Fatalf("got %q err=%v", raw, err)
	}
	entries, _ := os.ReadDir(filepath.Dir(p))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("leftover temp file: %s", e.Name())
		}
	}
}

func TestEnsureDirWritable(t *testing.T) {
	if cerr := EnsureDirWritable("   "); cerr == nil || cerr.Code != "dir_empty" {
		t.Fatalf("expected dir_empty, got %v", cerr)
	}
	dir := filepath.Join(t.TempDir(), "ok")
	if cerr := EnsureDirWritable(dir); cerr != nil {
		t.Fatalf("expected writable, got %v", cerr)
	}
	// 以文件充当目录 → 创建失败。
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if cerr := EnsureDirWritable(filepath.Join(blocker, "sub")); cerr == nil || cerr.Code != "dir_create_failed" {
		t.Fatalf("expected dir_create_failed, got %v", cerr)
	}
}

func TestCleanDirRespectsCutoffAndKeep(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "old.jpg")
	keepOld := filepath.Join(dir, "keep.jpg")
	fresh := filepath.Join(dir, "fresh.jpg")
	for _, p := range []string{old, keepOld, fresh} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-48 * time.Hour)
	_ = os.Chtimes(old, past, past)
	_ = os.Chtimes(keepOld, past, past)
	sub := filepath.Join(dir, "subdir")
	_ = os.MkdirAll(sub, 0o755)
	_ = os.WriteFile(filepath.Join(sub, "inner.jpg"), []byte("x"), 0o644)
	_ = os.Chtimes(filepath.Join(sub, "inner.jpg"), past, past)

	n, err := CleanDir(dir, time.Now().Add(-24*time.Hour), keepOld)
	if err != nil || n != 1 {
		t.Fatalf("CleanDir n=%d err=%v", n, err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old.jpg should be removed")
	}
	for _, p := range []string{keepOld, fresh, filepath.Join(sub, "inner.jpg")} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s should remain: %v", p, err)
		}
	}
	// 不存在的目录返回 0,nil。
	if n, err := CleanDir(filepath.Join(dir, "nope"), time.Now(), ""); n != 0 || err != nil {
		t.Fatalf("missing dir: n=%d err=%v", n, err)
	}
}

func TestClearDirRemovesEverythingButKeep(t *testing.T) {
	dir := t.TempDir()
	keep := filepath.Join(dir, "cur.jpg")
	if err := os.WriteFile(keep, []byte("k"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.jpg"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "nested", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nested", "deep", "b.jpg"), []byte("b"), 0o644); err != nil {
		t.Fatal(err)
	}
	n, err := ClearDir(dir, keep)
	if err != nil || n != 2 {
		t.Fatalf("ClearDir n=%d err=%v", n, err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("keep file removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "nested")); !os.IsNotExist(err) {
		t.Fatal("nested dir should be removed")
	}
	if n, err := ClearDir(filepath.Join(dir, "missing"), ""); n != 0 || err != nil {
		t.Fatalf("missing dir: n=%d err=%v", n, err)
	}
}

func TestMarshalJSONNoHTMLEscape(t *testing.T) {
	b, err := MarshalJSON(map[string]string{"u": "https://a/b?x=1&y=2"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "x=1&y=2") {
		t.Fatalf("HTML escaped: %s", b)
	}
}
