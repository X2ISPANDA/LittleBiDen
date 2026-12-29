package app

import (
	"strings"
	"unicode/utf8"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/X2ISPANDA/LittleBiDen/internal/pack"
)

// normalizeLocalSource 去空白并补齐默认值（不修改 ID）。
func normalizeLocalSource(src *model.Source) {
	src.Name = strings.TrimSpace(src.Name)
	src.URL = strings.TrimSpace(src.URL)
	src.JSONPath = strings.TrimSpace(src.JSONPath)
	src.Group = strings.TrimSpace(src.Group)
	if src.Group == "" {
		src.Group = model.DefaultGroup
	}
	if src.Method != model.MethodJSON {
		src.JSONPath = ""
	}
	src.Origin = ""
	src.OriginName = ""
}

// validateLocalSource 校验本地自定义源字段，返回语言无关的编码错误（nil 表示合法）。
func validateLocalSource(src model.Source) *model.CodedError {
	name := strings.TrimSpace(src.Name)
	if name == "" {
		return model.Err("name_empty")
	}
	if utf8.RuneCountInString(name) > pack.MaxNameLen {
		return model.Err("name_too_long", pack.MaxNameLen)
	}
	if err := pack.ValidateSourceURL(src.URL); err != nil {
		return err
	}
	if !model.ValidMethod(src.Method) {
		return model.Err("method_invalid")
	}
	jp := strings.TrimSpace(src.JSONPath)
	if src.Method == model.MethodJSON && jp == "" {
		return model.Err("json_path_required")
	}
	if utf8.RuneCountInString(jp) > pack.MaxJSONPathLen {
		return model.Err("json_path_too_long", pack.MaxJSONPathLen)
	}
	if utf8.RuneCountInString(strings.TrimSpace(src.Group)) > pack.MaxGroupLen {
		return model.Err("group_too_long", pack.MaxGroupLen)
	}
	return nil
}

func (c *Controller) localIDsLocked() map[string]bool {
	ids := make(map[string]bool, len(c.local))
	for _, s := range c.local {
		ids[s.ID] = true
	}
	return ids
}

