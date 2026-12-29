package imagex

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
)

// JPEGQuality 是 ToJPEG 重新编码时使用的 JPEG 质量。
const JPEGQuality = 90

// ToJPEG 解码图片（动图仅取首帧）并编码为 JPEG，透明区域铺白色背景。
// 用于在设置壁纸前把 WebP 等桌面壁纸不保证支持的格式转成通用格式。
func ToJPEG(data []byte) ([]byte, error) {
	if _, err := Probe(data); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, model.Err("image_decode_failed").WithFallback("decode: %v", err)
	}
	img = flattenOpaque(img)
	var buf bytes.Buffer
	buf.Grow(len(data))
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: JPEGQuality}); err != nil {
		return nil, model.Err("image_encode_failed").WithFallback("encode: %v", err)
	}
	return buf.Bytes(), nil
}

// flattenOpaque 在图片含透明像素时把它铺到白色背景上（JPEG 不支持透明通道）。
func flattenOpaque(img image.Image) image.Image {
	if o, ok := img.(interface{ Opaque() bool }); ok && o.Opaque() {
		return img
	}
	b := img.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Over)
	return dst
}
