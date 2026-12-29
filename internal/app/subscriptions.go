package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/X2ISPANDA/LittleBiDen/internal/pack"
)

// SubOp 说明一次订阅操作的类型。
type SubOp string

const (
	SubOpAdd     SubOp = "add"
	SubOpRefresh SubOp = "refresh"
)

// subFetchTimeout 是拉取源包的单次超时时间。
const (
	subFetchTimeout       = 20 * time.Second
	subOfficialTryTimeout = 10 * time.Second // 官方源多地址回退时，官方地址（raw.githubusercontent.com）的超时
	subMirrorTimeout      = 8 * time.Second  // 官方源镜像地址的超时
)

// subTimeLayout 是 fetched_at 的展示格式。
const subTimeLayout = "2006-01-02 15:04:05"

// SubResult 是一次添加/刷新订阅操作的结果（成功或失败），通过 SubscriptionDone 事件送出。
type SubResult struct {
	Op         SubOp
	ID         string
	Name       string
	Version    string
	OldVersion string
	Added      int // 相对上次缓存新增的源数量
	Removed    int // 相对上次缓存被移除的源数量
	Total      int // 当前缓存中的源数量
	Warnings   []model.Issue
	HasUpdate  bool // 刷新后版本发生变化
	Err        error
}

// SubscriptionDone 表示一次订阅添加/刷新操作结束（成功时界面应重新读取订阅与源列表）。
type SubscriptionDone struct {
	Result SubResult
}

func (SubscriptionDone) isEvent() {}

// packFetchAccept 是拉取源包时的 Accept 头。
const packFetchAccept = "application/json, text/plain;q=0.9, */*;q=0.5"

// packFallbackOn 报告某个失败是否值得回退到官方源镜像：网络错误、超时、空响应、5xx 或返回内容不是合法源包。
func packFallbackOn(err error) bool {
	var ce *model.CodedError
	if errors.As(err, &ce) {
		switch ce.Code {
		case "net_error", "timeout", "empty_response", "json_invalid":
			return true
		case "http_status":
			if len(ce.Args) == 1 {
				if code, ok := ce.Args[0].(int); ok {
					return code >= 500
				}
			}
		}
		return false
	}
	return true
}

// fetchPack 拉取并校验源包；etag 非空时带 If-None-Match，304 时 notModified=true。
// 官方源包在官方地址失败（网络不可达、超时、5xx 或内容非法）时依次回退到镜像地址；
// 镜像的 ETag 与官方地址不通用，回退请求不携带 If-None-Match。
func (c *Controller) fetchPack(ctx context.Context, rawURL, etag string) (p *model.SourcePack, warns []model.Issue, newETag string, notModified bool, err error) {
	candidates := append([]string{rawURL}, pack.OfficialMirrorURLs(rawURL)...)
	var lastErr error
	for i, candidate := range candidates {
		timeout := subFetchTimeout
		if len(candidates) > 1 {
			if i == 0 {
				timeout = subOfficialTryTimeout
			} else {
				timeout = subMirrorTimeout
			}
		}
		reqETag := etag
		if i > 0 {
			reqETag = ""
		}
		attemptCtx, cancel := context.WithTimeout(ctx, timeout)
		resp, gerr := c.fetcher.Get(attemptCtx, candidate, pack.MaxPackBytes, reqETag, packFetchAccept)
		cancel()
		hasNext := i < len(candidates)-1
		if gerr != nil {
			lastErr = gerr
			if hasNext && packFallbackOn(gerr) {
				c.logf("fetch pack failed at %s: %v; trying mirror", candidate, gerr)
				continue
			}
			return nil, nil, "", false, gerr
		}
		if resp.NotModified {
			return nil, nil, resp.ETag, true, nil
		}
		sp, w, perr := pack.ParseAndValidate(resp.Body, pack.MaxPackBytes)
		if perr != nil {
			lastErr = perr
			if hasNext {
				c.logf("fetch pack invalid at %s: %v; trying mirror", candidate, perr)
				continue
			}
			return nil, w, "", false, perr
		}
		return sp, w, resp.ETag, false, nil
	}
	if lastErr == nil {
		lastErr = model.Err("net_error")
	}
	return nil, nil, "", false, lastErr
}

// sourceIDSet 返回源列表的 id 集合。
func sourceIDSet(srcs []model.PackSource) map[string]bool {
	m := make(map[string]bool, len(srcs))
	for _, s := range srcs {
		m[s.ID] = true
	}
	return m
}

// diffCounts 统计 new 相对 old 的新增与被移除数量。
func diffCounts(oldSrcs, newSrcs []model.PackSource) (added, removed int) {
	oldSet := sourceIDSet(oldSrcs)
	newSet := sourceIDSet(newSrcs)
	for id := range newSet {
		if !oldSet[id] {
			added++
		}
	}
	for id := range oldSet {
		if !newSet[id] {
			removed++
		}
	}
	return added, removed
}

