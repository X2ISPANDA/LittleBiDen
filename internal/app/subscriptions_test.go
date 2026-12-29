package app

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/X2ISPANDA/LittleBiDen/internal/pack"
	"github.com/X2ISPANDA/LittleBiDen/internal/source"
	"github.com/X2ISPANDA/LittleBiDen/internal/store"
)

// packServer 是可变的源包测试服务器：可切换内容、ETag 与状态码，并记录 If-None-Match。
type packServer struct {
	mu     sync.Mutex
	status int
	body   string
	etag   string
	ifNone []string
	gets   int
}

func (p *packServer) set(status int, etag, body string) {
	p.mu.Lock()
	p.status = status
	p.etag = etag
	p.body = body
	p.mu.Unlock()
}

func (p *packServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	status, body, etag := p.status, p.body, p.etag
	inm := r.Header.Get("If-None-Match")
	p.ifNone = append(p.ifNone, inm)
	p.gets++
	p.mu.Unlock()
	if etag != "" {
		w.Header().Set("ETag", etag)
	}
	if status != 0 {
		http.Error(w, "server error", status)
		return
	}
	if inm != "" && inm == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(body))
}

func (p *packServer) lastIfNoneMatch() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.ifNone) == 0 {
		return ""
	}
	return p.ifNone[len(p.ifNone)-1]
}

func packJSON(id, name, version string, sources ...string) string {
	return fmt.Sprintf(`{"schema_version":1,"id":%q,"name":%q,"version":%q,"sources":[%s]}`,
		id, name, version, strings.Join(sources, ","))
}

const (
	srcAlpha = `{"id":"alpha","name":"Alpha","url":"https://example.com/a.jpg","method":"direct","group":"风景"}`
	srcBeta  = `{"id":"beta","name":"Beta","url":"https://example.com/b.jpg","method":"direct","group":"人物","nsfw":true}`
	srcGamma = `{"id":"gamma","name":"Gamma","url":"https://example.com/g","method":"json","json_path":"data.url","group":"风景"}`
	srcBad   = `{"id":"oops"}`
)

func (e *testEnv) waitSubDone(t *testing.T, n int) SubResult {
	t.Helper()
	evs := e.waitFor(5*time.Second, "SubscriptionDone", func(evs []Event) bool {
		return len(eventsOf[SubscriptionDone](evs)) >= n
	})
	return eventsOf[SubscriptionDone](evs)[n-1].Result
}

