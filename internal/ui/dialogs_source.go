package appui

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/X2ISPANDA/LittleBiDen/internal/pack"
	"github.com/X2ISPANDA/LittleBiDen/internal/source"
	vapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

type batchVarRow struct {
	name   string
	values string
}

type batchState struct {
	nameTpl  string
	urlTpl   string
	method   model.Method
	jsonPath string
	group    string
	nsfw     bool
	mode     source.BatchMode
	vars     []batchVarRow

	helperURL    string
	helperBusy   bool
	helperJSON   string
	helperPath   string
	helperField  string
	helperTarget string
	helperData   any
	helperMsg    string
	helperErr    bool
}

// importState 是"导入源包文件"模式的当前状态：选中的文件、校验后的源包与警告。
type importState struct {
	path   string
	pack   *model.SourcePack
	issues []model.Issue
	err    error
}

type addSourceDialog struct {
	open     bool
	gen      int
	mode     int // 0 单条添加，1 批量导入，2 导入源包文件
	name     string
	url      string
	method   model.Method
	jsonPath string
	group    string
	nsfw     bool
	batch    batchState
	imp      importState
	err      error
}

type editSourceDialog struct {
	open     bool
	gen      int
	src      model.Source
	name     string
	url      string
	method   model.Method
	jsonPath string
	group    string
	enabled  bool
	nsfw     bool
	testing  bool
	testMsg  string
	testOK   bool
	err      error
}

func (a *App) openAddSource() {
	gen := a.dlg.addSource.gen + 1
	a.dlg.addSource = addSourceDialog{
		open:   true,
		gen:    gen,
		method: model.MethodDirect,
		batch:  batchState{method: model.MethodDirect},
	}
}

// openImportPack 打开"添加源"对话框并直接停在"导入源包文件"模式。
func (a *App) openImportPack() {
	a.openAddSource()
	a.dlg.addSource.mode = 2
}

func (a *App) openEditSource(s model.Source) {
	gen := a.dlg.editSource.gen + 1
	a.dlg.editSource = editSourceDialog{
		open:     true,
		gen:      gen,
		src:      s,
		name:     s.Name,
		url:      s.URL,
		method:   s.Method,
		jsonPath: s.JSONPath,
		group:    s.Group,
		enabled:  s.Enabled,
		nsfw:     s.NSFW,
	}
}

// batchPreview 按当前批量模板与变量展开源（纯计算，不改状态）。
func (a *App) batchPreview(b *batchState) ([]model.Source, error) {
	vars := make([]source.Var, 0, len(b.vars))
	for _, v := range b.vars {
		name := strings.TrimSpace(v.name)
		if name == "" {
			if strings.TrimSpace(v.values) == "" {
				continue
			}
			vars = append(vars, source.Var{Name: "", Values: source.ParseValues(v.values)})
			continue
		}
		vars = append(vars, source.Var{Name: name, Values: source.ParseValues(v.values)})
	}
	jp := ""
	if b.method == model.MethodJSON {
		jp = strings.TrimSpace(b.jsonPath)
	}
	srcs, err := source.Expand(b.nameTpl, b.urlTpl, jp, b.group, vars, b.mode)
	if err != nil {
		return nil, err
	}
	for i := range srcs {
		srcs[i].NSFW = b.nsfw
	}
	return srcs, nil
}

