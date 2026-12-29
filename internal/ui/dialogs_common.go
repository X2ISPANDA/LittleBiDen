package appui

import (
	"context"
	"time"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/vivaui/viva/ui"
)

// dialogs 汇总所有对话框的状态（同一时间通常只有一个打开）。
type dialogs struct {
	addSource   addSourceDialog
	editSource  editSourceDialog
	export      exportDialog
	test        testDialog
	addFav      addFavDialog
	newFolder   newFolderDialog
	exit        exitDialog
	confirm     confirmDialog
	subSources  subSourcesDialog
	subWarnings subWarningsDialog
}

type confirmDialog struct {
	open         bool
	title        string
	message      string
	confirmLabel string
	danger       bool
	onConfirm    func()
}

type exitDialog struct {
	open  bool
	allow func()
}

type testItem struct {
	Key      string
	Name     string
	URL      string
	Method   model.Method
	JSONPath string
	done     bool
	ok       bool
	result   string
}

type testDialog struct {
	open    bool
	items   []testItem
	running bool
	okN     int
	failN   int
	cancel  context.CancelFunc
	gen     int
}

// openConfirm 打开一个通用确认框；onConfirm 在用户点击确认后执行。
func (a *App) openConfirm(title, msg, confirmLabel string, danger bool, onConfirm func()) {
	a.dlg.confirm = confirmDialog{
		open:         true,
		title:        title,
		message:      msg,
		confirmLabel: confirmLabel,
		danger:       danger,
		onConfirm:    onConfirm,
	}
}

func (a *App) confirmModal() {
	d := &a.dlg.confirm
	ui.Modal(&d.open, d.title, ui.ModalSpec{Width: 420}, func() {
		ui.Wrap(d.message).OverflowWrap(ui.OverflowWrapAnywhere)
	}, func() {
		if ui.Button(a.t("btn.cancel")).Outline().Clicked() {
			d.open = false
			d.onConfirm = nil
		}
		b := ui.Button(d.confirmLabel)
		if d.danger {
			b = b.Danger()
		} else {
			b = b.Primary()
		}
		if b.Clicked() {
			cb := d.onConfirm
			d.onConfirm = nil
			d.open = false
			if cb != nil {
				cb()
			}
		}
	})
	if !d.open {
		d.onConfirm = nil
	}
}

func (a *App) exitModal() {
	d := &a.dlg.exit
	ui.Modal(&d.open, a.t("dlg.exit.title"), ui.ModalSpec{Description: a.t("dlg.exit.message"), Width: 440}, nil, func() {
		if ui.Button(a.t("btn.cancel")).Outline().Clicked() {
			d.open = false
			d.allow = nil
		}
		if a.trayAvailable {
			if ui.Button(a.t("dlg.exit.minimize")).Primary().Clicked() {
				d.open = false
				d.allow = nil
				if a.actions.HideToTray != nil {
					a.actions.HideToTray()
				}
			}
		}
		if ui.Button(a.t("dlg.exit.quit")).Danger().Clicked() {
			allow := d.allow
			d.open = false
			d.allow = nil
			if allow != nil {
				allow()
			}
			if a.actions.Quit != nil {
				a.actions.Quit()
			}
		}
	})
	if !d.open {
		d.allow = nil
	}
}

func (a *App) openTest(items []model.Source) {
	d := &a.dlg.test
	d.gen++
	gen := d.gen
	d.items = make([]testItem, 0, len(items))
	work := make([]model.Source, 0, len(items))
	for _, s := range items {
		d.items = append(d.items, testItem{Key: s.Key(), Name: s.Name, URL: s.URL, Method: s.Method, JSONPath: s.JSONPath})
		work = append(work, model.Source{ID: s.Key(), Name: s.Name, URL: s.URL, Method: s.Method, JSONPath: s.JSONPath})
	}
	d.okN = 0
	d.failN = 0
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	d.open = true
	d.running = len(work) > 0
	if len(work) == 0 {
		cancel()
		d.cancel = nil
		return
	}
	go a.runTest(ctx, gen, work)
}

func (a *App) runTest(ctx context.Context, gen int, items []model.Source) {
	for i, s := range items {
		if ctx.Err() != nil {
			break
		}
		tctx, tcancel := context.WithTimeout(ctx, 20*time.Second)
		res, err := a.fetcher.Test(tctx, s)
		tcancel()
		if ctx.Err() != nil {
			break
		}
		idx := i
		a.deliverPost(func() {
			a.testItemResult(gen, idx, res, err)
		})
	}
	a.deliverPost(func() { a.testFinished(gen) })
}

func (a *App) testItemResult(gen, idx int, res string, err error) {
	d := &a.dlg.test
	if d.gen != gen || idx < 0 || idx >= len(d.items) {
		return
	}
	it := &d.items[idx]
	if it.done {
		return
	}
	it.done = true
	if err != nil {
		it.ok = false
		it.result = a.lang.ErrorText(err)
	} else {
		it.ok = true
		it.result = res
	}
	d.okN = 0
	d.failN = 0
	for i := range d.items {
		if !d.items[i].done {
			continue
		}
		if d.items[i].ok {
			d.okN++
		} else {
			d.failN++
		}
	}
}

func (a *App) testFinished(gen int) {
	d := &a.dlg.test
	if d.gen != gen {
		return
	}
	d.running = false
	if d.cancel != nil {
		d.cancel()
		d.cancel = nil
	}
}

func (a *App) testModal() {
	d := &a.dlg.test
	ui.Modal(&d.open, a.t("dlg.test.title"), ui.ModalSpec{Width: 520}, func() {
		if d.running {
			ui.Row().Gap(8).Items(ui.Center).Children(func() {
				ui.Spinner()
				ui.Text(a.t("dlg.test.running", len(d.items)))
			})
		} else {
			ui.Text(a.t("dlg.test.summary", d.okN, d.failN)).Bold()
		}
		ui.Scroll().Height(220).Scrollbars().Children(func() {
			for i := range d.items {
				it := &d.items[i]
				if !it.done {
					ui.Text(it.Name + " …").Muted().Ellipsis()
				} else if it.ok {
					ui.Text(a.t("dlg.test.lineOk", it.Name, it.result)).Color(a.theme.Success).Ellipsis()
				} else {
					ui.Text(a.t("dlg.test.lineFail", it.Name, it.result)).Color(a.theme.Danger).Ellipsis()
				}
			}
		})
	}, func() {
		if d.running {
			if ui.Button(a.t("dlg.test.cancel")).Outline().Clicked() {
				if d.cancel != nil {
					d.cancel()
				}
			}
		} else if ui.Button(a.t("btn.close")).Primary().Clicked() {
			d.open = false
		}
	})
	if !d.open && d.running && d.cancel != nil {
		d.cancel()
		d.cancel = nil
		d.running = false
	}
}
