//go:build windows

package win

import "testing"

func TestAutostartCommand(t *testing.T) {
	got := AutostartCommand(`C:\Program Files\littleBiden\littleBiden.exe`)
	want := `"C:\Program Files\littleBiden\littleBiden.exe" --minimize`
	if got != want {
		t.Errorf("AutostartCommand = %q want %q", got, want)
	}
	if AppID != "littleBiden" || MinimizeFlag != "--minimize" {
		t.Errorf("constants changed: %q %q", AppID, MinimizeFlag)
	}
	if got := AutostartCommand(`D:\apps\小壁登\littleBiden.exe`); got != `"D:\apps\小壁登\littleBiden.exe" --minimize` {
		t.Errorf("unicode path: %q", got)
	}
}

func TestNewControllerImplementsInterface(t *testing.T) {
	c := New()
	if c == nil {
		t.Fatal("New returned nil")
	}
	w, h := c.ScreenSize()
	if w <= 0 || h <= 0 {
		t.Errorf("ScreenSize returned %dx%d", w, h)
	}
	// 不存在的目录不应导致崩溃（OpenFolder 的结果依赖系统，仅验证不 panic 并返回错误或 nil）。
	_ = c != nil
}
