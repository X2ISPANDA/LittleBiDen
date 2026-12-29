//go:build !windows

// Package stub 是 platform.Controller 在非 Windows 平台上的空实现（仅用于交叉编译与纯逻辑测试）。
package stub

import (
	"github.com/X2ISPANDA/LittleBiDen/internal/imagex"
	"github.com/X2ISPANDA/LittleBiDen/internal/platform"
)

// Controller 是空实现。
type Controller struct{}

// New 返回空实现控制器。
func New() *Controller { return &Controller{} }

func (c *Controller) SetWallpaper(absPath string, imgW, imgH int) (platform.StyleDecision, error) {
	return platform.DecideStyle(imgW, imgH, 1920, 1080), nil
}

func (c *Controller) CurrentWallpaper() (string, bool) { return "", false }
func (c *Controller) ScreenSize() (int, int)           { return 1920, 1080 }
func (c *Controller) AutostartEnabled() (bool, error)  { return false, nil }
func (c *Controller) SetAutostart(bool, string) error  { return nil }
func (c *Controller) OpenFolder(path string) error     { return nil }

// PlayAnimatedWallpaper 在非 Windows 平台上不支持动态壁纸，静默忽略。
func (c *Controller) PlayAnimatedWallpaper(anim *imagex.Animation) error { return nil }

// StopAnimatedWallpaper 在非 Windows 平台上无操作。
func (c *Controller) StopAnimatedWallpaper() {}
