// Package model 定义小壁登的数据模型（源、源包、订阅、设置、收藏）与语言无关的编码错误。
package model

import (
	"fmt"
	"strings"
)

// Method 是壁纸源的解析方式。
type Method string

const (
	MethodDirect Method = "direct" // 直链图片；若响应是 HTML 则自动提取页面首张图片
	MethodJSON   Method = "json"   // JSON API + json_path 点路径
)

// ValidMethod 报告 m 是否为内置解析方式。
func ValidMethod(m Method) bool {
	return m == MethodDirect || m == MethodJSON
}

// Source 是合并视图中的一条壁纸源。
// 本地自定义源的 Origin 为空；订阅引入的源 Origin 为订阅（源包）id，且为只读。
type Source struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	URL         string   `json:"url"`
	Method      Method   `json:"method"`
	JSONPath    string   `json:"json_path,omitempty"`
	Group       string   `json:"group"`
	Tags        []string `json:"tags,omitempty"`
	NSFW        bool     `json:"nsfw,omitempty"`
	Enabled     bool     `json:"enabled"`
	Origin      string   `json:"-"`
	OriginName  string   `json:"-"` // 订阅包显示名；本地源为空
	Description string   `json:"-"`
}

// Key 返回界面与控制器使用的全局唯一键：本地源即 id，订阅源为 "<包 id>/<源 id>"。
func (s Source) Key() string {
	if s.Origin == "" {
		return s.ID
	}
	return s.Origin + "/" + s.ID
}

// Local 报告该源是否为本地自定义源（"我的源"）。
func (s Source) Local() bool { return s.Origin == "" }

// DefaultGroup 是源未填写分组时使用的分组名。
const DefaultGroup = "Default"

// LocalIDPrefix 是本地自定义源 id 的前缀。
const LocalIDPrefix = "local-"

// IsLocalID 报告 id 是否是本地自定义源的 id。
func IsLocalID(id string) bool {
	return strings.HasPrefix(id, LocalIDPrefix) && len(id) > len(LocalIDPrefix)
}

// IDPattern 说明：源包内的 id 只允许小写字母、数字、'-'、'_'。
// 这里提供一份纯函数校验，供 pack 与 app 共用。
func ValidSlug(s string, minLen, maxLen int) bool {
	if len(s) < minLen || len(s) > maxLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_'
		if !ok {
			return false
		}
	}
	return true
}

// CodedError 是语言无关的错误：Code 供界面层查 i18n 词典，Args 为占位符参数，
// Fallback 是日志与测试使用的英文兜底描述。所有内部包都返回 *CodedError，
// 界面层用 i18n 把它翻译为用户所选语言。
type CodedError struct {
	Code     string
	Args     []any
	Fallback string
}

// Err 构造一个编码错误。
func Err(code string, args ...any) *CodedError {
	return &CodedError{Code: code, Args: args}
}

// Error 实现 error；没有兜底文案时返回 Code。
func (e *CodedError) Error() string {
	if e == nil {
		return ""
	}
	if e.Fallback != "" {
		if len(e.Args) > 0 {
			return e.Fallback + ": " + fmt.Sprint(e.Args...)
		}
		return e.Fallback
	}
	return e.Code
}

// WithFallback 给错误附加英文兜底描述（可选）。
func (e *CodedError) WithFallback(format string, args ...any) *CodedError {
	e.Fallback = fmt.Sprintf(format, args...)
	return e
}

// ErrorCoder 由界面层用来提取错误码与参数（供 CodedError 之外的错误类型实现）。
type ErrorCoder interface {
	error
	Code() string
	ErrorArgs() []any
}
