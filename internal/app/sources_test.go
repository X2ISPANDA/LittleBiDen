package app

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/X2ISPANDA/LittleBiDen/internal/source"
	"github.com/X2ISPANDA/LittleBiDen/internal/store"
)

func TestAddLocalSourceValidation(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl
	longName := strings.Repeat("a", 81)
	cases := []struct {
		desc, name, url string
		method          model.Method
		jsonPath, group string
		code            string
	}{
		{"空名称", "", "https://example.com/a.jpg", model.MethodDirect, "", "", "name_empty"},
		{"空白名称", "   ", "https://example.com/a.jpg", model.MethodDirect, "", "", "name_empty"},
		{"名称过长", longName, "https://example.com/a.jpg", model.MethodDirect, "", "", "name_too_long"},
		{"空地址", "源", "", model.MethodDirect, "", "", "url_empty"},
		{"非 http 协议", "源", "ftp://example.com/a.jpg", model.MethodDirect, "", "", "url_scheme"},
		{"file 协议", "源", "file:///c:/a.jpg", model.MethodDirect, "", "", "url_scheme"},
		{"地址过长", "源", "https://example.com/" + strings.Repeat("a", 2100), model.MethodDirect, "", "", "url_too_long"},
		{"未知方式", "源", "https://example.com/a.jpg", "bogus", "", "", "method_invalid"},
		{"json 缺路径", "源", "https://example.com/api", model.MethodJSON, "  ", "", "json_path_required"},
		{"json 路径过长", "源", "https://example.com/api", model.MethodJSON, strings.Repeat("p", 301), "", "json_path_too_long"},
		{"分组过长", "源", "https://example.com/a.jpg", model.MethodDirect, "", strings.Repeat("g", 41), "group_too_long"},
	}
	for _, c := range cases {
		_, err := ctrl.AddLocalSource(c.name, c.url, c.method, c.jsonPath, c.group, false)
		if codedCode(err) != c.code {
			t.Errorf("%s: err = %v (code %q), want %q", c.desc, err, codedCode(err), c.code)
		}
	}
	if len(ctrl.LocalSources()) != 0 {
		t.Errorf("invalid sources must not be added: %+v", ctrl.LocalSources())
	}
	if len(eventsOf[SourcesChanged](env.snapshot())) != 0 {
		t.Errorf("failed adds must not emit SourcesChanged")
	}

	// 直链源的 json_path 被忽略 → 合法；分组缺省为 Default。
	src, err := ctrl.AddLocalSource("直链", "https://example.com/a.jpg", model.MethodDirect, strings.Repeat("p", 400), "", false)
	if err != nil {
		t.Fatalf("direct source with junk json_path should be accepted: %v", err)
	}
	if src.JSONPath != "" || src.Group != model.DefaultGroup || !src.Enabled || !model.IsLocalID(src.ID) {
		t.Errorf("normalized source wrong: %+v", src)
	}
}