func (a *App) addSourceModal() {
	d := &a.dlg.addSource
	ui.Modal(&d.open, a.t("dlg.addSource.title"), ui.ModalSpec{Width: 860}, func() {
		if ui.Choice(&d.mode, []int{0, 1, 2}, func(v int) string {
			switch v {
			case 1:
				return a.t("dlg.addSource.modeBatch")
			case 2:
				return a.t("dlg.addSource.modePack")
			default:
				return a.t("dlg.addSource.modeSingle")
			}
		}).Label(a.t("dlg.addSource.modeLabel")).Changed() {
			d.err = nil
		}
		switch d.mode {
		case 0:
			a.addSourceSingleBody(d)
		case 1:
			a.addSourceBatchBody(d)
		default:
			a.addSourcePackBody(d)
		}
		if d.err != nil {
			ui.Text(a.lang.ErrorText(d.err)).Color(a.theme.Danger)
		}
	}, func() {
		if ui.Button(a.t("btn.cancel")).Outline().Clicked() {
			d.open = false
		}
		if d.mode == 2 {
			if d.imp.pack == nil {
				ui.Button(a.t("dlg.addSource.importBtnEmpty")).Primary().Disabled(true)
				return
			}
			if ui.Button(a.t("dlg.addSource.importBtn", len(d.imp.pack.Sources))).Primary().Clicked() {
				a.submitAddSource(d)
			}
			return
		}
		if ui.Button(a.t("btn.add")).Primary().Clicked() {
			a.submitAddSource(d)
		}
	})
}

// addSourcePackBody 是"导入源包文件"模式的对话框主体：选文件、校验摘要、问题清单与源预览。
func (a *App) addSourcePackBody(d *addSourceDialog) {
	ui.Wrap(a.t("dlg.addSource.packHint")).Muted().OverflowWrap(ui.OverflowWrapAnywhere)
	imp := &d.imp
	pickLabel := a.t("dlg.addSource.pickFile")
	if imp.path != "" || imp.err != nil {
		pickLabel = a.t("dlg.addSource.pickAnother")
	}
	ui.Row().FillWidth().Gap(10).Items(ui.Center).Children(func() {
		if ui.Button(pickLabel).Primary().Clicked() {
			// 系统文件选择框是阻塞调用，必须在绘制结束之后打开（见 ui.After）。
			ui.After(func() { a.pickPackFile(d) })
		}
		if imp.path != "" {
			ui.Text(filepath.Base(imp.path)).Small().Ellipsis()
		}
	})
	if imp.err != nil {
		ui.Text(a.lang.ErrorText(imp.err)).Color(a.theme.Danger)
	}
	sp := imp.pack
	if sp == nil {
		return
	}
	ui.Text(a.t("dlg.addSource.packSummary", sp.Name, sp.Version, len(sp.Sources))).Bold()
	if strings.TrimSpace(sp.Description) != "" {
		ui.Wrap(sp.Description).Muted().Small().OverflowWrap(ui.OverflowWrapAnywhere)
	}
	if len(imp.issues) > 0 {
		ui.Text(a.t("dlg.addSource.packIssues", len(imp.issues))).Color(a.theme.Warning).Small()
		ui.Scroll().Height(64).Scrollbars().Children(func() {
			ui.Column().FillWidth().Gap(2).Children(func() {
				for _, is := range imp.issues {
					ui.Text(a.lang.IssueText(is)).Color(a.theme.Warning).Small()
				}
			})
		})
	}
	ui.Text(a.t("dlg.addSource.packPreviewTitle")).Bold()
	ui.Scroll().Height(140).Scrollbars().Children(func() {
		ui.Column().FillWidth().Gap(2).Children(func() {
			for _, s := range sp.Sources {
				ui.Text(a.t("batch.preview.row", s.Name, s.URL)).Small().Ellipsis()
			}
		})
	})
}

// pickPackFile 弹出系统文件选择框，读取并校验选中的 JSON 源包。
func (a *App) pickPackFile(d *addSourceDialog) {
	paths, err := vapp.OpenFiles(vapp.OpenFileOptions{
		Title: a.t("dlg.addSource.pickTitle"),
		Filters: []vapp.FileFilter{{
			Name:    a.t("dlg.export.filterName"),
			Pattern: "*.json",
		}},
		AllowMultiple: false,
	})
	if err != nil {
		if !errors.Is(err, vapp.ErrCanceled) {
			d.imp = importState{err: err}
		}
		return
	}
	if len(paths) == 0 {
		return
	}
	a.loadPackFile(d, paths[0])
}

