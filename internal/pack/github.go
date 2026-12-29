// Package pack 实现源包规范 Source Pack v1 的校验、GitHub 地址归一化与导出组装。
package pack

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
)

// 官方源仓库地址常量。
const (
	OfficialRepoURL = "https://github.com/X2ISPANDA/LittleBiDen-Source"
	OfficialRawURL  = "https://raw.githubusercontent.com/X2ISPANDA/LittleBiDen-Source/HEAD/pack.json"
)

// officialMirrorTemplates 是官方源包在官方地址网络不可达时的只读镜像模板（jsDelivr 加速的 GitHub 内容）。
// %s 处填入分支名（HEAD 映射为 main）。
var officialMirrorTemplates = []string{
	"https://fastly.jsdelivr.net/gh/X2ISPANDA/LittleBiDen-Source@%s/pack.json",
	"https://gcore.jsdelivr.net/gh/X2ISPANDA/LittleBiDen-Source@%s/pack.json",
}

// OfficialMirrorURLs 返回官方源包地址的镜像候选地址，供官方地址网络不可达时依次回退；
// 仅当 rawURL 指向官方源仓库的 pack.json 时返回候选，否则返回 nil。
func OfficialMirrorURLs(rawURL string) []string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(u.Hostname(), "raw.githubusercontent.com") {
		return nil
	}
	segs := splitPath(u.Path)
	if len(segs) != 4 ||
		!strings.EqualFold(segs[0], "X2ISPANDA") ||
		!strings.EqualFold(segs[1], "LittleBiDen-Source") ||
		!strings.EqualFold(segs[3], "pack.json") {
		return nil
	}
	ref := segs[2]
	if strings.EqualFold(ref, "HEAD") {
		ref = "main"
	}
	ref = url.PathEscape(ref)
	out := make([]string, 0, len(officialMirrorTemplates))
	for _, tpl := range officialMirrorTemplates {
		out = append(out, fmt.Sprintf(tpl, ref))
	}
	return out
}

// NormalizeURL 把用户输入的订阅地址归一化为可直接拉取源包 JSON 的地址：
//   - GitHub 仓库地址 https://github.com/<owner>/<repo> → https://raw.githubusercontent.com/<owner>/<repo>/HEAD/pack.json
//   - GitHub 文件页 https://github.com/<owner>/<repo>/blob/<ref>/<path> → https://raw.githubusercontent.com/<owner>/<repo>/<ref>/<path>
//   - 其他 https 地址原样使用；http 仅允许 localhost / 回环 / 局域网地址。
func NormalizeURL(input string) (string, error) {
	in := strings.TrimSpace(input)
	if in == "" {
		return "", model.Err("sub_url_empty")
	}
	u, err := url.Parse(in)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return "", model.Err("sub_url_invalid")
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	switch scheme {
	case "https":
	case "http":
		if !IsLocalHost(host) {
			return "", model.Err("sub_https_required")
		}
	default:
		return "", model.Err("sub_https_required")
	}
	u.Scheme = scheme
	u.Host = strings.ToLower(u.Host)
	u.Fragment = ""

	if host == "github.com" || host == "www.github.com" {
		segs := splitPath(u.Path)
		if len(segs) < 2 {
			return "", model.Err("sub_url_invalid")
		}
		owner := segs[0]
		repo := strings.TrimSuffix(segs[1], ".git")
		if owner == "" || repo == "" {
			return "", model.Err("sub_url_invalid")
		}
		switch {
		case len(segs) == 2:
			return fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/HEAD/pack.json", owner, repo), nil
		case len(segs) >= 5 && segs[2] == "blob":
			ref := segs[3]
			rest := strings.Join(segs[4:], "/")
			return fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s/%s", owner, repo, ref, rest), nil
		default:
			return "", model.Err("sub_use_raw")
		}
	}
	if host == "raw.githubusercontent.com" {
		// 已是 raw 地址：确保路径非空。
		if len(splitPath(u.Path)) < 3 {
			return "", model.Err("sub_url_invalid")
		}
		return u.String(), nil
	}
	if len(splitPath(u.Path)) == 0 {
		return "", model.Err("sub_url_invalid")
	}
	return u.String(), nil
}

// IsLocalHost 报告 host 是否为 localhost、回环地址或私有网段地址。
func IsLocalHost(host string) bool {
	h := strings.Trim(strings.ToLower(host), "[]")
	if h == "localhost" || h == "localhost.localdomain" {
		return true
	}
	ip := net.ParseIP(h)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate()
}

func splitPath(p string) []string {
	parts := strings.Split(p, "/")
	out := make([]string, 0, len(parts))
	for _, s := range parts {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// ValidateSourceURL 校验一条壁纸源的 URL：必填、仅 http/https、host 非空、长度受限。
func ValidateSourceURL(raw string) *model.CodedError {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return model.Err("url_empty")
	}
	if len(raw) > MaxURLLen {
		return model.Err("url_too_long")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return model.Err("url_scheme")
	}
	s := strings.ToLower(u.Scheme)
	if s != "http" && s != "https" {
		return model.Err("url_scheme")
	}
	return nil
}

// IsHTTPURL 报告 raw 是否为带 host 的 http/https 地址。
func IsHTTPURL(raw string) bool {
	return ValidateSourceURL(raw) == nil
}
