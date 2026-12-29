package pack

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
)

func codedCode(err error) string {
	if err == nil {
		return ""
	}
	if ce, ok := err.(*model.CodedError); ok {
		return ce.Code
	}
	return "?"
}

func TestNormalizeURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
		code string
	}{
		{"https://github.com/X2ISPANDA/LittleBiDen-Source", "https://raw.githubusercontent.com/X2ISPANDA/LittleBiDen-Source/HEAD/pack.json", ""},
		{"  https://github.com/X2ISPANDA/LittleBiDen-Source.git  ", "https://raw.githubusercontent.com/X2ISPANDA/LittleBiDen-Source/HEAD/pack.json", ""},
		{"https://www.github.com/o/r/", "https://raw.githubusercontent.com/o/r/HEAD/pack.json", ""},
		{"HTTPS://GitHub.com/O/R", "https://raw.githubusercontent.com/O/R/HEAD/pack.json", ""},
		{"https://github.com/o/r/blob/main/packs/pack.json", "https://raw.githubusercontent.com/o/r/main/packs/pack.json", ""},
		{"https://github.com/o/r/tree/main", "", "sub_use_raw"},
		{"https://github.com/onlyowner", "", "sub_url_invalid"},
		{"https://raw.githubusercontent.com/X2ISPANDA/LittleBiDen-Source/HEAD/pack.json", "https://raw.githubusercontent.com/X2ISPANDA/LittleBiDen-Source/HEAD/pack.json", ""},
		{"https://raw.githubusercontent.com/a/b", "", "sub_url_invalid"},
		{"https://example.com/packs/pack.json", "https://example.com/packs/pack.json", ""},
		{"https://example.com/", "", "sub_url_invalid"},
		{"http://example.com/pack.json", "", "sub_https_required"},
		{"http://localhost:8080/pack.json", "http://localhost:8080/pack.json", ""},
		{"http://127.0.0.1:9000/pack.json", "http://127.0.0.1:9000/pack.json", ""},
		{"http://192.168.1.5/pack.json", "http://192.168.1.5/pack.json", ""},
		{"ftp://example.com/pack.json", "", "sub_https_required"},
		{"", "", "sub_url_empty"},
		{"   ", "", "sub_url_empty"},
		{"not a url", "", "sub_url_invalid"},
		{"https://example.com/pack.json#frag", "https://example.com/pack.json", ""},
	}
	for _, c := range cases {
		got, err := NormalizeURL(c.in)
		if c.code == "" {
			if err != nil || got != c.want {
				t.Errorf("NormalizeURL(%q) = %q, %v; want %q", c.in, got, err, c.want)
			}
			continue
		}
		if codedCode(err) != c.code {
			t.Errorf("NormalizeURL(%q) err = %v (code %q); want code %q", c.in, err, codedCode(err), c.code)
		}
	}
}

func TestValidateSourceURL(t *testing.T) {
	if err := ValidateSourceURL("https://example.com/a.jpg"); err != nil {
		t.Errorf("https should pass: %v", err)
	}
	if err := ValidateSourceURL("http://example.com/a.jpg"); err != nil {
		t.Errorf("http should pass for source url: %v", err)
	}
	if err := ValidateSourceURL(""); err == nil || err.Code != "url_empty" {
		t.Errorf("empty: %v", err)
	}
	if err := ValidateSourceURL("file:///etc/passwd"); err == nil || err.Code != "url_scheme" {
		t.Errorf("file scheme: %v", err)
	}
	if err := ValidateSourceURL("https://example.com/" + strings.Repeat("a", MaxURLLen)); err == nil || err.Code != "url_too_long" {
		t.Errorf("long: %v", err)
	}
	if IsHTTPURL("/relative/path") {
		t.Error("relative path must not be http url")
	}
}

func TestOfficialMirrorURLs(t *testing.T) {
	want := []string{
		"https://fastly.jsdelivr.net/gh/X2ISPANDA/LittleBiDen-Source@main/pack.json",
		"https://gcore.jsdelivr.net/gh/X2ISPANDA/LittleBiDen-Source@main/pack.json",
	}
	got := OfficialMirrorURLs(OfficialRawURL)
	if len(got) != len(want) {
		t.Fatalf("OfficialMirrorURLs(OfficialRawURL) = %v; want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("mirror[%d] = %q; want %q", i, got[i], want[i])
		}
	}
	if m := OfficialMirrorURLs("https://raw.githubusercontent.com/X2ISPANDA/LittleBiDen-Source/main/pack.json"); len(m) != 2 || m[0] != want[0] {
		t.Errorf("explicit main mirrors = %v", m)
	}
	for _, raw := range []string{
		"",
		"https://example.com/pack.json",
		"https://raw.githubusercontent.com/other/LittleBiDen-Source/HEAD/pack.json",
		"https://raw.githubusercontent.com/X2ISPANDA/other/HEAD/pack.json",
		"https://raw.githubusercontent.com/X2ISPANDA/LittleBiDen-Source/HEAD/other.json",
		"https://raw.githubusercontent.com/X2ISPANDA/LittleBiDen-Source/HEAD/packs/pack.json",
	} {
		if m := OfficialMirrorURLs(raw); m != nil {
			t.Errorf("OfficialMirrorURLs(%q) = %v; want nil", raw, m)
		}
	}
}

