package appui

import (
	"context"
	"errors"
	"time"

	"github.com/X2ISPANDA/LittleBiDen/internal/updater"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/update"
)

// updateCheckTimeout 限制一次检查更新的总时长（包括读取更新源与签名）。
const updateCheckTimeout = 30 * time.Second

// updateState 是界面上的自动更新状态，只在窗口线程读写。
type updateState struct {
	checking  bool
	checked   bool
	available *updater.Release
	phase     string // 空表示没有在安装；否则为 updater.Stage*
	done      int64
	total     int64
	percent   float64
	lastErr   error
	cancel    context.CancelFunc
	gen       int // 每次安装/取消递增，用来丢弃过期的后台回调
}

// updateBusy 报告是否有检查或安装正在进行。
func (a *App) updateBusy() bool {
	return a.upd.checking || a.upd.phase != ""
}

// AutoCheckUpdates 在启动时静默检查更新：发现新版本时提示，失败只记录日志。
func (a *App) AutoCheckUpdates() { a.startUpdateCheck(true) }

// CheckForUpdates 由设置页“检查更新”按钮调用：失败时在卡片里显示原因。
func (a *App) CheckForUpdates() { a.startUpdateCheck(false) }

func (a *App) startUpdateCheck(silent bool) {
	if a.updater == nil || a.updateBusy() {
		return
	}
	a.upd.checking = true
	a.upd.lastErr = nil
	a.requestRedraw()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), updateCheckTimeout)
		defer cancel()
		rel, err := a.updater.Check(ctx)
		a.deliverPost(func() {
			a.upd.checking = false
			if err != nil {
				if silent {
					a.logf("check for updates: %v", err)
				} else {
					a.upd.lastErr = err
				}
				return
			}
			a.upd.checked = true
			if rel == nil {
				a.upd.available = nil
				return
			}
			a.upd.available = rel
			a.toast(a.t("toast.updateAvailableTitle"), a.t("toast.updateAvailableDesc", "v"+rel.Version), ui.ToastInfo)
		})
	}()
}

// InstallUpdate 开始下载并安装当前可用的新版本。
func (a *App) InstallUpdate() {
	rel := a.upd.available
	if a.updater == nil || rel == nil || a.updateBusy() {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.upd.gen++
	gen := a.upd.gen
	a.upd.phase = updater.StageDownload
	a.upd.done = 0
	a.upd.total = rel.Size
	a.upd.percent = 0
	a.upd.lastErr = nil
	a.upd.cancel = cancel
	a.requestRedraw()
	go func() {
		err := a.updater.InstallUpdate(ctx, rel, func() {
			// 安装已就绪：回到窗口线程执行退出动作（宿主会保存状态并退出，
			// 由 viva 的后台脚本替换程序并重新启动新版本）。
			a.deliverPost(func() {
				if a.upd.gen != gen {
					return
				}
				if a.actions.Quit != nil {
					a.actions.Quit()
				}
			})
		}, func(p updater.Progress) {
			a.deliverPost(func() {
				if a.upd.gen != gen {
					return
				}
				a.onUpdateProgress(p)
			})
		})
		a.deliverPost(func() {
			if a.upd.gen != gen {
				return
			}
			a.upd.cancel = nil
			a.upd.phase = ""
			a.upd.done = 0
			a.upd.total = 0
			a.upd.percent = 0
			if err != nil && !errors.Is(err, context.Canceled) {
				a.upd.lastErr = err
				a.logf("install update: %v", err)
			}
		})
	}()
}

func (a *App) onUpdateProgress(p updater.Progress) {
	switch p.Stage {
	case updater.StageDownload:
		a.upd.phase = updater.StageDownload
		if p.Total > 0 {
			a.upd.total = p.Total
		}
		a.upd.done = p.Done
		if a.upd.total > 0 {
			frac := float64(a.upd.done) / float64(a.upd.total)
			if frac < 0 {
				frac = 0
			} else if frac > 1 {
				frac = 1
			}
			a.upd.percent = frac * 100
		}
	case updater.StageExtract:
		a.upd.phase = updater.StageExtract
		a.upd.percent = 0
	case updater.StageInstall:
		a.upd.phase = updater.StageInstall
		a.upd.percent = 0
	}
}

// CancelUpdate 取消正在下载的更新。
func (a *App) CancelUpdate() {
	if a.upd.phase == "" {
		return
	}
	if a.upd.cancel != nil {
		a.upd.cancel()
		a.upd.cancel = nil
	}
	a.upd.gen++
	a.upd.phase = ""
	a.upd.done = 0
	a.upd.total = 0
	a.upd.percent = 0
	a.requestRedraw()
}

// stopUpdate 在界面退出时停止更新任务（不请求重绘）。
func (a *App) stopUpdate() {
	if a.upd.cancel != nil {
		a.upd.cancel()
		a.upd.cancel = nil
	}
	a.upd.gen++
	a.upd.phase = ""
	a.upd.checking = false
}

// updateErrorText 把更新错误映射为当前语言下的用户可读文案。
func (a *App) updateErrorText(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, update.ErrSignature):
		return a.t("settings.update.errSignature")
	case errors.Is(err, update.ErrChecksum), errors.Is(err, update.ErrSize), errors.Is(err, update.ErrTooLarge):
		return a.t("settings.update.errVerify")
	case errors.Is(err, update.ErrExpired):
		return a.t("settings.update.errExpired")
	case errors.Is(err, update.ErrInsecureURL):
		return a.t("settings.update.errInsecure")
	case errors.Is(err, update.ErrNoAsset), errors.Is(err, updater.ErrUnsupportedAsset), errors.Is(err, update.ErrUnsupported):
		return a.t("settings.update.errNoAsset")
	case errors.Is(err, update.ErrNotWritable):
		return a.t("settings.update.errNotWritable")
	case errors.Is(err, update.ErrUnsafeArchive), errors.Is(err, update.ErrUntrusted):
		return a.t("settings.update.errUnsafe")
	case errors.Is(err, update.ErrManifest):
		return a.t("settings.update.errManifest")
	default:
		return a.t("settings.update.errNetwork")
	}
}

