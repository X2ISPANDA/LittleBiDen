// Package platform 定义小壁登与操作系统交互的抽象接口（壁纸、动态壁纸、主屏尺寸、开机自启、打开文件夹）。
package platform

import "github.com/X2ISPANDA/LittleBiDen/internal/imagex"

// 桌面样式标识。
const (
	StyleFill    = "fill"    // 填充（WallpaperStyle=10, TileWallpaper=0）
	StyleTile    = "tile"    // 平铺（WallpaperStyle=0, TileWallpaper=1）
	StyleStretch = "stretch" // 拉伸（WallpaperStyle=2, TileWallpaper=0）
)

// StyleDecision 是一次壁纸设置所采用的桌面样式及要写入的注册表值。
type StyleDecision struct {
	Style          string // "fill" | "tile" | "stretch"
	WallpaperStyle string // 注册表 HKCU\Control Panel\Desktop\WallpaperStyle
	TileWallpaper  string // 注册表 HKCU\Control Panel\Desktop\TileWallpaper
}

// Controller 是平台能力接口；Windows 实现在 platform/win，其他平台为 platform/stub。
type Controller interface {
	// SetWallpaper 把 absPath 设为桌面壁纸（持久化），并按图片尺寸与主屏分辨率自动选择样式。
	SetWallpaper(absPath string, imgW, imgH int) (StyleDecision, error)
	// PlayAnimatedWallpaper 在桌面图标下层播放动画壁纸（anim 非 nil），替换正在播放的动画；
	// 动画层独立于系统静态壁纸，应用退出后桌面回落到 SetWallpaper 设置的静态图片。
	PlayAnimatedWallpaper(anim *imagex.Animation) error
	// StopAnimatedWallpaper 停止并销毁动态壁纸渲染层（不影响已设置的静态壁纸）。
	StopAnimatedWallpaper()
	// CurrentWallpaper 返回当前桌面壁纸文件路径；系统自带壁纸或文件不存在时返回 ("", false)。
	CurrentWallpaper() (string, bool)
	// ScreenSize 返回主屏分辨率（像素）。
	ScreenSize() (w, h int)
	// AutostartEnabled 读取当前用户启动项的实际状态。
	AutostartEnabled() (bool, error)
	// SetAutostart 写入或移除当前用户启动项（命令行为 "<exePath>" --minimize）。
	SetAutostart(enabled bool, exePath string) error
	// OpenFolder 在系统文件管理器中打开目录。
	OpenFolder(path string) error
}

// DecideStyle 按需求规则选择桌面样式：
//   - 竖图（h > w × 1.3）→ 平铺（0 / 1）
//   - 超宽图（w > h × 2.0）→ 填充（10 / 0）
//   - 图片宽 ≥ 屏宽 或 高 ≥ 屏高 → 填充（10 / 0）
//   - 其余小图 → 拉伸（2 / 0）
func DecideStyle(imgW, imgH, screenW, screenH int) StyleDecision {
	if imgW > 0 && imgH > 0 {
		// 竖图：h > w * 1.3  ⇔  h*10 > w*13
		if imgH*10 > imgW*13 {
			return StyleDecision{Style: StyleTile, WallpaperStyle: "0", TileWallpaper: "1"}
		}
		// 超宽图：w > h * 2.0  ⇔  w > h*2
		if imgW > imgH*2 {
			return StyleDecision{Style: StyleFill, WallpaperStyle: "10", TileWallpaper: "0"}
		}
		if (screenW > 0 && imgW >= screenW) || (screenH > 0 && imgH >= screenH) {
			return StyleDecision{Style: StyleFill, WallpaperStyle: "10", TileWallpaper: "0"}
		}
	}
	return StyleDecision{Style: StyleStretch, WallpaperStyle: "2", TileWallpaper: "0"}
}