const samplePack = `{
  "schema_version": 1,
  "id": "official-landscape",
  "name": "自然风光",
  "version": "2026.12.1",
  "description": "示例源包",
  "homepage": "https://github.com/X2ISPANDA/LittleBiDen-Source",
  "license": "CC0-1.0",
  "updated_at": "2026-12-29",
  "sources": [
    {"id": "picsum", "name": "Picsum Photos", "url": "https://picsum.photos/1920/1080", "method": "direct", "group": "风景", "tags": ["风景","摄影"], "description": "随机摄影图片"},
    {"id": "nature-json", "name": "JSON 源", "url": "https://example.com/api", "method": "json", "json_path": "data.url", "group": "  ", "nsfw": true, "json_path_extra": "x"},
    {"id": "bad-url", "name": "Bad", "url": "ftp://example.com/x", "method": "direct"},
    {"id": "picsum", "name": "Duplicate", "url": "https://example.com/dup", "method": "direct"},
    {"id": "no-path", "name": "NoPath", "url": "https://example.com/y", "method": "json"},
    {"name": "MissingID", "url": "https://example.com/z", "method": "direct"},
    "not an object"
  ]
}`

func TestParseAndValidateSample(t *testing.T) {
	sp, warns, err := ParseAndValidate([]byte(samplePack), 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sp.ID != "official-landscape" || sp.Name != "自然风光" || sp.Version != "2026.12.1" || sp.License != "CC0-1.0" || sp.UpdatedAt != "2026-12-29" {
		t.Fatalf("pack header wrong: %+v", sp)
	}
	if len(sp.Sources) != 2 {
		t.Fatalf("expected 2 valid sources, got %d: %+v", len(sp.Sources), sp.Sources)
	}
	p0 := sp.Sources[0]
	if p0.ID != "picsum" || p0.Group != "风景" || p0.Method != model.MethodDirect || len(p0.Tags) != 2 || p0.NSFW {
		t.Fatalf("source 0 wrong: %+v", p0)
	}
	p1 := sp.Sources[1]
	if p1.ID != "nature-json" || p1.Group != model.DefaultGroup || !p1.NSFW || p1.JSONPath != "data.url" {
		t.Fatalf("source 1 wrong: %+v", p1)
	}
	if len(warns) != 5 {
		t.Fatalf("expected 5 warnings, got %d: %+v", len(warns), warns)
	}
	wantCodes := []string{
		model.IssueSrcBadURL,
		model.IssueSrcDupID,
		model.IssueSrcNoJSONPath,
		model.IssueSrcMissingID,
		model.IssueSrcSkipped,
	}
	for i, w := range warns {
		if w.Code != wantCodes[i] {
			t.Errorf("warning %d = %+v, want %s", i, w, wantCodes[i])
		}
		if i < 4 && w.Index != i+2 {
			t.Errorf("warning %d index = %d, want %d", i, w.Index, i+2)
		}
	}
	if warns[1].ID != "picsum" || warns[0].Field != "url" {
		t.Errorf("warning metadata wrong: %+v %+v", warns[0], warns[1])
	}
}

func TestParseAndValidateRejectsBadPacks(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		code string
	}{
		{"invalid json", `{`, "pack_invalid_json"},
		{"not object", `[1,2]`, "pack_invalid_json"},
		{"missing version", `{"id":"ab","name":"n","version":"1","sources":[{"id":"a","name":"a","url":"https://e.com/a","method":"direct"}]}`, ""},
		{"unsupported version", `{"schema_version":2,"id":"ab","name":"n","version":"1","sources":[{"id":"a","name":"a","url":"https://e.com/a","method":"direct"}]}`, "pack_version_unsupported"},
		{"missing id", `{"schema_version":1,"name":"n","version":"1","sources":[{"id":"a","name":"a","url":"https://e.com/a","method":"direct"}]}`, "pack_missing_field"},
		{"bad id", `{"schema_version":1,"id":"A!","name":"n","version":"1","sources":[{"id":"a","name":"a","url":"https://e.com/a","method":"direct"}]}`, "pack_bad_field"},
		{"empty name", `{"schema_version":1,"id":"ab","name":" ","version":"1","sources":[{"id":"a","name":"a","url":"https://e.com/a","method":"direct"}]}`, "pack_bad_field"},
		{"bad homepage", `{"schema_version":1,"id":"ab","name":"n","version":"1","homepage":"javascript:alert(1)","sources":[{"id":"a","name":"a","url":"https://e.com/a","method":"direct"}]}`, "pack_bad_field"},
		{"no sources", `{"schema_version":1,"id":"ab","name":"n","version":"1","sources":[]}`, "pack_no_sources"},
		{"all invalid", `{"schema_version":1,"id":"ab","name":"n","version":"1","sources":[{"id":"a"}]}`, "pack_no_valid_sources"},
	}
	for _, c := range cases {
		if c.code == "" {
			// 缺少 schema_version 时应报错。
			if _, _, err := ParseAndValidate([]byte(c.raw), 0); err == nil {
				t.Errorf("%s: expected error", c.name)
			}
			continue
		}
		_, _, err := ParseAndValidate([]byte(c.raw), 0)
		if codedCode(err) != c.code {
			t.Errorf("%s: err=%v code=%q want %q", c.name, err, codedCode(err), c.code)
		}
	}
	// 超过字节上限。
	if _, _, err := ParseAndValidate([]byte(samplePack), 100); codedCode(err) != "pack_too_large" {
		t.Errorf("too large: %v", err)
	}
	// 超过条目上限。
	var sb strings.Builder
	sb.WriteString(`{"schema_version":1,"id":"ab","name":"n","version":"1","sources":[`)
	for i := 0; i < MaxPackSources+1; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(`{"id":"a","name":"a","url":"https://e.com/a","method":"direct"}`)
	}
	sb.WriteString(`]}`)
	if _, _, err := ParseAndValidate([]byte(sb.String()), 0); codedCode(err) != "pack_too_many_sources" {
		t.Errorf("too many sources: %v", err)
	}
}