// loadPackFile 读取本地源包文件（最多读 MaxPackBytes+1 字节）并校验；非法内容只记录错误，不导入。
func (a *App) loadPackFile(d *addSourceDialog, path string) {
	d.imp = importState{path: path}
	base := filepath.Base(path)
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			d.imp.err = model.Err("file_not_found", base)
		} else {
			d.imp.err = model.Err("store_read_failed", base).WithFallback("%v", err)
		}
		return
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, pack.MaxPackBytes+1))
	if err != nil {
		d.imp.err = model.Err("store_read_failed", base).WithFallback("%v", err)
		return
	}
	sp, issues, perr := pack.ParseAndValidate(raw, pack.MaxPackBytes)
	d.imp.issues = issues
	if perr != nil {
		d.imp.err = perr
		return
	}
	d.imp.pack = sp
}

func (a *App) addSourceSingleBody(d *addSourceDialog) {
	ui.TextField(&d.name, a.t("field.name"), a.t("field.name.placeholder"))
	ui.TextField(&d.url, a.t("field.url"), a.t("field.url.placeholder"))
	ui.Row().Gap(8).Items(ui.End).Children(func() {
		ui.Select(&d.method, []model.Method{model.MethodDirect, model.MethodJSON}, func(m model.Method) string {
			return a.t(methodKey(m))
		}).Label(a.t("field.method")).Width(180)
		ui.TextField(&d.group, a.t("field.group"), a.t("field.group.placeholder")).Grow(1)
	})
	if d.method == model.MethodJSON {
		ui.TextField(&d.jsonPath, a.t("field.jsonPath"), a.t("field.jsonPath.placeholder"))
	}
	ui.Switch(&d.nsfw, a.t("field.nsfw"))
	ui.Wrap(a.t("field.nsfwHint")).Muted().Small().OverflowWrap(ui.OverflowWrapAnywhere)
}

