// Package i18n 提供简体中文、繁體中文与 English 三套界面文案。
// 词条以 key 索引，占位符写作 {0}、{1}…，各语言可以自由调整语序。
package i18n

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
)

// Lang 是实际使用的界面语言。
type Lang string

const (
	ZhCN Lang = "zh-CN"
	ZhTW Lang = "zh-TW"
	En   Lang = "en"
)

// Catalog 是一套语言的词条表。
type Catalog map[string]string

// T 按 key 取文案并替换占位符；key 不存在时返回 key 本身（由测试保证不会发生）。
func (c Catalog) T(key string, args ...any) string {
	tpl, ok := c[key]
	if !ok {
		return key
	}
	return Format(tpl, args...)
}

// Format 把 tpl 中的 {0}、{1}… 替换为 args 对应项。
func Format(tpl string, args ...any) string {
	if len(args) == 0 || !strings.Contains(tpl, "{") {
		return tpl
	}
	var b strings.Builder
	b.Grow(len(tpl) + 16)
	for i := 0; i < len(tpl); {
		c := tpl[i]
		if c == '{' {
			end := strings.IndexByte(tpl[i:], '}')
			if end > 1 {
				if n, err := strconv.Atoi(tpl[i+1 : i+end]); err == nil && n >= 0 && n < len(args) {
					b.WriteString(fmt.Sprint(args[n]))
					i += end + 1
					continue
				}
			}
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

// Resolve 把设置中的语言值与系统语言解析为实际语言。
func Resolve(system, setting string) Lang {
	switch Lang(setting) {
	case ZhCN, ZhTW, En:
		return Lang(setting)
	}
	return MapSystem(system)
}

// MapSystem 把系统语言标签（如 zh-CN、zh-Hans-CN、zh-TW、zh-HK、en-US）映射到界面语言。
func MapSystem(tag string) Lang {
	t := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(tag, "_", "-")))
	switch {
	case t == "zh-cn", t == "zh-sg", strings.HasPrefix(t, "zh-hans"), t == "zh":
		return ZhCN
	case t == "zh-tw", t == "zh-hk", t == "zh-mo", strings.HasPrefix(t, "zh-hant"), strings.HasPrefix(t, "zh-hk"), strings.HasPrefix(t, "zh-tw"), strings.HasPrefix(t, "zh-mo"):
		return ZhTW
	default:
		return En
	}
}

// Catalogs 保存三套语言的词条。
var Catalogs = map[Lang]Catalog{
	ZhCN: zhCN,
	ZhTW: zhTW,
	En:   en,
}

// T 返回某语言下 key 的文案。
func (l Lang) T(key string, args ...any) string {
	c, ok := Catalogs[l]
	if !ok {
		c = Catalogs[En]
	}
	return c.T(key, args...)
}

// ValidLanguageSetting 报告 value 是否为合法的语言设置值（含 system）。
func ValidLanguageSetting(value string) bool {
	switch value {
	case model.LangSystem, model.LangZhCN, model.LangZhTW, model.LangEn:
		return true
	}
	return false
}

// LangLabel 返回语言的自称（不随界面语言变化）。
func LangLabel(l Lang) string {
	switch l {
	case ZhCN:
		return "简体中文"
	case ZhTW:
		return "繁體中文"
	default:
		return "English"
	}
}

// ErrorText 把任意错误翻译为当前语言文案：*model.CodedError 查 "err.<code>"；
// 未知错误原样返回其 Error()。
func (l Lang) ErrorText(err error) string {
	if err == nil {
		return ""
	}
	var ce *model.CodedError
	if errors.As(err, &ce) {
		return l.coded("err."+ce.Code, ce.Args)
	}
	var coder model.ErrorCoder
	if errors.As(err, &coder) {
		return l.coded("err."+coder.Code(), coder.ErrorArgs())
	}
	return err.Error()
}

// IssueText 把校验/导出问题翻译为当前语言文案。
func (l Lang) IssueText(is model.Issue) string {
	return l.coded("issue."+is.Code, is.IssueArgs())
}

// CodedText 按错误码 code（不含 "err." 前缀）取 "err.<code>" 文案并替换参数。
func (l Lang) CodedText(code string, args ...any) string {
	return l.coded("err."+code, args)
}

func (l Lang) coded(key string, args []any) string {
	c, ok := Catalogs[l]
	if !ok {
		c = Catalogs[En]
	}
	if tpl, ok := c[key]; ok {
		return Format(tpl, args...)
	}
	// 没有对应文案时退回英文，再退回 key。
	if tpl, ok := Catalogs[En][key]; ok {
		return Format(tpl, args...)
	}
	return key
}
