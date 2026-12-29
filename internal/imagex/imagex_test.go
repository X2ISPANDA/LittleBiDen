package imagex

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
)

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodeJPEG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodeGIF(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := gif.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// hugePNGHeader 构造只有 IHDR 的超大尺寸 PNG（用于测试像素上限，不需要真实像素数据）。
func hugePNGHeader(w, h uint32) []byte {
	var buf bytes.Buffer
	buf.Write([]byte("\x89PNG\r\n\x1a\n"))
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], w)
	binary.BigEndian.PutUint32(ihdr[4:8], h)
	ihdr[8] = 8 // bit depth
	ihdr[9] = 2 // color type RGB
	var chunk bytes.Buffer
	_ = binary.Write(&chunk, binary.BigEndian, uint32(13))
	chunk.WriteString("IHDR")
	chunk.Write(ihdr)
	_ = binary.Write(&chunk, binary.BigEndian, crc32.ChecksumIEEE(chunk.Bytes()[4:]))
	buf.Write(chunk.Bytes())
	return buf.Bytes()
}

func cerrCode(err error) string {
	if err == nil {
		return ""
	}
	if ce, ok := err.(*model.CodedError); ok {
		return ce.Code
	}
	return "?"
}

func TestDetectFormatAndExt(t *testing.T) {
	png := encodePNG(t, SolidColor(2, 2, color.White))
	jpg := encodeJPEG(t, SolidColor(2, 2, color.White))
	gifb := encodeGIF(t, SolidColor(2, 2, color.White))
	webp := []byte("RIFF\x10\x00\x00\x00WEBPVP8 ")
	cases := []struct {
		data []byte
		ct   string
		want string
	}{
		{png, "", "png"},
		{jpg, "", "jpeg"},
		{gifb, "", "gif"},
		{webp, "", "webp"},
		{[]byte("garbage"), "image/jpeg", "jpeg"},
		{[]byte("garbage"), "image/webp; charset=x", "webp"},
		{[]byte("garbage"), "text/html", ""},
		{[]byte("garbage"), "", ""},
		{nil, "", ""},
	}
	for _, c := range cases {
		if got := DetectFormat(c.data, c.ct); got != c.want {
			t.Errorf("DetectFormat(%q) = %q want %q", c.ct, got, c.want)
		}
	}
	exts := map[string]string{"jpeg": ".jpg", "png": ".png", "gif": ".gif", "webp": ".webp", "": ".img", "x": ".img"}
	for f, want := range exts {
		if got := Ext(f); got != want {
			t.Errorf("Ext(%q) = %q want %q", f, got, want)
		}
	}
}

func TestProbe(t *testing.T) {
	png := encodePNG(t, SolidColor(7, 3, color.White))
	jpg := encodeJPEG(t, SolidColor(9, 5, color.White))
	gifb := encodeGIF(t, SolidColor(4, 6, color.White))
	cases := []struct {
		data   []byte
		w, h   int
		format string
		code   string
	}{
		{png, 7, 3, "png", ""},
		{jpg, 9, 5, "jpeg", ""},
		{gifb, 4, 6, "gif", ""},
		{[]byte("not an image"), 0, 0, "", "unsupported_image"},
		{nil, 0, 0, "", "unsupported_image"},
		{[]byte("\xFF\xD8\xFF\xE0truncated"), 0, 0, "", "unsupported_image"},
		{hugePNGHeader(20000, 20000), 0, 0, "", "image_too_large"},
	}
	for i, c := range cases {
		info, err := Probe(c.data)
		if c.code != "" {
			if cerrCode(err) != c.code {
				t.Errorf("case %d: err=%v code=%q want %q", i, err, cerrCode(err), c.code)
			}
			continue
		}
		if err != nil || info.Width != c.w || info.Height != c.h || info.Format != c.format {
			t.Errorf("case %d: info=%+v err=%v", i, info, err)
		}
	}
}

func TestFitSize(t *testing.T) {
	cases := []struct{ w, h, max, tw, th int }{
		{1920, 1080, 1600, 1600, 900},
		{1080, 1920, 1600, 900, 1600},
		{800, 600, 1600, 800, 600}, // 不放大
		{10000, 100, 10, 10, 1},
		{100, 10000, 10, 1, 10},
		{0, 10, 10, 0, 0},
		{10, 0, 10, 0, 0},
		{50, 20, 0, 50, 20}, // 默认上限 1600，不放大
	}
	for _, c := range cases {
		tw, th := FitSize(c.w, c.h, c.max)
		if tw != c.tw || th != c.th {
			t.Errorf("FitSize(%d,%d,%d) = %d,%d want %d,%d", c.w, c.h, c.max, tw, th, c.tw, c.th)
		}
	}
}

