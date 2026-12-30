//go:build windows && manual

package win

import (
	"fmt"
	"hash/fnv"
	"os"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/X2ISPANDA/LittleBiDen/internal/imagex"
)

var (
	procManualPrintWindow      = user32.NewProc("PrintWindow")
	procManualGetDC            = user32.NewProc("GetDC")
	procManualReleaseDC        = user32.NewProc("ReleaseDC")
	procManualGetSystemMetrics = user32.NewProc("GetSystemMetrics")
	procManualCreateCompatDC   = gdi32Win.NewProc("CreateCompatibleDC")
	procManualCreateCompatBmp  = gdi32Win.NewProc("CreateCompatibleBitmap")
	procManualSelectObject     = gdi32Win.NewProc("SelectObject")
	procManualDeleteDC         = gdi32Win.NewProc("DeleteDC")
	procManualGetDIBits        = gdi32Win.NewProc("GetDIBits")
	procManualSetDpi           = user32.NewProc("SetProcessDpiAwarenessContext")
	procManualFillRect         = user32.NewProc("FillRect")
	manualFoundAnim            uintptr
)

var manualFindAnimCB = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
	if h := findWindowExAnyClass(hwnd, 0, "LittleBiDenAnimatedWallpaper"); h != 0 {
		manualFoundAnim = h
		return 0
	}
	return 1
})

func manualFindAnimWindow() uintptr {
	manualFoundAnim = 0
	procEnumWindows.Call(manualFindAnimCB, 0)
	return manualFoundAnim
}

func findWindowExAnyClass(parent, after uintptr, class string) uintptr {
	var cp *uint16
	switch class {
	case "LittleBiDenAnimatedWallpaper":
		cp = animClassPtr
	case "WorkerW":
		cp = workerWClassPtr
	case "SHELLDLL_DefView":
		cp = defViewClassPtr
	default:
		p, _ := syscall.UTF16PtrFromString(class)
		cp = p
	}
	h, _, _ := procFindWindowExW.Call(parent, after, uintptr(unsafe.Pointer(cp)), 0)
	return h
}

func manualProgmanSize() (int, int) {
	progman, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(progmanClassPtr)), 0)
	var cr winRect
	if progman != 0 {
		procGetClientRectAnim.Call(progman, uintptr(unsafe.Pointer(&cr)))
		if cr.Right > 0 && cr.Bottom > 0 {
			return int(cr.Right), int(cr.Bottom)
		}
	}
	sw, _, _ := procManualGetSystemMetrics.Call(0)
	sh, _, _ := procManualGetSystemMetrics.Call(1)
	return int(int32(sw)), int(int32(sh))
}

func captureProgman(w, h int) ([]byte, bool) {
	progman, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(progmanClassPtr)), 0)
	if progman == 0 {
		return nil, false
	}
	screenDC, _, _ := procManualGetDC.Call(0)
	mem, _, _ := procManualCreateCompatDC.Call(screenDC)
	bmp, _, _ := procManualCreateCompatBmp.Call(screenDC, uintptr(w), uintptr(h))
	old, _, _ := procManualSelectObject.Call(mem, bmp)
	r, _, _ := procManualPrintWindow.Call(progman, mem, 2)
	buf := make([]byte, w*h*4)
	bmi := winBitmapInfoHeader{
		Size:   uint32(unsafe.Sizeof(winBitmapInfoHeader{})),
		Width:  int32(w),
		Height: int32(-h),
		Planes: 1, BitCount: 32,
	}
	lines, _, _ := procManualGetDIBits.Call(mem, bmp, 0, uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&bmi)), 0)
	procManualSelectObject.Call(mem, old)
	procDeleteObjectAnim.Call(bmp)
	procManualDeleteDC.Call(mem)
	procManualReleaseDC.Call(0, screenDC)
	if r == 0 || lines == 0 {
		return nil, false
	}
	return buf, true
}

func colorShares(buf []byte, w, h int) map[string]float64 {
	counts := map[string]int{}
	total := 0
	for y := 0; y < h; y += 4 {
		row := y * w * 4
		for x := 0; x < w; x += 4 {
			o := row + x*4
			b, g, r := buf[o], buf[o+1], buf[o+2]
			name := "other"
			switch {
			case r > 180 && g < 90 && b < 90:
				name = "red"
			case g > 180 && r < 90 && b < 90:
				name = "green"
			case b > 180 && r < 90 && g < 90:
				name = "blue"
			}
			counts[name]++
			total++
		}
	}
	shares := make(map[string]float64, len(counts))
	for k, v := range counts {
		shares[k] = float64(v) / float64(total)
	}
	return shares
}

