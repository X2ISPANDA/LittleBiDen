package source

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
)

func TestParseAndJoinValues(t *testing.T) {
	got := ParseValues(" a, b，c\nd\r\n e ,, a ")
	want := []string{"a", "b", "c", "d", "e"}
	if len(got) != len(want) {
		t.Fatalf("ParseValues = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ParseValues = %v", got)
		}
	}
	if s := JoinValues(want); s != "a, b, c, d, e" {
		t.Errorf("JoinValues = %q", s)
	}
	if got := ParseValues("  , \n "); len(got) != 0 {
		t.Errorf("empty ParseValues = %v", got)
	}
}

func TestExpandCartesianAndAlign(t *testing.T) {
	vars := []Var{
		{Name: "cat", Values: []string{"nature", "city"}},
		{Name: "res", Values: []string{"1920x1080", "2560x1440"}},
	}
	out, err := Expand("壁纸 {cat}", "https://example.com/{cat}/{res}.jpg", "", "风景", vars, Cartesian)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 4 {
		t.Fatalf("expected 4, got %d", len(out))
	}
	seen := map[string]bool{}
	for _, s := range out {
		if s.Method != model.MethodDirect || s.JSONPath != "" || s.Group != "风景" || !s.Enabled || s.Origin != "" {
			t.Fatalf("bad source: %+v", s)
		}
		if !model.IsLocalID(s.ID) || seen[s.ID] {
			t.Fatalf("bad id: %q", s.ID)
		}
		seen[s.ID] = true
		if strings.Contains(s.Name, "{") || strings.Contains(s.URL, "{") {
			t.Fatalf("placeholder left: %+v", s)
		}
	}
	if out[0].URL != "https://example.com/nature/1920x1080.jpg" || out[0].Name != "壁纸 nature" {
		t.Errorf("first = %+v", out[0])
	}
	if out[1].URL != "https://example.com/nature/2560x1440.jpg" || out[2].URL != "https://example.com/city/1920x1080.jpg" || out[3].URL != "https://example.com/city/2560x1440.jpg" {
		t.Errorf("order wrong: %+v", out)
	}

	// Align：按位置配对；JSON 路径非空时为 json 方法。
	out, err = Expand("{cat}", "https://example.com/{res}", "/data/url", "", vars, Align)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0].URL != "https://example.com/1920x1080" || out[1].URL != "https://example.com/2560x1440" || out[0].Name != "nature" || out[1].Name != "city" {
		t.Fatalf("align result wrong: %+v", out)
	}
	if out[0].Method != model.MethodJSON || out[0].JSONPath != "/data/url" || out[0].Group != model.DefaultGroup {
		t.Errorf("json method/group wrong: %+v", out[0])
	}

	// Align 数量不一致。
	_, err = Expand("{cat}", "https://example.com/{res}", "", "", []Var{
		{Name: "cat", Values: []string{"a", "b", "c"}},
		{Name: "res", Values: []string{"1"}},
	}, Align)
	if errCode(err) != "batch_align_mismatch" {
		t.Errorf("align mismatch: %v", err)
	}

	// 没有变量：模板原样生成一条。
	out, err = Expand("Single", "https://example.com/x.jpg", "", "", nil, Cartesian)
	if err != nil || len(out) != 1 || out[0].Name != "Single" || out[0].URL != "https://example.com/x.jpg" {
		t.Fatalf("no vars: %+v %v", out, err)
	}
}