// AddLocalSource 校验并新增一条本地自定义源；nsfw 为 true 时标记为 NSFW（默认在主页隐藏）。
func (c *Controller) AddLocalSource(name, rawURL string, method model.Method, jsonPath, group string, nsfw bool) (model.Source, error) {
	src := model.Source{
		Name:     name,
		URL:      rawURL,
		Method:   model.Method(strings.ToLower(strings.TrimSpace(string(method)))),
		JSONPath: jsonPath,
		Group:    group,
		NSFW:     nsfw,
		Enabled:  true,
	}
	normalizeLocalSource(&src)
	if err := validateLocalSource(src); err != nil {
		return model.Source{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	src.ID = model.NewLocalID(c.localIDsLocked())
	next := append(append([]model.Source(nil), c.local...), src)
	if err := c.st.SaveSources(next); err != nil {
		return model.Source{}, err
	}
	c.local = next
	c.emitLocked(SourcesChanged{})
	return src, nil
}

// UpdateLocalSource 编辑一条本地自定义源（保留其 ID；订阅源只读不可编辑）。
func (c *Controller) UpdateLocalSource(src model.Source) error {
	normalizeLocalSource(&src)
	if err := validateLocalSource(src); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	idx := -1
	for i := range c.local {
		if c.local[i].ID == src.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		if c.subHasSourceLocked(src.ID) {
			return model.Err("source_readonly")
		}
		return model.Err("source_not_found")
	}
	next := append([]model.Source(nil), c.local...)
	next[idx] = src
	if err := c.st.SaveSources(next); err != nil {
		return err
	}
	c.local = next
	c.emitLocked(SourcesChanged{})
	return nil
}

func (c *Controller) subHasSourceLocked(key string) bool {
	for _, sub := range c.subs {
		for _, ps := range sub.Sources {
			if sub.ID+"/"+ps.ID == key || ps.ID == key && sub.ID == "" {
				return true
			}
		}
	}
	return false
}

// DeleteSources 删除若干本地自定义源（keys 为源的 Key）；订阅源只读，遇到时报 source_readonly。
func (c *Controller) DeleteSources(keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	drop := make(map[string]bool, len(keys))
	for _, k := range keys {
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		if c.subHasSourceLocked(k) {
			return model.Err("source_readonly")
		}
		found := false
		for _, s := range c.local {
			if s.ID == k {
				found = true
				break
			}
		}
		if !found {
			return model.Err("source_not_found")
		}
		drop[k] = true
	}
	if len(drop) == 0 {
		return nil
	}
	next := make([]model.Source, 0, len(c.local))
	for _, s := range c.local {
		if drop[s.ID] {
			continue
		}
		next = append(next, s)
	}
	if err := c.st.SaveSources(next); err != nil {
		return err
	}
	c.local = next
	c.emitLocked(SourcesChanged{})
	return nil
}

// CopySourceAsLocal 把任意源（本地或订阅）复制为新的本地自定义源，名称追加 suffix（如"（副本）"）。
func (c *Controller) CopySourceAsLocal(key, suffix string) (model.Source, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var found *model.Source
	for _, s := range c.mergedLocked(c.settings) {
		if s.Key() == key {
			cp := s
			found = &cp
			break
		}
	}
	if found == nil {
		return model.Source{}, model.Err("source_not_found")
	}
	name := found.Name
	maxBase := pack.MaxNameLen - utf8.RuneCountInString(suffix)
	if maxBase < 1 {
		maxBase = 1
	}
	if utf8.RuneCountInString(name) > maxBase {
		name = string([]rune(name)[:maxBase])
	}
	src := model.Source{
		Name:     name + suffix,
		URL:      found.URL,
		Method:   found.Method,
		JSONPath: found.JSONPath,
		Group:    found.Group,
		Tags:     append([]string(nil), found.Tags...),
		NSFW:     found.NSFW,
		Enabled:  true,
	}
	normalizeLocalSource(&src)
	src.ID = model.NewLocalID(c.localIDsLocked())
	next := append(append([]model.Source(nil), c.local...), src)
	if err := c.st.SaveSources(next); err != nil {
		return model.Source{}, err
	}
	c.local = next
	c.emitLocked(SourcesChanged{})
	return src, nil
}

// ToggleSource 启用或禁用一条源（本地源写入 sources.json；订阅源写入 subscriptions.json 的本地覆盖）。
func (c *Controller) ToggleSource(key string, enabled bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := range c.local {
		if c.local[i].ID == key {
			next := append([]model.Source(nil), c.local...)
			next[i].Enabled = enabled
			if err := c.st.SaveSources(next); err != nil {
				return err
			}
			c.local = next
			c.emitLocked(SourcesChanged{})
			return nil
		}
	}
	for si := range c.subs {
		sub := &c.subs[si]
		for _, ps := range sub.Sources {
			if sub.ID+"/"+ps.ID != key {
				continue
			}
			oldVal, had := sub.Enabled[ps.ID]
			if sub.Enabled == nil {
				sub.Enabled = map[string]bool{}
			}
			sub.Enabled[ps.ID] = enabled
			if err := c.st.SaveSubscriptions(c.subs); err != nil {
				if had {
					sub.Enabled[ps.ID] = oldVal
				} else {
					delete(sub.Enabled, ps.ID)
				}
				return err
			}
			c.emitLocked(SourcesChanged{})
			return nil
		}
	}
	return model.Err("source_not_found")
}

// AddBatchSources 一次性加入批量展开得到的本地源（全部合法才加入），返回新增数量。
func (c *Controller) AddBatchSources(srcs []model.Source) (int, error) {
	if len(srcs) == 0 {
		return 0, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ids := c.localIDsLocked()
	next := append([]model.Source(nil), c.local...)
	for _, src := range srcs {
		normalizeLocalSource(&src)
		if src.ID == "" || ids[src.ID] || !model.IsLocalID(src.ID) {
			src.ID = model.NewLocalID(ids)
		}
		if err := validateLocalSource(src); err != nil {
			return 0, err
		}
		src.Enabled = true
		ids[src.ID] = true
		next = append(next, src)
	}
	if err := c.st.SaveSources(next); err != nil {
		return 0, err
	}
	c.local = next
	c.emitLocked(SourcesChanged{})
	return len(srcs), nil
}

// emitLocked 在持有 c.mu 时使用：先短暂释放锁再由 emit 串行发送，避免 Sink 重入死锁。
// 使用前提：调用方持有 c.mu，且本函数返回前会重新加锁（通过延迟解锁实现）。
func (c *Controller) emitLocked(ev Event) {
	// 释放 c.mu → emit（emit 内部先取 emitMu 再取 c.mu）→ 重新加锁。
	c.mu.Unlock()
	c.emit(ev)
	c.mu.Lock()
}