func bestColor(shares map[string]float64) (string, float64) {
	best, bestV := "other", 0.0
	for _, k := range []string{"red", "green", "blue"} {
		if shares[k] > bestV {
			best, bestV = k, shares[k]
		}
	}
	return best, bestV
}

func solidAnimation(w, h int, colors [][3]byte, delay time.Duration) *imagex.Animation {
	frames := make([]imagex.Frame, len(colors))
	for i, c := range colors {
		pix := make([]byte, w*h*4)
		for p := 0; p < len(pix); p += 4 {
			pix[p] = c[2]
			pix[p+1] = c[1]
			pix[p+2] = c[0]
			pix[p+3] = 255
		}
		frames[i] = imagex.Frame{Pix: pix, Delay: delay}
	}
	return &imagex.Animation{Width: w, Height: h, LoopCount: 0, Frames: frames}
}

func bufHash(buf []byte) uint64 {
	h := fnv.New64a()
	_, _ = h.Write(buf)
	return h.Sum64()
}

func TestManualAnimatedWallpaper(t *testing.T) {
	if os.Getenv("LBD_MANUAL") != "1" {
		t.Skip("set LBD_MANUAL=1 to run the real-desktop animated wallpaper check")
	}
	if err := procManualSetDpi.Find(); err == nil {
		procManualSetDpi.Call(^uintptr(3))
	}
	oldPause := animPauseCheck
	animPauseCheck = func(hwnd, host uintptr) bool {
		return false
	}
	defer func() { animPauseCheck = oldPause }()

	w, h := manualProgmanSize()
	t.Logf("Progman client size = %dx%d", w, h)
	if w <= 0 || h <= 0 {
		t.Fatal("invalid progman size")
	}
	ctrl := New()
	defer ctrl.StopAnimatedWallpaper()

	// ---- Phase A：三色循环动画，验证桌面层出现并在帧间切换 ----
	anim := solidAnimation(64, 36, [][3]byte{{255, 0, 0}, {0, 255, 0}, {0, 0, 255}}, 300*time.Millisecond)
	if err := ctrl.PlayAnimatedWallpaper(anim); err != nil {
		t.Fatalf("PlayAnimatedWallpaper: %v", err)
	}
	hwnd := manualFindAnimWindow()
	t.Logf("render child window = 0x%x", hwnd)
	if hwnd == 0 {
		t.Fatalf("animated wallpaper child window not found")
	}
	seen := map[string]int{}
	start := time.Now()
	for time.Since(start) < 5*time.Second {
		buf, ok := captureProgman(w, h)
		if !ok {
			t.Fatal("PrintWindow(Progman) failed")
		}
		shares := colorShares(buf, w, h)
		best, share := bestColor(shares)
		if share > 0.35 {
			seen[best]++
		}
		if seen["red"] >= 2 && seen["green"] >= 2 && seen["blue"] >= 2 {
			break
		}
		time.Sleep(70 * time.Millisecond)
	}
	t.Logf("phase A colors seen: %v", seen)
	if seen["red"] == 0 || seen["green"] == 0 || seen["blue"] == 0 {
		t.Fatalf("animation frames not observed on desktop: %v", seen)
	}

	// ---- Phase B：真实多帧 GIF（可选，通过 LBD_MANUAL_GIF 指定） ----
	if gifPath := os.Getenv("LBD_MANUAL_GIF"); gifPath != "" {
		data, err := os.ReadFile(gifPath)
		if err != nil {
			t.Fatalf("read manual gif: %v", err)
		}
		gifAnim, err := imagex.DecodeGIFAnimation(data)
		if err != nil {
			t.Fatalf("decode manual gif: %v", err)
		}
		t.Logf("real gif: %dx%d frames=%d loop=%d delay0=%v", gifAnim.Width, gifAnim.Height, len(gifAnim.Frames), gifAnim.LoopCount, gifAnim.Frames[0].Delay)
		if err := ctrl.PlayAnimatedWallpaper(gifAnim); err != nil {
			t.Fatalf("PlayAnimatedWallpaper(real gif): %v", err)
		}
		time.Sleep(200 * time.Millisecond)
		hashes := map[uint64]bool{}
		var t0 time.Time
		for i := 0; i < 4; i++ {
			buf, ok := captureProgman(w, h)
			if !ok {
				t.Fatal("PrintWindow(Progman) failed (real gif)")
			}
			hashes[bufHash(buf)] = true
			if i == 0 {
				t0 = time.Now()
			}
			time.Sleep(120 * time.Millisecond)
		}
		t.Logf("real gif distinct captured states = %d (capture loop %v)", len(hashes), time.Since(t0))
		if len(hashes) < 2 {
			t.Fatalf("real gif animation did not change frames")
		}
	}

	// ---- Phase C：GDI 缩放开销基准（540x300 → 屏幕尺寸，HALFTONE） ----
	if sw, sh := manualProgmanSize(); sw > 0 && sh > 0 {
		framePix := solidAnimation(540, 300, [][3]byte{{10, 20, 30}}, time.Second).Frames[0].Pix
		screenDC, _, _ := procManualGetDC.Call(0)
		mem, _, _ := procManualCreateCompatDC.Call(screenDC)
		bmp, _, _ := procManualCreateCompatBmp.Call(screenDC, uintptr(sw), uintptr(sh))
		old, _, _ := procManualSelectObject.Call(mem, bmp)
		bmi := winBitmapInfoHeader{
			Size:   uint32(unsafe.Sizeof(winBitmapInfoHeader{})),
			Width:  540,
			Height: -300,
			Planes: 1, BitCount: 32, SizeImage: uint32(len(framePix)),
		}
		// cover 裁切参数
		dw, dh := sw, sh
		sx, sy, cw, ch := 0, 0, 540, 300
		if int64(dw)*int64(ch) > int64(dh)*int64(cw) {
			ch = int(int64(cw) * int64(dh) / int64(dw))
			sy = (300 - ch) / 2
		} else if int64(dw)*int64(ch) < int64(dh)*int64(cw) {
			cw = int(int64(ch) * int64(dw) / int64(dh))
			sx = (540 - cw) / 2
		}
		var total, max time.Duration
		const iters = 20
		for i := 0; i < iters; i++ {
			st := time.Now()
			procSetStretchBltMode.Call(mem, halftoneMode)
			procSetBrushOrgExAnim.Call(mem, 0, 0, 0)
			procStretchDIBitsAnim.Call(mem,
				0, 0, uintptr(dw), uintptr(dh),
				uintptr(sx), uintptr(sy), uintptr(cw), uintptr(ch),
				uintptr(unsafe.Pointer(&framePix[0])),
				uintptr(unsafe.Pointer(&bmi)),
				dibRGBColors, srcCopyROP)
			d := time.Since(st)
			total += d
			if d > max {
				max = d
			}
		}
		procManualSelectObject.Call(mem, old)
		procDeleteObjectAnim.Call(bmp)
		procManualDeleteDC.Call(mem)
		procManualReleaseDC.Call(0, screenDC)
		t.Logf("GDI StretchDIBits HALFTONE 540x300 -> %dx%d: avg=%v max=%v", sw, sh, total/iters, max)
	}

	// ---- Stop：销毁渲染窗口，桌面恢复静态壁纸 ----
	ctrl.StopAnimatedWallpaper()
	if isWindowHandle(hwnd) {
		t.Fatalf("render window 0x%x still exists after Stop", hwnd)
	}
	if cur := manualFindAnimWindow(); cur == hwnd {
		t.Fatalf("render window 0x%x still found after Stop", hwnd)
	}
	buf, ok := captureProgman(w, h)
	if !ok {
		t.Fatal("PrintWindow(Progman) after stop failed")
	}
	shares := colorShares(buf, w, h)
	best, share := bestColor(shares)
	t.Logf("after stop: best=%s share=%.3f (other=%.3f)", best, share, shares["other"])
	if share > 0.5 {
		t.Fatalf("desktop still shows test animation after Stop: %s %.3f", best, share)
	}
	fmt.Println("manual animated wallpaper test done")
}
