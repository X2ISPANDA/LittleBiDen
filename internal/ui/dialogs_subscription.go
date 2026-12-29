package appui

import (
	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/vivaui/viva/ui"
)

type subSourcesDialog struct {
	open bool
	id   string
}

type subWarningsDialog struct {
	open bool
	id   string
}

func (a *App) findSub(id string) (model.Subscription, bool) {
	for _, s := range a.subs {
		if s.ID == id {
			return s, true
		}
	}
	return model.Subscription{}, false
}

// subSourcesModal 只读展示某个订阅包含的源。
func (a *App) subSourcesModal() {
	d := &a.dlg.subSources
	sub, ok := a.findSub(d.id)
	if !ok {
		d.open = false
		return
	}
	ui.Modal(&d.open, a.t("dlg.subSources.title", sub.Name), ui.ModalSpec{Width: 560}, func() {
		ui.Text(a.t("dlg.subSources.meta", sub.Version, len(sub.Sources))).Muted()
		ui.Scroll().Height(300).Scrollbars().Children(func() {
			if len(sub.Sources) == 0 {
				ui.Text(a.t("dlg.subSources.empty")).Muted()
				return
			}
			for _, s := range sub.Sources {
				ui.Column().Gap(2).Children(func() {
					ui.Row().Gap(6).Items(ui.Center).Children(func() {
						ui.Text(s.Name).Bold().Ellipsis()
						if s.NSFW {
							ui.Badge(a.t("home.source.nsfw"))
						}
					})
					grp := s.Group
					if grp == "" {
						grp = model.DefaultGroup
					}
					ui.Text(grp + " · " + a.t(methodKey(s.Method))).Muted().Small()
				})
			}
		})
	}, func() {
		if ui.Button(a.t("btn.close")).Clicked() {
			d.open = false
		}
	})
}

// subWarningsModal 展示订阅校验时被跳过条目的问题清单。
func (a *App) subWarningsModal() {
	d := &a.dlg.subWarnings
	sub, ok := a.findSub(d.id)
	if !ok {
		d.open = false
		return
	}
	ui.Modal(&d.open, a.t("dlg.subWarnings.title", sub.Name), ui.ModalSpec{Width: 560}, func() {
		ui.Text(a.t("dlg.subWarnings.count", len(sub.Sources))).Muted()
		ui.Scroll().Height(260).Scrollbars().Children(func() {
			if len(sub.Warnings) == 0 {
				ui.Text(a.t("dlg.subWarnings.none")).Muted()
				return
			}
			for _, w := range sub.Warnings {
				ui.Text(a.lang.IssueText(w)).Small()
			}
		})
	}, func() {
		if ui.Button(a.t("btn.close")).Clicked() {
			d.open = false
		}
	})
}
