// Package imagex 提供图片格式探测、像素尺寸读取与为界面生成缩略图（预乘 BGRA 位图）的能力。
// 支持 JPEG、PNG、GIF（仅解码首帧用于预览）与 WebP。
package imagex

import (
	"bytes"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strings"

	_ "golang.org/x/image/webp"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
)

// 图片解码限制与默认值。
const (
	// MaxPixels 是允许解码的最大像素数（宽×高），防止小文件解压出超大位图耗尽内存。
	MaxPixels = 100_000_000
	// DefaultMaxEdge 是界面预览缩略图的默认最长边（像素）。
	DefaultMaxEdge = 1600
)

// Info 是图片的基本信息。
type Info struct {
	Width  int
	Height int
	Format string // "jpeg" | "png" | "gif" | "webp"
}

// DetectFormat 依据文件头魔数识别图片格式，返回 "jpeg"/"png"/"gif"/"webp"；
// 魔数无法识别时参考 content_type 仅用于扩展名判断，仍返回 "" 表示未知。
func DetectFormat(data []byte, contentType string) string {
	switch {
	case len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF:
		return "jpeg"
	case len(data) >= 8 && bytes.Equal(data[:8], []byte("\x89PNG\r\n\x1a\n")):
		return "png"
	case len(data) >= 6 && (bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a"))):
		return "gif"
	case len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return "webp"
	}
	switch mediaType(contentType) {
	case "image/jpeg", "image/jpg":
		return "jpeg"
	case "image/png":
		return "png"
	case "image/gif":
		return "gif"
	case "image/webp":
		return "webp"
	}
	return ""
}

// Ext 返回格式对应的文件扩展名（含点）；未知格式返回 ".img"。
func Ext(format string) string {
	switch format {
	case "jpeg":
		return ".jpg"
	case "png":
		return ".png"
	case "gif":
		return ".gif"
	case "webp":
		return ".webp"
	default:
		return ".img"
	}
}

// Probe 只读取文件头，返回图片像素尺寸与格式；不校验完整文件能否解码。
func Probe(data []byte) (Info, error) {
	if len(data) == 0 {
		return Info{}, model.Err("unsupported_image")
	}
	magic := DetectFormat(data, "")
	if magic == "" {
		return Info{}, model.Err("unsupported_image")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Info{}, model.Err("unsupported_image").WithFallback("decode config: %v", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return Info{}, model.Err("unsupported_image")
	}
	if int64(cfg.Width)*int64(cfg.Height) > MaxPixels {
		return Info{}, model.Err("image_too_large", cfg.Width, cfg.Height)
	}
	if format == "" {
		format = magic
	}
	return Info{Width: cfg.Width, Height: cfg.Height, Format: format}, nil
}

func mediaType(ct string) string {
	ct = strings.TrimSpace(ct)
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = ct[:i]
	}
	return strings.ToLower(strings.TrimSpace(ct))
}
