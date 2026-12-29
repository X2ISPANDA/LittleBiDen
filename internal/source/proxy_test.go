package source

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseProxyServer(t *testing.T) {
	// 单地址：同时用于 http 与 https。
	cfg := parseProxyServer("127.0.0.1:7897")
	if cfg == nil || cfg.http == nil || cfg.https == nil || cfg.socks != nil {
		t.Fatalf("plain proxy = %+v", cfg)
	}
	if cfg.http.String() != "http://127.0.0.1:7897" || cfg.https.String() != "http://127.0.0.1:7897" {
		t.Fatalf("plain proxy urls = %v / %v", cfg.http, cfg.https)
	}

	// 显式 scheme、缺省端口。
	if c := parseProxyServer("http://proxy.local"); c == nil || c.http.String() != "http://proxy.local:80" {
		t.Fatalf("explicit http = %+v", c)
	}
	if c := parseProxyServer("socks5://127.0.0.1:1080"); c == nil || c.socks == nil || c.socks.String() != "socks5://127.0.0.1:1080" || c.http != nil {
		t.Fatalf("explicit socks = %+v", c)
	}

	// 分协议写法。
	cfg = parseProxyServer("http=127.0.0.1:8080;https=127.0.0.1:8443")
	if cfg == nil || cfg.http.String() != "http://127.0.0.1:8080" || cfg.https.String() != "http://127.0.0.1:8443" || cfg.socks != nil {
		t.Fatalf("per-scheme = %+v", cfg)
	}
	cfg = parseProxyServer("socks=127.0.0.1:1080")
	if cfg == nil || cfg.socks == nil || cfg.socks.String() != "socks5://127.0.0.1:1080" || cfg.http != nil || cfg.https != nil {
		t.Fatalf("socks only = %+v", cfg)
	}

	// 无效值。
	for _, raw := range []string{"", "   ", "http=", "ftp=127.0.0.1:21", "foo=bar", "://"} {
		if c := parseProxyServer(raw); c != nil {
			t.Errorf("parseProxyServer(%q) = %+v; want nil", raw, c)
		}
	}
}

func TestProxyConfigURLFor(t *testing.T) {
	httpProxy, _ := url.Parse("http://127.0.0.1:8080")
	httpsProxy, _ := url.Parse("http://127.0.0.1:8443")
	socksProxy, _ := url.Parse("socks5://127.0.0.1:1080")

	// 只配 http：https 也回退到它。
	cfg := proxyConfig{http: httpProxy}
	if u := cfg.urlFor("http", "example.com", ""); u != httpProxy {
		t.Errorf("http = %v", u)
	}
	if u := cfg.urlFor("https", "example.com", ""); u != httpProxy {
		t.Errorf("https fallback = %v", u)
	}
	// 分协议各用各的。
	cfg = proxyConfig{http: httpProxy, https: httpsProxy, socks: socksProxy}
	if u := cfg.urlFor("http", "example.com", ""); u != httpProxy {
		t.Errorf("http = %v", u)
	}
	if u := cfg.urlFor("https", "example.com", ""); u != httpsProxy {
		t.Errorf("https = %v", u)
	}
	// 只配 socks：两者都走 SOCKS5。
	cfg = proxyConfig{socks: socksProxy}
	if u := cfg.urlFor("http", "example.com", ""); u != socksProxy {
		t.Errorf("http via socks = %v", u)
	}
	if u := cfg.urlFor("https", "example.com", ""); u != socksProxy {
		t.Errorf("https via socks = %v", u)
	}
	// 空配置：直连。
	if u := (proxyConfig{}).urlFor("https", "example.com", ""); u != nil {
		t.Errorf("empty config = %v", u)
	}
}

func TestProxyOverrideBypass(t *testing.T) {
	cfg := proxyConfig{override: parseProxyOverride("localhost;127.*;10.*;172.16.*;192.168.*;*.example.com;intranet.local:8080;*:8081;<local>")}
	cases := []struct {
		host string
		port string
		want bool
	}{
		{"localhost", "", true},
		{"127.0.0.1", "", true},
		{"127.8.9.10", "", true},
		{"10.0.0.5", "", true},
		{"172.16.3.4", "", true},
		{"192.168.88.1", "", true},
		{"8.8.8.8", "", false},
		{"example.com", "", true}, // *.example.com 同时匹配域名本身
		{"sub.example.com", "", true},
		{"a.b.example.com", "", true},
		{"notexample.com", "", false},
		{"intranet.local", "8080", true},
		{"intranet.local", "80", false},
		{"whatever", "8081", true},
		{"router", "", true},         // <local>
		{"printer.local", "", false}, // 带点号不算 <local>
		{"::1", "", true},            // 回环地址始终绕过
		{"github.com", "", false},
	}
	for _, c := range cases {
		if got := cfg.bypass(c.host, c.port); got != c.want {
			t.Errorf("bypass(%q, %q) = %v; want %v", c.host, c.port, got, c.want)
		}
	}
	// "*" 绕过全部。
	all := proxyConfig{http: &url.URL{Scheme: "http", Host: "127.0.0.1:7897"}, override: []string{"*"}}
	if !all.bypass("github.com", "") || all.urlFor("https", "github.com", "") != nil {
		t.Error(`override "*" must bypass everything`)
	}
}

