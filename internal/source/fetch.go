package source

import (
	"context"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/X2ISPANDA/LittleBiDen/internal/imagex"
	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/X2ISPANDA/LittleBiDen/internal/pack"
)

// 默认网络参数。
const (
	DefaultUserAgent       = "LittleBiDen/0.1.2 (+https://github.com/X2ISPANDA/LittleBiDen)"
	DefaultMaxImageBytes   = 64 << 20 // 64 MiB
	DefaultMaxDataBytes    = 4 << 20  // 4 MiB（JSON / HTML 等文本响应）
	DefaultResolveTimeout  = 15 * time.Second
	DefaultDownloadTimeout = 30 * time.Second
	MaxRedirects           = 10
)

// Response 是一次 HTTP GET 的结果。
type Response struct {
	Body        []byte
	ETag        string
	ContentType string // 归一化后的媒体类型（小写、不含参数），如 "image/jpeg"
	FinalURL    string // 跟随重定向后的最终地址
	Status      int
	NotModified bool // 服务端返回 304
}

// Download 是一次图片下载的结果。
type Download struct {
	Data        []byte
	ContentType string
	FinalURL    string
}

// Fetcher 负责所有对外 HTTP 请求：解析源、下载图片、拉取源包。
// 零值不可用，请用 NewFetcher；字段可在测试中替换。
type Fetcher struct {
	Client          *http.Client
	MaxImageBytes   int64
	MaxDataBytes    int64
	UserAgent       string
	ResolveTimeout  time.Duration
	DownloadTimeout time.Duration
}

// NewFetcher 返回带默认参数、系统代理识别与重定向上限的 Fetcher。
// 代理选择顺序：环境变量（HTTP_PROXY / HTTPS_PROXY）优先，其次 Windows 系统代理；回环地址始终直连。
func NewFetcher() *Fetcher {
	f := &Fetcher{
		MaxImageBytes:   DefaultMaxImageBytes,
		MaxDataBytes:    DefaultMaxDataBytes,
		UserAgent:       DefaultUserAgent,
		ResolveTimeout:  DefaultResolveTimeout,
		DownloadTimeout: DefaultDownloadTimeout,
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = newProxyFunc()
	f.Client = &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= MaxRedirects {
				return model.Err("too_many_redirects", MaxRedirects)
			}
			if s := req.URL.Scheme; s != "http" && s != "https" {
				return model.Err("bad_redirect")
			}
			return nil
		},
	}
	return f
}

func (f *Fetcher) client() *http.Client {
	if f != nil && f.Client != nil {
		return f.Client
	}
	return http.DefaultClient
}

func (f *Fetcher) maxImage() int64 {
	if f != nil && f.MaxImageBytes > 0 {
		return f.MaxImageBytes
	}
	return DefaultMaxImageBytes
}

func (f *Fetcher) maxData() int64 {
	if f != nil && f.MaxDataBytes > 0 {
		return f.MaxDataBytes
	}
	return DefaultMaxDataBytes
}

func (f *Fetcher) userAgent() string {
	if f != nil && f.UserAgent != "" {
		return f.UserAgent
	}
	return DefaultUserAgent
}

func (f *Fetcher) resolveTimeout() time.Duration {
	if f != nil && f.ResolveTimeout > 0 {
		return f.ResolveTimeout
	}
	return DefaultResolveTimeout
}

func (f *Fetcher) downloadTimeout() time.Duration {
	if f != nil && f.DownloadTimeout > 0 {
		return f.DownloadTimeout
	}
	return DefaultDownloadTimeout
}

