package i18n

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
)

var errCallRe = regexp.MustCompile(`Err\("([a-z0-9_]+)"`)
var uiKeyRe = regexp.MustCompile(`\.t\("([a-z0-9_.]+)"`)
var issueConstRe = regexp.MustCompile(`Issue[A-Za-z0-9]+\s*=\s*"([a-z0-9_]+)"`)
var placeholderRe = regexp.MustCompile(`\{(\d+)\}`)

func sortedKeys(c Catalog) []string {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func placeholders(s string) []string {
	found := placeholderRe.FindAllStringSubmatch(s, -1)
	set := map[string]bool{}
	for _, f := range found {
		set[f[1]] = true
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestCatalogsSameKeysAndNonEmpty(t *testing.T) {
	base := Catalogs[ZhCN]
	if len(base) == 0 {
		t.Fatal("zh-CN catalog is empty")
	}
	for _, lang := range []Lang{ZhTW, En} {
		c := Catalogs[lang]
		missing, extra := []string{}, []string{}
		for _, k := range sortedKeys(base) {
			if _, ok := c[k]; !ok {
				missing = append(missing, k)
			}
		}
		for _, k := range sortedKeys(c) {
			if _, ok := base[k]; !ok {
				extra = append(extra, k)
			}
		}
		if len(missing) > 0 || len(extra) > 0 {
			t.Errorf("%s: missing=%v extra=%v", lang, missing, extra)
		}
	}
	for _, lang := range []Lang{ZhCN, ZhTW, En} {
		c := Catalogs[lang]
		for _, k := range sortedKeys(c) {
			if strings.TrimSpace(c[k]) == "" {
				t.Errorf("%s: key %q is empty", lang, k)
			}
		}
	}
	// 占位符集合三种语言一致。
	for _, k := range sortedKeys(base) {
		want := placeholders(base[k])
		for _, lang := range []Lang{ZhTW, En} {
			got := placeholders(Catalogs[lang][k])
			if strings.Join(got, ",") != strings.Join(want, ",") {
				t.Errorf("%s: key %q placeholders %v, want %v (zh-CN: %v)", lang, k, got, want, base[k])
			}
		}
	}
}

func hasKey(lang Lang, key string) bool {
	_, ok := Catalogs[lang][key]
	return ok
}

// repoRoot 返回仓库根目录（internal/i18n 的上两级）。
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestAllErrorCodesTranslated(t *testing.T) {
	root := repoRoot(t)
	codes := map[string]string{} // code -> first file seen
	add := func(code, file string) {
		if _, ok := codes[code]; !ok {
			codes[code] = file
		}
	}
	// 扫描 internal/ 与根目录 main.go 中的 literal Err("code")。
	scanDir := filepath.Join(root, "internal")
	err := filepath.WalkDir(scanDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		for _, m := range errCallRe.FindAllStringSubmatch(string(raw), -1) {
			add(m[1], path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(root, "main.go")); err == nil {
		for _, m := range errCallRe.FindAllStringSubmatch(string(raw), -1) {
			add(m[1], "main.go")
		}
	}
	// 内置错误码：错误模块自身的错误应被扫到；再补上文档列出的完整清单兜底。
	required := []string{
		"animated_wallpaper_failed", "animation_too_large", "autostart_read_failed", "autostart_write_failed", "bad_redirect", "bad_url",
		"batch_align_mismatch", "batch_empty_result", "batch_name_empty", "batch_too_many",
		"batch_unknown_var", "batch_url_empty", "batch_var_dup", "batch_var_name_empty",
		"batch_var_name_invalid", "batch_var_no_values", "canceled", "clean_failed",
		"copy_failed", "delete_failed", "dir_create_failed", "dir_empty", "dir_not_writable",
		"empty_response", "export_failed", "export_invalid", "export_path_empty",
		"favorite_file_missing", "favorite_not_found", "favorite_path_invalid",
		"favorite_source_missing", "file_not_found", "folder_exists", "folder_name_empty",
		"folder_name_invalid", "folder_name_too_long", "folder_not_found", "group_not_selected",
		"group_too_long", "html_no_image", "http_status", "image_decode_failed",
		"image_encode_failed", "image_too_large", "json_invalid", "json_path_empty", "json_path_missing",
		"json_path_not_url", "json_path_required", "json_path_too_long", "json_path_type",
		"method_invalid", "mkdir_failed", "name_empty", "name_too_long", "net_error",
		"no_current_wallpaper", "no_enabled_source", "no_source_in_group",
		"no_source_selected", "no_sources", "not_image", "nsfw_hidden", "open_folder_failed",
		"pack_bad_field", "pack_invalid_json", "pack_missing_field", "pack_no_sources",
		"pack_no_valid_sources", "pack_too_large", "pack_too_many_sources",
		"pack_version_unsupported", "source_disabled", "source_not_found", "source_readonly",
		"store_corrupt", "store_read_failed", "style_registry_failed", "sub_exists",
		"sub_https_required", "sub_not_found", "sub_url_empty", "sub_url_invalid",
		"sub_use_raw", "timeout", "too_large", "too_many_redirects", "unknown",
		"unsupported_image", "unsupported_method", "url_empty", "url_scheme",
		"url_too_long", "wallpaper_set_failed", "write_failed",
	}
	for _, c := range required {
		add(c, "(required list)")
	}
	for code, file := range codes {
		for _, lang := range []Lang{ZhCN, ZhTW, En} {
			if !hasKey(lang, "err."+code) {
				t.Errorf("%s: missing translation for error code %q (used in %s)", lang, code, file)
			}
		}
	}
	// 反向：目录里没有多余的错误码文案。
	known := map[string]bool{}
	for _, c := range required {
		known["err."+c] = true
	}
	for _, k := range sortedKeys(Catalogs[En]) {
		if strings.HasPrefix(k, "err.") && !known[k] {
			t.Errorf("catalog key %q has no matching error code in the required list", k)
		}
	}
}

func TestAllIssueCodesTranslated(t *testing.T) {
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "internal", "model", "sourcepack.go"))
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, m := range issueConstRe.FindAllStringSubmatch(string(raw), -1) {
		found[m[1]] = true
		for _, lang := range []Lang{ZhCN, ZhTW, En} {
			if !hasKey(lang, "issue."+m[1]) {
				t.Errorf("%s: missing translation for issue code %q", lang, m[1])
			}
		}
	}
	if len(found) == 0 {
		t.Fatal("no Issue constants found in sourcepack.go")
	}
	for _, k := range sortedKeys(Catalogs[En]) {
		if strings.HasPrefix(k, "issue.") && !found[strings.TrimPrefix(k, "issue.")] {
			t.Errorf("catalog key %q has no matching Issue constant", k)
		}
	}
}

func TestUIKeysExist(t *testing.T) {
	root := repoRoot(t)
	uiDir := filepath.Join(root, "internal", "ui")
	entries, err := os.ReadDir(uiDir)
	if err != nil {
		t.Skip("internal/ui not present yet")
	}
	checked := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		raw, rerr := os.ReadFile(filepath.Join(uiDir, e.Name()))
		if rerr != nil {
			t.Fatal(rerr)
		}
		for _, m := range uiKeyRe.FindAllStringSubmatch(string(raw), -1) {
			checked++
			for _, lang := range []Lang{ZhCN, ZhTW, En} {
				if !hasKey(lang, m[1]) {
					t.Errorf("%s: UI key %q (in internal/ui/%s) missing in %s", lang, m[1], e.Name(), lang)
				}
			}
		}
	}
	if checked == 0 {
		t.Log("no literal .t(...) keys found yet in internal/ui")
	}
}

func TestDynamicKeyFamilies(t *testing.T) {
	families := map[string][]string{
		"interval.":  model.IntervalValues(),
		"method.":    {string(model.MethodDirect), string(model.MethodJSON)},
		"stage.":     {"resolve", "download", "prepare", "apply"},
		"notify.":    {model.NotifyOff, model.NotifyErrors, model.NotifyAll},
		"style.":     {"fill", "tile", "stretch"},
		"home.mode.": {model.ModeSelected, model.ModeGroup, model.ModeAll},
	}
	for prefix, values := range families {
		for _, v := range values {
			key := prefix + v
			for _, lang := range []Lang{ZhCN, ZhTW, En} {
				if !hasKey(lang, key) {
					t.Errorf("%s: missing dynamic key %q", lang, key)
				}
			}
		}
	}
}

func TestFormat(t *testing.T) {
	cases := []struct {
		tpl  string
		args []any
		want string
	}{
		{"plain", nil, "plain"},
		{"plain {0}", nil, "plain {0}"},
		{"a {0} b {1}", []any{"x", 2}, "a x b 2"},
		{"{1} before {0}", []any{"A", "B"}, "B before A"},
		{"{0} {2} {1}", []any{"a", "b"}, "a {2} b"},
		{"cost {0}%", []any{50}, "cost 50%"},
		{"empty {}", []any{"x"}, "empty {}"},
		{"brace {a}", []any{"x"}, "brace {a}"},
		{"mixed {0} and {x}", []any{"v"}, "mixed v and {x}"},
		{"{0}{1}", []any{"a", "b"}, "ab"},
	}
	for _, c := range cases {
		if got := Format(c.tpl, c.args...); got != c.want {
			t.Errorf("Format(%q, %v) = %q, want %q", c.tpl, c.args, got, c.want)
		}
	}
}

func TestCatalogTMissingKeyReturnsKey(t *testing.T) {
	if got := (Catalog{}).T("no.such.key", 1); got != "no.such.key" {
		t.Errorf("missing key = %q", got)
	}
	if got := zhCN.T("app.name"); got != "小壁登" {
		t.Errorf("app.name = %q", got)
	}
}

func TestResolveAndMapSystem(t *testing.T) {
	cases := []struct {
		system, setting string
		want            Lang
	}{
		{"zh-CN", "system", ZhCN},
		{"zh-TW", "system", ZhTW},
		{"en-US", "system", En},
		{"fr-FR", "system", En},
		{"", "system", En},
		{"zh-CN", "en", En},
		{"en-US", "zh-CN", ZhCN},
		{"zh-CN", "zh-TW", ZhTW},
		{"zh-TW", "bogus", ZhTW},
	}
	for _, c := range cases {
		if got := Resolve(c.system, c.setting); got != c.want {
			t.Errorf("Resolve(%q, %q) = %q, want %q", c.system, c.setting, got, c.want)
		}
	}
	mapCases := map[string]Lang{
		"zh-CN":      ZhCN,
		"zh_CN":      ZhCN,
		"zh-Hans":    ZhCN,
		"zh-Hans-CN": ZhCN,
		"zh":         ZhCN,
		"zh-TW":      ZhTW,
		"zh-Hant":    ZhTW,
		"zh-HK":      ZhTW,
		"zh-MO":      ZhTW,
		"en-US":      En,
		"en":         En,
		"ja-JP":      En,
		"de":         En,
		"":           En,
	}
	for tag, want := range mapCases {
		if got := MapSystem(tag); got != want {
			t.Errorf("MapSystem(%q) = %q, want %q", tag, got, want)
		}
	}
}

func TestErrorText(t *testing.T) {
	ce := model.Err("name_too_long", 80)
	for _, lang := range []Lang{ZhCN, ZhTW, En} {
		txt := lang.ErrorText(ce)
		if txt == "err.name_too_long" || !strings.Contains(txt, "80") {
			t.Errorf("%s: ErrorText(name_too_long) = %q", lang, txt)
		}
	}
	if got := ZhCN.ErrorText(nil); got != "" {
		t.Errorf("ErrorText(nil) = %q", got)
	}
	plain := errors.New("boom")
	if got := En.ErrorText(plain); got != "boom" {
		t.Errorf("ErrorText(plain) = %q", got)
	}
	// 未在文案表中的错误码退回英文再退回 key。
	unknown := model.Err("definitely_unknown_code")
	if got := En.ErrorText(unknown); got != "err.definitely_unknown_code" {
		t.Errorf("ErrorText(unknown) = %q", got)
	}
	// ErrorCoder 接口。
	if got := ZhCN.ErrorText(codedStub{code: "url_empty"}); got != zhCN["err.url_empty"] {
		t.Errorf("ErrorText(codedStub) = %q", got)
	}
}

type codedStub struct{ code string }

func (c codedStub) Error() string    { return "stub " + c.code }
func (c codedStub) Code() string     { return c.code }
func (c codedStub) ErrorArgs() []any { return nil }

func TestCodedText(t *testing.T) {
	for _, lang := range []Lang{ZhCN, ZhTW, En} {
		got := lang.CodedText("name_too_long", 80)
		if !strings.Contains(got, "80") {
			t.Errorf("%s: CodedText = %q", lang, got)
		}
	}
	if got := ZhCN.CodedText("url_empty"); got != zhCN["err.url_empty"] {
		t.Errorf("CodedText(url_empty) = %q", got)
	}
}

func TestIssueText(t *testing.T) {
	is := model.Issue{Code: model.IssueSrcBadURL, Index: 2, ID: "s1", Field: "url"}
	for _, lang := range []Lang{ZhCN, ZhTW, En} {
		got := lang.IssueText(is)
		if !strings.Contains(got, "3") || !strings.Contains(got, "s1") {
			t.Errorf("%s: IssueText = %q", lang, got)
		}
		if strings.HasPrefix(got, "issue.") {
			t.Errorf("%s: IssueText returned raw key %q", lang, got)
		}
	}
	// 包级问题（Index=-1 → 0）。
	got := En.IssueText(model.Issue{Code: model.IssueExportNoSources, Index: -1})
	if got != en["issue.export_no_sources"] {
		t.Errorf("IssueText(export_no_sources) = %q", got)
	}
}

func TestLanguageHelpers(t *testing.T) {
	for _, v := range []string{model.LangSystem, model.LangZhCN, model.LangZhTW, model.LangEn} {
		if !ValidLanguageSetting(v) {
			t.Errorf("ValidLanguageSetting(%q) = false", v)
		}
	}
	for _, v := range []string{"", "zh", "EN", "en-US", "japanese"} {
		if ValidLanguageSetting(v) {
			t.Errorf("ValidLanguageSetting(%q) = true", v)
		}
	}
	if LangLabel(ZhCN) != "简体中文" || LangLabel(ZhTW) != "繁體中文" || LangLabel(En) != "English" {
		t.Errorf("LangLabel = %q %q %q", LangLabel(ZhCN), LangLabel(ZhTW), LangLabel(En))
	}
	// 未知 Lang 的 T 回退到英文。
	if got := Lang("fr").T("app.name"); got != en["app.name"] {
		t.Errorf("unknown lang T = %q", got)
	}
}

func TestPlaceholderValuesRender(t *testing.T) {
	// 每个带占位符的 key 用对应数量的参数渲染后，不应残留 {N}。
	for _, lang := range []Lang{ZhCN, ZhTW, En} {
		for k, tpl := range Catalogs[lang] {
			ph := placeholderRe.FindAllString(tpl, -1)
			if len(ph) == 0 {
				continue
			}
			maxIdx := -1
			for _, p := range ph {
				n, err := strconv.Atoi(strings.Trim(p, "{}"))
				if err == nil && n > maxIdx {
					maxIdx = n
				}
			}
			args := make([]any, maxIdx+1)
			for i := range args {
				args[i] = "v" + strconv.Itoa(i)
			}
			out := Catalogs[lang].T(k, args...)
			if placeholderRe.MatchString(out) {
				t.Errorf("%s: key %q still contains placeholders after render: %q", lang, k, out)
			}
		}
	}
}
