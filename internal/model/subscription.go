package model

import (
	"errors"
	"fmt"
)

// Subscription 是一个已添加的源包订阅及其上次成功拉取的缓存。
type Subscription struct {
	ID        string          `json:"id"`
	InputURL  string          `json:"input_url"` // 用户输入的原始地址
	RawURL    string          `json:"raw_url"`   // 归一化后的拉取地址
	Name      string          `json:"name"`      // 包名（来自源包）
	Version   string          `json:"version"`   // 包版本（来自源包）
	FetchedAt string          `json:"fetched_at"`
	Enabled   map[string]bool `json:"enabled"` // 源 id → 本地启用状态；缺省视为启用
	Sources   []PackSource    `json:"sources"` // 上次成功拉取的源列表
	Warnings  []Issue         `json:"warnings,omitempty"`
	ETag      string          `json:"etag,omitempty"`
	// LastError 是最近一次刷新失败的兜底描述（日志/兼容用）；
	// 界面文案由 LastErrCode + LastErrArgs 经 i18n 翻译得到。
	LastError   string   `json:"last_error,omitempty"`
	LastErrCode string   `json:"last_error_code,omitempty"`
	LastErrArgs []string `json:"last_error_args,omitempty"`
	// HasUpdate 仅在本次会话刷新得到新版本时为 true，用于界面提示"有更新"。
	HasUpdate bool `json:"-"`
}

// SourceEnabled 报告订阅内某条源在本地是否启用（未记录的默认启用）。
func (s Subscription) SourceEnabled(id string) bool {
	if v, ok := s.Enabled[id]; ok {
		return v
	}
	return true
}

// SetError 记录一次刷新错误（同时保留语言无关的错误码与参数）。
func (s *Subscription) SetError(err error) {
	if err == nil {
		s.ClearError()
		return
	}
	s.LastError = err.Error()
	s.LastErrArgs = nil
	var ce *CodedError
	if errors.As(err, &ce) {
		s.LastErrCode = ce.Code
		for _, a := range ce.Args {
			s.LastErrArgs = append(s.LastErrArgs, fmt.Sprint(a))
		}
		return
	}
	var coder ErrorCoder
	if errors.As(err, &coder) {
		s.LastErrCode = coder.Code()
		for _, a := range coder.ErrorArgs() {
			s.LastErrArgs = append(s.LastErrArgs, fmt.Sprint(a))
		}
		return
	}
	s.LastErrCode = "unknown"
	s.LastErrArgs = []string{err.Error()}
}

// ClearError 清除刷新错误状态。
func (s *Subscription) ClearError() {
	s.LastError = ""
	s.LastErrCode = ""
	s.LastErrArgs = nil
}
