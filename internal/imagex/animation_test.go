package imagex

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"testing"
	"time"
)

// bgraAt 返回合成画布上 (x,y) 的 BGRA 四字节。
func bgraAt(pix []byte, w, x, y int) [4]byte {
	o := (y*w + x) * 4
	return [4]byte{pix[o], pix[o+1], pix[o+2], pix[o+3]}
}

func encodeTestGIF(t *testing.T, w, h int, g *gif.GIF) []byte {
	t.Helper()
	g.Config = image.Config{Width: w, Height: h, ColorModel: color.Palette{color.Black, color.White}}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatalf("EncodeAll: %v", err)
	}
	return buf.Bytes()
}

func TestFrameDelay(t *testing.T) {
	cases := []struct {
		cs   []int
		i    int
		want time.Duration
	}{
		{nil, 0, 100 * time.Millisecond},
		{[]int{-1}, 0, 100 * time.Millisecond},
		{[]int{0, 1, 2, 3, 10, 60}, 0, 100 * time.Millisecond},
		{[]int{0, 1, 2, 3, 10, 60}, 1, 100 * time.Millisecond},
		{[]int{0, 1, 2, 3, 10, 60}, 2, 20 * time.Millisecond},
		{[]int{0, 1, 2, 3, 10, 60}, 3, 30 * time.Millisecond},
		{[]int{0, 1, 2, 3, 10, 60}, 4, 100 * time.Millisecond},
		{[]int{0, 1, 2, 3, 10, 60}, 5, 600 * time.Millisecond},
	}
	for _, c := range cases {
		if got := frameDelay(c.cs, c.i); got != c.want {
			t.Errorf("frameDelay(%v, %d) = %v, want %v", c.cs, c.i, got, c.want)
		}
	}
}

func TestDecodeGIFAnimationCompositesFrames(t *testing.T) {
	pal := color.Palette{
		color.RGBA{},               // 0 透明
		color.RGBA{R: 255, A: 255}, // 1 红
		color.RGBA{G: 255, A: 255}, // 2 绿
		color.RGBA{B: 255, A: 255}, // 3 蓝
	}
	// 4×4 画布。
	f1 := image.NewPaletted(image.Rect(0, 0, 4, 4), pal)
	for i := range f1.Pix {
		f1.Pix[i] = 1 // 全红
	}
	f2 := image.NewPaletted(image.Rect(2, 2, 3, 3), pal)
	f2.Pix[0] = 2 // (2,2) 绿点
	f3 := image.NewPaletted(image.Rect(0, 0, 4, 4), pal)
	f3.Pix[0] = 3 // (0,0) 蓝点，其余透明；disposal=background 已把 (2,2) 清黑
	f4 := image.NewPaletted(image.Rect(0, 0, 4, 4), pal)
	for i := range f4.Pix {
		f4.Pix[i] = 3 // 全蓝
	}
	data := encodeTestGIF(t, 4, 4, &gif.GIF{
		Image:     []*image.Paletted{f1, f2, f3, f4},
		Delay:     []int{0, 2, 5, 1},
		Disposal:  []byte{gif.DisposalNone, gif.DisposalBackground, gif.DisposalNone, gif.DisposalNone},
		LoopCount: 2,
	})
	anim, err := DecodeGIFAnimation(data)
	if err != nil {
		t.Fatalf("DecodeGIFAnimation: %v", err)
	}
	if anim.Width != 4 || anim.Height != 4 || len(anim.Frames) != 4 {
		t.Fatalf("anim = %dx%d %d frames, want 4x4 4 frames", anim.Width, anim.Height, len(anim.Frames))
	}
	if anim.LoopCount != 2 {
		t.Errorf("LoopCount = %d, want 2", anim.LoopCount)
	}
	wantDelays := []time.Duration{100 * time.Millisecond, 20 * time.Millisecond, 50 * time.Millisecond, 100 * time.Millisecond}
	for i, want := range wantDelays {
		if anim.Frames[i].Delay != want {
			t.Errorf("frame %d delay = %v, want %v", i, anim.Frames[i].Delay, want)
		}
		if len(anim.Frames[i].Pix) != 4*4*4 {
			t.Errorf("frame %d pix len = %d", i, len(anim.Frames[i].Pix))
		}
	}
	red := [4]byte{0, 0, 255, 255}
	green := [4]byte{0, 255, 0, 255}
	blue := [4]byte{255, 0, 0, 255}
	black := [4]byte{0, 0, 0, 255}

	// 第 1 帧全红。
	for _, p := range [][2]int{{0, 0}, {3, 3}, {2, 2}} {
		if got := bgraAt(anim.Frames[0].Pix, 4, p[0], p[1]); got != red {
			t.Errorf("frame0 (%d,%d) = %v, want red", p[0], p[1], got)
		}
	}
	// 第 2 帧：只有 (2,2) 变绿，其余保留红色。
	if got := bgraAt(anim.Frames[1].Pix, 4, 2, 2); got != green {
		t.Errorf("frame1 (2,2) = %v, want green", got)
	}
	if got := bgraAt(anim.Frames[1].Pix, 4, 0, 0); got != red {
		t.Errorf("frame1 (0,0) = %v, want red", got)
	}
	// 第 3 帧：(2,2) 已按背景清黑，(0,0) 蓝色，其余保留红色。
	if got := bgraAt(anim.Frames[2].Pix, 4, 2, 2); got != black {
		t.Errorf("frame2 (2,2) = %v, want black", got)
	}
	if got := bgraAt(anim.Frames[2].Pix, 4, 0, 0); got != blue {
		t.Errorf("frame2 (0,0) = %v, want blue", got)
	}
	if got := bgraAt(anim.Frames[2].Pix, 4, 3, 0); got != red {
		t.Errorf("frame2 (3,0) = %v, want red", got)
	}
	// 第 4 帧全蓝。
	for _, p := range [][2]int{{0, 0}, {2, 2}, {3, 3}} {
		if got := bgraAt(anim.Frames[3].Pix, 4, p[0], p[1]); got != blue {
			t.Errorf("frame3 (%d,%d) = %v, want blue", p[0], p[1], got)
		}
	}
}