func (a *App) addSourceBatchBody(d *addSourceDialog) {
	b := &d.batch
	ui.Row().FillWidth().Gap(16).Items(ui.Start).Children(func() {
		ui.Column().Grow(1).Gap(8).Children(func() {
			ui.Text(a.t("batch.section.template")).Bold()
			ui.TextField(&b.nameTpl, a.t("batch.nameTpl"), a.t("batch.nameTpl.placeholder"))
			ui.TextField(&b.urlTpl, a.t("batch.urlTpl"), a.t("batch.urlTpl.placeholder"))
			ui.Row().Gap(8).Items(ui.End).Children(func() {
				ui.Select(&b.method, []model.Method{model.MethodDirect, model.MethodJSON}, func(m model.Method) string {
					return a.t(methodKey(m))
				}).Label(a.t("field.method")).Width(160)
				ui.TextField(&b.group, a.t("field.group"), a.t("field.group.placeholder")).Grow(1)
			})
			if b.method == model.MethodJSON {
				ui.TextField(&b.jsonPath, a.t("field.jsonPath"), a.t("field.jsonPath.placeholder"))
			}
			ui.Switch(&b.nsfw, a.t("field.nsfw"))
			ui.Wrap(a.t("field.nsfwHint")).Muted().Small().OverflowWrap(ui.OverflowWrapAnywhere)
			ui.Text(a.t("batch.section.vars")).Bold()
			for i := range b.vars {
				v := &b.vars[i]
				idx := i
				ui.KeyInt(i)
				ui.Row().Gap(6).Items(ui.End).Children(func() {
					ui.TextField(&v.name, a.t("batch.var.name"), a.t("batch.var.namePlaceholder")).Width(120)
					ui.TextField(&v.values, a.t("batch.var.values"), a.t("batch.var.valuesPlaceholder")).Grow(1)
					if ui.Button("✕").Ghost().Small().Label(a.t("batch.var.remove", idx+1)).Clicked() {
						ui.After(func() {
							if idx < len(b.vars) {
								b.vars = append(b.vars[:idx], b.vars[idx+1:]...)
							}
						})
					}
				})
			}
			if ui.Button(a.t("batch.var.add")).Small().Clicked() {
				ui.After(func() {
					b.vars = append(b.vars, batchVarRow{})
				})
			}
			ui.Select(&b.mode, []source.BatchMode{source.Cartesian, source.Align}, func(m source.BatchMode) string {
				if m == source.Align {
					return a.t("batch.mode.align")
				}
				return a.t("batch.mode.cartesian")
			}).Label(a.t("batch.mode")).Width(240)
		})
		ui.Column().Grow(1).Gap(8).Children(func() {
			ui.Text(a.t("batch.section.helper")).Bold()
			ui.Row().Gap(6).Items(ui.End).Children(func() {
				ui.TextField(&b.helperURL, a.t("batch.helper.apiUrl"), a.t("batch.helper.apiUrlPlaceholder")).Grow(1)
				fetchLabel := a.t("batch.helper.fetch")
				if b.helperBusy {
					fetchLabel = a.t("batch.helper.fetching")
				}
				if ui.Button(fetchLabel).Small().Disabled(strings.TrimSpace(b.helperURL) == "" || b.helperBusy).Loading(b.helperBusy).Clicked() {
					b.helperBusy = true
					a.fetchHelperJSON(d, strings.TrimSpace(b.helperURL))
				}
			})
			ui.TextArea(&b.helperJSON, a.t("batch.helper.json"), a.t("batch.helper.jsonPlaceholder")).Height(90)
			ui.Row().Gap(6).Items(ui.End).Children(func() {
				ui.TextField(&b.helperPath, a.t("batch.helper.jsonPath"), a.t("batch.helper.jsonPathPlaceholder")).Grow(1)
				ui.TextField(&b.helperField, a.t("batch.helper.field"), a.t("batch.helper.fieldPlaceholder")).Grow(1)
			})
			names := []string{}
			for _, v := range b.vars {
				if name := strings.TrimSpace(v.name); name != "" {
					names = append(names, name)
				}
			}
			ui.Row().Gap(6).Items(ui.End).Children(func() {
				ui.Select(&b.helperTarget, names, func(v string) string { return v }).Label(a.t("batch.helper.target")).Placeholder(a.t("batch.helper.target")).Width(160)
				if ui.Button(a.t("batch.helper.apply")).Small().Clicked() {
					a.applyHelper(b)
				}
			})
			if b.helperMsg != "" {
				if b.helperErr {
					ui.Text(b.helperMsg).Color(a.theme.Danger).Small()
				} else {
					ui.Text(b.helperMsg).Color(a.theme.Success).Small()
				}
			}
			ui.Text(a.t("batch.section.preview")).Bold()
			a.batchPreviewView(b)
		})
	})
}

func (a *App) batchPreviewView(b *batchState) {
	if strings.TrimSpace(b.nameTpl) == "" && strings.TrimSpace(b.urlTpl) == "" {
		ui.Text(a.t("batch.preview.empty")).Muted()
		return
	}
	srcs, err := a.batchPreview(b)
	if err != nil {
		ui.Text(a.lang.ErrorText(err)).Color(a.theme.Danger).Small()
		return
	}
	shown := len(srcs)
	if shown > 30 {
		shown = 30
	}
	ui.Text(a.t("batch.preview.count", len(srcs), shown)).Muted().Small()
	ui.Scroll().Height(140).Scrollbars().Children(func() {
		for i := 0; i < shown; i++ {
			ui.Text(a.t("batch.preview.row", srcs[i].Name, srcs[i].URL)).Small().Ellipsis()
		}
	})
}

