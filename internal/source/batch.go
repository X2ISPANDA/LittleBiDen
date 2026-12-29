package source

import (
	"encoding/json"
	"sort"
	"strings"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
)

// Var 是批量导入中的一个变量：名称 + 取值列表。
type Var struct {
	Name   string
	Values []string
}

// BatchMode 是多个变量的组合方式。
type BatchMode int

const (
	// Cartesian 全部变量取值做笛卡尔积。
	Cartesian BatchMode = iota
	// Align 按位置一一配对（所有变量取值数量必须相同）。
	Align
)

// MaxBatchSources 是一次批量展开允许生成的最大源数量。
const MaxBatchSources = 1000

// ParseValues 把"逗号或换行分隔"的取值文本拆为去空白、去重、保序的取值列表。
func ParseValues(text string) []string {
	fields := strings.FieldsFunc(text, func(r rune) bool {
		return r == ',' || r == '，' || r == '\n' || r == '\r'
	})
	out := make([]string, 0, len(fields))
	seen := map[string]bool{}
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f == "" || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}

// JoinValues 把取值列表用 ", " 连接（写回变量行）。
func JoinValues(values []string) string {
	return strings.Join(values, ", ")
}

// Expand 按模板与变量展开生成待添加的本地源。
//   - nameTpl / urlTpl 中的 {变量名} 会被替换为对应取值；出现未声明的占位符会报错；
//   - vars 为空时按模板原样生成一条（模板不得含 {…} 占位符）；
//   - Cartesian 生成全部组合；Align 要求所有变量取值数量相同，否则返回 batch_align_mismatch；
//   - jsonPath 非空时源的解析方式为 json，否则为 direct；group 缺省为 Default；
//   - 所有生成的源均启用（Enabled=true），id 为新生成的本地 id（local-xxxxxx）。
func Expand(nameTpl, urlTpl, jsonPath, group string, vars []Var, mode BatchMode) ([]model.Source, error) {
	nameTpl = strings.TrimSpace(nameTpl)
	urlTpl = strings.TrimSpace(urlTpl)
	jsonPath = strings.TrimSpace(jsonPath)
	group = strings.TrimSpace(group)
	if group == "" {
		group = model.DefaultGroup
	}
	if nameTpl == "" {
		return nil, model.Err("batch_name_empty")
	}
	if urlTpl == "" {
		return nil, model.Err("batch_url_empty")
	}

	// 规范化变量：名称去空白，取值去空白、去空、去重。
	cleaned := make([]Var, 0, len(vars))
	known := map[string]bool{}
	for _, v := range vars {
		name := strings.TrimSpace(v.Name)
		if name == "" {
			// 完全空白的变量行忽略。
			if len(ParseValues(strings.Join(v.Values, ","))) == 0 && len(v.Values) == 0 {
				continue
			}
			return nil, model.Err("batch_var_name_empty")
		}
		if !validVarName(name) {
			return nil, model.Err("batch_var_name_invalid", name)
		}
		if known[name] {
			return nil, model.Err("batch_var_dup", name)
		}
		known[name] = true
		vals := cleanValues(v.Values)
		if len(vals) == 0 {
			return nil, model.Err("batch_var_no_values", name)
		}
		cleaned = append(cleaned, Var{Name: name, Values: vals})
	}

	// 模板中的占位符必须都已声明。
	for _, tpl := range []string{nameTpl, urlTpl} {
		for _, ph := range placeholders(tpl) {
			if !known[ph] {
				return nil, model.Err("batch_unknown_var", ph)
			}
		}
	}

	// 计算组合数并生成每一组取值。
	var combos [][]string
	if len(cleaned) == 0 {
		combos = [][]string{{}}
	} else if mode == Align {
		n := len(cleaned[0].Values)
		for _, v := range cleaned[1:] {
			if len(v.Values) != n {
				return nil, model.Err("batch_align_mismatch", v.Name, len(v.Values), cleaned[0].Name, n)
			}
		}
		if n > MaxBatchSources {
			return nil, model.Err("batch_too_many", n, MaxBatchSources)
		}
		combos = make([][]string, n)
		for i := 0; i < n; i++ {
			row := make([]string, len(cleaned))
			for j, v := range cleaned {
				row[j] = v.Values[i]
			}
			combos[i] = row
		}
	} else {
		total := 1
		for _, v := range cleaned {
			if total > MaxBatchSources/len(v.Values) {
				// 超出上限，返回上限值即可（避免继续相乘溢出）。
				return nil, model.Err("batch_too_many", MaxBatchSources+1, MaxBatchSources)
			}
			total *= len(v.Values)
		}
		if total > MaxBatchSources {
			return nil, model.Err("batch_too_many", total, MaxBatchSources)
		}
		combos = [][]string{{}}
		for _, v := range cleaned {
			next := make([][]string, 0, len(combos)*len(v.Values))
			for _, prefix := range combos {
				for _, val := range v.Values {
					row := make([]string, len(prefix)+1)
					copy(row, prefix)
					row[len(prefix)] = val
					next = append(next, row)
				}
			}
			combos = next
		}
	}

	used := map[string]bool{}
	out := make([]model.Source, 0, len(combos))
	method := model.MethodDirect
	if jsonPath != "" {
		method = model.MethodJSON
	}
	for _, combo := range combos {
		var pair []string
		for i, v := range cleaned {
			pair = append(pair, "{"+v.Name+"}", combo[i])
		}
		rep := strings.NewReplacer(pair...)
		name := strings.TrimSpace(rep.Replace(nameTpl))
		rawURL := strings.TrimSpace(rep.Replace(urlTpl))
		if name == "" || rawURL == "" {
			return nil, model.Err("batch_empty_result")
		}
		src := model.Source{
			ID:       model.NewLocalID(used),
			Name:     name,
			URL:      rawURL,
			Method:   method,
			JSONPath: jsonPath,
			Group:    group,
			Enabled:  true,
		}
		if method != model.MethodJSON {
			src.JSONPath = ""
		}
		used[src.ID] = true
		out = append(out, src)
	}
	return out, nil
}