func TestLocalSourceCRUD(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl

	a := env.addLocal("源A", " https://example.com/a.jpg ", " DIRECT ", "ignored", " 风景 ")
	if a.Name != "源A" || a.URL != "https://example.com/a.jpg" || a.Method != model.MethodDirect || a.JSONPath != "" ||
		a.Group != "风景" || !a.Enabled || !model.IsLocalID(a.ID) {
		t.Fatalf("added source = %+v", a)
	}
	if got := len(eventsOf[SourcesChanged](env.snapshot())); got != 1 {
		t.Errorf("SourcesChanged count = %d, want 1", got)
	}
	b := env.addLocal("JSON源", "https://example.com/api", model.MethodJSON, " data.items.0.url ", "")
	if b.Group != model.DefaultGroup || b.JSONPath != "data.items.0.url" || b.ID == a.ID || !model.IsLocalID(b.ID) {
		t.Errorf("second source = %+v", b)
	}

	// 持久化到 sources.json。
	disk, warns := store.New(env.dir).LoadSources()
	if len(warns) != 0 || len(disk) != 2 || disk[0].ID != a.ID || disk[1].ID != b.ID || disk[1].JSONPath != "data.items.0.url" {
		t.Fatalf("persisted sources wrong: %+v warns=%v", disk, warns)
	}

	// 编辑：保留 ID。
	b.Name = "JSON源改"
	b.Group = "接口"
	if err := ctrl.UpdateLocalSource(b); err != nil {
		t.Fatalf("UpdateLocalSource: %v", err)
	}
	got := ctrl.LocalSources()[1]
	if got.ID != b.ID || got.Name != "JSON源改" || got.Group != "接口" || got.JSONPath != "data.items.0.url" {
		t.Errorf("updated source = %+v", got)
	}
	disk, _ = store.New(env.dir).LoadSources()
	if disk[1].Name != "JSON源改" || disk[1].Group != "接口" {
		t.Errorf("update not persisted: %+v", disk)
	}

	// 编辑非法字段被拒，原值不变。
	bad := b
	bad.Name = ""
	if err := ctrl.UpdateLocalSource(bad); codedCode(err) != "name_empty" {
		t.Errorf("invalid update err = %v", err)
	}
	if ctrl.LocalSources()[1].Name != "JSON源改" {
		t.Errorf("invalid update changed source")
	}
	// 不存在的 ID。
	if err := ctrl.UpdateLocalSource(model.Source{ID: "local-zzzzzz", Name: "x", URL: "https://example.com/x.jpg", Method: model.MethodDirect}); codedCode(err) != "source_not_found" {
		t.Errorf("unknown id err = %v", err)
	}

	// 编辑不能把本地源伪装成订阅源；Enabled 按传入值保留。
	c := ctrl.LocalSources()[0]
	c.Origin = "evil"
	c.OriginName = "evil"
	c.Enabled = false
	if err := ctrl.UpdateLocalSource(c); err != nil {
		t.Fatalf("UpdateLocalSource: %v", err)
	}
	after := ctrl.LocalSources()[0]
	if after.Origin != "" || after.OriginName != "" || after.Enabled {
		t.Errorf("origin must be cleared and enabled kept as passed: %+v", after)
	}

	// 启停本地源写入 sources.json。
	if err := ctrl.ToggleSource(b.ID, false); err != nil {
		t.Fatalf("ToggleSource: %v", err)
	}
	if ctrl.LocalSources()[1].Enabled {
		t.Errorf("source should be disabled")
	}
	disk, _ = store.New(env.dir).LoadSources()
	if disk[1].Enabled {
		t.Errorf("toggle not persisted: %+v", disk[1])
	}
	if err := ctrl.ToggleSource(b.ID, true); err != nil {
		t.Fatal(err)
	}
	if !ctrl.LocalSources()[1].Enabled {
		t.Errorf("source should be enabled again")
	}
	if err := ctrl.ToggleSource("local-nope", true); codedCode(err) != "source_not_found" {
		t.Errorf("toggle unknown err = %v", err)
	}

	// 删除。
	if err := ctrl.DeleteSources(nil); err != nil {
		t.Errorf("DeleteSources(nil) = %v", err)
	}
	if err := ctrl.DeleteSources([]string{"local-nope"}); codedCode(err) != "source_not_found" {
		t.Errorf("delete unknown err = %v", err)
	}
	before := len(eventsOf[SourcesChanged](env.snapshot()))
	if err := ctrl.DeleteSources([]string{a.ID}); err != nil {
		t.Fatalf("DeleteSources: %v", err)
	}
	if list := ctrl.LocalSources(); len(list) != 1 || list[0].ID != b.ID {
		t.Errorf("local sources after delete = %+v", list)
	}
	if got := len(eventsOf[SourcesChanged](env.snapshot())); got != before+1 {
		t.Errorf("SourcesChanged count = %d, want %d", got, before+1)
	}
	disk, _ = store.New(env.dir).LoadSources()
	if len(disk) != 1 || disk[0].ID != b.ID {
		t.Errorf("delete not persisted: %+v", disk)
	}
}

