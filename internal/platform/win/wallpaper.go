//go:build windows

// Package win 是 platform.Controller 的 Windows 实现。
package win

import (
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows/registry"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/X2ISPANDA/LittleBiDen/internal/platform"
)

var (
	user32                 = syscall.NewLazyDLL("user32.dll")
	procSystemParameters   = user32.NewProc("SystemParametersInfoW")
	procGetSystemMetrics   = user32.NewProc("GetSystemMetrics")
	spiSetDesktopWallpaper = 0x0014
	spifUpdateIniFile      = 0x01
	spifSendChange         = 0x02
	smCxScreen             = 0
	smCyScreen             = 1
)

// Controller 实现 platform.Controller。
type Controller struct {
	animMu sync.Mutex
	anim   *animator
}

// New 返回 Windows 平台控制器。
func New() *Controller { return &Controller{} }

// SetWallpaper 先把选定的样式写入 HKCU\Control Panel\Desktop，再调用 SystemParametersInfoW 持久化设置壁纸。
func (c *Controller) SetWallpaper(absPath string, imgW, imgH int) (platform.StyleDecision, error) {
	if absPath == "" {
		return platform.StyleDecision{}, model.Err("wallpaper_set_failed", "empty path")
	}
	sw, sh := c.ScreenSize()
	dec := platform.DecideStyle(imgW, imgH, sw, sh)
	if err := writeDesktopStyle(dec); err != nil {
		return dec, err
	}
	pathPtr, err := syscall.UTF16PtrFromString(absPath)
	if err != nil {
		return dec, model.Err("wallpaper_set_failed", err.Error()).WithFallback("%v", err)
	}
	flags := uintptr(spifUpdateIniFile | spifSendChange)
	r1, _, callErr := procSystemParameters.Call(
		uintptr(spiSetDesktopWallpaper), 0, uintptr(unsafe.Pointer(pathPtr)), flags,
	)
	if r1 == 0 {
		msg := "SystemParametersInfoW failed"
		if callErr != nil && callErr != syscall.Errno(0) {
			msg = callErr.Error()
		}
		return dec, model.Err("wallpaper_set_failed", msg).WithFallback("%s", msg)
	}
	return dec, nil
}

// writeDesktopStyle 写入桌面样式注册表值（WallpaperStyle / TileWallpaper）。
func writeDesktopStyle(dec platform.StyleDecision) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, `Control Panel\Desktop`, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return model.Err("style_registry_failed", err.Error()).WithFallback("%v", err)
	}
	defer k.Close()
	if err := k.SetStringValue("WallpaperStyle", dec.WallpaperStyle); err != nil {
		return model.Err("style_registry_failed", err.Error()).WithFallback("%v", err)
	}
	if err := k.SetStringValue("TileWallpaper", dec.TileWallpaper); err != nil {
		return model.Err("style_registry_failed", err.Error()).WithFallback("%v", err)
	}
	return nil
}

// ScreenSize 返回主屏分辨率（SM_CXSCREEN / SM_CYSCREEN）；调用失败时退回 1920×1080。
func (c *Controller) ScreenSize() (int, int) {
	w, _, _ := procGetSystemMetrics.Call(uintptr(smCxScreen))
	h, _, _ := procGetSystemMetrics.Call(uintptr(smCyScreen))
	iw, ih := int(int32(w)), int(int32(h))
	if iw <= 0 || ih <= 0 {
		return 1920, 1080
	}
	return iw, ih
}

// OpenFolder 用资源管理器打开目录。
func (c *Controller) OpenFolder(path string) error {
	if path == "" {
		return model.Err("open_folder_failed", "empty path")
	}
	if err := exec.Command("explorer.exe", path).Start(); err != nil {
		return model.Err("open_folder_failed", err.Error()).WithFallback("%v", err)
	}
	return nil
}