func TestSubscriptionAddRefreshMergeRemove(t *testing.T) {
	ps := &packServer{}
	ps.set(0, `"v1"`, packJSON("test-pack", "测试包", "1.0.0", srcAlpha, srcBeta))
	srv := httptest.NewServer(ps)
	defer srv.Close()

	env := newEnv(t)
	ctrl := env.ctrl
	url := srv.URL + "/pack.json"

	// --- 添加订阅 ---
	ctrl.AddSubscriptionAsync(url)
	res := env.waitSubDone(t, 1)
	if res.Op != SubOpAdd || res.Err != nil || res.ID != "test-pack" || res.Name != "测试包" || res.Version != "1.0.0" ||
		res.Added != 2 || res.Removed != 0 || res.Total != 2 || res.OldVersion != "" || res.HasUpdate || len(res.Warnings) != 0 {
		t.Fatalf("add result = %+v (err=%v)", res, res.Err)
	}
	subs := ctrl.Subscriptions()
	if len(subs) != 1 {
		t.Fatalf("subscriptions = %+v", subs)
	}
	sub := subs[0]
	if sub.ID != "test-pack" || sub.InputURL != url || sub.RawURL != url || sub.Name != "测试包" || sub.Version != "1.0.0" ||
		sub.FetchedAt != "2026-12-29 10:00:00" || sub.ETag != `"v1"` || len(sub.Sources) != 2 || len(sub.Enabled) != 0 || sub.LastErrCode != "" {
		t.Fatalf("stored subscription wrong: %+v", sub)
	}
	// 订阅源进入合并视图：只读（Origin 非空）、带包名、默认启用。
	srcs := ctrl.Sources()
	if len(srcs) != 2 {
		t.Fatalf("sources = %+v", srcs)
	}
	if srcs[0].Key() != "test-pack/alpha" || srcs[0].Origin != "test-pack" || srcs[0].OriginName != "测试包" || srcs[0].Local() || !srcs[0].Enabled || srcs[0].Group != "风景" {
		t.Errorf("merged alpha wrong: %+v", srcs[0])
	}
	if srcs[1].Key() != "test-pack/beta" || !srcs[1].NSFW || !srcs[1].Enabled || srcs[1].Group != "人物" {
		t.Errorf("merged beta wrong: %+v", srcs[1])
	}
	disk, _ := store.New(env.dir).LoadSubscriptions()
	if len(disk) != 1 || disk[0].ID != "test-pack" || len(disk[0].Sources) != 2 || disk[0].FetchedAt != "2026-12-29 10:00:00" {
		t.Errorf("persisted subscription wrong: %+v", disk)
	}

	// --- 启用状态本地覆盖 ---
	if err := ctrl.ToggleSource("test-pack/alpha", false); err != nil {
		t.Fatalf("ToggleSource: %v", err)
	}
	if ctrl.Sources()[0].Enabled {
		t.Errorf("alpha should be disabled locally")
	}
	if ctrl.Subscriptions()[0].SourceEnabled("alpha") || !ctrl.Subscriptions()[0].SourceEnabled("beta") {
		t.Errorf("enabled override not reflected in subscriptions")
	}
	disk, _ = store.New(env.dir).LoadSubscriptions()
	if v, ok := disk[0].Enabled["alpha"]; !ok || v {
		t.Errorf("enabled override not persisted: %+v", disk[0].Enabled)
	}
	if len(eventsOf[SourcesChanged](env.snapshot())) == 0 {
		t.Errorf("ToggleSource must emit SourcesChanged")
	}

	// --- 重复添加同一地址（带首尾空白） ---
	ctrl.AddSubscriptionAsync("  " + url + "  ")
	res = env.waitSubDone(t, 2)
	if codedCode(res.Err) != "sub_exists" || res.Op != SubOpAdd {
		t.Errorf("duplicate add = %+v (err=%v)", res, res.Err)
	}
	if len(ctrl.Subscriptions()) != 1 {
		t.Errorf("duplicate add must not add a subscription")
	}

	// --- 刷新：服务器更新到 2.0.0（alpha 保留、beta 移除、gamma 新增、一条非法条目） ---
	ps.set(0, `"v2"`, packJSON("test-pack", "测试包", "2.0.0", srcAlpha, srcGamma, srcBad))
	env.clock.Advance(5 * time.Minute)
	ctrl.RefreshSubscriptionAsync("test-pack")
	res = env.waitSubDone(t, 3)
	if ps.lastIfNoneMatch() != `"v1"` {
		t.Errorf("refresh If-None-Match = %q, want %q", ps.lastIfNoneMatch(), `"v1"`)
	}
	if res.Op != SubOpRefresh || res.Err != nil || res.ID != "test-pack" || res.OldVersion != "1.0.0" || res.Version != "2.0.0" ||
		!res.HasUpdate || res.Added != 1 || res.Removed != 1 || res.Total != 2 {
		t.Fatalf("refresh result = %+v (err=%v)", res, res.Err)
	}
	if len(res.Warnings) != 1 || res.Warnings[0].Code != model.IssueSrcMissingName {
		t.Errorf("refresh warnings = %+v", res.Warnings)
	}
	sub = ctrl.Subscriptions()[0]
	if sub.Version != "2.0.0" || sub.FetchedAt != "2026-12-29 10:05:00" || sub.ETag != `"v2"` || !sub.HasUpdate || sub.LastErrCode != "" {
		t.Errorf("refreshed subscription wrong: %+v", sub)
	}
	if v, ok := sub.Enabled["alpha"]; !ok || v {
		t.Errorf("alpha enabled override lost: %+v", sub.Enabled)
	}
	if _, ok := sub.Enabled["beta"]; ok {
		t.Errorf("removed source beta must be pruned from enabled: %+v", sub.Enabled)
	}
	if len(sub.Sources) != 2 || sub.Sources[1].ID != "gamma" || sub.Sources[1].Method != model.MethodJSON || sub.Sources[1].JSONPath != "data.url" {
		t.Errorf("merged sources wrong: %+v", sub.Sources)
	}
	srcs = ctrl.Sources()
	if len(srcs) != 2 || srcs[0].Key() != "test-pack/alpha" || srcs[0].Enabled || srcs[1].Key() != "test-pack/gamma" || !srcs[1].Enabled {
		t.Errorf("merged view after refresh wrong: %+v", srcs)
	}
	disk, _ = store.New(env.dir).LoadSubscriptions()
	if len(disk) != 1 || disk[0].Version != "2.0.0" || disk[0].HasUpdate || len(disk[0].Sources) != 2 || len(disk[0].Warnings) != 1 {
		t.Errorf("persisted refreshed subscription wrong: %+v", disk)
	}

	// --- 再次刷新：ETag 匹配 → 304，仅更新上次刷新时间并清除"有更新" ---
	env.clock.Advance(5 * time.Minute)
	ctrl.RefreshSubscriptionAsync("test-pack")
	res = env.waitSubDone(t, 4)
	if ps.lastIfNoneMatch() != `"v2"` {
		t.Errorf("second refresh If-None-Match = %q", ps.lastIfNoneMatch())
	}
	if res.Err != nil || res.Op != SubOpRefresh || res.HasUpdate || res.Added != 0 || res.Removed != 0 || res.Version != "2.0.0" || res.OldVersion != "2.0.0" || res.Total != 2 {
		t.Errorf("304 refresh result = %+v (err=%v)", res, res.Err)
	}
	sub = ctrl.Subscriptions()[0]
	if sub.FetchedAt != "2026-12-29 10:10:00" || sub.HasUpdate || sub.LastErrCode != "" || sub.Version != "2.0.0" {
		t.Errorf("304 refresh subscription wrong: %+v", sub)
	}

	// --- 刷新失败：保留上次缓存与启用状态，记录错误码 ---
	ps.set(http.StatusInternalServerError, `"v3"`, "")
	ctrl.RefreshSubscriptionAsync("test-pack")
	res = env.waitSubDone(t, 5)
	if codedCode(res.Err) != "http_status" || res.Op != SubOpRefresh || res.Total != 2 || res.Version != "2.0.0" {
		t.Errorf("failed refresh result = %+v (err=%v)", res, res.Err)
	}
	sub = ctrl.Subscriptions()[0]
	if sub.LastErrCode != "http_status" || len(sub.LastErrArgs) != 1 || sub.LastErrArgs[0] != "500" {
		t.Errorf("error not recorded: code=%q args=%v", sub.LastErrCode, sub.LastErrArgs)
	}
	if len(sub.Sources) != 2 || sub.Version != "2.0.0" || sub.FetchedAt != "2026-12-29 10:10:00" || sub.ETag != `"v2"` {
		t.Errorf("cache must be kept after failed refresh: %+v", sub)
	}
	if v, ok := sub.Enabled["alpha"]; !ok || v {
		t.Errorf("enabled override lost after failed refresh: %+v", sub.Enabled)
	}
	srcs = ctrl.Sources()
	if len(srcs) != 2 || srcs[0].Key() != "test-pack/alpha" || srcs[0].Enabled || srcs[1].Key() != "test-pack/gamma" {
		t.Errorf("offline sources wrong: %+v", srcs)
	}
	disk, _ = store.New(env.dir).LoadSubscriptions()
	if len(disk) != 1 || disk[0].LastErrCode != "http_status" || len(disk[0].Sources) != 2 {
		t.Errorf("failed refresh not persisted: %+v", disk)
	}

	// --- 恢复：服务器恢复、版本未变（304）→ 清除错误 ---
	ps.set(0, `"v2"`, packJSON("test-pack", "测试包", "2.0.0", srcAlpha, srcGamma, srcBad))
	ctrl.RefreshSubscriptionAsync("test-pack")
	res = env.waitSubDone(t, 6)
	if ps.lastIfNoneMatch() != `"v2"` {
		t.Errorf("recovery refresh If-None-Match = %q", ps.lastIfNoneMatch())
	}
	if res.Err != nil || res.HasUpdate || res.Total != 2 || res.Version != "2.0.0" {
		t.Errorf("recovery refresh result = %+v (err=%v)", res, res.Err)
	}
	sub = ctrl.Subscriptions()[0]
	if sub.LastErrCode != "" || len(sub.LastErrArgs) != 0 || sub.LastError != "" || sub.FetchedAt != "2026-12-29 10:10:00" {
		t.Errorf("error not cleared after recovery: %+v", sub)
	}

	// --- 刷新不存在的订阅 ---
	ctrl.RefreshSubscriptionAsync("nope")
	res = env.waitSubDone(t, 7)
	if codedCode(res.Err) != "sub_not_found" || res.Op != SubOpRefresh {
		t.Errorf("refresh missing = %+v (err=%v)", res, res.Err)
	}

	// --- 删除订阅：只删本地缓存 ---
	if err := ctrl.RemoveSubscription("nope"); codedCode(err) != "sub_not_found" {
		t.Errorf("remove missing = %v", err)
	}
	if err := ctrl.RemoveSubscription("test-pack"); err != nil {
		t.Fatalf("RemoveSubscription: %v", err)
	}
	if len(ctrl.Subscriptions()) != 0 || len(ctrl.Sources()) != 0 {
		t.Errorf("subscription/sources not removed")
	}
	disk, _ = store.New(env.dir).LoadSubscriptions()
	if len(disk) != 0 {
		t.Errorf("removed subscription still on disk: %+v", disk)
	}
	if len(eventsOf[SubscriptionsChanged](env.snapshot())) != 1 {
		t.Errorf("RemoveSubscription must emit SubscriptionsChanged once")
	}
}

