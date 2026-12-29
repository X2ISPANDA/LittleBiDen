// Package source 实现壁纸源的解析（direct / json）、下载、批量测试与批量展开。
package source

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/X2ISPANDA/LittleBiDen/internal/pack"
)

// ResolveJSONPath 按点分路径从 JSON 数据中取值。
// 字符串段表示对象键，数字段表示数组下标（如 data.0.path、items.0.url、message）。
func ResolveJSONPath(data any, path string) (any, bool) {
	path = strings.TrimSpace(path)
	if path == "" {
		return data, true
	}
	cur := data
	for _, seg := range strings.Split(path, ".") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			return nil, false
		}
		switch node := cur.(type) {
		case map[string]any:
			v, ok := node[seg]
			if !ok {
				return nil, false
			}
			cur = v
		case []any:
			idx, err := strconv.Atoi(seg)
			if err != nil || idx < 0 || idx >= len(node) {
				return nil, false
			}
			cur = node[idx]
		default:
			return nil, false
		}
	}
	return cur, true
}

// DecodeJSON 解析 JSON 文本，数字保留为 json.Number 以免大整数丢精度。
func DecodeJSON(raw []byte) (any, error) {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

// 注意：src 前必须是空白（避免匹配 data-src 之类的属性）。
var imgSrcRe = regexp.MustCompile(`(?is)<img\b[^>]*?\s+src\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>` + "`" + `]+))`)

// ExtractImageFromHTML 提取 HTML 页面中第一张可用的 <img> 的 src 并解析为绝对地址（支持 //、/、相对路径）。
// data:、javascript:、blob: 等不可用地址会被跳过；只返回 http/https 地址。
func ExtractImageFromHTML(body []byte, base *url.URL) (string, bool) {
	if base == nil {
		return "", false
	}
	matches := imgSrcRe.FindAllSubmatch(body, -1)
	for _, m := range matches {
		var src string
		for _, g := range m[1:] {
			if len(g) > 0 {
				src = string(g)
				break
			}
		}
		src = strings.TrimSpace(htmlUnescape(src))
		if src == "" {
			continue
		}
		low := strings.ToLower(src)
		if strings.HasPrefix(low, "data:") || strings.HasPrefix(low, "javascript:") || strings.HasPrefix(low, "blob:") {
			continue
		}
		ref, err := url.Parse(src)
		if err != nil {
			continue
		}
		abs := base.ResolveReference(ref)
		if !pack.IsHTTPURL(abs.String()) {
			continue
		}
		return abs.String(), true
	}
	return "", false
}

func htmlUnescape(s string) string {
	if !strings.Contains(s, "&") {
		return s
	}
	r := strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`, "&#39;", "'", "&#x2F;", "/", "&#47;", "/")
	return r.Replace(s)
}

// looksLikeHTML 粗略判断响应体是否为 HTML 页面。
func looksLikeHTML(body []byte) bool {
	low := strings.ToLower(string(body))
	return strings.Contains(low, "<html") || strings.Contains(low, "<img") || strings.Contains(low, "<!doctype html")
}

func describeValue(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "bool"
	case json.Number, float64:
		return "number"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	default:
		return fmt.Sprintf("%T", v)
	}
}
