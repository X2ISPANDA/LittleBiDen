//go:build windows

package win

import (
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/X2ISPANDA/LittleBiDen/internal/imagex"
	"github.com/X2ISPANDA/LittleBiDen/internal/model"
)

// 动态壁纸（GIF）渲染层。
//
// 渲染窗口是一个无边框、不抢焦点、分层（WS_EX_LAYERED + 不透明 alpha）的子窗口：
//   - Windows 11 24H2 等 raised desktop（Progman 带 WS_EX_NOREDIRECTIONBITMAP，自身没有 GDI
//     重定向表面）：先让 Explorer 在 Progman 内生成渲染壁纸的子 WorkerW，再把 Progman 作为父窗口、
//     用 SetWindowPos 放到 SHELLDLL_DefView 之后（图标层下方、WorkerW 上方）；缺少这层 WorkerW
//     时窗口虽然存在且逐帧绘制，但不会被桌面合成显示；
//   - 经典布局（DefView 在 WorkerW 中）：挂到 DefView 容器下方的兄弟 WorkerW。
//
// 窗口只做 GDI 逐帧绘制（StretchDIBits，cover 居中裁切），帧数据由 imagex.DecodeGIFAnimation
// 预先合成；独立 goroutine 锁定 OS 线程跑消息循环，Play/Stop 通过线程消息与 ack 同步。
// Explorer 重启导致渲染窗口销毁时，只要仍在播放，就定时重新挂载。

var (
	gdi32Win    = syscall.NewLazyDLL("gdi32.dll")
	kernel32Win = syscall.NewLazyDLL("kernel32.dll")

	procFindWindowW            = user32.NewProc("FindWindowW")
	procSetDpiAwarenessCtx     = user32.NewProc("SetProcessDpiAwarenessContext")
	procFindWindowExW          = user32.NewProc("FindWindowExW")
	procEnumWindows            = user32.NewProc("EnumWindows")
	procEnumChildWindowsAnim   = user32.NewProc("EnumChildWindows")
	procSendMessageTimeoutAnim = user32.NewProc("SendMessageTimeoutW")
	procGetWindowLongPtrAnim   = user32.NewProc("GetWindowLongPtrW")
	procGetClientRectAnim      = user32.NewProc("GetClientRect")
	procGetWindowRectAnim      = user32.NewProc("GetWindowRect")
	procIsWindowAnim           = user32.NewProc("IsWindow")
	procIsWindowVisibleAnim    = user32.NewProc("IsWindowVisible")
	procIsIconicAnim           = user32.NewProc("IsIconic")
	procGetForegroundWindow    = user32.NewProc("GetForegroundWindow")
	procGetWindowThreadPID     = user32.NewProc("GetWindowThreadProcessId")
	procGetClassNameAnim       = user32.NewProc("GetClassNameW")
	procRegisterClassExAnim    = user32.NewProc("RegisterClassExW")
	procCreateWindowExAnim     = user32.NewProc("CreateWindowExW")
	procDestroyWindowAnim      = user32.NewProc("DestroyWindow")
	procDefWindowProcAnim      = user32.NewProc("DefWindowProcW")
	procSetWindowPosAnim       = user32.NewProc("SetWindowPos")
	procSetLayeredWindowAttr   = user32.NewProc("SetLayeredWindowAttributes")
	procGetMessageAnim         = user32.NewProc("GetMessageW")
	procPeekMessageAnim        = user32.NewProc("PeekMessageW")
	procTranslateMessageAnim   = user32.NewProc("TranslateMessage")
	procDispatchMessageAnim    = user32.NewProc("DispatchMessageW")
	procPostThreadMessageAnim  = user32.NewProc("PostThreadMessageW")
	procSetTimerAnim           = user32.NewProc("SetTimer")
	procKillTimerAnim          = user32.NewProc("KillTimer")
	procInvalidateRectAnim     = user32.NewProc("InvalidateRect")
	procBeginPaintAnim         = user32.NewProc("BeginPaint")
	procEndPaintAnim           = user32.NewProc("EndPaint")
	procFillRectAnim           = user32.NewProc("FillRect")
	procMonitorFromWindowAnim  = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfoAnim     = user32.NewProc("GetMonitorInfoW")

	procGetCurrentThreadID  = kernel32Win.NewProc("GetCurrentThreadId")
	procGetModuleHandleAnim = kernel32Win.NewProc("GetModuleHandleW")

	procCreateSolidBrushAnim = gdi32Win.NewProc("CreateSolidBrush")
	procDeleteObjectAnim     = gdi32Win.NewProc("DeleteObject")
	procStretchDIBitsAnim    = gdi32Win.NewProc("StretchDIBits")
	procSetStretchBltMode    = gdi32Win.NewProc("SetStretchBltMode")
	procSetBrushOrgExAnim    = gdi32Win.NewProc("SetBrushOrgEx")
)

