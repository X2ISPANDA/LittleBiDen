//go:build windows

package win

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// CurrentWallpaper 读取当前用户桌面壁纸文件路径；系统自带壁纸或文件不存在时返回 ("", false)。
func (c *Controller) CurrentWallpaper() (string, bool) {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Control Panel\Desktop`, registry.QUERY_VALUE)
	if err != nil {
		return "", false
	}
	defer k.Close()
	val, _, err := k.GetStringValue("WallPaper")
	if err != nil {
		return "", false
	}
	p := strings.Trim(strings.TrimSpace(val), `"`)
	if p == "" {
		return "", false
	}
	p = filepath.Clean(p)
	info, err := os.Stat(p)
	if err != nil || info.IsDir() {
		return "", false
	}
	return p, true
}