func TestLocalSourceNSFWFlag(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl

	// 新增时标记 NSFW，写入 sources.json。
	src, err := ctrl.AddLocalSource("NSFW源", "https://example.com/nsfw.jpg", model.MethodDirect, "", "人物", true)
	if err != nil || !src.NSFW {
		t.Fatalf("AddLocalSource(nsfw=true) = %+v, %v", src, err)
	}
	disk, warns := store.New(env.dir).LoadSources()
	if len(warns) != 0 || len(disk) != 1 || !disk[0].NSFW {
		t.Fatalf("nsfw flag not persisted: %+v warns=%v", disk, warns)
	}
	if merged := ctrl.Sources(); len(merged) != 1 || !merged[0].NSFW {
		t.Fatalf("nsfw flag missing from merged sources: %+v", merged)
	}

	// 编辑取消 NSFW 标记。
	src.NSFW = false
	src.Name = "NSFW源改"
	if err := ctrl.UpdateLocalSource(src); err != nil {
		t.Fatalf("UpdateLocalSource: %v", err)
	}
	if ctrl.LocalSources()[0].NSFW || ctrl.LocalSources()[0].Name != "NSFW源改" {
		t.Errorf("nsfw flag should be cleared: %+v", ctrl.LocalSources()[0])
	}
	disk, _ = store.New(env.dir).LoadSources()
	if disk[0].NSFW || disk[0].Name != "NSFW源改" {
		t.Errorf("cleared nsfw flag not persisted: %+v", disk)
	}

	// 批量加入保留各自的 NSFW 标记。
	if n, err := ctrl.AddBatchSources([]model.Source{
		{Name: "批量普通", URL: "https://example.com/b1.jpg", Method: model.MethodDirect},
		{Name: "批量NSFW", URL: "https://example.com/b2.jpg", Method: model.MethodDirect, NSFW: true},
	}); err != nil || n != 2 {
		t.Fatalf("AddBatchSources = %d, %v", n, err)
	}
	list := ctrl.LocalSources()
	if len(list) != 3 || list[1].NSFW || !list[2].NSFW {
		t.Fatalf("batch nsfw flags = %+v", list)
	}

	// 复制为我的源保留 NSFW 标记。
	cp, err := ctrl.CopySourceAsLocal(list[2].ID, "（副本）")
	if err != nil || !cp.NSFW || cp.Name != "批量NSFW（副本）" {
		t.Fatalf("CopySourceAsLocal = %+v, %v", cp, err)
	}
}