// Get 发起一次带 UA 的 GET，最多读取 maxBytes 字节（<=0 表示不限制外层上限，仍受内层约束）。
// etag 非空时带 If-None-Match，304 时返回 NotModified=true。
func (f *Fetcher) Get(ctx context.Context, rawurl string, maxBytes int64, etag, accept string) (*Response, error) {
	if err := pack.ValidateSourceURL(rawurl); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawurl, nil)
	if err != nil {
		return nil, model.Err("bad_url").WithFallback("%v", err)
	}
	req.Header.Set("User-Agent", f.userAgent())
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := f.client().Do(req)
	if err != nil {
		return nil, wrapNetErr(ctx, err)
	}
	defer resp.Body.Close()

	final := rawurl
	if resp.Request != nil && resp.Request.URL != nil {
		final = resp.Request.URL.String()
	}
	out := &Response{
		ETag:        resp.Header.Get("ETag"),
		ContentType: mediaType(resp.Header.Get("Content-Type")),
		FinalURL:    final,
		Status:      resp.StatusCode,
	}
	if resp.StatusCode == http.StatusNotModified {
		out.NotModified = true
		return out, nil
	}
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 32<<10))
		return nil, model.Err("http_status", resp.StatusCode)
	}
	body, err := readLimited(resp.Body, maxBytes)
	if err != nil {
		return nil, err
	}
	if len(body) == 0 {
		return nil, model.Err("empty_response")
	}
	out.Body = body
	return out, nil
}

// GetJSON 以 JSON 响应上限拉取文本（供批量导入的"从 API 获取值"使用）。
func (f *Fetcher) GetJSON(ctx context.Context, rawurl string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, f.resolveTimeout())
	defer cancel()
	resp, err := f.Get(ctx, rawurl, f.maxData(), "", "application/json, text/plain;q=0.9, */*;q=0.5")
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// Resolve 把一条源解析为图片直链地址（超时 15 秒，可在 ctx 中提前取消）。
func (f *Fetcher) Resolve(ctx context.Context, src model.Source) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, f.resolveTimeout())
	defer cancel()
	switch src.Method {
	case model.MethodDirect:
		return f.resolveDirect(ctx, src)
	case model.MethodJSON:
		return f.resolveJSON(ctx, src)
	default:
		return "", model.Err("unsupported_method", string(src.Method))
	}
}

// Test 测试一条源是否可以解析出图片地址，返回解析到的图片地址。
func (f *Fetcher) Test(ctx context.Context, src model.Source) (string, error) {
	return f.Resolve(ctx, src)
}

func (f *Fetcher) resolveDirect(ctx context.Context, src model.Source) (string, error) {
	if err := pack.ValidateSourceURL(src.URL); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSpace(src.URL), nil)
	if err != nil {
		return "", model.Err("bad_url").WithFallback("%v", err)
	}
	req.Header.Set("User-Agent", f.userAgent())
	req.Header.Set("Accept", "text/html,application/xhtml+xml,image/*;q=0.9,*/*;q=0.8")
	resp, err := f.client().Do(req)
	if err != nil {
		return "", wrapNetErr(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 32<<10))
		return "", model.Err("http_status", resp.StatusCode)
	}
	final := strings.TrimSpace(src.URL)
	if resp.Request != nil && resp.Request.URL != nil {
		final = resp.Request.URL.String()
	}
	ct := mediaType(resp.Header.Get("Content-Type"))
	// 响应本身就是图片：直接使用重定向后的最终地址，不必读取正文。
	if strings.HasPrefix(ct, "image/") {
		return final, nil
	}
	body, err := readLimited(resp.Body, f.maxData())
	if err != nil {
		var ce *model.CodedError
		if errors.As(err, &ce) && ce.Code == "empty_response" {
			return "", model.Err("not_image")
		}
		return "", err
	}
	// HTML 页面（Content-Type 含 text/html 或正文含 <img）：提取第一张可用图片。
	if strings.Contains(ct, "html") || looksLikeHTML(body) {
		base := resp.Request.URL
		if base == nil {
			base, _ = url.Parse(final)
		}
		if img, ok := ExtractImageFromHTML(body, base); ok {
			return img, nil
		}
		return "", model.Err("html_no_image")
	}
	// 未声明图片类型，但内容是已知图片格式（如 application/octet-stream）。
	if imagex.DetectFormat(body, ct) != "" {
		return final, nil
	}
	return "", model.Err("not_image")
}