func TestSubscriptionAddBySamePackIDUpdatesExisting(t *testing.T) {
	ps := &packServer{}
	ps.set(0, `"a"`, packJSON("shared", "共享包", "1.0.0", srcAlpha, srcBeta))
	srv := httptest.NewServer(ps)
	defer srv.Close()
	env := newEnv(t)
	ctrl := env.ctrl

	ctrl.AddSubscriptionAsync(srv.URL + "/a/pack.json")
	if res := env.waitSubDone(t, 1); res.Err != nil {
		t.Fatalf("first add failed: %v", res.Err)
	}
	if err := ctrl.ToggleSource("shared/beta", false); err != nil {
		t.Fatal(err)
	}

	// 同一包 id 从镜像地址添加：更新已有订阅、保留启用状态、不新增列表项。
	ps.set(0, `"b"`, packJSON("shared", "共享包", "1.1.0", srcAlpha, srcGamma))
	ctrl.AddSubscriptionAsync(srv.URL + "/mirror/pack.json")
	res := env.waitSubDone(t, 2)
	if res.Op != SubOpAdd || res.Err != nil || res.ID != "shared" || res.OldVersion != "1.0.0" || res.Version != "1.1.0" ||
		!res.HasUpdate || res.Added != 1 || res.Removed != 1 || res.Total != 2 {
		t.Fatalf("same-id add result = %+v (err=%v)", res, res.Err)
	}
	if len(ctrl.Subscriptions()) != 1 {
		t.Fatalf("same pack id must update existing subscription, got %d", len(ctrl.Subscriptions()))
	}
	sub := ctrl.Subscriptions()[0]
	if sub.InputURL != srv.URL+"/mirror/pack.json" || sub.RawURL != srv.URL+"/mirror/pack.json" || sub.Version != "1.1.0" || sub.ETag != `"b"` || !sub.HasUpdate {
		t.Errorf("updated subscription wrong: %+v", sub)
	}
	if _, ok := sub.Enabled["beta"]; ok {
		t.Errorf("removed source beta must be pruned: %+v", sub.Enabled)
	}
	if !sub.SourceEnabled("alpha") || len(sub.Enabled) != 0 {
		t.Errorf("enabled map after merge = %+v, want empty with alpha enabled", sub.Enabled)
	}
	if !sub.SourceEnabled("gamma") {
		t.Errorf("new source gamma must default to enabled")
	}
}