// pruneEnabled 按新源列表裁剪本地启用覆盖表（保留仍存在源的启用状态；被移除源的条目丢弃）。
func pruneEnabled(old map[string]bool, srcs []model.PackSource) map[string]bool {
	out := make(map[string]bool, len(old))
	present := sourceIDSet(srcs)
	for id, v := range old {
		if present[id] {
			out[id] = v
		}
	}
	return out
}

// AddSubscriptionAsync 异步添加订阅：归一化地址 → 拉取并校验源包 → 按包 id 去重合并（保留本地启用状态）→ 落盘。
// 结果通过 SubscriptionDone 事件送出；失败时不改动已有缓存。
func (c *Controller) AddSubscriptionAsync(input string) {
	go func() {
		res := c.addSubscription(input)
		c.emit(SubscriptionDone{Result: res})
	}()
}

func (c *Controller) addSubscription(input string) SubResult {
	res := SubResult{Op: SubOpAdd}
	fail := func(err error) SubResult {
		res.Err = err
		c.logf("subscription add failed: %v", err)
		return res
	}
	input = strings.TrimSpace(input)
	if input == "" {
		return fail(model.Err("sub_url_empty"))
	}
	rawURL, err := pack.NormalizeURL(input)
	if err != nil {
		return fail(err)
	}
	// 已订阅同一地址：直接报"已存在"，不必联网。
	c.mu.Lock()
	for _, sub := range c.subs {
		if sub.RawURL == rawURL {
			c.mu.Unlock()
			return fail(model.Err("sub_exists"))
		}
	}
	c.mu.Unlock()

	sp, warns, etag, _, err := c.fetchPack(context.Background(), rawURL, "")
	if err != nil {
		return fail(err)
	}
	fetchedAt := c.now().Format(subTimeLayout)

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return fail(model.Err("canceled"))
	}
	nowSrcs := append([]model.PackSource(nil), sp.Sources...)
	res.ID = sp.ID
	res.Name = sp.Name
	res.Version = sp.Version
	res.Total = len(nowSrcs)
	res.Warnings = append([]model.Issue(nil), warns...)

	idx := -1
	for i := range c.subs {
		if c.subs[i].ID == sp.ID {
			idx = i
			break
		}
	}
	next := make([]model.Subscription, len(c.subs))
	for i := range c.subs {
		next[i] = cloneSubscription(c.subs[i])
	}
	if idx >= 0 {
		// 同一包 id 以最新包内容为准：更新已有订阅并保留本地启用状态。
		old := c.subs[idx]
		res.OldVersion = old.Version
		res.Added, res.Removed = diffCounts(old.Sources, nowSrcs)
		res.HasUpdate = old.Version != sp.Version
		next[idx].InputURL = input
		next[idx].RawURL = rawURL
		next[idx].Name = sp.Name
		next[idx].Version = sp.Version
		next[idx].FetchedAt = fetchedAt
		next[idx].Enabled = pruneEnabled(old.Enabled, nowSrcs)
		next[idx].Sources = nowSrcs
		next[idx].Warnings = append([]model.Issue(nil), warns...)
		next[idx].ETag = etag
		next[idx].HasUpdate = res.HasUpdate
		next[idx].ClearError()
	} else {
		res.Added = len(nowSrcs)
		next = append(next, model.Subscription{
			ID:        sp.ID,
			InputURL:  input,
			RawURL:    rawURL,
			Name:      sp.Name,
			Version:   sp.Version,
			FetchedAt: fetchedAt,
			Enabled:   map[string]bool{},
			Sources:   nowSrcs,
			Warnings:  append([]model.Issue(nil), warns...),
			ETag:      etag,
		})
	}
	if err := c.st.SaveSubscriptions(next); err != nil {
		c.mu.Unlock()
		return fail(err)
	}
	c.subs = next
	c.mu.Unlock()
	c.logf("subscription added: %s (%s) %d source(s)", res.ID, res.Version, res.Total)
	return res
}

// RefreshSubscriptionAsync 异步刷新指定订阅：带 ETag 条件请求，304 或未变化时保留缓存与启用状态；
// 失败时保留上次成功缓存的源并记录错误（离线仍可使用）。
func (c *Controller) RefreshSubscriptionAsync(id string) {
	go func() {
		res := c.refreshSubscription(id)
		c.emit(SubscriptionDone{Result: res})
	}()
}