func TestExpandErrors(t *testing.T) {
	cases := []struct {
		name            string
		nameTpl, urlTpl string
		vars            []Var
		mode            BatchMode
		code            string
	}{
		{"empty name", "", "https://e.com/{x}", nil, Cartesian, "batch_name_empty"},
		{"empty url", "n", "", nil, Cartesian, "batch_url_empty"},
		{"empty var name", "n", "https://e.com/{x}", []Var{{Name: " ", Values: []string{"a"}}}, Cartesian, "batch_var_name_empty"},
		{"invalid var name", "n", "https://e.com/{x}", []Var{{Name: "a b", Values: []string{"a"}}}, Cartesian, "batch_var_name_invalid"},
		{"dup var", "n", "https://e.com/{x}", []Var{{Name: "x", Values: []string{"a"}}, {Name: "x", Values: []string{"b"}}}, Cartesian, "batch_var_dup"},
		{"no values", "n", "https://e.com/{x}", []Var{{Name: "x", Values: []string{" ", ""}}}, Cartesian, "batch_var_no_values"},
		{"unknown var", "n {y}", "https://e.com/{x}", []Var{{Name: "x", Values: []string{"a"}}}, Cartesian, "batch_unknown_var"},
		{"too many", "n", "https://e.com/{x}{y}", []Var{{Name: "x", Values: numStrings(40)}, {Name: "y", Values: numStrings(40)}}, Cartesian, "batch_too_many"},
	}
	for _, c := range cases {
		_, err := Expand(c.nameTpl, c.urlTpl, "", "", c.vars, c.mode)
		if errCode(err) != c.code {
			t.Errorf("%s: err=%v code=%q want %q", c.name, err, errCode(err), c.code)
		}
	}
	// 空白变量行被忽略（无取值、无名字）。
	out, err := Expand("n", "https://e.com/x", "", "", []Var{{Name: ""}}, Cartesian)
	if err != nil || len(out) != 1 {
		t.Errorf("blank var row should be ignored: %+v %v", out, err)
	}
}

func numStrings(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = string(rune('a'+i%26)) + strings.Repeat("x", i/26)
	}
	return out
}

func mustJSON(t *testing.T, s string) any {
	t.Helper()
	v, err := DecodeJSON([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestExtractValues(t *testing.T) {
	data := mustJSON(t, `{
		"items": [
			{"id": 1, "name": "one", "url": "https://e.com/1.jpg", "meta": {"k": "v"}},
			{"id": 2, "name": "two", "url": "https://e.com/2.jpg"},
			{"id": 3, "name": "two-dup", "url": "https://e.com/1.jpg"}
		],
		"tags": ["a", "b", "a", " c "],
		"dict": {"z": "last", "a": "first", "n": 7, "obj": {"x": 1}},
		"scalar": "solo",
		"nested": {"deep": {"value": ["x", "y"]}}
	}`)

	check := func(got []string, want ...string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("got %v want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("got %v want %v", got, want)
			}
		}
	}

	check(ExtractValues(data, "items", ""), "https://e.com/1.jpg", "https://e.com/2.jpg") // 智能默认：url 优先，去重
	check(ExtractValues(data, "items", "name"), "one", "two", "two-dup")
	check(ExtractValues(data, "items", "id"), "1", "2", "3")
	check(ExtractValues(data, "items", "@keys"), "id", "meta", "name", "url")
	check(ExtractValues(data, "items", "@values"), "https://e.com/1.jpg", "https://e.com/2.jpg")
	check(ExtractValues(data, "tags", ""), "a", "b", "c")
	check(ExtractValues(data, "tags", "@values"), "a", "b", "c")
	check(ExtractValues(data, "dict", "@keys"), "a", "n", "obj", "z")
	check(ExtractValues(data, "dict", "@values"), "first", "7", "last")
	check(ExtractValues(data, "dict", "z"), "last")
	check(ExtractValues(data, "scalar", ""), "solo")
	check(ExtractValues(data, "nested.deep.value", ""), "x", "y")
	// 直接以数组/对象/标量为根。
	check(ExtractValues([]any{"p", "q"}, "", ""), "p", "q")
	check(ExtractValues(map[string]any{"b": "2", "a": "1"}, "", "@keys"), "a", "b")
	// 不存在或无法提取返回 nil。
	if got := ExtractValues(data, "nope", ""); got != nil {
		t.Errorf("missing path: %v", got)
	}
	if got := ExtractValues(data, "items", "meta"); got != nil {
		t.Errorf("object field should be skipped: %v", got)
	}
	if got := ExtractValues(data, "scalar", "x"); got != nil {
		t.Errorf("scalar with field: %v", got)
	}
	// 数字类型（float64 路径）也能转字符串。
	var generic any
	if err := json.Unmarshal([]byte(`[{"value": 12.5}, {"value": true}]`), &generic); err != nil {
		t.Fatal(err)
	}
	check(ExtractValues(generic, "", ""), "12.5", "true")
}