// updateCard 是设置页的“软件更新”卡片：检查更新、显示进度并一键安装。
func (a *App) updateCard() {
	a.card(a.t("settings.update.title"), func() {
		ui.Text(a.t("settings.update.currentVersion", "v"+a.version)).Muted()
		switch a.upd.phase {
		case updater.StageDownload:
			frac := float32(a.upd.percent / 100)
			if frac < 0 {
				frac = 0
			} else if frac > 1 {
				frac = 1
			}
			ui.Progress(frac).FillWidth()
			ui.Text(a.t("settings.update.downloading", int(a.upd.percent))).Muted()
		case updater.StageExtract:
			ui.Text(a.t("settings.update.extracting")).Muted()
		case updater.StageInstall:
			ui.Text(a.t("settings.update.installing")).Muted()
		}
		if a.upd.phase == "" {
			switch {
			case a.upd.checking:
				ui.Text(a.t("settings.update.checking")).Muted()
			case a.upd.available != nil:
				ui.Text(a.t("settings.update.available", "v"+a.upd.available.Version)).Bold()
			case a.upd.checked && a.upd.lastErr == nil:
				ui.Text(a.t("settings.update.upToDate")).Color(a.theme.Success)
			}
		}
		if a.upd.lastErr != nil {
			ui.Wrap(a.updateErrorText(a.upd.lastErr)).Color(a.theme.Danger).OverflowWrap(ui.OverflowWrapAnywhere)
		}
		ui.Flow().Gap(8).Children(func() {
			if ui.Button(a.t("settings.update.check")).
				Disabled(a.updater == nil || a.updateBusy()).
				Loading(a.upd.checking).
				Clicked() {
				a.CheckForUpdates()
			}
			if a.upd.available != nil && a.upd.phase == "" {
				if ui.Button(a.t("settings.update.install")).Primary().Disabled(a.updater == nil || a.upd.checking).Clicked() {
					a.InstallUpdate()
				}
			}
			if a.upd.phase == updater.StageDownload {
				if ui.Button(a.t("btn.cancel")).Clicked() {
					a.CancelUpdate()
				}
			}
		})
		ui.Wrap(a.t("settings.update.desc")).Muted().OverflowWrap(ui.OverflowWrapAnywhere)
	})
}
