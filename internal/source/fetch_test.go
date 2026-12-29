package source

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
)

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 200, G: 100, B: 50, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func jpegBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func errCode(err error) string {
	if err == nil {
		return ""
	}
	if ce, ok := err.(*model.CodedError); ok {
		return ce.Code
	}
	return "?"
}

func newTestFetcher() *Fetcher {
	f := NewFetcher()
	f.ResolveTimeout = 2 * time.Second
	f.DownloadTimeout = 2 * time.Second
	return f
}

func TestResolveDirectImageAndRedirect(t *testing.T) {
	png := pngBytes(t, 4, 3)
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/img.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
	})
	mux.HandleFunc("/redir", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srv.URL+"/img.png", http.StatusFound)
	})
	mux.HandleFunc("/octet", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(png)
	})
	mux.HandleFunc("/page", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><body><img data-src="x" src="data:image/png;base64,AAA"><img src="/img.png"></body></html>`))
	})
	mux.HandleFunc("/noimg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><body>no pictures here</body></html>`))
	})
	mux.HandleFunc("/text", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("hello"))
	})
	mux.HandleFunc("/missing", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	srv = httptest.NewServer(mux)
	defer srv.Close()

	f := newTestFetcher()
	ctx := context.Background()

	got, err := f.Resolve(ctx, model.Source{Method: model.MethodDirect, URL: srv.URL + "/img.png"})
	if err != nil || got != srv.URL+"/img.png" {
		t.Errorf("direct image: %q %v", got, err)
	}
	got, err = f.Resolve(ctx, model.Source{Method: model.MethodDirect, URL: srv.URL + "/redir"})
	if err != nil || got != srv.URL+"/img.png" {
		t.Errorf("redirect: %q %v", got, err)
	}
	got, err = f.Resolve(ctx, model.Source{Method: model.MethodDirect, URL: srv.URL + "/octet"})
	if err != nil || got != srv.URL+"/octet" {
		t.Errorf("octet-stream image: %q %v", got, err)
	}
	got, err = f.Resolve(ctx, model.Source{Method: model.MethodDirect, URL: srv.URL + "/page"})
	if err != nil || got != srv.URL+"/img.png" {
		t.Errorf("html page: %q %v", got, err)
	}
	if _, err = f.Resolve(ctx, model.Source{Method: model.MethodDirect, URL: srv.URL + "/noimg"}); errCode(err) != "html_no_image" {
		t.Errorf("no image page: %v", err)
	}
	if _, err = f.Resolve(ctx, model.Source{Method: model.MethodDirect, URL: srv.URL + "/text"}); errCode(err) != "not_image" {
		t.Errorf("text: %v", err)
	}
	if _, err = f.Resolve(ctx, model.Source{Method: model.MethodDirect, URL: srv.URL + "/missing"}); errCode(err) != "http_status" {
		t.Errorf("404: %v", err)
	}
	if _, err = f.Resolve(ctx, model.Source{Method: "bogus", URL: srv.URL + "/img.png"}); errCode(err) != "unsupported_method" {
		t.Errorf("bogus method: %v", err)
	}
	if _, err = f.Resolve(ctx, model.Source{Method: model.MethodDirect, URL: "file:///c:/x.jpg"}); errCode(err) != "url_scheme" {
		t.Errorf("file url: %v", err)
	}
}

func TestResolveJSON(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"items":[{"url":"https://cdn.example.com/a.jpg"}]},"num":5,"empty":"","bad":"notaurl"}`))
	})
	mux.HandleFunc("/bad", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{not json`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	f := newTestFetcher()
	ctx := context.Background()
	cases := []struct {
		path string
		want string
		code string
	}{
		{"data.items.0.url", "https://cdn.example.com/a.jpg", ""},
		{"data.items.1.url", "", "json_path_missing"},
		{"num", "", "json_path_type"},
		{"empty", "", "json_path_empty"},
		{"bad", "", "json_path_not_url"},
		{"", "", "json_path_empty"},
	}
	for _, c := range cases {
		got, err := f.Resolve(ctx, model.Source{Method: model.MethodJSON, URL: srv.URL + "/ok", JSONPath: c.path})
		if c.code == "" {
			if err != nil || got != c.want {
				t.Errorf("path %q: got %q err %v", c.path, got, err)
			}
		} else if errCode(err) != c.code {
			t.Errorf("path %q: err %v code %q want %q", c.path, err, errCode(err), c.code)
		}
	}
	if _, err := f.Resolve(ctx, model.Source{Method: model.MethodJSON, URL: srv.URL + "/bad", JSONPath: "a"}); errCode(err) != "json_invalid" {
		t.Errorf("invalid json: %v", err)
	}
}

func TestGetETagAndLimits(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/etag", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	mux.HandleFunc("/big", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bytes.Repeat([]byte("a"), 2048))
	})
	mux.HandleFunc("/empty", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	f := newTestFetcher()
	ctx := context.Background()

	r1, err := f.Get(ctx, srv.URL+"/etag", 1024, "", "")
	if err != nil || r1.NotModified || r1.ETag != `"v1"` || string(r1.Body) != `{"ok":true}` {
		t.Fatalf("first get: %+v %v", r1, err)
	}
	r2, err := f.Get(ctx, srv.URL+"/etag", 1024, `"v1"`, "")
	if err != nil || !r2.NotModified {
		t.Fatalf("conditional get: %+v %v", r2, err)
	}
	if _, err := f.Get(ctx, srv.URL+"/big", 512, "", ""); errCode(err) != "too_large" {
		t.Errorf("too large: %v", err)
	}
	if _, err := f.Get(ctx, srv.URL+"/empty", 512, "", ""); errCode(err) != "empty_response" {
		t.Errorf("empty: %v", err)
	}
}

