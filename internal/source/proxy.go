package source

import (
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// proxyConfig 是一组系统代理设置：http / https 为 HTTP 代理地址（https 请求经其 CONNECT 隧道），
// socks 为 SOCKS5 代理地址，override 为不走代理的主机列表（Windows ProxyOverride 原始条目）。
type proxyConfig struct {
	http     *url.URL
	https    *url.URL
	socks    *url.URL
	override []string
}

// systemProxyLoader 读取系统代理设置；Windows 下读取注册表，其他平台返回 false。
// 定义为变量以便测试替换。
var systemProxyLoader = readPlatformSystemProxy

// newProxyFunc 返回 http.Transport 使用的代理选择函数：
//   - 回环地址（localhost、127.0.0.0/8、::1）始终直连，不走代理；
//   - 设置了 HTTP_PROXY / HTTPS_PROXY 环境变量时按环境变量（含 NO_PROXY 规则）选择代理；
//   - 否则使用系统代理（Windows 为 Internet 选项/设置中的代理，含 ProxyOverride 绕过列表）。
func newProxyFunc() func(*http.Request) (*url.URL, error) {
	return func(req *http.Request) (*url.URL, error) {
		if req == nil || req.URL == nil {
			return nil, nil
		}
		host := strings.ToLower(req.URL.Hostname())
		if isLoopbackHost(host) {
			return nil, nil
		}
		if envProxyConfigured() {
			return http.ProxyFromEnvironment(req)
		}
		cfg, ok := systemProxyLoader()
		if !ok {
			return nil, nil
		}
		return cfg.urlFor(req.URL.Scheme, host, req.URL.Port()), nil
	}
}

// envProxyConfigured 报告是否通过环境变量显式配置了代理。
func envProxyConfigured() bool {
	for _, name := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy"} {
		if strings.TrimSpace(os.Getenv(name)) != "" {
			return true
		}
	}
	return false
}