func TestNewProxyFunc(t *testing.T) {
	orig := systemProxyLoader
	t.Cleanup(func() { systemProxyLoader = orig })
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		t.Setenv(name, "")
	}

	proxyURL, _ := url.Parse("http://127.0.0.1:7897")
	systemProxyLoader = func() (proxyConfig, bool) {
		return proxyConfig{
			http:     proxyURL,
			https:    proxyURL,
			override: parseProxyOverride("*.internal;192.168.*"),
		}, true
	}
	pf := newProxyFunc()

	// 回环地址始终直连。
	for _, raw := range []string{"http://127.0.0.1:8080/a", "http://localhost:3000/b", "http://[::1]:9000/c", "https://sub.localhost/x"} {
		req, _ := http.NewRequest(http.MethodGet, raw, nil)
		if u, err := pf(req); err != nil || u != nil {
			t.Errorf("loopback %s: proxy=%v err=%v; want direct", raw, u, err)
		}
	}
	// 非回环地址走系统代理。
	for _, raw := range []string{
		"https://raw.githubusercontent.com/X2ISPANDA/LittleBiDen-Source/HEAD/pack.json",
		"http://picsum.photos/1920/1080",
	} {
		req, _ := http.NewRequest(http.MethodGet, raw, nil)
		u, err := pf(req)
		if err != nil || u == nil || u.String() != "http://127.0.0.1:7897" {
			t.Errorf("%s: proxy=%v err=%v; want system proxy", raw, u, err)
		}
	}
	// 绕过列表命中则直连。
	for _, raw := range []string{"https://git.internal/x", "http://192.168.1.9/x"} {
		req, _ := http.NewRequest(http.MethodGet, raw, nil)
		if u, err := pf(req); err != nil || u != nil {
			t.Errorf("bypass %s: proxy=%v err=%v; want direct", raw, u, err)
		}
	}
	// 系统代理未启用/不可用时直连。
	systemProxyLoader = func() (proxyConfig, bool) { return proxyConfig{}, false }
	req, _ := http.NewRequest(http.MethodGet, "https://raw.githubusercontent.com/x", nil)
	if u, err := pf(req); err != nil || u != nil {
		t.Errorf("no system proxy: proxy=%v err=%v; want direct", u, err)
	}
}

func TestEnvProxyConfigured(t *testing.T) {
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		t.Setenv(name, "")
	}
	if envProxyConfigured() {
		t.Fatal("no env proxy configured, want false")
	}
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:7897")
	if !envProxyConfigured() {
		t.Fatal("HTTPS_PROXY set, want true")
	}
}

func TestFetcherUsesSystemProxy(t *testing.T) {
	orig := systemProxyLoader
	t.Cleanup(func() { systemProxyLoader = orig })
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		t.Setenv(name, "")
	}

	var proxied atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied.Add(1)
		if r.URL.Host != "wallpaper.invalid" || r.URL.Path != "/pack.json" {
			http.Error(w, "unexpected target", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"via":"proxy"}`))
	}))
	defer proxy.Close()
	pu, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	systemProxyLoader = func() (proxyConfig, bool) { return proxyConfig{http: pu, https: pu}, true }

	f := NewFetcher()
	f.ResolveTimeout = 2 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	resp, err := f.Get(ctx, "http://wallpaper.invalid/pack.json", 0, "", "")
	if err != nil {
		t.Fatalf("Get via system proxy: %v", err)
	}
	if string(resp.Body) != `{"via":"proxy"}` || proxied.Load() != 1 {
		t.Fatalf("body=%q proxied=%d; want response via fake system proxy", resp.Body, proxied.Load())
	}

	// 回环地址请求即使启用了系统代理也直连。
	direct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"via":"direct"}`))
	}))
	defer direct.Close()
	resp, err = f.Get(ctx, direct.URL+"/pack.json", 0, "", "")
	if err != nil {
		t.Fatalf("Get loopback: %v", err)
	}
	if string(resp.Body) != `{"via":"direct"}` || proxied.Load() != 1 {
		t.Fatalf("loopback body=%q proxied=%d; loopback must bypass proxy", resp.Body, proxied.Load())
	}
}