const (
	animCmdMessage    = 0x8000 + 0x501
	animTimerID       = 1
	animRetryTimerID  = 2
	animRetryInterval = 500 // 毫秒

	wsChildAnim        = 0x40000000
	wsVisibleAnim      = 0x10000000
	wsClipSiblingsAnim = 0x04000000
	wsExLayeredAnim    = 0x00080000
	wsExTransparentAlt = 0x00000020
	wsExNoActivateAnim = 0x08000000
	wsExToolWindowAnim = 0x00000080
	wsExNoRedirection  = 0x00200000

	wmDestroyAnim      = 0x0002
	wmPaintAnim        = 0x000F
	wmEraseBkgndAnim   = 0x0014
	wmMouseActivateWin = 0x0021
	wmNcDestroyAnim    = 0x0082
	wmDisplayChange    = 0x007E
	wmTimerAnim        = 0x0113
	wmNCHitTestWin     = 0x0084

	maNoActivateWin = 3
	lwaAlpha        = 2
	hwndBottom      = 1
	swpNoSize       = 0x0001
	swpNoMove       = 0x0002
	swpNoZOrder     = 0x0004
	swpNoActivate   = 0x0010
	smtoAbortIfHung = 0x0002
	gwlExStyle      = ^uintptr(19) // GWL_EXSTYLE = -20
	monitorNearest  = 2
	halftoneMode    = 4
	dibRGBColors    = 0
	srcCopyROP      = 0x00CC0020
	pmNoRemove      = 0
)

var (
	progmanClassPtr  = mustUTF16Ptr("Progman")
	workerWClassPtr  = mustUTF16Ptr("WorkerW")
	defViewClassPtr  = mustUTF16Ptr("SHELLDLL_DefView")
	animClassPtr     = mustUTF16Ptr("LittleBiDenAnimatedWallpaper")
	animTitlePtr     = mustUTF16Ptr("LittleBiDen Animated Wallpaper")
	trayClassPtr     = mustUTF16Ptr("Shell_TrayWnd")
	tray2ClassPtr    = mustUTF16Ptr("Shell_SecondaryTrayWnd")
	animWndProcPtr   uintptr
	animCallbackOnce sync.Once
	animClassAtom    uintptr
	animState        atomic.Pointer[animator]
	animEnumFound    atomic.Uintptr
	animChildLast    atomic.Uintptr
	// animPauseCheck 判断是否应暂停动画推进；正常情况下就是 shouldPauseAnim（manual 测试可替换）。
	animPauseCheck = shouldPauseAnim
)

func mustUTF16Ptr(s string) *uint16 {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		panic(err)
	}
	return p
}

type winRect struct {
	Left, Top, Right, Bottom int32
}

type winPoint struct {
	X, Y int32
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      winPoint
}

type winPaintStruct struct {
	Hdc       uintptr
	FErase    int32
	RcPaint   winRect
	Restore   int32
	IncUpdate int32
	Reserved  [32]byte
}

type winWndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type winBitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type winMonitorInfo struct {
	Size    uint32
	Monitor winRect
	Work    winRect
	Flags   uint32
}

type animCmd struct {
	anim *imagex.Animation
	stop bool
	ack  chan error
}