func TestDownloadValidatesFormat(t *testing.T) {
	png := pngBytes(t, 5, 5)
	jpg := jpegBytes(t, 8, 6)
	mux := http.NewServeMux()
	mux.HandleFunc("/p.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
	})
	mux.HandleFunc("/j.jpg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(jpg)
	})
	mux.HandleFunc("/html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html></html>"))
	})
	mux.HandleFunc("/unknown", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte("plain bytes, not an image"))
	})
	mux.HandleFunc("/htmlcontent", func(w http.ResponseWriter, r *http.Request) {
		// 伪装成图片内容类型的 HTML 也会被魔数识别为未知/文本而被拒。
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("<html><body>login</body></html>"))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	f := newTestFetcher()
	f.MaxImageBytes = 1 << 20
	ctx := context.Background()

	dl, err := f.Download(ctx, srv.URL+"/p.png")
	if err != nil || !bytes.Equal(dl.Data, png) || dl.ContentType != "image/png" {
		t.Fatalf("png download: %v", err)
	}
	dl, err = f.Download(ctx, srv.URL+"/j.jpg")
	if err != nil || !bytes.Equal(dl.Data, jpg) {
		t.Fatalf("jpeg download: %v", err)
	}
	if _, err := f.Download(ctx, srv.URL+"/html"); errCode(err) != "not_image" {
		t.Errorf("html: %v", err)
	}
	if _, err := f.Download(ctx, srv.URL+"/unknown"); errCode(err) != "unsupported_image" {
		t.Errorf("unknown: %v", err)
	}
	if _, err := f.Download(ctx, srv.URL+"/htmlcontent"); errCode(err) != "not_image" {
		t.Errorf("html pretending to be png: %v", err)
	}
	// 超过大小上限。
	f.MaxImageBytes = 10
	if _, err := f.Download(ctx, srv.URL+"/p.png"); errCode(err) != "too_large" {
		t.Errorf("too large image: %v", err)
	}
}

func TestTimeoutCancelAndRedirectLoop(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
	})
	mux.HandleFunc("/loop", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/loop", http.StatusFound)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	f := newTestFetcher()
	f.ResolveTimeout = 80 * time.Millisecond
	if _, err := f.Resolve(context.Background(), model.Source{Method: model.MethodDirect, URL: srv.URL + "/slow"}); errCode(err) != "timeout" {
		t.Errorf("timeout: %v", err)
	}
	f.ResolveTimeout = 2 * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	if _, err := f.Resolve(ctx, model.Source{Method: model.MethodDirect, URL: srv.URL + "/slow"}); errCode(err) != "canceled" {
		t.Errorf("cancel: %v", err)
	}
	if _, err := f.Resolve(context.Background(), model.Source{Method: model.MethodDirect, URL: srv.URL + "/loop"}); errCode(err) != "too_many_redirects" {
		t.Errorf("redirect loop: %v", err)
	}
}

func TestExtractImageFromHTML(t *testing.T) {
	base, _ := http.NewRequest("GET", "https://example.com/dir/page.html", nil)
	b := base.URL
	cases := []struct {
		html string
		want string
		ok   bool
	}{
		{`<img src="a.jpg">`, "https://example.com/dir/a.jpg", true},
		{`<img src="/root.png">`, "https://example.com/root.png", true},
		{`<img src="//cdn.example.com/x.webp">`, "https://cdn.example.com/x.webp", true},
		{`<IMG SRC='https://other.com/a.png?x=1&amp;y=2'>`, "https://other.com/a.png?x=1&y=2", true},
		{`<img src="javascript:alert(1)"><img src="/ok.png">`, "https://example.com/ok.png", true},
		{`<img src="data:image/png;base64,AAAA">`, "", false},
		{`<img src="relative/img.jpg"/>`, "https://example.com/dir/relative/img.jpg", true},
		{`<p>no image</p>`, "", false},
	}
	for _, c := range cases {
		got, ok := ExtractImageFromHTML([]byte(c.html), b)
		if ok != c.ok || got != c.want {
			t.Errorf("ExtractImageFromHTML(%q) = %q,%v; want %q,%v", c.html, got, ok, c.want, c.ok)
		}
	}
	if _, ok := ExtractImageFromHTML([]byte(`<img src="/x.png">`), nil); ok {
		t.Error("nil base must fail")
	}
}

func TestResolveJSONPath(t *testing.T) {
	data, err := DecodeJSON([]byte(`{"a":{"b":[{"c":"x"},{"c":"y"}]},"n":1234567890123456789}`))
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := ResolveJSONPath(data, "a.b.1.c"); !ok || v != "y" {
		t.Errorf("a.b.1.c = %v %v", v, ok)
	}
	if _, ok := ResolveJSONPath(data, "a.b.2.c"); ok {
		t.Error("out of range should fail")
	}
	if _, ok := ResolveJSONPath(data, "a.b.x"); ok {
		t.Error("non-numeric index should fail")
	}
	if v, ok := ResolveJSONPath(data, "n"); !ok || !strings.Contains(strings.TrimSpace(v.(interface{ String() string }).String()), "1234567890123456789") {
		t.Errorf("number precision lost: %v", v)
	}
}
