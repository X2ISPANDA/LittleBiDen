package imagex

import (
	"bytes"
	"image"
	"image/color"
	"math"

	"golang.org/x/image/draw"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/vivaui/viva/gfx"
)

// Thumbnail 解码图片（GIF 等动图仅取首帧）并等比缩小到最长边不超过 maxEdge，
// 返回可直接交给 ui.Image 显示的预乘 BGRA 位图（gfx.Bitmap）。maxEdge <= 0 时使用 DefaultMaxEdge。
func Thumbnail(data []byte, maxEdge int) (*gfx.Bitmap, error) {
	return thumbnail(data, maxEdge, draw.CatmullRom)
}

// thumbnail 是可替换缩放算法（测试用）的内部实现。
func thumbnail(data []byte, maxEdge int, scaler draw.Scaler) (*gfx.Bitmap, error) {
	if maxEdge <= 0 {
		maxEdge = DefaultMaxEdge
	}
	info, err := Probe(data)
	if err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, model.Err("image_decode_failed").WithFallback("decode: %v", err)
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, model.Err("image_decode_failed").WithFallback("empty bounds")
	}
	if int64(w)*int64(h) > MaxPixels {
		return nil, model.Err("image_too_large", w, h)
	}
	_ = info
	tw, th := FitSize(w, h, maxEdge)

	// 先缩放/绘制到预乘 RGBA 图像，再转换为预乘 BGRA。
	dst := image.NewRGBA(image.Rect(0, 0, tw, th))
	if tw == w && th == h {
		draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Src)
	} else {
		scaler.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	}
	return rgbaToBitmap(dst), nil
}

// FitSize 返回把 w×h 等比缩放到最长边不超过 maxEdge 后的尺寸（不会放大；最小为 1×1）。
func FitSize(w, h, maxEdge int) (int, int) {
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	if maxEdge <= 0 {
		maxEdge = DefaultMaxEdge
	}
	long := w
	if h > long {
		long = h
	}
	if long <= maxEdge {
		return w, h
	}
	scale := float64(maxEdge) / float64(long)
	tw := int(math.Round(float64(w) * scale))
	th := int(math.Round(float64(h) * scale))
	if tw < 1 {
		tw = 1
	}
	if th < 1 {
		th = 1
	}
	return tw, th
}

// rgbaToBitmap 把预乘 RGBA 图像转换为顶行在前的预乘 BGRA gfx.Bitmap。
func rgbaToBitmap(src *image.RGBA) *gfx.Bitmap {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	stride := w * 4
	pix := make([]byte, stride*h)
	for y := 0; y < h; y++ {
		row := src.Pix[y*src.Stride : y*src.Stride+w*4]
		out := pix[y*stride : y*stride+stride]
		for x := 0; x < w; x++ {
			r, g, b, a := row[x*4], row[x*4+1], row[x*4+2], row[x*4+3]
			out[x*4] = b
			out[x*4+1] = g
			out[x*4+2] = r
			out[x*4+3] = a
		}
	}
	return &gfx.Bitmap{Pix: pix, Width: w, Height: h, Stride: stride}
}

// BitmapFromImage 把任意 image.Image 转为最长边不超过 maxEdge 的预乘 BGRA 位图（供图标缩放等使用）。
func BitmapFromImage(img image.Image, maxEdge int) *gfx.Bitmap {
	b := img.Bounds()
	tw, th := FitSize(b.Dx(), b.Dy(), maxEdge)
	dst := image.NewRGBA(image.Rect(0, 0, tw, th))
	if tw == b.Dx() && th == b.Dy() {
		draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Src)
	} else {
		draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	}
	return rgbaToBitmap(dst)
}

// SolidColor 便于测试与占位：生成一个纯色图像。
func SolidColor(w, h int, c color.Color) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: c}, image.Point{}, draw.Src)
	return img
}