// animator 独占一个锁定 OS 线程的消息循环与渲染窗口。
type animator struct {
	cmds   chan animCmd
	sendMu sync.Mutex
	tid    uint32

	// 以下字段只在该消息循环线程访问。
	hwnd            uintptr
	host            uintptr
	containerIsHost bool
	defView         uintptr
	workerW         uintptr
	anim            *imagex.Animation
	frame           int
	loopsLeft       int
	paused          bool
	winW, winH      int
	retryOn         bool
}

// getAnimator 返回（必要时创建）Controller 的动态壁纸管理器。
func (c *Controller) getAnimator(create bool) *animator {
	c.animMu.Lock()
	defer c.animMu.Unlock()
	if c.anim == nil && create {
		c.anim = newAnimator()
	}
	return c.anim
}

func newAnimator() *animator {
	a := &animator{cmds: make(chan animCmd, 8)}
	ready := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		// 与 viva 主窗口一致使用 PER_MONITOR_AWARE_V2（-4），保证 host 矩形与窗口尺寸都是物理像素。
		// 即使控制器在 viva 创建窗口之前就恢复了动态壁纸，也能正确定位。
		if err := procSetDpiAwarenessCtx.Find(); err == nil {
			procSetDpiAwarenessCtx.Call(^uintptr(3))
		}
		// 先创建线程消息队列，保证外部 PostThreadMessage 不会丢失。
		var m winMsg
		procPeekMessageAnim.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 0, pmNoRemove)
		tid, _, _ := procGetCurrentThreadID.Call()
		a.tid = uint32(tid)
		animState.Store(a)
		close(ready)
		a.loop()
		runtime.UnlockOSThread()
	}()
	<-ready
	return a
}

// PlayAnimatedWallpaper 解码好的动画交给渲染线程播放（替换当前动画）。
func (c *Controller) PlayAnimatedWallpaper(anim *imagex.Animation) error {
	if anim == nil || len(anim.Frames) == 0 {
		c.StopAnimatedWallpaper()
		return nil
	}
	return c.getAnimator(true).send(animCmd{anim: anim})
}

// StopAnimatedWallpaper 停止并销毁动态壁纸窗口（等待清理完成，静态壁纸不受影响）。
func (c *Controller) StopAnimatedWallpaper() {
	c.getAnimator(false).sendStop()
}

func (a *animator) sendStop() {
	if a == nil {
		return
	}
	a.sendMu.Lock()
	defer a.sendMu.Unlock()
	cmd := animCmd{stop: true, ack: make(chan error, 1)}
	a.cmds <- cmd
	if r, _, _ := procPostThreadMessageAnim.Call(uintptr(a.tid), animCmdMessage, 0, 0); r == 0 {
		// 线程消息发送失败（消息循环已不存在）：仍等待处理，避免悬挂；正常情况下不会发生。
		return
	}
	<-cmd.ack
}

func (a *animator) send(cmd animCmd) error {
	a.sendMu.Lock()
	defer a.sendMu.Unlock()
	cmd.ack = make(chan error, 1)
	a.cmds <- cmd
	r, _, err := procPostThreadMessageAnim.Call(uintptr(a.tid), animCmdMessage, 0, 0)
	if r == 0 {
		return model.Err("animated_wallpaper_failed", "PostThreadMessage: "+err.Error())
	}
	return <-cmd.ack
}