func (f *Fetcher) resolveJSON(ctx context.Context, src model.Source) (string, error) {
	path := strings.TrimSpace(src.JSONPath)
	if path == "" {
		return "", model.Err("json_path_empty")
	}
	resp, err := f.Get(ctx, src.URL, f.maxData(), "", "application/json, text/plain;q=0.9, */*;q=0.5")
	if err != nil {
		return "", err
	}
	data, err := DecodeJSON(resp.Body)
	if err != nil {
		return "", model.Err("json_invalid").WithFallback("%v", err)
	}
	v, ok := ResolveJSONPath(data, path)
	if !ok {
		return "", model.Err("json_path_missing", path)
	}
	s, ok := v.(string)
	if !ok {
		return "", model.Err("json_path_type", path, describeValue(v))
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "", model.Err("json_path_empty", path)
	}
	if !pack.IsHTTPURL(s) {
		return "", model.Err("json_path_not_url", path)
	}
	return s, nil
}

// Download 下载图片（超时 30 秒，默认最大 64 MiB），校验响应不是 HTML 或未知格式。
func (f *Fetcher) Download(ctx context.Context, rawurl string) (*Download, error) {
	ctx, cancel := context.WithTimeout(ctx, f.downloadTimeout())
	defer cancel()
	resp, err := f.Get(ctx, rawurl, f.maxImage(), "", "image/webp,image/apng,image/*,*/*;q=0.8")
	if err != nil {
		return nil, err
	}
	if strings.Contains(resp.ContentType, "html") || strings.HasPrefix(resp.ContentType, "text/") {
		return nil, model.Err("not_image")
	}
	if imagex.DetectFormat(resp.Body, "") == "" {
		// 声称是图片但魔数未知：若是 HTML（登录页/错误页）按"不是图片"处理，否则按不支持格式处理。
		head := resp.Body
		if len(head) > 4096 {
			head = head[:4096]
		}
		if looksLikeHTML(head) {
			return nil, model.Err("not_image")
		}
		return nil, model.Err("unsupported_image")
	}
	return &Download{Data: resp.Body, ContentType: resp.ContentType, FinalURL: resp.FinalURL}, nil
}

// readLimited 读取 r 至多 maxBytes 字节；超过则返回 too_large；空内容返回 empty_response。
func readLimited(r io.Reader, maxBytes int64) ([]byte, error) {
	var (
		body []byte
		err  error
	)
	if maxBytes > 0 {
		body, err = io.ReadAll(io.LimitReader(r, maxBytes+1))
		if err == nil && int64(len(body)) > maxBytes {
			return nil, model.Err("too_large", maxBytes)
		}
	} else {
		body, err = io.ReadAll(r)
	}
	if err != nil {
		return nil, model.Err("net_error", err.Error()).WithFallback("%v", err)
	}
	if len(body) == 0 {
		return nil, model.Err("empty_response")
	}
	return body, nil
}

func mediaType(ct string) string {
	ct = strings.TrimSpace(ct)
	if ct == "" {
		return ""
	}
	if mt, _, err := mime.ParseMediaType(ct); err == nil {
		return strings.ToLower(mt)
	}
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = ct[:i]
	}
	return strings.ToLower(strings.TrimSpace(ct))
}

// wrapNetErr 把底层网络错误归一为编码错误：超时 → timeout，主动取消 → canceled，其余 → net_error。
func wrapNetErr(ctx context.Context, err error) error {
	var ce *model.CodedError
	if errors.As(err, &ce) {
		return ce
	}
	if errors.Is(err, context.Canceled) || (ctx != nil && errors.Is(ctx.Err(), context.Canceled)) {
		return model.Err("canceled")
	}
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		return model.Err("timeout").WithFallback("%v", err)
	}
	msg := err.Error()
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		msg = ue.Err.Error()
	}
	return model.Err("net_error", msg).WithFallback("%v", err)
}