func TestBuildExportRules(t *testing.T) {
	meta := ExportMeta{ID: "my-sources", Name: "我的壁纸源", Version: "2026.12.29"}
	local := []model.Source{
		{ID: "local-aaa111", Name: "A", URL: "https://example.com/a", Method: model.MethodDirect, Group: "风景", Enabled: false, Tags: []string{"x"}, NSFW: true},
		{ID: "local-bbb222", Name: "B", URL: "https://example.com/b", Method: model.MethodJSON, JSONPath: "img", Group: ""},
	}
	sub := []model.Source{
		{ID: "picsum", Name: "SubSrc", URL: "https://example.com/s", Method: model.MethodDirect, Origin: "official-landscape", OriginName: "Official"},
	}
	p, issues := BuildExport(meta, append(local, sub...))
	if len(issues) != 0 {
		t.Fatalf("unexpected issues: %+v", issues)
	}
	if p.SchemaVersion != 1 || p.License != DefaultExportLicense || p.ID != "my-sources" || p.UpdatedAt == "" {
		t.Fatalf("pack header wrong: %+v", p)
	}
	if len(p.Sources) != 2 {
		t.Fatalf("expected only 2 local sources, got %d", len(p.Sources))
	}
	if p.Sources[0].Group != "风景" || !p.Sources[0].NSFW || p.Sources[1].NSFW || len(p.Sources[0].Tags) != 0 || p.Sources[1].Group != model.DefaultGroup {
		t.Fatalf("export entries wrong: %+v", p.Sources)
	}
	// 不写入 enabled 字段；NSFW 标记保留（仅 true 写出）。
	raw, err := Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "enabled") {
		t.Fatalf("export must not contain enabled: %s", raw)
	}
	if got := strings.Count(string(raw), `"nsfw"`); got != 1 {
		t.Fatalf("export must contain nsfw only for the NSFW source, got %d: %s", got, raw)
	}
	// 导出 → 订阅校验闭环。
	back, warns, err := ParseAndValidate(raw, 0)
	if err != nil || len(warns) != 0 {
		t.Fatalf("export did not round-trip: err=%v warns=%v", err, warns)
	}
	if len(back.Sources) != 2 || back.Sources[0].ID != "local-aaa111" || !back.Sources[0].NSFW || back.Sources[1].NSFW ||
		back.Sources[1].Method != model.MethodJSON || back.Sources[1].JSONPath != "img" {
		t.Fatalf("round-trip content mismatch: %+v", back.Sources)
	}
}

