package app

import (
	"path/filepath"
	"strings"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/X2ISPANDA/LittleBiDen/internal/pack"
	"github.com/X2ISPANDA/LittleBiDen/internal/store"
)

// BuildExport 把选中的本地自定义源（"我的源"）与包信息组装为源包 v1，并返回全部校验问题。
// ids 为选中的本地源 ID；ids == nil 表示全部本地源；订阅源不参与导出（即使传入其 Key 也会被忽略）。
// issues 非空时不应写出文件；界面可据此实时校验并标红。
func (c *Controller) BuildExport(ids []string, meta pack.ExportMeta) (model.SourcePack, []model.Issue) {
	c.mu.Lock()
	local := append([]model.Source(nil), c.local...)
	c.mu.Unlock()

	var picked []model.Source
	if ids == nil {
		picked = local
	} else {
		want := make(map[string]bool, len(ids))
		for _, id := range ids {
			want[strings.TrimSpace(id)] = true
		}
		for _, s := range local {
			if want[s.ID] {
				picked = append(picked, s)
			}
		}
	}
	return pack.BuildExport(meta, picked)
}

// WriteExport 校验源包并原子写入 destPath（UTF-8、2 空格缩进、末尾换行）。
// 校验不通过时不写文件并返回编码错误。
func (c *Controller) WriteExport(destPath string, p model.SourcePack) error {
	destPath = strings.TrimSpace(destPath)
	if destPath == "" {
		return model.Err("export_path_empty")
	}
	data, err := pack.Marshal(p)
	if err != nil {
		return model.Err("export_invalid").WithFallback("%v", err)
	}
	sp, warns, perr := pack.ParseAndValidate(data, pack.MaxPackBytes)
	if perr != nil {
		// 直接透传源包校验错误（pack_* 系列已有三语文案）。
		return perr
	}
	if sp == nil || len(sp.Sources) == 0 {
		return model.Err("export_invalid")
	}
	if len(warns) > 0 {
		return model.Err("export_invalid", warns[0].Code)
	}
	if err := store.WriteFileAtomic(destPath, data, 0o644); err != nil {
		return model.Err("export_failed", filepath.Base(destPath)).WithFallback("%v", err)
	}
	return nil
}
