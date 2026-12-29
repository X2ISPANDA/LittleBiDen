package pack

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
)

// 源包 v1 的尺寸与长度上限。
const (
	MaxPackBytes   = 1 << 20 // 1 MiB
	MaxPackSources = 500
	MaxURLLen      = 2048
	MaxJSONPathLen = 300
	MaxNameLen     = 80
	MaxGroupLen    = 40
	MaxDescLen     = 200
	MaxPackDescLen = 500
	MaxVersionLen  = 40
	MaxLicenseLen  = 40
	MaxHomepageLen = 300
	MaxTags        = 10
	MaxTagLen      = 40
)

type rawSource struct {
	ID          *string  `json:"id"`
	Name        *string  `json:"name"`
	URL         *string  `json:"url"`
	Method      *string  `json:"method"`
	JSONPath    *string  `json:"json_path"`
	Group       *string  `json:"group"`
	Tags        []string `json:"tags"`
	NSFW        *bool    `json:"nsfw"`
	Description *string  `json:"description"`
}

// ParseAndValidate 解析并校验源包 JSON（不可信数据）：
//   - 整包无法解析、版本不支持、包头必填字段缺失/非法、条目过多或为空 → 返回错误并整体拒绝；
//   - 单条源非法或重复 id → 跳过该条并记入 warnings，不影响其余合法条目；
//   - 合法条目数为 0 → 返回错误（并附带 warnings）。
func ParseAndValidate(raw []byte, maxBytes int64) (*model.SourcePack, []model.Issue, error) {
	if maxBytes <= 0 {
		maxBytes = MaxPackBytes
	}
	if int64(len(raw)) > maxBytes {
		return nil, nil, model.Err("pack_too_large", maxBytes)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil || top == nil {
		return nil, nil, model.Err("pack_invalid_json")
	}

	var ver int
	if vraw, ok := top["schema_version"]; !ok {
		return nil, nil, model.Err("pack_missing_field", "schema_version")
	} else if err := json.Unmarshal(vraw, &ver); err != nil {
		return nil, nil, model.Err("pack_bad_field", "schema_version")
	}
	if ver != model.SchemaVersionV1 {
		return nil, nil, model.Err("pack_version_unsupported", ver)
	}

	id, err := reqString(top, "id")
	if err != nil {
		return nil, nil, err
	}
	id = strings.TrimSpace(id)
	if !model.ValidSlug(id, 2, 64) {
		return nil, nil, model.Err("pack_bad_field", "id")
	}
	name, err := reqString(top, "name")
	if err != nil {
		return nil, nil, err
	}
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > MaxNameLen {
		return nil, nil, model.Err("pack_bad_field", "name")
	}
	version, err := reqString(top, "version")
	if err != nil {
		return nil, nil, err
	}
	version = strings.TrimSpace(version)
	if version == "" || utf8.RuneCountInString(version) > MaxVersionLen {
		return nil, nil, model.Err("pack_bad_field", "version")
	}

	optString := func(key string, max int) (string, error) {
		vraw, ok := top[key]
		if !ok || string(vraw) == "null" {
			return "", nil
		}
		var v string
		if err := json.Unmarshal(vraw, &v); err != nil {
			return "", model.Err("pack_bad_field", key)
		}
		v = strings.TrimSpace(v)
		if utf8.RuneCountInString(v) > max {
			return "", model.Err("pack_bad_field", key)
		}
		return v, nil
	}
	desc, err := optString("description", MaxPackDescLen)
	if err != nil {
		return nil, nil, err
	}
	homepage, err := optString("homepage", MaxHomepageLen)
	if err != nil {
		return nil, nil, err
	}
	if homepage != "" && !IsHTTPURL(homepage) {
		return nil, nil, model.Err("pack_bad_field", "homepage")
	}
	license, err := optString("license", MaxLicenseLen)
	if err != nil {
		return nil, nil, err
	}
	updatedAt, err := optString("updated_at", MaxVersionLen)
	if err != nil {
		return nil, nil, err
	}

	sraw, ok := top["sources"]
	if !ok || string(sraw) == "null" {
		return nil, nil, model.Err("pack_missing_field", "sources")
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(sraw, &entries); err != nil {
		return nil, nil, model.Err("pack_bad_field", "sources")
	}
	if len(entries) == 0 {
		return nil, nil, model.Err("pack_no_sources")
	}
	if len(entries) > MaxPackSources {
		return nil, nil, model.Err("pack_too_many_sources", MaxPackSources)
	}

	p := &model.SourcePack{
		SchemaVersion: model.SchemaVersionV1,
		ID:            id,
		Name:          name,
		Version:       version,
		Description:   desc,
		Homepage:      homepage,
		License:       license,
		UpdatedAt:     updatedAt,
		Sources:       make([]model.PackSource, 0, len(entries)),
	}
	var warnings []model.Issue
	seen := make(map[string]bool, len(entries))
	for i, eraw := range entries {
		ps, issue := parseSourceEntry(eraw, i)
		if issue != nil {
			warnings = append(warnings, *issue)
			continue
		}
		if seen[ps.ID] {
			warnings = append(warnings, model.Issue{Code: model.IssueSrcDupID, Index: i, ID: ps.ID, Field: "id"})
			continue
		}
		seen[ps.ID] = true
		p.Sources = append(p.Sources, ps)
	}
	if len(p.Sources) == 0 {
		return nil, warnings, model.Err("pack_no_valid_sources")
	}
	return p, warnings, nil
}

func reqString(top map[string]json.RawMessage, key string) (string, error) {
	vraw, ok := top[key]
	if !ok || string(vraw) == "null" {
		return "", model.Err("pack_missing_field", key)
	}
	var v string
	if err := json.Unmarshal(vraw, &v); err != nil {
		return "", model.Err("pack_bad_field", key)
	}
	return v, nil
}

func parseSourceEntry(eraw json.RawMessage, index int) (model.PackSource, *model.Issue) {
	var rs rawSource
	if err := json.Unmarshal(eraw, &rs); err != nil {
		return model.PackSource{}, &model.Issue{Code: model.IssueSrcSkipped, Index: index}
	}
	fail := func(code, field string) (model.PackSource, *model.Issue) {
		id := ""
		if rs.ID != nil {
			id = strings.TrimSpace(*rs.ID)
		}
		return model.PackSource{}, &model.Issue{Code: code, Index: index, ID: id, Field: field}
	}
	if rs.ID == nil || strings.TrimSpace(*rs.ID) == "" {
		return fail(model.IssueSrcMissingID, "id")
	}
	id := strings.TrimSpace(*rs.ID)
	if !model.ValidSlug(id, 1, 64) {
		return fail(model.IssueSrcBadID, "id")
	}
	if rs.Name == nil || strings.TrimSpace(*rs.Name) == "" {
		return fail(model.IssueSrcMissingName, "name")
	}
	name := strings.TrimSpace(*rs.Name)
	if utf8.RuneCountInString(name) > MaxNameLen {
		return fail(model.IssueSrcNameTooLong, "name")
	}
	if rs.URL == nil || strings.TrimSpace(*rs.URL) == "" {
		return fail(model.IssueSrcMissingURL, "url")
	}
	rawURL := strings.TrimSpace(*rs.URL)
	if len(rawURL) > MaxURLLen {
		return fail(model.IssueSrcURLTooLong, "url")
	}
	if !IsHTTPURL(rawURL) {
		return fail(model.IssueSrcBadURL, "url")
	}
	if rs.Method == nil || strings.TrimSpace(*rs.Method) == "" {
		return fail(model.IssueSrcBadMethod, "method")
	}
	method := model.Method(strings.ToLower(strings.TrimSpace(*rs.Method)))
	if !model.ValidMethod(method) {
		return fail(model.IssueSrcBadMethod, "method")
	}
	jsonPath := ""
	if rs.JSONPath != nil {
		jsonPath = strings.TrimSpace(*rs.JSONPath)
	}
	if method == model.MethodJSON && jsonPath == "" {
		return fail(model.IssueSrcNoJSONPath, "json_path")
	}
	if utf8.RuneCountInString(jsonPath) > MaxJSONPathLen {
		return fail(model.IssueSrcPathTooLong, "json_path")
	}
	if method != model.MethodJSON {
		jsonPath = ""
	}
	group := ""
	if rs.Group != nil {
		group = strings.TrimSpace(*rs.Group)
	}
	if utf8.RuneCountInString(group) > MaxGroupLen {
		return fail(model.IssueSrcGroupLong, "group")
	}
	if group == "" {
		group = model.DefaultGroup
	}
	desc := ""
	if rs.Description != nil {
		desc = strings.TrimSpace(*rs.Description)
	}
	if utf8.RuneCountInString(desc) > MaxDescLen {
		return fail(model.IssueSrcDescTooLong, "description")
	}
	var tags []string
	if len(rs.Tags) > MaxTags {
		return fail(model.IssueSrcTooManyTags, "tags")
	}
	for _, tg := range rs.Tags {
		tg = strings.TrimSpace(tg)
		if tg == "" {
			continue
		}
		if utf8.RuneCountInString(tg) > MaxTagLen {
			return fail(model.IssueSrcTagTooLong, "tags")
		}
		tags = append(tags, tg)
	}
	nsfw := false
	if rs.NSFW != nil {
		nsfw = *rs.NSFW
	}
	return model.PackSource{
		ID:          id,
		Name:        name,
		URL:         rawURL,
		Method:      method,
		JSONPath:    jsonPath,
		Group:       group,
		Tags:        tags,
		NSFW:        nsfw,
		Description: desc,
	}, nil
}

// ValidateLocalSource 校验一条本地自定义源的基础字段；返回 nil 表示合法。
// 返回的 Issue.Index 为传入的 index。
func ValidateLocalSource(src model.Source, index int) *model.Issue {
	fail := func(code, field string) *model.Issue {
		return &model.Issue{Code: code, Index: index, ID: src.ID, Field: field}
	}
	name := strings.TrimSpace(src.Name)
	rawURL := strings.TrimSpace(src.URL)
	if rawURL == "" {
		return fail(model.IssueSrcMissingURL, "url")
	}
	if len(rawURL) > MaxURLLen {
		return fail(model.IssueSrcURLTooLong, "url")
	}
	if !IsHTTPURL(rawURL) {
		return fail(model.IssueSrcBadURL, "url")
	}
	if name == "" {
		return fail(model.IssueSrcMissingName, "name")
	}
	if utf8.RuneCountInString(name) > MaxNameLen {
		return fail(model.IssueSrcNameTooLong, "name")
	}
	if !model.ValidMethod(src.Method) {
		return fail(model.IssueSrcBadMethod, "method")
	}
	jp := strings.TrimSpace(src.JSONPath)
	if src.Method == model.MethodJSON && jp == "" {
		return fail(model.IssueSrcNoJSONPath, "json_path")
	}
	if utf8.RuneCountInString(jp) > MaxJSONPathLen {
		return fail(model.IssueSrcPathTooLong, "json_path")
	}
	if utf8.RuneCountInString(strings.TrimSpace(src.Group)) > MaxGroupLen {
		return fail(model.IssueSrcGroupLong, "group")
	}
	return nil
}