func TestBuildExportValidation(t *testing.T) {
	// 空选择 → export_no_sources。
	_, issues := BuildExport(ExportMeta{ID: "my-sources", Name: "X", Version: "1"}, nil)
	if len(issues) != 1 || issues[0].Code != model.IssueExportNoSources {
		t.Fatalf("expected export_no_sources, got %+v", issues)
	}
	// 只有订阅源 → 同样不能导出。
	_, issues = BuildExport(ExportMeta{ID: "my-sources", Name: "X", Version: "1"}, []model.Source{{ID: "x", Name: "X", URL: "https://e.com/a", Method: model.MethodDirect, Origin: "sub"}})
	if len(issues) != 1 || issues[0].Code != model.IssueExportNoSources {
		t.Fatalf("subscription-only export should fail: %+v", issues)
	}
	// 包信息缺失/非法。
	_, issues = BuildExport(ExportMeta{}, []model.Source{{ID: "local-aaa111", Name: "A", URL: "https://e.com/a", Method: model.MethodDirect}})
	codes := map[string]bool{}
	for _, is := range issues {
		codes[is.Code] = true
	}
	for _, want := range []string{model.IssuePackIDRequired, model.IssuePackNameRequired, model.IssuePackVersionMissing} {
		if !codes[want] {
			t.Errorf("missing issue %s in %+v", want, issues)
		}
	}
	// 非法字段。
	metaIssues := ValidateMeta(ExportMeta{ID: "Bad ID", Name: strings.Repeat("n", MaxNameLen+1), Version: strings.Repeat("1", MaxVersionLen+1), Homepage: "ftp://x", License: strings.Repeat("l", MaxLicenseLen+1), Description: strings.Repeat("d", MaxPackDescLen+1)})
	got := map[string]bool{}
	for _, is := range metaIssues {
		got[is.Code] = true
	}
	for _, want := range []string{model.IssuePackIDInvalid, model.IssuePackNameTooLong, model.IssuePackVersionTooLong, model.IssuePackHomepageBad, model.IssuePackLicenseTooLong, model.IssuePackDescTooLong} {
		if !got[want] {
			t.Errorf("missing meta issue %s in %+v", want, metaIssues)
		}
	}
	// 本地源字段非法会被列出；重复 id 只在合法条目之间判定。
	_, issues = BuildExport(ExportMeta{ID: "my-sources", Name: "X", Version: "1"}, []model.Source{
		{ID: "local-aaa111", Name: "", URL: "https://e.com/a", Method: model.MethodDirect},
		{ID: "local-bbb222", Name: "dup1", URL: "https://e.com/b", Method: model.MethodDirect},
		{ID: "local-bbb222", Name: "dup2", URL: "https://e.com/c", Method: model.MethodDirect},
		{ID: "local-ccc333", Name: "C", URL: "https://e.com/d", Method: model.MethodDirect},
	})
	got = map[string]bool{}
	for _, is := range issues {
		got[is.Code] = true
	}
	if !got[model.IssueSrcMissingName] || !got[model.IssueSrcDupID] {
		t.Errorf("expected missing name and dup issues: %+v", issues)
	}
}

func TestTodayHelpers(t *testing.T) {
	tm := time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC)
	if got := Today(tm); got != "2026.12.29" {
		t.Errorf("Today = %q", got)
	}
	if got := TodayISO(tm); got != "2026-12-29" {
		t.Errorf("TodayISO = %q", got)
	}
}

// TestExamplePackFile 确保仓库自带、供"导入源包文件"使用的示例源包始终是合法且无警告的。
func TestExamplePackFile(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "examples", "pack.json"))
	if err != nil {
		t.Fatalf("read example pack: %v", err)
	}
	sp, issues, perr := ParseAndValidate(raw, MaxPackBytes)
	if perr != nil {
		t.Fatalf("example pack rejected: %v", perr)
	}
	if len(issues) != 0 {
		t.Fatalf("example pack has issues: %+v", issues)
	}
	if sp.ID == "" || sp.Name == "" || sp.Version == "" || len(sp.Sources) != 3 {
		t.Fatalf("example pack header wrong: %+v", sp)
	}
	if sp.Sources[0].Method != model.MethodDirect || sp.Sources[1].Method != model.MethodJSON || sp.Sources[2].Method != model.MethodJSON {
		t.Fatalf("example pack methods wrong: %+v", sp.Sources)
	}
}