func (c *Controller) refreshSubscription(id string) SubResult {
	res := SubResult{Op: SubOpRefresh, ID: id}
	fail := func(sub *model.Subscription, err error) SubResult {
		res.Err = err
		if sub != nil {
			res.Name = sub.Name
			res.Version = sub.Version
			res.OldVersion = sub.Version
			res.Total = len(sub.Sources)
			res.Warnings = append([]model.Issue(nil), sub.Warnings...)
		}
		c.logf("subscription refresh %s failed: %v", id, err)
		return res
	}
	// 记录错误但保留缓存，并把缓存信息填入结果。
	recordErr := func(err error) {
		c.mu.Lock()
		defer c.mu.Unlock()
		for i := range c.subs {
			if c.subs[i].ID != id {
				continue
			}
			old := cloneSubscription(c.subs[i])
			c.subs[i].SetError(err)
			if serr := c.st.SaveSubscriptions(c.subs); serr != nil {
				c.subs[i] = old
			}
			res.Name = old.Name
			res.Version = old.Version
			res.OldVersion = old.Version
			res.Total = len(old.Sources)
			res.Warnings = append([]model.Issue(nil), old.Warnings...)
			return
		}
	}

	c.mu.Lock()
	idx := -1
	for i := range c.subs {
		if c.subs[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		c.mu.Unlock()
		res.Err = model.Err("sub_not_found")
		return res
	}
	rawURL := c.subs[idx].RawURL
	etag := c.subs[idx].ETag
	c.mu.Unlock()

	sp, warns, newETag, notModified, err := c.fetchPack(context.Background(), rawURL, etag)
	if err != nil {
		recordErr(err)
		return fail(nil, err)
	}
	fetchedAt := c.now().Format(subTimeLayout)

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return fail(nil, model.Err("canceled"))
	}
	idx = -1
	for i := range c.subs {
		if c.subs[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		c.mu.Unlock()
		res.Err = model.Err("sub_not_found")
		return res
	}
	old := cloneSubscription(c.subs[idx])
	res.Name = old.Name
	res.Version = old.Version
	res.OldVersion = old.Version
	res.Total = len(old.Sources)
	res.Warnings = append([]model.Issue(nil), old.Warnings...)

	if notModified {
		old.FetchedAt = fetchedAt
		if newETag != "" {
			old.ETag = newETag
		}
		old.HasUpdate = false
		old.ClearError()
		if err := c.saveSubAtLocked(idx, old); err != nil {
			c.mu.Unlock()
			recordErr(err)
			return fail(nil, err)
		}
		c.mu.Unlock()
		c.logf("subscription refresh %s: not modified", id)
		return res
	}

	nowSrcs := append([]model.PackSource(nil), sp.Sources...)
	res.Name = sp.Name
	res.Version = sp.Version
	res.Total = len(nowSrcs)
	res.Warnings = append([]model.Issue(nil), warns...)
	res.Added, res.Removed = diffCounts(old.Sources, nowSrcs)
	res.HasUpdate = old.Version != sp.Version
	old.Name = sp.Name
	old.Version = sp.Version
	old.FetchedAt = fetchedAt
	old.Enabled = pruneEnabled(old.Enabled, nowSrcs)
	old.Sources = nowSrcs
	old.Warnings = append([]model.Issue(nil), warns...)
	if newETag != "" {
		old.ETag = newETag
	}
	old.HasUpdate = res.HasUpdate
	old.ClearError()
	if err := c.saveSubAtLocked(idx, old); err != nil {
		c.mu.Unlock()
		recordErr(err)
		return fail(nil, err)
	}
	c.mu.Unlock()
	c.logf("subscription refreshed: %s (%s -> %s) +%d -%d", id, res.OldVersion, res.Version, res.Added, res.Removed)
	return res
}

// saveSubAtLocked 把修改后的订阅写回内存与磁盘；失败时恢复旧值并返回错误。调用方必须持有 c.mu。
func (c *Controller) saveSubAtLocked(idx int, updated model.Subscription) error {
	old := cloneSubscription(c.subs[idx])
	c.subs[idx] = updated
	if err := c.st.SaveSubscriptions(c.subs); err != nil {
		c.subs[idx] = old
		return err
	}
	return nil
}

// RemoveSubscription 删除一条订阅（仅移除本地缓存，不影响源包本身）；同步执行并发出 SubscriptionsChanged。
func (c *Controller) RemoveSubscription(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	idx := -1
	for i := range c.subs {
		if c.subs[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return model.Err("sub_not_found")
	}
	next := make([]model.Subscription, 0, len(c.subs)-1)
	next = append(next, c.subs[:idx]...)
	next = append(next, c.subs[idx+1:]...)
	if err := c.st.SaveSubscriptions(next); err != nil {
		return err
	}
	c.subs = next
	c.emitLocked(SubscriptionsChanged{})
	return nil
}