func (a *animator) loop() {
	var m winMsg
	for {
		ret, _, _ := procGetMessageAnim.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 0)
		if int32(ret) <= 0 {
			return
		}
		if m.Hwnd == 0 {
			switch m.Message {
			case animCmdMessage:
				a.handleCommands()
			case wmTimerAnim:
				if m.WParam == animRetryTimerID {
					a.retryAttach()
				}
			}
			continue
		}
		procTranslateMessageAnim.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageAnim.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func (a *animator) handleCommands() {
	for {
		select {
		case cmd := <-a.cmds:
			var err error
			if cmd.stop {
				a.stopRender()
			} else {
				err = a.apply(cmd.anim)
			}
			if cmd.ack != nil {
				cmd.ack <- err
			}
		default:
			return
		}
	}
}

// apply 开始播放新动画；已有窗口时直接替换帧数据，不重建窗口。
func (a *animator) apply(anim *imagex.Animation) error {
	if anim == nil || len(anim.Frames) == 0 {
		a.stopRender()
		return nil
	}
	if a.hwnd != 0 && (!isWindowHandle(a.hwnd) || !isWindowHandle(a.host)) {
		a.stopRender()
	}
	a.anim = anim
	if a.hwnd == 0 {
		if err := a.attach(); err != nil {
			a.anim = nil
			return err
		}
	}
	a.resetPlayback()
	a.syncSize()
	procInvalidateRectAnim.Call(a.hwnd, 0, 0)
	procSetTimerAnim.Call(a.hwnd, animTimerID, uintptr(frameDelayMs(a.anim, 0)), 0)
	return nil
}

func (a *animator) resetPlayback() {
	a.frame = 0
	a.loopsLeft = a.anim.LoopCount
	if a.loopsLeft < 0 {
		a.loopsLeft = 0
	}
	a.paused = false
}

// stopRender 销毁渲染窗口并清空播放状态。先清空 a.anim，使 WM_NCDESTROY 不会再安排重挂。
func (a *animator) stopRender() {
	a.anim = nil
	a.frame = 0
	a.paused = false
	a.stopRetry()
	if a.hwnd != 0 {
		hw := a.hwnd
		procKillTimerAnim.Call(hw, animTimerID)
		procDestroyWindowAnim.Call(hw)
		a.hwnd = 0
	}
	a.host = 0
	a.defView = 0
	a.workerW = 0
	a.containerIsHost = false
	a.winW, a.winH = 0, 0
}

// attach 找到当前桌面壁纸层宿主并创建分层渲染窗口。
func (a *animator) attach() error {
	if err := ensureAnimClass(); err != nil {
		return err
	}
	host, containerIsHost, defView, workerW, err := findWallpaperHost()
	if err != nil {
		return err
	}
	var cr winRect
	procGetClientRectAnim.Call(host, uintptr(unsafe.Pointer(&cr)))
	w, h := int(cr.Right-cr.Left), int(cr.Bottom-cr.Top)
	if w <= 0 || h <= 0 {
		sw, sh := (&Controller{}).ScreenSize()
		w, h = sw, sh
	}
	inst, _, _ := procGetModuleHandleAnim.Call(0)
	hwnd, _, cerr := procCreateWindowExAnim.Call(
		uintptr(wsExLayeredAnim|wsExTransparentAlt|wsExNoActivateAnim|wsExToolWindowAnim),
		uintptr(unsafe.Pointer(animClassPtr)),
		uintptr(unsafe.Pointer(animTitlePtr)),
		uintptr(wsChildAnim|wsVisibleAnim|wsClipSiblingsAnim),
		0, 0, uintptr(w), uintptr(h),
		host, 0, inst, 0,
	)
	if hwnd == 0 {
		return model.Err("animated_wallpaper_failed", "CreateWindowExW: "+cerr.Error())
	}
	a.hwnd = hwnd
	a.host = host
	a.containerIsHost = containerIsHost
	a.defView = defView
	a.workerW = workerW
	a.winW, a.winH = w, h
	if r, _, lerr := procSetLayeredWindowAttr.Call(hwnd, 0, 255, lwaAlpha); r == 0 {
		a.stopRender()
		return model.Err("animated_wallpaper_failed", "SetLayeredWindowAttributes: "+lerr.Error())
	}
	if containerIsHost && defView != 0 {
		// 与桌面图标层同属一个父窗口时，放到 SHELLDLL_DefView 后面（Z 序下方）；
		// raised desktop 下这也会把渲染窗口放到壁纸 WorkerW 之上。
		if r, _, werr := procSetWindowPosAnim.Call(hwnd, defView, 0, 0, 0, 0, swpNoSize|swpNoMove|swpNoActivate); r == 0 {
			a.stopRender()
			return model.Err("animated_wallpaper_failed", "SetWindowPos: "+werr.Error())
		}
	}
	if workerW != 0 {
		ensureWorkerWZOrder(host, workerW)
	}
	return nil
}

// scheduleRetry 安排重新挂载（Explorer 重启后宿主窗口被销毁时）。
func (a *animator) scheduleRetry() {
	if a.retryOn {
		return
	}
	if r, _, _ := procSetTimerAnim.Call(0, animRetryTimerID, animRetryInterval, 0); r != 0 {
		a.retryOn = true
	}
}

func (a *animator) stopRetry() {
	if !a.retryOn {
		return
	}
	procKillTimerAnim.Call(0, animRetryTimerID)
	a.retryOn = false
}

// retryAttach 在线程重试定时器到点时尝试重新挂载并继续播放。
func (a *animator) retryAttach() {
	if a.anim == nil || a.hwnd != 0 {
		a.stopRetry()
		return
	}
	if err := a.attach(); err != nil {
		return
	}
	a.stopRetry()
	a.resetPlayback()
	a.syncSize()
	procInvalidateRectAnim.Call(a.hwnd, 0, 0)
	procSetTimerAnim.Call(a.hwnd, animTimerID, uintptr(frameDelayMs(a.anim, 0)), 0)
}

func (a *animator) syncSize() {
	if a.hwnd == 0 || a.host == 0 {
		return
	}
	var cr winRect
	procGetClientRectAnim.Call(a.host, uintptr(unsafe.Pointer(&cr)))
	w, h := int(cr.Right-cr.Left), int(cr.Bottom-cr.Top)
	if w <= 0 || h <= 0 || (w == a.winW && h == a.winH) {
		return
	}
	a.winW, a.winH = w, h
	procSetWindowPosAnim.Call(a.hwnd, 0, 0, 0, uintptr(w), uintptr(h), swpNoZOrder|swpNoActivate)
}

// onWindowGone 在渲染窗口收到 WM_NCDESTROY 时调用：若仍在播放（被父窗口销毁），安排重挂。
func (a *animator) onWindowGone(hwnd uintptr) {
	if a.hwnd != hwnd {
		return
	}
	a.hwnd = 0
	a.host = 0
	a.defView = 0
	a.workerW = 0
	a.containerIsHost = false
	a.winW, a.winH = 0, 0
	if a.anim != nil {
		a.scheduleRetry()
	}
}

// onTimer 处理帧定时器：暂停检测、推进帧、重置下一次定时。
func (a *animator) onTimer(hwnd uintptr) {
	if a == nil || a.hwnd != hwnd || a.anim == nil || len(a.anim.Frames) == 0 {
		return
	}
	if !isWindowHandle(a.host) {
		procKillTimerAnim.Call(hwnd, animTimerID)
		procDestroyWindowAnim.Call(hwnd)
		return
	}
	a.syncSize()
	if animPauseCheck(hwnd, a.host) {
		a.paused = true
		procSetTimerAnim.Call(hwnd, animTimerID, animRetryInterval, 0)
		return
	}
	if a.paused {
		a.paused = false
		procInvalidateRectAnim.Call(hwnd, 0, 0)
		procSetTimerAnim.Call(hwnd, animTimerID, uintptr(frameDelayMs(a.anim, a.frame)), 0)
		return
	}
	n := len(a.anim.Frames)
	if a.frame+1 < n {
		a.frame++
	} else {
		switch {
		case a.anim.LoopCount == 0:
			a.frame = 0
		case a.loopsLeft > 0:
			a.loopsLeft--
			a.frame = 0
		default:
			// 有限循环播放完毕：停留在最后一帧。
			procKillTimerAnim.Call(hwnd, animTimerID)
			return
		}
	}
	procInvalidateRectAnim.Call(hwnd, 0, 0)
	procSetTimerAnim.Call(hwnd, animTimerID, uintptr(frameDelayMs(a.anim, a.frame)), 0)
}

func frameDelayMs(anim *imagex.Animation, i int) int {
	if anim == nil || i < 0 || i >= len(anim.Frames) {
		return 100
	}
	ms := int(anim.Frames[i].Delay / 1e6)
	if ms < 20 {
		ms = 20
	}
	return ms
}

// onPaint 处理 WM_PAINT：把当前帧按 cover 方式居中裁切铺满窗口。
func (a *animator) onPaint(hwnd uintptr) uintptr {
	var ps winPaintStruct
	hdc, _, _ := procBeginPaintAnim.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if hdc != 0 {
		var rc winRect
		procGetClientRectAnim.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
		dw, dh := int(rc.Right-rc.Left), int(rc.Bottom-rc.Top)
		drawn := false
		if a != nil && a.hwnd == hwnd && a.anim != nil && dw > 0 && dh > 0 && a.frame >= 0 && a.frame < len(a.anim.Frames) {
			f := a.anim.Frames[a.frame]
			sw, sh := a.anim.Width, a.anim.Height
			if sw > 0 && sh > 0 && len(f.Pix) >= sw*sh*4 {
				sx, sy, cw, ch := 0, 0, sw, sh
				if int64(dw)*int64(sh) > int64(dh)*int64(sw) {
					// 窗口比图片更宽：裁掉源图上下。
					ch = int(int64(sw) * int64(dh) / int64(dw))
					if ch < 1 {
						ch = 1
					}
					sy = (sh - ch) / 2
				} else if int64(dw)*int64(sh) < int64(dh)*int64(sw) {
					// 窗口比图片更高（更窄）：裁掉源图左右。
					cw = int(int64(sh) * int64(dw) / int64(dh))
					if cw < 1 {
						cw = 1
					}
					sx = (sw - cw) / 2
				}
				bmi := winBitmapInfoHeader{
					Size:      uint32(unsafe.Sizeof(winBitmapInfoHeader{})),
					Width:     int32(sw),
					Height:    int32(-sh),
					Planes:    1,
					BitCount:  32,
					SizeImage: uint32(len(f.Pix)),
				}
				procSetStretchBltMode.Call(hdc, halftoneMode)
				procSetBrushOrgExAnim.Call(hdc, 0, 0, 0)
				procStretchDIBitsAnim.Call(hdc,
					0, 0, uintptr(dw), uintptr(dh),
					uintptr(sx), uintptr(sy), uintptr(cw), uintptr(ch),
					uintptr(unsafe.Pointer(&f.Pix[0])),
					uintptr(unsafe.Pointer(&bmi)),
					dibRGBColors, srcCopyROP)
				drawn = true
			}
		}
		if !drawn {
			if brush, _, _ := procCreateSolidBrushAnim.Call(0); brush != 0 {
				procFillRectAnim.Call(hdc, uintptr(unsafe.Pointer(&rc)), brush)
				procDeleteObjectAnim.Call(brush)
			}
		}
	}
	procEndPaintAnim.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	return 0
}

// shouldPauseAnim 在全屏前台窗口或桌面不可见时暂停动画刷新（保持当前帧，不消耗 CPU 推进）。
func shouldPauseAnim(hwnd, host uintptr) bool {
	if v, _, _ := procIsWindowVisibleAnim.Call(hwnd); v == 0 {
		return true
	}
	if v, _, _ := procIsWindowVisibleAnim.Call(host); v == 0 {
		return true
	}
	fg, _, _ := procGetForegroundWindow.Call()
	if fg == 0 {
		return false
	}
	if v, _, _ := procIsIconicAnim.Call(fg); v != 0 {
		return false
	}
	if v, _, _ := procIsWindowVisibleAnim.Call(fg); v == 0 {
		return false
	}
	var pid uint32
	procGetWindowThreadPID.Call(fg, uintptr(unsafe.Pointer(&pid)))
	if pid == uint32(os.Getpid()) {
		return false
	}
	switch windowClassName(fg) {
	case "Progman", "WorkerW", "Shell_TrayWnd", "Shell_SecondaryTrayWnd":
		return false
	}
	var r winRect
	if v, _, _ := procGetWindowRectAnim.Call(fg, uintptr(unsafe.Pointer(&r))); v == 0 {
		return false
	}
	mon, _, _ := procMonitorFromWindowAnim.Call(fg, monitorNearest)
	if mon == 0 {
		return false
	}
	var mi winMonitorInfo
	mi.Size = uint32(unsafe.Sizeof(mi))
	if v, _, _ := procGetMonitorInfoAnim.Call(mon, uintptr(unsafe.Pointer(&mi))); v == 0 {
		return false
	}
	// 覆盖整个显示器（最大化窗口的不可见边框略超显示器也算）。
	return r.Left <= mi.Monitor.Left+1 && r.Top <= mi.Monitor.Top+1 &&
		r.Right >= mi.Monitor.Right-1 && r.Bottom >= mi.Monitor.Bottom-1
}

func windowClassName(h uintptr) string {
	var buf [128]uint16
	n, _, _ := procGetClassNameAnim.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

func isWindowHandle(h uintptr) bool {
	if h == 0 {
		return false
	}
	r, _, _ := procIsWindowAnim.Call(h)
	return r != 0
}

// ensureAnimClass 注册一次渲染窗口类。
func ensureAnimClass() error {
	animCallbackOnce.Do(func() {
		animWndProcPtr = syscall.NewCallback(animWndProc)
	})
	if animClassAtom != 0 {
		return nil
	}
	inst, _, _ := procGetModuleHandleAnim.Call(0)
	wc := winWndClassEx{
		Size:      uint32(unsafe.Sizeof(winWndClassEx{})),
		WndProc:   animWndProcPtr,
		Instance:  inst,
		ClassName: animClassPtr,
	}
	atom, _, err := procRegisterClassExAnim.Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		if errno, ok := err.(syscall.Errno); ok && errno == 1410 { // ERROR_CLASS_ALREADY_EXISTS
			atom = 1
		} else {
			return model.Err("animated_wallpaper_failed", "RegisterClassExW: "+err.Error())
		}
	}
	animClassAtom = atom
	return nil
}

func animWndProc(hwnd, umsg, wparam, lparam uintptr) uintptr {
	switch uint32(umsg) {
	case wmEraseBkgndAnim:
		return 1
	case wmMouseActivateWin:
		return maNoActivateWin
	case wmNCHitTestWin:
		return ^uintptr(0) // HTTRANSPARENT
	case wmPaintAnim:
		if a := animState.Load(); a != nil {
			return a.onPaint(hwnd)
		}
		return 0
	case wmTimerAnim:
		if wparam == animTimerID {
			if a := animState.Load(); a != nil {
				a.onTimer(hwnd)
			}
		}
		return 0
	case wmDisplayChange:
		if a := animState.Load(); a != nil && a.hwnd == hwnd {
			a.syncSize()
			procInvalidateRectAnim.Call(hwnd, 0, 0)
		}
		return 0
	case wmNcDestroyAnim:
		if a := animState.Load(); a != nil {
			a.onWindowGone(hwnd)
		}
		// 继续交给 DefWindowProcW 做系统清理。
	case wmDestroyAnim:
		return 0
	}
	r, _, _ := procDefWindowProcAnim.Call(hwnd, umsg, wparam, lparam)
	return r
}

// findWallpaperHost 定位桌面壁纸层宿主窗口：
// 返回 host（渲染窗口父窗口）、containerIsHost（host 是否同时是 DefView 的直接父窗口，需要把自己放到 DefView 下方）、DefView，
// 以及 raised desktop 下用于保持最底层的壁纸 WorkerW（其余布局为 0）。
func findWallpaperHost() (host uintptr, containerIsHost bool, defView, workerW uintptr, err error) {
	progman, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(progmanClassPtr)), 0)
	if progman == 0 {
		return 0, false, 0, 0, model.Err("animated_wallpaper_failed", "Progman window not found")
	}
	// Windows 11 24H2+ raised desktop：Progman 带 WS_EX_NOREDIRECTIONBITMAP（自身没有 GDI 重定向表面），
	// DefView 是带 WS_EX_LAYERED 的直接子窗口。必须让 Explorer 在 Progman 内生成渲染壁纸的子 WorkerW，
	// 再把渲染窗口放到 DefView 之下、WorkerW 之上才会被桌面合成显示；否则窗口存在且在逐帧绘制，但桌面上看不到。
	ex, _, _ := procGetWindowLongPtrAnim.Call(progman, gwlExStyle)
	if ex&wsExNoRedirection != 0 {
		workerW = ensureRaisedWorkerW(progman)
		if dv := findWindowEx(progman, 0, "SHELLDLL_DefView"); dv != 0 {
			return progman, true, dv, workerW, nil
		}
	}
	// 经典布局：请求 Explorer 生成壁纸 WorkerW。
	triggerWallpaperWorker(progman)
	container := findTopLevelWithDefView()
	if container != 0 && container != progman {
		// 经典布局：包含 DefView 的顶层窗口下方紧邻的 WorkerW 才是壁纸宿主。
		if beside := findWindowEx(0, container, "WorkerW"); beside != 0 {
			return beside, false, 0, 0, nil
		}
	}
	if dv := findWindowEx(progman, 0, "SHELLDLL_DefView"); dv != 0 {
		// DefView 留在 Progman（含 24H2 未带 NOREDIRECTIONBITMAP 的兼容路径）。
		return progman, true, dv, 0, nil
	}
	if container != 0 {
		// 兜底：直接挂到 DefView 容器下方，至少不遮挡图标。
		if dv := findWindowEx(container, 0, "SHELLDLL_DefView"); dv != 0 {
			return container, true, dv, 0, nil
		}
	}
	return 0, false, 0, 0, model.Err("animated_wallpaper_failed", "desktop DefView window not found")
}