func TestThumbnailScalesAndPremultipliesBGRA(t *testing.T) {
	// 纯红不透明图。
	src := image.NewRGBA(image.Rect(0, 0, 100, 50))
	for y := 0; y < 50; y++ {
		for x := 0; x < 100; x++ {
			src.SetRGBA(x, y, color.RGBA{R: 255, G: 0, B: 0, A: 255})
		}
	}
	bm, err := Thumbnail(encodePNG(t, src), 40)
	if err != nil {
		t.Fatal(err)
	}
	if bm.Width != 40 || bm.Height != 20 || bm.Stride != 160 || len(bm.Pix) != 160*20 {
		t.Fatalf("bitmap geometry wrong: %dx%d stride=%d len=%d", bm.Width, bm.Height, bm.Stride, len(bm.Pix))
	}
	// 预乘 BGRA：R=255 在字节 2；中间像素应为红色。
	off := (10*bm.Stride + 20*4)
	if bm.Pix[off] != 0 || bm.Pix[off+1] != 0 || bm.Pix[off+2] != 255 || bm.Pix[off+3] != 255 {
		t.Fatalf("pixel = %v, want premultiplied BGRA red", bm.Pix[off:off+4])
	}
	// 小于上限的图不放大，原尺寸输出。
	bm, err = Thumbnail(encodePNG(t, SolidColor(30, 20, color.RGBA{R: 0, G: 0, B: 255, A: 255})), 100)
	if err != nil {
		t.Fatal(err)
	}
	if bm.Width != 30 || bm.Height != 20 {
		t.Fatalf("small image must not upscale: %dx%d", bm.Width, bm.Height)
	}
	if bm.Pix[0] != 255 || bm.Pix[1] != 0 || bm.Pix[2] != 0 || bm.Pix[3] != 255 {
		t.Fatalf("pixel = %v, want BGRA blue", bm.Pix[:4])
	}
	// JPEG 与 GIF（取首帧）都可生成缩略图。
	for _, data := range [][]byte{
		encodeJPEG(t, SolidColor(60, 40, color.RGBA{R: 10, G: 200, B: 30, A: 255})),
		encodeGIF(t, SolidColor(25, 15, color.RGBA{R: 10, G: 200, B: 30, A: 255})),
	} {
		if _, err := Thumbnail(data, 20); err != nil {
			t.Errorf("thumbnail: %v", err)
		}
	}
	// 非图片数据 → unsupported_image；默认上限参数。
	if _, err := Thumbnail([]byte("junk"), 0); cerrCode(err) != "unsupported_image" {
		t.Errorf("junk thumbnail: %v", err)
	}
}