// fetchHelperJSON 在后台获取"取值辅助"的 API JSON 并回填对话框。
func (a *App) fetchHelperJSON(d *addSourceDialog, url string) {
	gen := d.gen
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		raw, err := a.fetcher.GetJSON(ctx, url)
		a.deliverPost(func() {
			if d.gen != gen {
				return
			}
			b := &d.batch
			b.helperBusy = false
			if err != nil {
				b.helperMsg = a.lang.ErrorText(err)
				b.helperErr = true
				return
			}
			data, derr := source.DecodeJSON(raw)
			if derr != nil {
				b.helperMsg = a.lang.ErrorText(model.Err("json_invalid").WithFallback("%v", derr))
				b.helperErr = true
				return
			}
			b.helperData = data
			b.helperMsg = ""
			b.helperErr = false
		})
	}()
}

// applyHelper 从粘贴的 JSON 或已获取的数据中提取取值，写入目标变量。
func (a *App) applyHelper(b *batchState) {
	var data any
	errMsg := ""
	if raw := strings.TrimSpace(b.helperJSON); raw != "" {
		v, derr := source.DecodeJSON([]byte(raw))
		if derr != nil {
			errMsg = a.lang.ErrorText(model.Err("json_invalid").WithFallback("%v", derr))
		} else {
			data = v
		}
	} else {
		data = b.helperData
	}
	if errMsg != "" {
		b.helperMsg = errMsg
		b.helperErr = true
		return
	}
	if data == nil {
		b.helperMsg = a.t("batch.helper.noJson")
		b.helperErr = true
		return
	}
	target := strings.TrimSpace(b.helperTarget)
	idx := -1
	for i := range b.vars {
		if strings.TrimSpace(b.vars[i].name) == target && target != "" {
			idx = i
			break
		}
	}
	if idx < 0 {
		b.helperMsg = a.t("batch.helper.noTarget")
		b.helperErr = true
		return
	}
	vals := source.ExtractValues(data, strings.TrimSpace(b.helperPath), strings.TrimSpace(b.helperField))
	if len(vals) == 0 {
		b.helperMsg = a.t("batch.helper.noValues")
		b.helperErr = true
		return
	}
	b.vars[idx].values = source.JoinValues(vals)
	b.helperMsg = a.t("batch.helper.done", len(vals), target)
	b.helperErr = false
}

func (a *App) submitAddSource(d *addSourceDialog) {
	if d.mode == 2 {
		sp := d.imp.pack
		if sp == nil {
			return
		}
		srcs := make([]model.Source, 0, len(sp.Sources))
		for _, ps := range sp.Sources {
			srcs = append(srcs, model.Source{
				Name:        ps.Name,
				URL:         ps.URL,
				Method:      ps.Method,
				JSONPath:    ps.JSONPath,
				Group:       ps.Group,
				Tags:        append([]string(nil), ps.Tags...),
				NSFW:        ps.NSFW,
				Description: ps.Description,
				Enabled:     true,
			})
		}
		n, err := a.ctl.AddBatchSources(srcs)
		if err != nil {
			d.err = err
			return
		}
		d.open = false
		a.toast(a.t("toast.packImported", sp.Name, n), "", ui.ToastSuccess)
		if len(d.imp.issues) > 0 {
			a.toast(a.t("toast.packSkipped", len(d.imp.issues)), "", ui.ToastWarning)
		}
		return
	}
	if d.mode == 0 {
		jp := strings.TrimSpace(d.jsonPath)
		if d.method != model.MethodJSON {
			jp = ""
		}
		if _, err := a.ctl.AddLocalSource(strings.TrimSpace(d.name), strings.TrimSpace(d.url), d.method, jp, strings.TrimSpace(d.group), d.nsfw); err != nil {
			d.err = err
			return
		}
		d.open = false
		a.toast(a.t("toast.sourcesAdded", 1), "", ui.ToastSuccess)
		return
	}
	srcs, err := a.batchPreview(&d.batch)
	if err != nil {
		d.err = err
		return
	}
	n, err := a.ctl.AddBatchSources(srcs)
	if err != nil {
		d.err = err
		return
	}
	d.open = false
	a.toast(a.t("toast.sourcesAdded", n), "", ui.ToastSuccess)
}