// ensureRaisedWorkerW 确保 raised desktop 下 Progman 拥有渲染壁纸的子 WorkerW，并返回它。
func ensureRaisedWorkerW(progman uintptr) uintptr {
	if w := findWindowEx(progman, 0, "WorkerW"); w != 0 {
		return w
	}
	var res uintptr
	procSendMessageTimeoutAnim.Call(progman, 0x052C, 0xD, 0x1, smtoAbortIfHung, 1000, uintptr(unsafe.Pointer(&res)))
	if w := findWindowEx(progman, 0, "WorkerW"); w != 0 {
		return w
	}
	procSendMessageTimeoutAnim.Call(progman, 0x052C, 0, 0, smtoAbortIfHung, 1000, uintptr(unsafe.Pointer(&res)))
	return findWindowEx(progman, 0, "WorkerW")
}

// ensureWorkerWZOrder 保持壁纸 WorkerW 位于 Progman 子窗口 Z 序最底层，避免盖住渲染窗口。
func ensureWorkerWZOrder(progman, workerW uintptr) {
	if progman == 0 || workerW == 0 || lastChildWindow(progman) == workerW {
		return
	}
	procSetWindowPosAnim.Call(workerW, hwndBottom, 0, 0, 0, 0, swpNoSize|swpNoMove|swpNoActivate)
}