func TestToJPEG(t *testing.T) {
	// 64×36 的 WebP（Pillow 生成，RGB 渐变）。
	const tinyWebP = "UklGRtQAAABXRUJQVlA4IMgAAAAQBwCdASpAACQAPmEmjEWwIiEapQEABgSzAMIA9wS+H7+A5FoPRMsAZoiKy0z+RkZMe9xHCmM2f5ld6LdFB1R8MAD+/eK9WxhXHS43g+//5m3UqiLfJYuqunFpzrFGb0VNfWZe7msMkFTTh7oLjWkwx1x06dqgytO1ukbGrhARLJ3BlZnOAbxB1mbt5tVTjtSw3nNTZLliQYsLHrYkaTiVZGtaPsE/l9cPlzxvXUlxeAEX3/+TtTQRzCtxuAIrw6mWnV7o8qAAAA=="
	// 8×8 透明底、中心 4×4 纯红的 WebP（无损，带 alpha 通道）。
	const alphaWebP = "UklGRh4AAABXRUJQVlA4TBIAAAAvB8ABEA8Q8x/zH4zhieh/8AA="

	tiny, err := base64.StdEncoding.DecodeString(tinyWebP)
	if err != nil {
		t.Fatal(err)
	}
	jpg, err := ToJPEG(tiny)
	if err != nil {
		t.Fatalf("ToJPEG(tiny): %v", err)
	}
	if got := DetectFormat(jpg, ""); got != "jpeg" {
		t.Fatalf("transcoded format = %q, want jpeg", got)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(jpg))
	if err != nil || cfg.Width != 64 || cfg.Height != 36 {
		t.Fatalf("jpeg config = %+v err=%v, want 64x36", cfg, err)
	}

	// 透明区域铺白底：角上近白，中心近红。
	alpha, err := base64.StdEncoding.DecodeString(alphaWebP)
	if err != nil {
		t.Fatal(err)
	}
	jpg2, err := ToJPEG(alpha)
	if err != nil {
		t.Fatalf("ToJPEG(alpha): %v", err)
	}
	img, err := jpeg.Decode(bytes.NewReader(jpg2))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 8 || b.Dy() != 8 {
		t.Fatalf("alpha jpeg bounds = %v, want 8x8", b)
	}
	if r, g, bl, _ := img.At(0, 0).RGBA(); r>>8 < 220 || g>>8 < 220 || bl>>8 < 220 {
		t.Errorf("transparent corner not flattened to white: r=%d g=%d b=%d", r>>8, g>>8, bl>>8)
	}
	if r, g, bl, _ := img.At(4, 4).RGBA(); r>>8 < 200 || g>>8 > 60 || bl>>8 > 60 {
		t.Errorf("opaque center not red: r=%d g=%d b=%d", r>>8, g>>8, bl>>8)
	}

	// 非图片数据沿用 Probe 的错误码。
	if _, err := ToJPEG([]byte("junk")); cerrCode(err) != "unsupported_image" {
		t.Errorf("ToJPEG(junk) err = %v", err)
	}
}

// 动图 GIF 转 JPEG 只取首帧：首帧纯红、次帧纯蓝，转码结果应为红色。
func TestToJPEGFromAnimatedGIFUsesFirstFrame(t *testing.T) {
	pal := color.Palette{color.RGBA{R: 255, A: 255}, color.RGBA{B: 255, A: 255}}
	first := image.NewPaletted(image.Rect(0, 0, 16, 12), pal)
	second := image.NewPaletted(image.Rect(0, 0, 16, 12), pal)
	for i := range second.Pix {
		second.Pix[i] = 1
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, &gif.GIF{
		Image: []*image.Paletted{first, second},
		Delay: []int{5, 5},
	}); err != nil {
		t.Fatal(err)
	}
	jpg, err := ToJPEG(buf.Bytes())
	if err != nil {
		t.Fatalf("ToJPEG(gif): %v", err)
	}
	if got := DetectFormat(jpg, ""); got != "jpeg" {
		t.Fatalf("transcoded format = %q, want jpeg", got)
	}
	img, err := jpeg.Decode(bytes.NewReader(jpg))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 16 || b.Dy() != 12 {
		t.Fatalf("jpeg bounds = %v, want 16x12", b)
	}
	if r, g, b, _ := img.At(8, 6).RGBA(); r>>8 < 200 || g>>8 > 80 || b>>8 > 80 {
		t.Errorf("pixel = r%d g%d b%d, want first frame red", r>>8, g>>8, b>>8)
	}
}

func TestBitmapFromImageAndSolidColor(t *testing.T) {
	img := SolidColor(200, 100, color.RGBA{R: 0, G: 255, B: 0, A: 255})
	bm := BitmapFromImage(img, 50)
	if bm.Width != 50 || bm.Height != 25 || bm.Stride != 200 {
		t.Fatalf("scaled bitmap wrong: %dx%d", bm.Width, bm.Height)
	}
	bm2 := BitmapFromImage(SolidColor(10, 10, color.NRGBA{R: 255, G: 0, B: 0, A: 128}), 32)
	if bm2.Width != 10 || bm2.Height != 10 {
		t.Fatalf("no upscale expected: %dx%d", bm2.Width, bm2.Height)
	}
	// 半透明红：RGBA 预乘为 (128,0,0,128) → BGRA (0,0,128,128)。
	if bm2.Pix[0] != 0 || bm2.Pix[1] != 0 || bm2.Pix[2] != 128 || bm2.Pix[3] != 128 {
		t.Fatalf("premultiplied pixel = %v", bm2.Pix[:4])
	}
}
