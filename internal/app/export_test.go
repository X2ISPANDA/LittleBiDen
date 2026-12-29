package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/X2ISPANDA/LittleBiDen/internal/pack"
)

func TestBuildExportSelectsLocalOnly(t *testing.T) {
	env := newEnvPrep(t, writeTestSubscriptions(t))
	ctrl := env.ctrl
	a := env.addLocal("风景源", "https://example.com/a.jpg", model.MethodDirect, "", "风景")
	b := env.addLocal("接口源", "https://example.com/api", model.MethodJSON, "data.url", "接口")
	meta := pack.ExportMeta{
		ID: " my-pack ", Name: " 我的包 ", Version: " 1.0.0 ", Description: " 描述 ",
		Homepage: "https://example.com/p", License: "",
	}

	p, issues := ctrl.BuildExport(nil, meta)
	if len(issues) != 0 {
		t.Fatalf("issues = %+v", issues)
	}
	if p.SchemaVersion != model.SchemaVersionV1 || p.ID != "my-pack" || p.Name != "我的包" || p.Version != "1.0.0" ||
		p.Description != "描述" || p.Homepage != "https://example.com/p" || p.License != pack.DefaultExportLicense ||
		p.UpdatedAt != pack.TodayISO(time.Now()) {
		t.Errorf("pack header wrong: %+v", p)
	}
	if len(p.Sources) != 2 {
		t.Fatalf("exported sources = %d (%+v), want 2 local only", len(p.Sources), p.Sources)
	}
	s0, s1 := p.Sources[0], p.Sources[1]
	if s0.ID != a.ID || s0.Name != "风景源" || s0.URL != "https://example.com/a.jpg" || s0.Method != model.MethodDirect || s0.JSONPath != "" || s0.Group != "风景" {
		t.Errorf("source 0 = %+v", s0)
	}
	if s1.ID != b.ID || s1.Name != "接口源" || s1.URL != "https://example.com/api" || s1.Method != model.MethodJSON || s1.JSONPath != "data.url" || s1.Group != "接口" {
		t.Errorf("source 1 = %+v", s1)
	}

	// 指定 id：只导出选中的本地源；订阅源 Key 与不存在的 id 被忽略。
	p, issues = ctrl.BuildExport([]string{b.ID, "sub-x/one", "missing"}, meta)
	if len(issues) != 0 || len(p.Sources) != 1 || p.Sources[0].ID != b.ID {
		t.Errorf("selected export = %+v issues=%+v", p.Sources, issues)
	}
	// 非 nil 空选择 → 没有可导出的源。
	p, issues = ctrl.BuildExport([]string{}, meta)
	if len(p.Sources) != 0 {
		t.Errorf("empty selection sources = %+v", p.Sources)
	}
	if len(issues) == 0 || issues[len(issues)-1].Code != model.IssueExportNoSources || issues[len(issues)-1].Index != -1 {
		t.Errorf("empty selection issues = %+v", issues)
	}

	// 自定义许可证被保留（去除首尾空白）。
	meta.License = " MIT "
	p, issues = ctrl.BuildExport(nil, meta)
	if len(issues) != 0 || p.License != "MIT" {
		t.Errorf("license = %q issues=%+v", p.License, issues)
	}

	// 包信息校验：逐字段报告问题。
	bad := pack.ExportMeta{
		ID: "x", Name: "", Version: "",
		Description: strings.Repeat("长", 501),
		Homepage:    "ftp://example.com",
		License:     strings.Repeat("l", 41),
	}
	_, issues = ctrl.BuildExport(nil, bad)
	wantFields := map[string]string{
		"id":          model.IssuePackIDInvalid,
		"name":        model.IssuePackNameRequired,
		"version":     model.IssuePackVersionMissing,
		"description": model.IssuePackDescTooLong,
		"homepage":    model.IssuePackHomepageBad,
		"license":     model.IssuePackLicenseTooLong,
	}
	got := map[string]string{}
	for _, is := range issues {
		got[is.Field] = is.Code
	}
	for f, code := range wantFields {
		if got[f] != code {
			t.Errorf("field %s issue = %q, want %q (all=%+v)", f, got[f], code, issues)
		}
	}
	if _, ok := got[""]; ok {
		t.Errorf("unexpected non-field issue in %+v", issues)
	}
}