func validVarName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		switch r {
		case '{', '}', ',', '，', ' ', '\t', '\n', '\r':
			return false
		}
		if r < 0x20 {
			return false
		}
	}
	return true
}

// cleanValues 去掉空白与重复项（保序）。
func cleanValues(values []string) []string {
	out := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, raw := range values {
		for _, v := range ParseValues(raw) {
			if seen[v] {
				continue
			}
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// placeholders 返回模板中所有 {name} 占位符的名称（保序去重）。
func placeholders(tpl string) []string {
	var out []string
	seen := map[string]bool{}
	for i := 0; i < len(tpl); i++ {
		if tpl[i] != '{' {
			continue
		}
		end := strings.IndexByte(tpl[i+1:], '}')
		if end <= 0 {
			continue
		}
		name := tpl[i+1 : i+1+end]
		i += end + 1
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

// ExtractValues 从已解析的 JSON 数据中按"数组路径 + 提取字段"提取字符串列表：
//   - jsonPath 为空表示数据本身即数组/对象；数字段表示数组下标；
//   - field == ""（智能默认）：数组标量取自身；数组对象每条取常见字段（url/value/id/name/path/src/link/image/file）中
//     第一个标量值，都没有则取按字典序第一个标量字段；对象取其按字典序的值；标量取自身；
//   - field == "@keys"：对象的键（按字典序）；数组对象取第一条对象的键；
//   - field == "@values"：对象按字典序键对应的值；数组取各元素（标量取自身，对象取智能默认字段）；
//   - 其他值：字段名。数组逐条取该字段；对象取该字段；标量无法提取。
//
// 结果去空白、去空、去重并保持顺序；路径不存在或无法提取时返回 nil。
func ExtractValues(data any, jsonPath, field string) []string {
	target := data
	if p := strings.TrimSpace(jsonPath); p != "" {
		v, ok := ResolveJSONPath(data, p)
		if !ok {
			return nil
		}
		target = v
	}
	field = strings.TrimSpace(field)
	var raw []string
	switch node := target.(type) {
	case []any:
		switch field {
		case "@keys":
			if len(node) > 0 {
				if m, ok := node[0].(map[string]any); ok {
					raw = sortedKeys(m)
				}
			}
		case "@values":
			for _, el := range node {
				if s, ok := smartScalar(el); ok {
					raw = append(raw, s)
				}
			}
		case "":
			for _, el := range node {
				if s, ok := smartScalar(el); ok {
					raw = append(raw, s)
				}
			}
		default:
			for _, el := range node {
				if m, ok := el.(map[string]any); ok {
					if s, ok := scalarString(m[field]); ok {
						raw = append(raw, s)
					}
				}
			}
		}
	case map[string]any:
		switch field {
		case "@keys":
			raw = sortedKeys(node)
		case "@values":
			for _, k := range sortedKeys(node) {
				if s, ok := scalarString(node[k]); ok {
					raw = append(raw, s)
				}
			}
		case "":
			for _, k := range sortedKeys(node) {
				if s, ok := scalarString(node[k]); ok {
					raw = append(raw, s)
				}
			}
		default:
			if s, ok := scalarString(node[field]); ok {
				raw = append(raw, s)
			}
		}
	case nil:
		return nil
	default:
		if field == "" || field == "@values" {
			if s, ok := scalarString(node); ok {
				raw = append(raw, s)
			}
		}
	}
	res := cleanValues(raw)
	if len(res) == 0 {
		return nil
	}
	return res
}

// preferredFields 是智能默认取值的字段优先级。
var preferredFields = []string{"url", "value", "id", "name", "path", "src", "link", "image", "file"}

// smartScalar 对标量返回其字符串；对对象按常见字段优先级取第一个标量，否则取字典序第一个标量字段。
func smartScalar(v any) (string, bool) {
	if s, ok := scalarString(v); ok {
		return s, true
	}
	m, ok := v.(map[string]any)
	if !ok {
		return "", false
	}
	for _, k := range preferredFields {
		if val, ok := m[k]; ok {
			if s, ok := scalarString(val); ok {
				return s, true
			}
		}
	}
	for _, k := range sortedKeys(m) {
		if s, ok := scalarString(m[k]); ok {
			return s, true
		}
	}
	return "", false
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// scalarString 把 JSON 标量转为字符串；对象/数组/空值返回 false。
func scalarString(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case json.Number:
		return x.String(), true
	case float64:
		return strings.TrimRight(strings.TrimRight(jsonNumber(x), "0"), "."), true
	case bool:
		if x {
			return "true", true
		}
		return "false", true
	default:
		return "", false
	}
}

func jsonNumber(f float64) string {
	b, err := json.Marshal(f)
	if err != nil {
		return ""
	}
	return string(b)
}