func TestSubscriptionAddValidationErrors(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl
	cases := []struct {
		input string
		code  string
	}{
		{"", "sub_url_empty"},
		{"   ", "sub_url_empty"},
		{"http://example.com/pack.json", "sub_https_required"},
		{"ftp://example.com/pack.json", "sub_https_required"},
		{"not a url", "sub_url_invalid"},
		{"https://github.com/onlyowner", "sub_url_invalid"},
		{"https://github.com/o/r/tree/main", "sub_use_raw"},
	}
	n := 0
	for _, c := range cases {
		ctrl.AddSubscriptionAsync(c.input)
		n++
		res := env.waitSubDone(t, n)
		if res.Op != SubOpAdd || codedCode(res.Err) != c.code {
			t.Errorf("AddSubscriptionAsync(%q) err = %v (code %q), want %q", c.input, res.Err, codedCode(res.Err), c.code)
		}
	}
	if len(ctrl.Subscriptions()) != 0 {
		t.Errorf("failed adds must not create subscriptions")
	}

	ps := &packServer{}
	srv := httptest.NewServer(ps)
	defer srv.Close()
	bad := []struct {
		etag, body, code string
	}{
		{`"x1"`, `{not json`, "pack_invalid_json"},
		{`"x2"`, `{"schema_version":9,"id":"ab","name":"n","version":"1","sources":[]}`, "pack_version_unsupported"},
		{`"x3"`, `{"schema_version":1,"id":"ab","name":"n","version":"1","sources":[]}`, "pack_no_sources"},
		{`"x4"`, packJSON("only-bad", "坏包", "1.0.0", srcBad), "pack_no_valid_sources"},
		{`"x5"`, `{"schema_version":1,"id":"ab","name":"n","version":"1"}`, "pack_missing_field"},
	}
	for _, b := range bad {
		ps.set(0, b.etag, b.body)
		ctrl.AddSubscriptionAsync(srv.URL + "/pack.json")
		n++
		res := env.waitSubDone(t, n)
		if res.Op != SubOpAdd || codedCode(res.Err) != b.code {
			t.Errorf("pack %s: err = %v (code %q), want %q", b.code, res.Err, codedCode(res.Err), b.code)
		}
	}
	// 服务器错误。
	ps.set(http.StatusNotFound, "", "")
	ctrl.AddSubscriptionAsync(srv.URL + "/missing/pack.json")
	n++
	if res := env.waitSubDone(t, n); codedCode(res.Err) != "http_status" {
		t.Errorf("404 pack: err = %v", res.Err)
	}
	if len(ctrl.Subscriptions()) != 0 {
		t.Errorf("failed adds must not create subscriptions: %+v", ctrl.Subscriptions())
	}
	disk, _ := store.New(env.dir).LoadSubscriptions()
	if len(disk) != 0 {
		t.Errorf("failed adds must not write subscriptions.json: %+v", disk)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func respondJSON(r *http.Request, status int, etag, body string) *http.Response {
	h := http.Header{"Content-Type": []string{"application/json"}}
	if etag != "" {
		h.Set("ETag", etag)
	}
	return &http.Response{
		StatusCode: status,
		Header:     h,
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    r,
	}
}

// 官方源在 raw.githubusercontent.com 网络失败时回退到镜像，但订阅里保存的仍是官方规范地址。
func TestSubscriptionOfficialMirrorFallback(t *testing.T) {
	body := packJSON("littlebiden-official", "小壁登官方源", "2026.12.29", srcAlpha)
	var mu sync.Mutex
	var hosts []string
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		hosts = append(hosts, r.URL.Host)
		mu.Unlock()
		host := r.URL.Hostname()
		if host == "raw.githubusercontent.com" {
			return nil, errors.New("read tcp: connection was forcibly closed")
		}
		if host == "fastly.jsdelivr.net" && r.URL.Path == "/gh/X2ISPANDA/LittleBiDen-Source@main/pack.json" {
			if r.Header.Get("If-None-Match") != "" {
				t.Errorf("mirror request must not carry official ETag, got %q", r.Header.Get("If-None-Match"))
			}
			return respondJSON(r, http.StatusOK, `"mirror-v1"`, body), nil
		}
		return respondJSON(r, http.StatusNotFound, "", "not found"), nil
	})}

	env := newEnv(t)
	env.ctrl.fetcher = &source.Fetcher{Client: client}
	env.ctrl.AddSubscriptionAsync(pack.OfficialRepoURL)
	res := env.waitSubDone(t, 1)
	if res.Err != nil || res.Op != SubOpAdd || res.ID != "littlebiden-official" || res.Name != "小壁登官方源" ||
		res.Version != "2026.12.29" || res.Total != 1 || len(res.Warnings) != 0 {
		t.Fatalf("fallback add result = %+v (err=%v)", res, res.Err)
	}
	subs := env.ctrl.Subscriptions()
	if len(subs) != 1 || subs[0].RawURL != pack.OfficialRawURL || subs[0].InputURL != pack.OfficialRepoURL ||
		subs[0].ETag != `"mirror-v1"` || subs[0].Version != "2026.12.29" {
		t.Fatalf("subscription after fallback = %+v", subs)
	}
	if got := strings.Join(hosts, ","); got != "raw.githubusercontent.com,fastly.jsdelivr.net" {
		t.Fatalf("hosts tried = %s", got)
	}

	// 刷新时同样先试官方地址，失败再回退镜像，且镜像请求不带 ETag。
	mu.Lock()
	hosts = nil
	mu.Unlock()
	env.ctrl.RefreshSubscriptionAsync(subs[0].ID)
	res = env.waitSubDone(t, 2)
	if res.Err != nil || res.Op != SubOpRefresh || res.ID != "littlebiden-official" || res.Version != "2026.12.29" {
		t.Fatalf("fallback refresh result = %+v (err=%v)", res, res.Err)
	}
	if got := strings.Join(hosts, ","); got != "raw.githubusercontent.com,fastly.jsdelivr.net" {
		t.Fatalf("refresh hosts tried = %s", got)
	}
}

// 官方源返回 404 等不可回退的客户端错误时，不再请求镜像。
func TestSubscriptionOfficialMirrorFallbackSkips404(t *testing.T) {
	var mu sync.Mutex
	var hosts []string
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		hosts = append(hosts, r.URL.Host)
		mu.Unlock()
		return respondJSON(r, http.StatusNotFound, "", "not found"), nil
	})}

	env := newEnv(t)
	env.ctrl.fetcher = &source.Fetcher{Client: client}
	env.ctrl.AddSubscriptionAsync(pack.OfficialRepoURL)
	res := env.waitSubDone(t, 1)
	if codedCode(res.Err) != "http_status" {
		t.Fatalf("404 result err = %v (code %q); want http_status", res.Err, codedCode(res.Err))
	}
	if got := strings.Join(hosts, ","); got != "raw.githubusercontent.com" {
		t.Fatalf("hosts tried = %s; want only official address", got)
	}
}