func (a *App) editSourceModal() {
	d := &a.dlg.editSource
	ui.Modal(&d.open, a.t("dlg.editSource.title"), ui.ModalSpec{Width: 560}, func() {
		ui.TextField(&d.name, a.t("field.name"), a.t("field.name.placeholder"))
		ui.TextField(&d.url, a.t("field.url"), a.t("field.url.placeholder"))
		ui.Row().Gap(8).Items(ui.End).Children(func() {
			ui.Select(&d.method, []model.Method{model.MethodDirect, model.MethodJSON}, func(m model.Method) string {
				return a.t(methodKey(m))
			}).Label(a.t("field.method")).Width(180)
			ui.TextField(&d.group, a.t("field.group"), a.t("field.group.placeholder")).Grow(1)
		})
		if d.method == model.MethodJSON {
			ui.TextField(&d.jsonPath, a.t("field.jsonPath"), a.t("field.jsonPath.placeholder"))
		}
		ui.Switch(&d.enabled, a.t("field.enabled"))
		ui.Switch(&d.nsfw, a.t("field.nsfw"))
		ui.Wrap(a.t("field.nsfwHint")).Muted().Small().OverflowWrap(ui.OverflowWrapAnywhere)
		ui.Row().Gap(10).Items(ui.Center).Children(func() {
			testLabel := a.t("dlg.editSource.test")
			if d.testing {
				testLabel = a.t("dlg.editSource.testing")
			}
			if ui.Button(testLabel).Disabled(d.testing).Loading(d.testing).Clicked() {
				d.testing = true
				d.testMsg = ""
				gen := d.gen
				src := model.Source{ID: d.src.ID, Name: d.name, URL: d.url, Method: d.method, JSONPath: d.jsonPath}
				if d.method != model.MethodJSON {
					src.JSONPath = ""
				}
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
					defer cancel()
					res, err := a.fetcher.Test(ctx, src)
					a.deliverPost(func() {
						if d.gen != gen {
							return
						}
						d.testing = false
						if err != nil {
							d.testOK = false
							d.testMsg = a.t("dlg.editSource.testFail", a.lang.ErrorText(err))
						} else {
							d.testOK = true
							d.testMsg = a.t("dlg.editSource.testOk", truncateRunes(res, 80))
						}
					})
				}()
			}
			if d.testMsg != "" {
				if d.testOK {
					ui.Text(d.testMsg).Color(a.theme.Success).Small().Ellipsis()
				} else {
					ui.Text(d.testMsg).Color(a.theme.Danger).Small().Ellipsis()
				}
			}
		})
		if d.err != nil {
			ui.Text(a.lang.ErrorText(d.err)).Color(a.theme.Danger)
		}
	}, func() {
		if ui.Button(a.t("btn.cancel")).Outline().Clicked() {
			d.open = false
		}
		if ui.Button(a.t("btn.save")).Primary().Clicked() {
			src := d.src
			src.Name = strings.TrimSpace(d.name)
			src.URL = strings.TrimSpace(d.url)
			src.Method = d.method
			src.JSONPath = strings.TrimSpace(d.jsonPath)
			if src.Method != model.MethodJSON {
				src.JSONPath = ""
			}
			src.Group = strings.TrimSpace(d.group)
			src.Enabled = d.enabled
			src.NSFW = d.nsfw
			if err := a.ctl.UpdateLocalSource(src); err != nil {
				d.err = err
				return
			}
			d.open = false
			a.toast(a.t("toast.sourceSaved"), "", ui.ToastSuccess)
		}
	})
}