func TestWriteExportRoundTrip(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl
	env.addLocal("风景源", "https://example.com/a.jpg", model.MethodDirect, "", "风景")
	env.addLocal("接口源", "https://example.com/api", model.MethodJSON, "data.url", "接口")
	meta := pack.ExportMeta{ID: "my-pack", Name: "我的包", Version: "1.0.0", Description: "a<b&c", License: "CC0-1.0"}
	p, issues := ctrl.BuildExport(nil, meta)
	if len(issues) != 0 {
		t.Fatalf("issues = %+v", issues)
	}

	// 目标目录不存在时自动创建。
	dest := filepath.Join(t.TempDir(), "sub", "my-pack.json")
	if err := ctrl.WriteExport(dest, p); err != nil {
		t.Fatalf("WriteExport: %v", err)
	}
	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !utf8.Valid(data) {
		t.Errorf("export is not valid UTF-8")
	}
	if !strings.HasSuffix(text, "\n") || !strings.HasPrefix(text, "{\n  \"schema_version\": 1,\n") {
		t.Errorf("export formatting wrong:\n%s", text)
	}
	if !strings.Contains(text, `"description": "a<b&c"`) {
		t.Errorf("HTML characters must not be escaped:\n%s", text)
	}
	if !strings.Contains(text, "\n  \"id\": \"my-pack\",") || !strings.Contains(text, "\n    {\n      \"id\": \"") {
		t.Errorf("2-space indentation wrong:\n%s", text)
	}
	if strings.Contains(text, `"enabled"`) {
		t.Errorf("export must not contain enabled:\n%s", text)
	}

	// 往返：导出的文件可被源包解析器接受且无警告。
	sp, warns, err := pack.ParseAndValidate(data, pack.MaxPackBytes)
	if err != nil || len(warns) != 0 {
		t.Fatalf("round trip err=%v warns=%+v", err, warns)
	}
	if sp.ID != "my-pack" || sp.Name != "我的包" || sp.Version != "1.0.0" || sp.Description != "a<b&c" || sp.License != "CC0-1.0" || len(sp.Sources) != 2 {
		t.Errorf("round-trip pack = %+v", sp)
	}
	if sp.Sources[1].Method != model.MethodJSON || sp.Sources[1].JSONPath != "data.url" || sp.Sources[1].Group != "接口" {
		t.Errorf("round-trip source = %+v", sp.Sources[1])
	}

	// 覆盖写：二次导出不同内容，文件被完整替换，无临时文件残留。
	meta.Version = "1.0.1"
	p2, issues := ctrl.BuildExport(nil, meta)
	if len(issues) != 0 {
		t.Fatalf("issues = %+v", issues)
	}
	if err := ctrl.WriteExport(dest, p2); err != nil {
		t.Fatalf("WriteExport overwrite: %v", err)
	}
	data2, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data2), `"version": "1.0.1"`) {
		t.Errorf("overwrite failed:\n%s", data2)
	}
	entries, err := os.ReadDir(filepath.Dir(dest))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "my-pack.json" {
		t.Errorf("unexpected files after export: %v", entries)
	}
}

func TestWriteExportErrors(t *testing.T) {
	env := newEnv(t)
	ctrl := env.ctrl
	a := env.addLocal("好源", "https://example.com/a.jpg", model.MethodDirect, "", "组")

	good, issues := ctrl.BuildExport(nil, pack.ExportMeta{ID: "my-pack", Name: "包", Version: "1.0.0"})
	if len(issues) != 0 {
		t.Fatalf("issues = %+v", issues)
	}

	// 空路径。
	if err := ctrl.WriteExport("", good); codedCode(err) != "export_path_empty" {
		t.Errorf("empty path err = %v", err)
	}
	if err := ctrl.WriteExport("   ", good); codedCode(err) != "export_path_empty" {
		t.Errorf("blank path err = %v", err)
	}

	tmp := t.TempDir()
	dest := filepath.Join(tmp, "keep.json")
	if err := os.WriteFile(dest, []byte("old-content"), 0o644); err != nil {
		t.Fatal(err)
	}

	// nil 源数组序列化为 null → pack_missing_field。
	bad := model.SourcePack{SchemaVersion: model.SchemaVersionV1, ID: "my-pack", Name: "包", Version: "1.0.0"}
	if err := ctrl.WriteExport(dest, bad); codedCode(err) != "pack_missing_field" {
		t.Errorf("nil sources err = %v", err)
	}
	// 空源数组 → pack_no_sources。
	bad.Sources = []model.PackSource{}
	if err := ctrl.WriteExport(dest, bad); codedCode(err) != "pack_no_sources" {
		t.Errorf("empty sources err = %v", err)
	}
	// 所有源均非法 → pack_no_valid_sources。
	bad.Sources = []model.PackSource{{ID: "s1", Name: "坏", URL: "ftp://example.com/x.jpg", Method: model.MethodDirect}}
	if err := ctrl.WriteExport(dest, bad); codedCode(err) != "pack_no_valid_sources" {
		t.Errorf("all bad sources err = %v", err)
	}
	// 一条合法 + 一条非法 → export_invalid，参数为被跳过条目的问题码。
	bad.Sources = []model.PackSource{
		{ID: a.ID, Name: "好源", URL: "https://example.com/a.jpg", Method: model.MethodDirect, Group: "组"},
		{ID: "s2", Name: "坏", URL: "ftp://example.com/x.jpg", Method: model.MethodDirect},
	}
	err := ctrl.WriteExport(dest, bad)
	var ce *model.CodedError
	if !errors.As(err, &ce) || ce.Code != "export_invalid" || len(ce.Args) != 1 || ce.Args[0] != model.IssueSrcBadURL {
		t.Errorf("mixed pack err = %v (%+v)", err, ce)
	}
	// 包头字段非法 → pack_bad_field。
	bad.Sources = good.Sources
	bad.ID = "x"
	if err := ctrl.WriteExport(dest, bad); codedCode(err) != "pack_bad_field" {
		t.Errorf("bad header err = %v", err)
	}

	// 校验失败均不得触碰目标文件。
	if data, _ := os.ReadFile(dest); string(data) != "old-content" {
		t.Errorf("failed export modified destination: %q", data)
	}

	// 目标父路径是文件 → export_failed。
	blocker := filepath.Join(tmp, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ctrl.WriteExport(filepath.Join(blocker, "pack.json"), good); codedCode(err) != "export_failed" {
		t.Errorf("blocked dest err = %v", err)
	}
}