// writeTestSubscriptions 返回一个 prep 函数：在数据目录预置一条包含两个源的订阅（模拟离线缓存）。
func writeTestSubscriptions(t *testing.T) func(dir string) {
	return func(dir string) {
		st := store.New(dir)
		if err := st.SaveSubscriptions([]model.Subscription{{
			ID:      "sub-x",
			Name:    "订阅X",
			Version: "1.0.0",
			Enabled: map[string]bool{},
			Sources: []model.PackSource{
				{ID: "one", Name: "One", URL: "https://example.com/1.jpg", Method: model.MethodDirect, Group: "风景"},
				{ID: "two", Name: "Two", URL: "https://example.com/2.jpg", Method: model.MethodDirect, Group: "人物", Tags: []string{"人像"}, NSFW: true},
			},
		}}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSubscriptionSourcesReadOnlyAndCopy(t *testing.T) {
	env := newEnvPrep(t, writeTestSubscriptions(t))
	ctrl := env.ctrl

	srcs := ctrl.Sources()
	if len(srcs) != 2 || srcs[0].Key() != "sub-x/one" || srcs[1].Key() != "sub-x/two" || srcs[1].OriginName != "订阅X" {
		t.Fatalf("merged sources = %+v", srcs)
	}
	if !srcs[0].Enabled || !srcs[1].Enabled {
		t.Errorf("subscription sources must default to enabled")
	}

	// 订阅源只读：不能直接编辑。
	if err := ctrl.UpdateLocalSource(model.Source{ID: "sub-x/one", Name: "改", URL: "https://example.com/x.jpg", Method: model.MethodDirect}); codedCode(err) != "source_readonly" {
		t.Errorf("edit sub source err = %v", err)
	}
	// 不能直接删除。
	if err := ctrl.DeleteSources([]string{"sub-x/one"}); codedCode(err) != "source_readonly" {
		t.Errorf("delete sub source err = %v", err)
	}

	// 批量删除含订阅源：整体失败，本地源保持。
	local := env.addLocal("本地", "https://example.com/l.jpg", model.MethodDirect, "", "风景")
	if err := ctrl.DeleteSources([]string{local.ID, "sub-x/two"}); codedCode(err) != "source_readonly" {
		t.Errorf("mixed delete err = %v", err)
	}
	if len(ctrl.LocalSources()) != 1 || ctrl.LocalSources()[0].ID != local.ID {
		t.Errorf("mixed delete must be atomic: %+v", ctrl.LocalSources())
	}
	// 含不存在 Key：整体失败。
	if err := ctrl.DeleteSources([]string{local.ID, "missing"}); codedCode(err) != "source_not_found" {
		t.Errorf("delete with missing key err = %v", err)
	}
	if len(ctrl.LocalSources()) != 1 {
		t.Errorf("atomic delete violated")
	}

	// 复制为我的源：携带 URL/方式/路径/分组/标签/NSFW，名称追加后缀，默认启用。
	cp, err := ctrl.CopySourceAsLocal("sub-x/two", "（副本）")
	if err != nil {
		t.Fatalf("CopySourceAsLocal: %v", err)
	}
	if cp.Name != "Two（副本）" || cp.Origin != "" || cp.OriginName != "" || !model.IsLocalID(cp.ID) ||
		cp.URL != "https://example.com/2.jpg" || cp.Method != model.MethodDirect || cp.Group != "人物" ||
		!cp.Enabled || !cp.NSFW || len(cp.Tags) != 1 || cp.Tags[0] != "人像" {
		t.Errorf("copied source = %+v", cp)
	}
	if len(ctrl.LocalSources()) != 2 {
		t.Errorf("local sources after copy = %+v", ctrl.LocalSources())
	}
	// 副本可编辑、可删除，原订阅源不变。
	if err := ctrl.UpdateLocalSource(model.Source{ID: cp.ID, Name: "Two 改", URL: cp.URL, Method: cp.Method, Group: cp.Group, Enabled: true}); err != nil {
		t.Errorf("edit copy: %v", err)
	}
	subTwo := ctrl.Sources()
	found := false
	for _, s := range subTwo {
		if s.Key() == "sub-x/two" {
			found = true
			if s.Name != "Two" || !s.NSFW || len(s.Tags) != 1 {
				t.Errorf("subscription source changed by editing copy: %+v", s)
			}
		}
	}
	if !found {
		t.Errorf("subscription source missing after copy edit")
	}

	// 复制名称超长时截断到上限，后缀保留。
	longName := strings.Repeat("名", 80)
	long := env.addLocal(longName, "https://example.com/long.jpg", model.MethodDirect, "", "组")
	cp2, err := ctrl.CopySourceAsLocal(long.ID, "（副本）")
	if err != nil {
		t.Fatalf("CopySourceAsLocal(long): %v", err)
	}
	if utf8.RuneCountInString(cp2.Name) != 80 || !strings.HasSuffix(cp2.Name, "（副本）") {
		t.Errorf("long copy name = %q (runes=%d)", cp2.Name, utf8.RuneCountInString(cp2.Name))
	}
	if _, err := ctrl.CopySourceAsLocal("sub-x/nope", "（副本）"); codedCode(err) != "source_not_found" {
		t.Errorf("copy missing err = %v", err)
	}

	// 启停订阅源：仅写入本地覆盖（subscriptions.json），不修改订阅内容。
	before := len(eventsOf[SourcesChanged](env.snapshot()))
	if err := ctrl.ToggleSource("sub-x/one", false); err != nil {
		t.Fatalf("ToggleSource sub: %v", err)
	}
	if got := len(eventsOf[SourcesChanged](env.snapshot())); got != before+1 {
		t.Errorf("ToggleSource(sub) must emit SourcesChanged")
	}
	disk, _ := store.New(env.dir).LoadSubscriptions()
	if len(disk) != 1 || disk[0].SourceEnabled("one") || !disk[0].SourceEnabled("two") {
		t.Errorf("enabled override not persisted: %+v", disk)
	}
	if ctrl.Subscriptions()[0].SourceEnabled("one") {
		t.Errorf("in-memory override wrong")
	}
	for _, s := range ctrl.Sources() {
		if s.Key() == "sub-x/one" && s.Enabled {
			t.Errorf("merged view must reflect enabled override: %+v", s)
		}
	}
	if err := ctrl.ToggleSource("sub-x/two", true); err != nil {
		t.Fatal(err)
	}
	sub := ctrl.Subscriptions()[0]
	if sub.Version != "1.0.0" || len(sub.Sources) != 2 || sub.Sources[1].Name != "Two" {
		t.Errorf("toggle must not modify subscription content: %+v", sub)
	}

	// 删除订阅：只删本地缓存；订阅源消失，本地副本保留。
	if err := ctrl.RemoveSubscription("sub-x"); err != nil {
		t.Fatalf("RemoveSubscription: %v", err)
	}
	remaining := ctrl.Sources()
	if len(remaining) != 4 {
		t.Fatalf("sources after removing subscription = %d (%+v), want 4 local", len(remaining), remaining)
	}
	for _, s := range remaining {
		if !s.Local() {
			t.Errorf("subscription source still present: %+v", s)
		}
	}
	if _, err := ctrl.CopySourceAsLocal("sub-x/one", "（副本）"); codedCode(err) != "source_not_found" {
		t.Errorf("copy after remove err = %v", err)
	}
}

func TestAddBatchSources(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl
	existing := env.addLocal("已有", "https://example.com/e.jpg", model.MethodDirect, "", "组")

	// 与界面一致的批量导入路径：先用 source.Expand 展开模板。
	generated, err := source.Expand("图{num}", "https://example.com/{cat}/{num}.jpg", "", "批量", []source.Var{
		{Name: "cat", Values: []string{"猫", "狗"}},
		{Name: "num", Values: []string{"1", "2"}},
	}, source.Cartesian)
	if err != nil || len(generated) != 4 {
		t.Fatalf("Expand: len=%d err=%v", len(generated), err)
	}

	// 含非法条目（空 URL）→ 整批拒绝，不落盘。
	bad := append([]model.Source(nil), generated[:2]...)
	bad = append(bad, model.Source{Name: "坏", URL: "", Method: model.MethodDirect})
	if n, err := ctrl.AddBatchSources(bad); codedCode(err) != "url_empty" || n != 0 {
		t.Fatalf("bad batch = %d, %v; want 0, url_empty", n, err)
	}
	if len(ctrl.LocalSources()) != 1 {
		t.Errorf("bad batch must not add anything: %+v", ctrl.LocalSources())
	}

	// 含与已有源重复的 ID 或非本地格式 ID → 重新分配 ID，其余照常加入。
	dup := []model.Source{
		{ID: existing.ID, Name: "克隆", URL: "https://example.com/c1.jpg", Method: model.MethodDirect},
		{ID: "not-local-id", Name: "外部ID", URL: "https://example.com/c2.jpg", Method: model.MethodDirect},
	}
	n, err := ctrl.AddBatchSources(dup)
	if err != nil || n != 2 {
		t.Fatalf("AddBatchSources(dup) = %d, %v", n, err)
	}
	list := ctrl.LocalSources()
	if len(list) != 3 {
		t.Fatalf("local sources = %d, want 3", len(list))
	}
	if list[0].ID != existing.ID || list[0].Name != "已有" {
		t.Errorf("existing source changed: %+v", list[0])
	}
	seen := map[string]bool{}
	for i, s := range list {
		if !model.IsLocalID(s.ID) || seen[s.ID] {
			t.Errorf("id invalid or duplicated: %+v", s)
		}
		seen[s.ID] = true
		if !s.Enabled {
			t.Errorf("batch source must be enabled: %+v", s)
		}
		if i > 0 && s.Group != model.DefaultGroup {
			t.Errorf("batch source default group wrong: %+v", s)
		}
	}
	if list[1].Name != "克隆" || list[2].Name != "外部ID" {
		t.Errorf("batch names wrong: %+v", list[1:])
	}

	// 批量加入 Expand 生成的 4 条。
	before := len(eventsOf[SourcesChanged](env.snapshot()))
	n, err = ctrl.AddBatchSources(generated)
	if err != nil || n != 4 {
		t.Fatalf("AddBatchSources(generated) = %d, %v", n, err)
	}
	list = ctrl.LocalSources()
	if len(list) != 7 {
		t.Fatalf("local sources = %d, want 7", len(list))
	}
	if list[3].Name != "图1" || list[3].URL != "https://example.com/猫/1.jpg" || list[3].Group != "批量" || !list[3].Enabled {
		t.Errorf("expanded source wrong: %+v", list[3])
	}
	if list[6].Name != "图2" || list[6].URL != "https://example.com/狗/2.jpg" {
		t.Errorf("expanded source wrong: %+v", list[6])
	}
	if got := len(eventsOf[SourcesChanged](env.snapshot())); got != before+1 {
		t.Errorf("SourcesChanged count = %d, want %d", got, before+1)
	}
	disk, warns := store.New(env.dir).LoadSources()
	if len(warns) != 0 || len(disk) != 7 {
		t.Errorf("persisted batch sources = %d warns=%v", len(disk), warns)
	}

	// 空批次：无变化、不报错、不发事件。
	before = len(eventsOf[SourcesChanged](env.snapshot()))
	if n, err := ctrl.AddBatchSources(nil); err != nil || n != 0 {
		t.Errorf("empty batch = %d, %v", n, err)
	}
	if len(ctrl.LocalSources()) != 7 || len(eventsOf[SourcesChanged](env.snapshot())) != before {
		t.Errorf("empty batch must be a no-op")
	}
}