var animChildEnumCallback = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
	animChildLast.Store(hwnd)
	return 1
})

// lastChildWindow 返回 parent 的最后一个后代窗口（Z 序最底层）。
func lastChildWindow(parent uintptr) uintptr {
	animChildLast.Store(0)
	procEnumChildWindowsAnim.Call(animChildEnumCallback, parent, 0)
	return animChildLast.Load()
}

func triggerWallpaperWorker(progman uintptr) {
	var res uintptr
	procSendMessageTimeoutAnim.Call(progman, 0x052C, 0xD, 0x1, smtoAbortIfHung, 1000, uintptr(unsafe.Pointer(&res)))
	procSendMessageTimeoutAnim.Call(progman, 0x052C, 0, 0, smtoAbortIfHung, 1000, uintptr(unsafe.Pointer(&res)))
}

func findWindowEx(parent, after uintptr, class string) uintptr {
	var cp *uint16
	switch class {
	case "WorkerW":
		cp = workerWClassPtr
	case "SHELLDLL_DefView":
		cp = defViewClassPtr
	default:
		return 0
	}
	h, _, _ := procFindWindowExW.Call(parent, after, uintptr(unsafe.Pointer(cp)), 0)
	return h
}

var animEnumCallback = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
	if animEnumFound.Load() != 0 {
		return 0
	}
	if dv := findWindowEx(hwnd, 0, "SHELLDLL_DefView"); dv != 0 {
		animEnumFound.Store(hwnd)
		return 0
	}
	return 1
})

// findTopLevelWithDefView 枚举顶层窗口，返回直接包含 SHELLDLL_DefView 的那个窗口。
func findTopLevelWithDefView() uintptr {
	animEnumFound.Store(0)
	procEnumWindows.Call(animEnumCallback, 0)
	return animEnumFound.Load()
}
