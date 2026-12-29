package logx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotatorRotatesAndKeepsHistory(t *testing.T) {
	dir := t.TempDir()
	r, err := OpenWith(dir, 40, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	// 每次写 30 字节：第 1 次直接写入；第 2 次触发轮转（app.log → .1），新 app.log 写入第 2 条；
	// 第 3 次再轮转（.1 → .2，app.log → .1）；第 4 次轮转时旧的 .2 被丢弃。
	for i := 0; i < 4; i++ {
		line := strings.Repeat(string(rune('A'+i)), 29) + "\n"
		if n, err := r.Write([]byte(line)); err != nil || n != 30 {
			t.Fatalf("write %d: n=%d err=%v", i, n, err)
		}
	}
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return string(b)
	}
	if got := read(FileName); !strings.HasPrefix(got, "DDDD") {
		t.Errorf("app.log = %q, want latest write D", got)
	}
	if got := read(FileName + ".1"); !strings.HasPrefix(got, "CCCC") {
		t.Errorf("app.log.1 = %q, want C", got)
	}
	if got := read(FileName + ".2"); !strings.HasPrefix(got, "BBBB") {
		t.Errorf("app.log.2 = %q, want B", got)
	}
	if _, err := os.Stat(filepath.Join(dir, FileName+".3")); !os.IsNotExist(err) {
		t.Errorf("app.log.3 should not exist with maxFiles=2 (err=%v)", err)
	}
}

func TestWriteAfterCloseFails(t *testing.T) {
	dir := t.TempDir()
	r, err := OpenWith(dir, 1000, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Write([]byte("hello\n")); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("second close should be nil: %v", err)
	}
	if _, err := r.Write([]byte("more")); err == nil {
		t.Error("write after close should fail")
	}
	raw, _ := os.ReadFile(filepath.Join(dir, FileName))
	if string(raw) != "hello\n" {
		t.Errorf("content = %q", raw)
	}
}

func TestLoggerWritesWithPrefix(t *testing.T) {
	dir := t.TempDir()
	lg, rot, err := Logger(dir)
	if err != nil {
		t.Fatal(err)
	}
	lg.Println("started")
	if err := rot.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "started") {
		t.Errorf("log content = %q", raw)
	}
}

func TestOpenRejectsFileAsDir(t *testing.T) {
	f := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenWith(filepath.Join(f, "sub"), 100, 1); err == nil {
		t.Error("expected error when log dir cannot be created")
	}
}
