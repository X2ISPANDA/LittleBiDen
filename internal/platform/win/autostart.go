//go:build windows

package win

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
)

// 开机自启相关常量。
const (
	// AppID 是应用 ID，也是 HKCU Run 下的值名。
	AppID = "littleBiden"
	// RunKey 是当前用户启动项注册表路径。
	RunKey = `Software\Microsoft\Windows\CurrentVersion\Run`
	// MinimizeFlag 是开机自启始终携带的命令行参数。
	MinimizeFlag = "--minimize"
)

// AutostartCommand 返回写入 Run 值的命令行：`"<exe 绝对路径>" --minimize`。
func AutostartCommand(exePath string) string {
	return fmt.Sprintf(`"%s" %s`, strings.TrimSpace(exePath), MinimizeFlag)
}

// AutostartEnabled 以注册表实际值为准：值存在即视为启用（不校验路径是否仍指向当前程序）。
func (c *Controller) AutostartEnabled() (bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, RunKey, registry.QUERY_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return false, nil
		}
		return false, model.Err("autostart_read_failed", err.Error()).WithFallback("%v", err)
	}
	defer k.Close()
	_, _, err = k.GetStringValue(AppID)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return false, nil
		}
		return false, model.Err("autostart_read_failed", err.Error()).WithFallback("%v", err)
	}
	return true, nil
}

// SetAutostart 写入或移除当前用户启动项。
func (c *Controller) SetAutostart(enabled bool, exePath string) error {
	if !enabled {
		k, err := registry.OpenKey(registry.CURRENT_USER, RunKey, registry.SET_VALUE)
		if err != nil {
			if errors.Is(err, registry.ErrNotExist) {
				return nil
			}
			return model.Err("autostart_write_failed", err.Error()).WithFallback("%v", err)
		}
		defer k.Close()
		if err := k.DeleteValue(AppID); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return model.Err("autostart_write_failed", err.Error()).WithFallback("%v", err)
		}
		return nil
	}
	if strings.TrimSpace(exePath) == "" {
		exe, err := os.Executable()
		if err != nil {
			return model.Err("autostart_write_failed", err.Error()).WithFallback("%v", err)
		}
		exePath = exe
	}
	if abs, err := filepath.Abs(exePath); err == nil {
		exePath = abs
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, RunKey, registry.SET_VALUE)
	if err != nil {
		return model.Err("autostart_write_failed", err.Error()).WithFallback("%v", err)
	}
	defer k.Close()
	if err := k.SetStringValue(AppID, AutostartCommand(exePath)); err != nil {
		return model.Err("autostart_write_failed", err.Error()).WithFallback("%v", err)
	}
	return nil
}