// isLoopbackHost 报告 host（不含端口，可带 IPv6 方括号）是否为回环地址。
func isLoopbackHost(host string) bool {
	h := strings.Trim(strings.ToLower(strings.TrimSpace(host)), "[]")
	if h == "" {
		return false
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// urlFor 选择 scheme 对应的代理地址；命中原生绕过列表或回环地址时返回 nil。
func (c proxyConfig) urlFor(scheme, host, port string) *url.URL {
	if c.bypass(host, port) {
		return nil
	}
	if strings.EqualFold(scheme, "https") {
		if c.https != nil {
			return c.https
		}
		if c.http != nil {
			return c.http
		}
		return c.socks
	}
	if c.http != nil {
		return c.http
	}
	if c.socks != nil {
		return c.socks
	}
	return c.https
}

// bypass 报告 host 是否在 ProxyOverride 绕过列表内。
func (c proxyConfig) bypass(host, port string) bool {
	h := strings.Trim(strings.ToLower(strings.TrimSpace(host)), "[]")
	if h == "" {
		return false
	}
	if isLoopbackHost(h) {
		return true
	}
	isIP := net.ParseIP(h) != nil
	for _, pat := range c.override {
		if overrideMatches(pat, h, port, isIP) {
			return true
		}
	}
	return false
}

// overrideMatches 判断单条 ProxyOverride 规则是否命中主机。
// 支持 "*"（全部绕过）、"<local>"（不带点号的主机名）、"*"/"?" 通配符以及可选的 ":端口" 限定。
func overrideMatches(pat, host, port string, isIP bool) bool {
	pat = strings.ToLower(strings.TrimSpace(pat))
	if pat == "" {
		return false
	}
	if pat == "*" {
		return true
	}
	if pat == "<local>" {
		return !isIP && !strings.Contains(host, ".")
	}
	hostPat := pat
	if i := strings.LastIndexByte(pat, ':'); i > 0 && !strings.Contains(pat[:i], ":") && isDigits(pat[i+1:]) {
		hostPat = pat[:i]
		if port == "" || port != pat[i+1:] {
			return false
		}
	}
	if base, ok := strings.CutPrefix(hostPat, "*."); ok {
		// 通配子域同时匹配域名本身：*.example.com 也匹配 example.com。
		if host == base || strings.HasSuffix(host, "."+base) {
			return true
		}
	}
	return wildcardMatch(hostPat, host)
}

// wildcardMatch 以不区分大小写的方式匹配含 "*"（任意长度）与 "?"（单个字符）的模式。
func wildcardMatch(pattern, s string) bool {
	pi, si := 0, 0
	star, mark := -1, 0
	for si < len(s) {
		switch {
		case pi < len(pattern) && (pattern[pi] == '?' || pattern[pi] == s[si]):
			pi++
			si++
		case pi < len(pattern) && pattern[pi] == '*':
			star = pi
			mark = si
			pi++
		case star >= 0:
			pi = star + 1
			mark++
			si = mark
		default:
			return false
		}
	}
	for pi < len(pattern) && pattern[pi] == '*' {
		pi++
	}
	return pi == len(pattern)
}

// parseProxyServer 解析 Windows 注册表的 ProxyServer 值。支持两种写法：
//   - 单地址：host:port 或 [scheme://]host:port，同时用于 http 与 https（socks 前缀视为 SOCKS5）；
//   - 分协议：http=host:port;https=host:port;socks=host:port（socks 视为 SOCKS5）。
//
// 无法解析出任何可用地址时返回 nil。
func parseProxyServer(raw string) *proxyConfig {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	cfg := &proxyConfig{}
	if strings.Contains(s, "=") {
		for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ';' || r == ',' }) {
			kind, addr, ok := strings.Cut(part, "=")
			if !ok {
				continue
			}
			kind = strings.ToLower(strings.TrimSpace(kind))
			u := parseProxyAddress(addr, kind)
			if u == nil {
				continue
			}
			switch kind {
			case "http":
				cfg.http = u
			case "https":
				cfg.https = u
			case "socks", "socks4", "socks5":
				u.Scheme = "socks5"
				cfg.socks = u
			}
		}
	} else {
		u := parseProxyAddress(s, "http")
		if u == nil {
			return nil
		}
		if u.Scheme == "socks5" {
			cfg.socks = u
		} else {
			cfg.http = u
			cp := *u
			cfg.https = &cp
		}
	}
	if cfg.http == nil && cfg.https == nil && cfg.socks == nil {
		return nil
	}
	return cfg
}

// parseProxyAddress 把 "host:port" 或 "scheme://host:port" 归一化为代理 URL；缺省端口按协议补齐。
func parseProxyAddress(raw, kind string) *url.URL {
	addr := strings.TrimSpace(raw)
	if addr == "" {
		return nil
	}
	if strings.Contains(addr, "://") {
		u, err := url.Parse(addr)
		if err != nil || u.Hostname() == "" {
			return nil
		}
		switch strings.ToLower(u.Scheme) {
		case "http", "https":
			u.Scheme = strings.ToLower(u.Scheme)
		case "socks", "socks4", "socks5":
			u.Scheme = "socks5"
		default:
			return nil
		}
		fillProxyPort(u)
		return u
	}
	scheme := "http"
	switch kind {
	case "socks", "socks4", "socks5":
		scheme = "socks5"
	}
	u, err := url.Parse(scheme + "://" + addr)
	if err != nil || u.Hostname() == "" {
		return nil
	}
	fillProxyPort(u)
	return u
}

// fillProxyPort 在代理地址缺少端口时补上协议默认端口。
func fillProxyPort(u *url.URL) {
	if u.Port() != "" {
		return
	}
	port := "80"
	switch u.Scheme {
	case "https":
		port = "443"
	case "socks5":
		port = "1080"
	}
	u.Host = net.JoinHostPort(u.Hostname(), port)
}

// parseProxyOverride 把 Windows ProxyOverride 字符串（分号分隔）拆为小写条目列表。
func parseProxyOverride(raw string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == ';' || r == ',' }) {
		p := strings.ToLower(strings.TrimSpace(part))
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