func TestDecodeGIFAnimationDisposalPrevious(t *testing.T) {
	pal := color.Palette{
		color.RGBA{},
		color.RGBA{R: 255, A: 255},
		color.RGBA{G: 255, A: 255},
		color.RGBA{B: 255, A: 255},
	}
	f1 := image.NewPaletted(image.Rect(0, 0, 2, 2), pal)
	for i := range f1.Pix {
		f1.Pix[i] = 1 // 全红
	}
	f2 := image.NewPaletted(image.Rect(0, 0, 2, 2), pal)
	for i := range f2.Pix {
		f2.Pix[i] = 2 // 全绿，disposal=previous
	}
	f3 := image.NewPaletted(image.Rect(1, 1, 2, 2), pal)
	f3.Pix[0] = 3 // (1,1) 蓝，其余透明
	data := encodeTestGIF(t, 2, 2, &gif.GIF{
		Image:    []*image.Paletted{f1, f2, f3},
		Delay:    []int{10, 10, 10},
		Disposal: []byte{gif.DisposalNone, gif.DisposalPrevious, gif.DisposalNone},
	})
	anim, err := DecodeGIFAnimation(data)
	if err != nil {
		t.Fatalf("DecodeGIFAnimation: %v", err)
	}
	if len(anim.Frames) != 3 {
		t.Fatalf("frames = %d, want 3", len(anim.Frames))
	}
	red := [4]byte{0, 0, 255, 255}
	green := [4]byte{0, 255, 0, 255}
	blue := [4]byte{255, 0, 0, 255}
	// 第 2 帧显示全绿。
	if got := bgraAt(anim.Frames[1].Pix, 2, 0, 0); got != green {
		t.Errorf("frame1 (0,0) = %v, want green", got)
	}
	// 第 3 帧：disposal=previous 把画布恢复为第 1 帧的红色，再叠加 (1,1) 蓝色。
	if got := bgraAt(anim.Frames[2].Pix, 2, 1, 1); got != blue {
		t.Errorf("frame2 (1,1) = %v, want blue", got)
	}
	if got := bgraAt(anim.Frames[2].Pix, 2, 0, 0); got != red {
		t.Errorf("frame2 (0,0) = %v, want red", got)
	}
	if got := bgraAt(anim.Frames[2].Pix, 2, 1, 0); got != red {
		t.Errorf("frame2 (1,0) = %v, want red", got)
	}
}

func TestDecodeGIFAnimationRejectsNonGIFAndBadData(t *testing.T) {
	if _, err := DecodeGIFAnimation(encodePNG(t, image.NewRGBA(image.Rect(0, 0, 8, 8)))); err == nil {
		t.Error("PNG accepted as GIF animation")
	}
	if _, err := DecodeGIFAnimation([]byte("GIF89a not really a gif")); err == nil {
		t.Error("corrupt GIF accepted")
	}
	if _, err := DecodeGIFAnimation(nil); err == nil {
		t.Error("empty data accepted")
	}
}
