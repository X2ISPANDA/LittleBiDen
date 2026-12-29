package appui

import (
	"errors"
	"strings"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/X2ISPANDA/LittleBiDen/internal/pack"
	vapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

// exportDialog 是"导出为源包"对话框的状态：勾选的本地源 + 包信息。
type exportDialog struct {
	open        bool
	check       map[string]bool
	id          string
	name        string
	version     string
	description string
	homepage    string
	license     string
}

// openExport 打开导出对话框：若主页勾选了本地源则默认只导出这些，否则默认全选。
func (a *App) openExport() {
	if a.ctl == nil {
		return
	}
	local := a.ctl.LocalSources()
	if len(local) == 0 {
		return
	}
	check := make(map[string]bool, len(local))
	anySel := false
	for _, s := range local {
		if a.home.selected[s.Key()] {
			check[s.ID] = true
			anySel = true
		}
	}
	if !anySel {
		for _, s := range local {
			check[s.ID] = true
		}
	}
	a.dlg.export = exportDialog{
		open:    true,
		check:   check,
		id:      "my-sources",
		name:    a.t("dlg.export.defaultName"),
		version: pack.Today(a.now()),
		license: pack.DefaultExportLicense,
	}
}

func (a *App) exportModal() {
	d := &a.dlg.export
	local := a.ctl.LocalSources()

	selectedIDs := make([]string, 0, len(local))
	for _, src := range local {
		if d.check[src.ID] {
			selectedIDs = append(selectedIDs, src.ID)
		}
	}
	meta := pack.ExportMeta{
		ID:          strings.TrimSpace(d.id),
		Name:        strings.TrimSpace(d.name),
		Version:     strings.TrimSpace(d.version),
		Description: strings.TrimSpace(d.description),
		Homepage:    strings.TrimSpace(d.homepage),
		License:     strings.TrimSpace(d.license),
	}
	sp, issues := a.ctl.BuildExport(selectedIDs, meta)
	fieldErr := map[string]bool{}
	for _, is := range pack.ValidateMeta(meta) {
		if is.Field != "" {
			fieldErr[is.Field] = true
		}
	}

	ui.Modal(&d.open, a.t("dlg.export.title"), ui.ModalSpec{Width: 640}, func() {
		ui.Text(a.t("dlg.export.sourcesTitle")).Bold()
		if len(local) == 0 {
			ui.Text(a.t("dlg.export.noLocal")).Muted()
		} else {
			ui.Row().Gap(8).Children(func() {
				if ui.Button(a.t("dlg.export.selectAll")).Small().Clicked() {
					for _, src := range local {
						d.check[src.ID] = true
					}
				}
				if ui.Button(a.t("dlg.export.selectNone")).Small().Clicked() {
					for _, src := range local {
						d.check[src.ID] = false
					}
				}
			})
			ui.Scroll().Height(140).Scrollbars().Children(func() {
				for _, src := range local {
					ui.Key(src.ID)
					checked := d.check[src.ID]
					if ui.Checkbox(&checked, src.Name).Changed() {
						d.check[src.ID] = checked
					}
				}
			})
		}
		ui.Text(a.t("dlg.export.packInfo")).Bold()
		ui.Row().Gap(8).Items(ui.End).Children(func() {
			ui.TextField(&d.id, a.t("dlg.export.id"), a.t("dlg.export.idPlaceholder")).Grow(1).Invalid(fieldErr["id"])
			ui.TextField(&d.version, a.t("dlg.export.version"), "").Width(180).Invalid(fieldErr["version"])
		})
		ui.TextField(&d.name, a.t("dlg.export.name"), a.t("dlg.export.namePlaceholder")).Invalid(fieldErr["name"])
		ui.TextField(&d.description, a.t("dlg.export.description"), "").Invalid(fieldErr["description"])
		ui.Row().Gap(8).Items(ui.End).Children(func() {
			ui.TextField(&d.homepage, a.t("dlg.export.homepage"), "").Grow(1).Invalid(fieldErr["homepage"])
			ui.TextField(&d.license, a.t("dlg.export.license"), "").Width(180).Invalid(fieldErr["license"])
		})
		for _, is := range issues {
			ui.Text(a.lang.IssueText(is)).Color(a.theme.Danger).Small()
		}
	}, func() {
		if ui.Button(a.t("btn.cancel")).Outline().Clicked() {
			d.open = false
		}
		if ui.Button(a.t("dlg.export.exportBtn")).Primary().Disabled(len(local) == 0 || len(issues) > 0).Clicked() {
			// 系统"另存为"对话框是阻塞调用，必须在绘制结束之后打开（见 ui.After）。
			ui.After(func() { a.saveExport(sp) })
		}
	})
}

// saveExport 让用户选择保存位置并写出源包文件。
func (a *App) saveExport(sp model.SourcePack) {
	path, err := vapp.SaveFile(vapp.SaveFileOptions{
		Title:            a.t("dlg.export.title"),
		SuggestedName:    "pack.json",
		DefaultExtension: "json",
		Filters:          []vapp.FileFilter{{Name: a.t("dlg.export.filterName"), Pattern: "*.json"}},
	})
	if err != nil {
		if errors.Is(err, vapp.ErrCanceled) {
			return
		}
		a.toastErr(a.t("toast.opFailed"), err)
		return
	}
	if strings.TrimSpace(path) == "" {
		return
	}
	if err := a.ctl.WriteExport(path, sp); err != nil {
		a.toastErr(a.t("toast.opFailed"), err)
		return
	}
	a.dlg.export.open = false
	a.toast(a.t("toast.exported"), a.t("toast.exportedDesc", path), ui.ToastSuccess)
}
