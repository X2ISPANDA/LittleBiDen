package imagex

import (
	"bytes"
	"image"
	"image/gif"
	"time"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
)

// 动图解码限制。
const (
	// MaxAnimationFrames 是单个动图允许的最大帧数。
	MaxAnimationFrames = 1000
	// MaxAnimationBytes 是动图全部合成帧占用的内存上限（每帧 Width×Height×4 字节）。
	MaxAnimationBytes = 192 << 20
)

// Frame 是动图合成后的一帧：Pix 为不透明 BGRA 像素（自上而下，步长 Width×4）。
type Frame struct {
	Pix   []byte
	Delay time.Duration
}

// Animation 是解码并合成好的动图。每帧尺寸均为 Width×Height、不透明，
// 透明区域在合成时铺黑色背景；帧不可修改，可在多个 goroutine 间只读共享。
type Animation struct {
	Width     int
	Height    int
	LoopCount int // 0 表示无限循环，-1 表示只播放一次，N>0 表示总共播放 N+1 次
	Frames    []Frame
}

// DecodeGIFAnimation 解码 GIF 全部帧并按 disposal 规则合成为完整画布，
// 输出可直接用于 GDI 绘制的 BGRA 帧；透明区域铺黑色。单帧 GIF 返回 1 帧的 Animation。
func DecodeGIFAnimation(data []byte) (*Animation, error) {
	info, err := Probe(data)
	if err != nil {
		return nil, err
	}
	if info.Format != "gif" {
		return nil, model.Err("unsupported_image")
	}
	g, err := gif.DecodeAll(bytes.NewReader(data))
	if err != nil {
		return nil, model.Err("image_decode_failed").WithFallback("decode gif: %v", err)
	}
	w, h := g.Config.Width, g.Config.Height
	if w <= 0 || h <= 0 {
		return nil, model.Err("image_decode_failed").WithFallback("invalid gif size %dx%d", w, h)
	}
	if int64(w)*int64(h) > MaxPixels {
		return nil, model.Err("image_too_large", w, h)
	}
	n := len(g.Image)
	if n == 0 {
		return nil, model.Err("image_decode_failed").WithFallback("gif has no frames")
	}
	if n > MaxAnimationFrames {
		return nil, model.Err("animation_too_large", n, MaxAnimationFrames)
	}
	frameBytes := int64(w) * int64(h) * 4
	if frameBytes*int64(n) > MaxAnimationBytes {
		return nil, model.Err("animation_too_large", n, MaxAnimationBytes>>20)
	}

	canvas := make([]byte, int(frameBytes))
	for i := 3; i < len(canvas); i += 4 {
		canvas[i] = 255 // 初始背景：不透明黑色
	}
	frames := make([]Frame, 0, n)
	for i, img := range g.Image {
		var disposal byte
		if i < len(g.Disposal) {
			disposal = g.Disposal[i]
		}
		var saved []byte
		if disposal == gif.DisposalPrevious {
			saved = append([]byte(nil), canvas...)
		}
		if img != nil {
			drawFrame(canvas, w, h, img)
		}
		pix := make([]byte, len(canvas))
		copy(pix, canvas)
		frames = append(frames, Frame{Pix: pix, Delay: frameDelay(g.Delay, i)})

		switch disposal {
		case gif.DisposalBackground:
			if img != nil {
				clearRect(canvas, w, h, img.Bounds())
			}
		case gif.DisposalPrevious:
			if saved != nil {
				copy(canvas, saved)
			}
		}
	}
	return &Animation{Width: w, Height: h, LoopCount: g.LoopCount, Frames: frames}, nil
}

// frameDelay 把 GIF 的 1/100 秒延迟换算为播放间隔：
// 0 或 1（10ms 及以下）按浏览器惯例视为 100ms，其余下限 20ms，避免过快闪烁并尊重 30/60ms 动图。
func frameDelay(delays []int, i int) time.Duration {
	cs := 0
	if i < len(delays) {
		cs = delays[i]
	}
	if cs <= 1 {
		return 100 * time.Millisecond
	}
	d := time.Duration(cs) * 10 * time.Millisecond
	if d < 20*time.Millisecond {
		return 20 * time.Millisecond
	}
	return d
}

// drawFrame 把一帧 Paletted 图像按透明索引叠加到 BGRA 画布上（透明像素保留原内容）。
func drawFrame(canvas []byte, cw, ch int, img *image.Paletted) {
	ob := img.Bounds()
	b := ob.Intersect(image.Rect(0, 0, cw, ch))
	if b.Empty() {
		return
	}
	type bgra struct{ b, g, r, a byte }
	pal := make([]bgra, len(img.Palette))
	for i, c := range img.Palette {
		r, g, bb, a := c.RGBA()
		if a == 0 {
			continue
		}
		pal[i] = bgra{byte(bb >> 8), byte(g >> 8), byte(r >> 8), 255}
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		srcRow := (y - ob.Min.Y) * img.Stride
		dst := (y*cw + b.Min.X) * 4
		for x := b.Min.X; x < b.Max.X; x++ {
			idx := int(img.Pix[srcRow+(x-ob.Min.X)])
			if idx < len(pal) {
				c := pal[idx]
				if c.a != 0 {
					canvas[dst] = c.b
					canvas[dst+1] = c.g
					canvas[dst+2] = c.r
					canvas[dst+3] = 255
				}
			}
			dst += 4
		}
	}
}

// clearRect 把画布上的矩形区域清为不透明黑色（GIF DisposalBackground）。
func clearRect(canvas []byte, cw, ch int, r image.Rectangle) {
	b := r.Intersect(image.Rect(0, 0, cw, ch))
	if b.Empty() {
		return
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		dst := (y*cw + b.Min.X) * 4
		for x := b.Min.X; x < b.Max.X; x++ {
			canvas[dst] = 0
			canvas[dst+1] = 0
			canvas[dst+2] = 0
			canvas[dst+3] = 255
			dst += 4
		}
	}
}
