package model

// SchemaVersionV1 是当前所有数据文件与源包使用的 schema 版本。
const SchemaVersionV1 = 1

// PackSource 是源包内的一条源：不含 enabled（由本地状态决定），不参与界面运行期字段。
type PackSource struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	URL         string   `json:"url"`
	Method      Method   `json:"method"`
	JSONPath    string   `json:"json_path,omitempty"`
	Group       string   `json:"group,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	NSFW        bool     `json:"nsfw,omitempty"`
	Description string   `json:"description,omitempty"`
}

// SourcePack 是 Source Pack v1 的源包文档。
type SourcePack struct {
	SchemaVersion int          `json:"schema_version"`
	ID            string       `json:"id"`
	Name          string       `json:"name"`
	Version       string       `json:"version"`
	Description   string       `json:"description,omitempty"`
	Homepage      string       `json:"homepage,omitempty"`
	License       string       `json:"license,omitempty"`
	UpdatedAt     string       `json:"updated_at,omitempty"`
	Sources       []PackSource `json:"sources"`
}

// Issue 是校验/导出结果中的一条问题或警告（语言无关，界面层按 Code 翻译）。
type Issue struct {
	Code  string `json:"code"`
	Index int    `json:"index,omitempty"` // 源在数组中的下标（从 0 开始；-1 表示非条目问题）
	ID    string `json:"id,omitempty"`
	Field string `json:"field,omitempty"`
}

// 校验/导出问题码。
const (
	IssuePackIDInvalid      = "pack_id_invalid"
	IssuePackIDRequired     = "pack_id_required"
	IssuePackNameRequired   = "pack_name_required"
	IssuePackNameTooLong    = "pack_name_too_long"
	IssuePackNameLong       = "pack_name_long"
	IssuePackVersionMissing = "pack_version_required"
	IssuePackVersionTooLong = "pack_version_too_long"
	IssuePackDescTooLong    = "pack_desc_too_long"
	IssuePackHomepageBad    = "pack_homepage_invalid"
	IssuePackLicenseTooLong = "pack_license_too_long"
	IssuePackNoSources      = "pack_no_sources"
	IssueExportNoSources    = "export_no_sources"
	IssueExportManualOnly   = "export_local_only"

	IssueSrcMissingID   = "src_missing_id"
	IssueSrcBadID       = "src_bad_id"
	IssueSrcMissingName = "src_missing_name"
	IssueSrcNameTooLong = "src_name_too_long"
	IssueSrcMissingURL  = "src_missing_url"
	IssueSrcBadURL      = "src_bad_url"
	IssueSrcURLTooLong  = "src_url_too_long"
	IssueSrcBadMethod   = "src_bad_method"
	IssueSrcNoJSONPath  = "src_missing_json_path"
	IssueSrcPathTooLong = "src_json_path_too_long"
	IssueSrcGroupLong   = "src_group_too_long"
	IssueSrcDescTooLong = "src_desc_too_long"
	IssueSrcDupID       = "src_duplicate_id"
	IssueSrcTooManyTags = "src_too_many_tags"
	IssueSrcTagTooLong  = "src_tag_too_long"
	IssueSrcSkipped     = "src_invalid_entry"
)

// IssueArg 把 Issue 转成 i18n.T 的位置参数：{0}=第几条(1 起) {1}=id {2}=字段名。
func (is Issue) IssueArgs() []any {
	n := is.Index + 1
	if is.Index < 0 {
		n = 0
	}
	return []any{n, is.ID, is.Field}
}
