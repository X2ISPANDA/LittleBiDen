package pack

import (
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/X2ISPANDA/LittleBiDen/internal/store"
)

// DefaultExportLicense 是导出源包默认填写的许可证。
const DefaultExportLicense = "CC0-1.0"

// ExportMeta 是导出对话框填写的包信息。
type ExportMeta struct {
	ID          string
	Name        string
	Version     string
	Description string
	Homepage    string
	License     string
}

// ValidateMeta 实时校验包信息，返回全部问题（空切片表示合法）。
func ValidateMeta(meta ExportMeta) []model.Issue {
	var issues []model.Issue
	id := strings.TrimSpace(meta.ID)
	switch {
	case id == "":
		issues = append(issues, model.Issue{Code: model.IssuePackIDRequired, Field: "id"})
	case !model.ValidSlug(id, 2, 64):
		issues = append(issues, model.Issue{Code: model.IssuePackIDInvalid, Field: "id"})
	}
	name := strings.TrimSpace(meta.Name)
	switch {
	case name == "":
		issues = append(issues, model.Issue{Code: model.IssuePackNameRequired, Field: "name"})
	case utf8.RuneCountInString(name) > MaxNameLen:
		issues = append(issues, model.Issue{Code: model.IssuePackNameTooLong, Field: "name"})
	}
	ver := strings.TrimSpace(meta.Version)
	switch {
	case ver == "":
		issues = append(issues, model.Issue{Code: model.IssuePackVersionMissing, Field: "version"})
	case utf8.RuneCountInString(ver) > MaxVersionLen:
		issues = append(issues, model.Issue{Code: model.IssuePackVersionTooLong, Field: "version"})
	}
	if utf8.RuneCountInString(strings.TrimSpace(meta.Description)) > MaxPackDescLen {
		issues = append(issues, model.Issue{Code: model.IssuePackDescTooLong, Field: "description"})
	}
	hp := strings.TrimSpace(meta.Homepage)
	if hp != "" && (!IsHTTPURL(hp) || len(hp) > MaxHomepageLen) {
		issues = append(issues, model.Issue{Code: model.IssuePackHomepageBad, Field: "homepage"})
	}
	if utf8.RuneCountInString(strings.TrimSpace(meta.License)) > MaxLicenseLen {
		issues = append(issues, model.Issue{Code: model.IssuePackLicenseTooLong, Field: "license"})
	}
	return issues
}

// Today 返回当天日期 YYYY.MM.DD（导出源包版本默认值）。
func Today(t time.Time) string {
	return t.Format("2006.01.02")
}

// TodayISO 返回当天日期 YYYY-MM-DD（updated_at）。
func TodayISO(t time.Time) string {
	return t.Format("2006-01-02")
}

// BuildExport 把选中的本地自定义源组装为 Source Pack v1：
//   - 只接受本地自定义源（Origin 为空）；订阅源只读、不参与导出；
//   - 不写入 enabled 与 tags/description；保留 NSFW 标记（仅 nsfw=true 时写出）；
//   - 自动写入 schema_version=1 与 updated_at（当天日期）；许可证为空时默认 CC0-1.0。
//
// 返回组装好的源包与全部校验问题；issues 非空时不应写出文件。
func BuildExport(meta ExportMeta, sources []model.Source) (model.SourcePack, []model.Issue) {
	issues := ValidateMeta(meta)
	pack := model.SourcePack{
		SchemaVersion: model.SchemaVersionV1,
		ID:            strings.TrimSpace(meta.ID),
		Name:          strings.TrimSpace(meta.Name),
		Version:       strings.TrimSpace(meta.Version),
		Description:   strings.TrimSpace(meta.Description),
		Homepage:      strings.TrimSpace(meta.Homepage),
		License:       strings.TrimSpace(meta.License),
		UpdatedAt:     TodayISO(time.Now()),
		Sources:       []model.PackSource{},
	}
	if pack.License == "" {
		pack.License = DefaultExportLicense
	}
	seen := map[string]bool{}
	valid := 0
	for i, src := range sources {
		if src.Origin != "" {
			continue
		}
		src.ID = strings.TrimSpace(src.ID)
		src.Name = strings.TrimSpace(src.Name)
		src.URL = strings.TrimSpace(src.URL)
		src.JSONPath = strings.TrimSpace(src.JSONPath)
		src.Group = strings.TrimSpace(src.Group)
		if src.Group == "" {
			src.Group = model.DefaultGroup
		}
		if src.ID == "" {
			issues = append(issues, model.Issue{Code: model.IssueSrcMissingID, Index: i, Field: "id"})
			continue
		}
		if !model.ValidSlug(src.ID, 1, 64) {
			issues = append(issues, model.Issue{Code: model.IssueSrcBadID, Index: i, ID: src.ID, Field: "id"})
			continue
		}
		if seen[src.ID] {
			issues = append(issues, model.Issue{Code: model.IssueSrcDupID, Index: i, ID: src.ID, Field: "id"})
			continue
		}
		if is := ValidateLocalSource(src, i); is != nil {
			issues = append(issues, *is)
			continue
		}
		seen[src.ID] = true
		ps := model.PackSource{
			ID:       src.ID,
			Name:     src.Name,
			URL:      src.URL,
			Method:   src.Method,
			JSONPath: src.JSONPath,
			Group:    src.Group,
			NSFW:     src.NSFW,
		}
		if ps.Method != model.MethodJSON {
			ps.JSONPath = ""
		}
		pack.Sources = append(pack.Sources, ps)
		valid++
	}
	if valid == 0 {
		issues = append(issues, model.Issue{Code: model.IssueExportNoSources, Index: -1})
	}
	return pack, issues
}

// Marshal 把源包序列化为 UTF-8、2 空格缩进、末尾换行的 JSON。
func Marshal(p model.SourcePack) ([]byte, error) {
	return store.MarshalJSON(p)
}

// ValidHomepage 报告 homepage 是否可作为包主页（空串合法）。
func ValidHomepage(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return true
	}
	if len(raw) > MaxHomepageLen {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}
