//go:build windows

package win

import (
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

// 主窗口的静默启动与托盘点击提醒。
//
// viva 的 OpenWindow 创建窗口后会无条件 ShowWindow(SW_SHOWNORMAL) 并激活窗口，
// 而 Window.Hide 只是向消息循环异步投递隐藏消息，所以“启动时最小化到托盘”
// （尤其是开机自启的 --minimize）会先闪出一帧再消失。viva 没有启动即隐藏的选项，
// 这里在创建窗口前给当前线程装一个 WH_CBT 钩子：
//   - HCBT_CREATEWND 时按类名 VivaNativeWindow 认出 viva 主窗口并记下 HWND；
//   - ShowWindow 设置可见样式后、离开 ShowWindow 和消息循环之前会触发
//     HCBT_ACTIVATE（个别情况下是 HCBT_SETFOCUS），此时调用
//     DwmSetWindowAttribute(DWMWA_CLOAK) 罩住窗口；此时 viva 尚未发送首帧，
//     WM_PAINT 也还没处理，DWM 不会合成窗口，屏幕上不会出现窗口；
//   - viva 随后投递的 Hide 消息把窗口真正隐藏，调用方再解除 cloak。
//
// 钩子是线程级的，必须与创建窗口在同一个 OS 线程上：主协程需要 LockOSThread。
//
// 另外，viva Windows 托盘把单击和双击都映射为 primary 点击回调；窗口已经显示时
// 再次单击托盘需要由应用自己闪边框/任务栏提醒，FlashMainWindow 负责这件事。

var (
	dwmapiMW = syscall.NewLazyDLL("dwmapi.dll")

	procSetWindowsHookExW     = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx   = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx        = user32.NewProc("CallNextHookEx")
	procFlashWindowEx         = user32.NewProc("FlashWindowEx")
	procDwmSetWindowAttribute = dwmapiMW.NewProc("DwmSetWindowAttribute")
)

const (
	whCBTWin        = 5
	hcbtCreateWnd   = 3
	hcbtActivate    = 5
	hcbtSetFocus    = 9
	dwmwaCloak      = 13
	flashwCaption   = 0x00000001
	flashwTray      = 0x00000002
	flashwAllWin    = flashwCaption | flashwTray
	flashCountWin   = 3
	mainWindowClass = "VivaNativeWindow"
)

// flashWInfo 对应 Win32 FLASHWINFO。
type flashWInfo struct {
	Size    uint32
	Hwnd    uintptr
	Flags   uint32
	Count   uint32
	Timeout uint32
}

var (
	cbtHookProcOnce sync.Once
	cbtHookProc     uintptr

	cbtMu     sync.Mutex
	cbtHooked bool
	cbtArmed  atomic.Bool

	cbtPending atomic.Uintptr
	cbtCloaked atomic.Uintptr
	mainHwnd   atomic.Uintptr

	enumMainOnce  sync.Once
	enumMainProc  uintptr
	enumMainFound atomic.Uintptr
)

func setWindowCloak(hwnd uintptr, cloak bool) bool {
	var value int32
	if cloak {
		value = 1
	}
	r, _, _ := procDwmSetWindowAttribute.Call(hwnd, dwmwaCloak, uintptr(unsafe.Pointer(&value)), 4)
	return r == 0 // S_OK
}

// mainWindowCBTHook 是线程级 WH_CBT 钩子：认出 viva 主窗口并在它第一次被激活前罩住。
func mainWindowCBTHook(code int, wParam, lParam uintptr) uintptr {
	if code >= 0 {
		switch code {
		case hcbtCreateWnd:
			if cbtArmed.Load() && wParam != 0 && windowClassName(wParam) == mainWindowClass {
				mainHwnd.Store(wParam)
				cbtPending.Store(wParam)
			}
		case hcbtActivate, hcbtSetFocus:
			// 激活与获得焦点都是 ShowWindow 让窗口可见的同一次调用里同步发生的；
			// 两个入口都试一次，避免某些环境只触发其中之一而漏罩。
			if h := cbtPending.Load(); h != 0 && cbtArmed.Load() && wParam == h && cbtCloaked.Load() == 0 {
				if setWindowCloak(wParam, true) {
					cbtCloaked.Store(wParam)
				}
			}
		}
	}
	r, _, _ := procCallNextHookEx.Call(0, uintptr(code), wParam, lParam)
	return r
}

// ArmHiddenStart 在当前线程安装 WH_CBT 钩子，使随后创建并显示的 viva 主窗口
// 从第一帧起就被 DWM cloak 隐藏。创建窗口后的 OpenWindow 返回时调用
// DisarmHiddenStart；若返回值表明已 cloak，调用方需在隐藏窗口后调用
// ReleaseMainWindowCloak，或在托盘中不可用时立即调用它恢复显示。
//
// 必须在即将调用 OpenWindow 的同一个 OS 线程调用（主协程 LockOSThread）。
func ArmHiddenStart() {
	cbtPending.Store(0)
	cbtCloaked.Store(0)
	cbtArmed.Store(false)
	cbtHookProcOnce.Do(func() { cbtHookProc = syscall.NewCallback(mainWindowCBTHook) })
	tid, _, _ := procGetCurrentThreadID.Call()
	hook, _, _ := procSetWindowsHookExW.Call(whCBTWin, cbtHookProc, 0, tid)
	if hook == 0 {
		return
	}
	cbtArmed.Store(true)
	cbtMu.Lock()
	cbtHooked = true
	cbtMu.Unlock()
}

// DisarmHiddenStart 停止隐藏启动守卫并摘掉钩子；返回值表示主窗口是否已被 cloaked
// （为真时需由调用方择机 ReleaseMainWindowCloak）。可重复调用。
func DisarmHiddenStart() bool {
	cbtArmed.Store(false)
	cbtMu.Lock()
	hooked := cbtHooked
	cbtHooked = false
	cbtMu.Unlock()
	if hooked {
		procUnhookWindowsHookEx.Call(cbtHookProc)
	}
	cbtPending.Store(0)
	return cbtCloaked.Load() != 0
}

// ReleaseMainWindowCloak 解除主窗口的 DWM cloak，让窗口可以正常显示。可重复调用，
// 也可以在任意 goroutine 调用。
func ReleaseMainWindowCloak() {
	if h := cbtCloaked.Swap(0); h != 0 {
		setWindowCloak(h, false)
	}
}

// FlashMainWindow 让主窗口的标题栏和任务栏按钮闪烁几次，提醒用户窗口在哪里。
// 用于托盘图标被反复点击但窗口已经在屏幕上时。
func FlashMainWindow() {
	h := mainHwnd.Load()
	if h == 0 || !isWindowHandle(h) || windowClassName(h) != mainWindowClass {
		h = findMainWindow()
	}
	if h == 0 {
		return
	}
	mainHwnd.Store(h)
	fi := flashWInfo{
		Size:  uint32(unsafe.Sizeof(flashWInfo{})),
		Hwnd:  h,
		Flags: flashwAllWin,
		Count: flashCountWin,
	}
	procFlashWindowEx.Call(uintptr(unsafe.Pointer(&fi)))
}

// findMainWindow 枚举当前进程里可见的 viva 主窗口。
func findMainWindow() uintptr {
	enumMainOnce.Do(func() { enumMainProc = syscall.NewCallback(enumMainCallback) })
	enumMainFound.Store(0)
	procEnumWindows.Call(enumMainProc, 0)
	return enumMainFound.Load()
}

func enumMainCallback(hwnd, _ uintptr) uintptr {
	if windowClassName(hwnd) != mainWindowClass {
		return 1
	}
	var pid uint32
	procGetWindowThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid != uint32(os.Getpid()) {
		return 1
	}
	if v, _, _ := procIsWindowVisibleAnim.Call(hwnd); v == 0 {
		return 1
	}
	enumMainFound.Store(hwnd)
	return 0
}
