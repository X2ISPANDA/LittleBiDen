package appui

import (
	"sort"
	"strings"

	core "github.com/X2ISPANDA/LittleBiDen/internal/app"
	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/X2ISPANDA/LittleBiDen/internal/pack"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// homeTab 是主页：上方是"壁纸舞台"（预览、当前壁纸信息与主操作），下方是壁纸源卡片区。
func (a *App) homeTab() {
	ui.Column().Fill().Gap(14).Children(func() {
		a.homeStage()
		a.homeSources()
	})
}

// homeStage 是横向的壁纸舞台：左侧预览图，右侧当前壁纸、取图方式与主操作按钮。
func (a *App) homeStage() {
	ui.Row().
		FillWidth().
		Height(248).
		Gap(18).
		Pad(16).
		Background(a.theme.Card).
		Border(1, a.theme.Border).
		Radius(12).
		Items(ui.Center).
		Children(func() {
			ui.Column().
				Width(296).
				Height(216).
				Background(a.theme.Background).
				Border(1, a.theme.Border).
				Radius(10).
				Items(ui.Center).
				Justify(ui.Center).
				Children(func() {
					if a.preview != nil {
						w, h := fitPreview(a.preview, 280, 200)
						ui.Image(*a.preview).Width(w).Height(h).Radius(6).Clip()
					} else {
						ui.Text(a.t("home.preview.empty")).Muted()
					}
				})
			ui.Column().Grow(1).Gap(8).Children(func() {
				ui.Text(a.t("home.stage.caption")).Muted().Small()
				label := a.t("home.info.unknown")
				if a.hasCur {
					label = a.wallpaperLabel(a.cur)
				}
				ui.Text(label).FontSize(17).Bold().Ellipsis()
				if a.fetching {
					frac := a.fetchFraction
					if frac < 0 {
						frac = 0
					}
					if frac > 1 {
						frac = 1
					}
					stage := a.fetchStage
					if stage == "" {
						stage = core.StageResolve
					}
					ui.Progress(float32(frac)).FillWidth()
					ui.Text(a.t("home.progress.text", a.t(stageKey(stage)), int(frac*100))).Small()
				} else {
					ui.Text(a.t("home.stage.hint")).Muted().Small().Ellipsis()
				}
				ui.Flow().Gap(10).Items(ui.Center).Children(func() {
					mode := a.st.SourceMode
					if ui.Select(&mode, []string{model.ModeSelected, model.ModeGroup, model.ModeAll}, func(v string) string {
						return a.t(modeKey(v))
					}).Label(a.t("home.mode.label")).Width(180).Changed() {
						a.updateSettings(func(st *model.Settings) { st.SourceMode = mode })
					}
					if a.st.SourceMode == model.ModeGroup {
						group := a.st.SelectedGroup
						choices := a.groupNames()
						found := false
						for _, g := range choices {
							if g == group {
								found = true
								break
							}
						}
						if group != "" && !found {
							choices = append([]string{group}, choices...)
						}
						if ui.Select(&group, choices, func(v string) string { return v }).Label(a.t("home.randomGroup.label")).Placeholder(a.t("home.randomGroup.label")).Width(170).Changed() {
							a.updateSettings(func(st *model.Settings) { st.SelectedGroup = group })
						}
					}
				})
				ui.Flow().Gap(8).Children(func() {
					if ui.Button(a.t("home.btn.fetch")).Primary().Loading(a.fetching).Clicked() {
						a.ctl.FetchNow()
					}
					if ui.Button(a.t("home.btn.random")).Clicked() {
						a.ctl.FetchRandom(core.ReasonManual)
					}
					if ui.Button(a.t("home.btn.useCurrent")).Clicked() {
						a.ctl.UseCurrentWallpaperAsync()
					}
					if ui.Button(a.t("home.btn.favorite")).Disabled(!a.hasCur).Clicked() {
						a.openAddFav()
					}
				})
			})
		})
}

// homeSources 是壁纸源区：标题/搜索/分组筛选、工具条与卡片网格（或空状态）。
func (a *App) homeSources() {
	ui.Column().Grow(1).FillWidth().Gap(10).Children(func() {
		ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Text(a.t("home.sources.title")).FontSize(16).Bold()
			if len(a.sources) > 0 {
				ui.Text(a.t("home.sources.count", len(a.sources))).Muted().Small()
			}
			ui.Spacer()
			ui.TextField(&a.home.query, a.t("home.search.label"), a.t("home.search.placeholder")).Width(250)
			if a.home.query != "" {
				if ui.Button("✕").Ghost().Small().Label(a.t("home.search.clear")).Clicked() {
					a.home.query = ""
				}
			}
			groups := append([]string{""}, a.groupNames()...)
			ui.Select(&a.home.filterGroup, groups, func(g string) string {
				if g == "" {
					return a.t("home.group.all")
				}
				return g
			}).Label(a.t("home.group.filterLabel")).Width(160)
		})

		ui.Flow().Gap(8).Children(func() {
			if ui.Button(a.t("home.btn.add")).Primary().Clicked() {
				a.openAddSource()
			}
			if ui.Button(a.t("home.btn.import")).Clicked() {
				a.openImportPack()
			}
			selCount := len(a.home.selected)
			if ui.Button(a.t("home.btn.edit")).Disabled(selCount != 1).Clicked() {
				a.editSelectedSource()
			}
			if ui.Button(a.t("home.btn.delete")).Disabled(selCount == 0).Clicked() {
				a.requestDeleteSources(a.selectedSourceKeys())
			}
			localCount := len(a.localSources())
			exp := ui.Button(a.t("home.btn.export")).Disabled(localCount == 0)
			if localCount == 0 {
				exp = exp.Tooltip(a.t("home.btn.exportDisabledHint"))
			}
			if exp.Clicked() {
				a.openExport()
			}
			if ui.Button(a.t("home.btn.testAll")).Disabled(len(a.testTargets()) == 0).Clicked() {
				a.openTest(a.testTargets())
			}
		})

		if n := a.nsfwSourceCount(); n > 0 {
			if a.st.ShowNSFW {
				a.nsfwBanner(a.t("home.nsfw.shownHint", n), a.t("home.nsfw.hide"), false)
			} else {
				a.nsfwBanner(a.t("home.nsfw.hiddenHint", n), a.t("home.nsfw.show"), true)
			}
		}

		ui.Scroll().Grow(1).Scrollbars().Children(func() {
			ui.Column().FillWidth().Gap(10).Children(func() {
				if len(a.sources) == 0 {
					a.homeEmptyState()
					return
				}
				visible := a.visibleSources()
				if len(visible) == 0 {
					if a.nsfwSourceCount() > 0 && !a.st.ShowNSFW && a.home.query == "" && a.home.filterGroup == "" {
						ui.Text(a.t("home.sources.allHidden")).Muted()
					} else {
						ui.Text(a.t("home.sources.noMatch")).Muted()
					}
					return
				}
				ui.Grid(230).FillWidth().Gap(10).Children(func() {
					for _, s := range visible {
						a.sourceCard(s)
					}
				})
			})
		})
	})
}

// homeEmptyState 在没有任何源时给出三种起步方式：手动添加、导入源包文件、订阅官方源。
func (a *App) homeEmptyState() {
	ui.Column().FillWidth().Pad(24).Gap(10).Items(ui.Center).Children(func() {
		ui.Text(a.t("home.sources.empty")).Bold()
		ui.Text(a.t("home.sources.emptyHint")).Muted()
		ui.Flow().Gap(8).Items(ui.Center).Children(func() {
			if ui.Button(a.t("home.empty.add")).Primary().Clicked() {
				a.openAddSource()
			}
			if ui.Button(a.t("home.empty.import")).Clicked() {
				a.openImportPack()
			}
			subLabel := a.t("home.empty.subscribe")
			if a.home.subBusy {
				subLabel = a.t("home.empty.subscribing")
			}
			if ui.Button(subLabel).Disabled(a.hasOfficialSub() || a.home.subBusy).Loading(a.home.subBusy).Clicked() {
				a.home.subBusy = true
				a.ctl.AddSubscriptionAsync(pack.OfficialRawURL)
			}
		})
	})
}

// nsfwSourceCount 返回当前全部源中标记为 NSFW 的条数（不受搜索/分组筛选影响）。
func (a *App) nsfwSourceCount() int {
	n := 0
	for _, s := range a.sources {
		if s.NSFW {
			n++
		}
	}
	return n
}

// nsfwBanner 是主页源区的 NSFW 状态提示条：隐藏时提供"显示 NSFW 源"快捷按钮，显示时提供"隐藏 NSFW 源"。
func (a *App) nsfwBanner(text, action string, hidden bool) {
	ui.Row().
		FillWidth().
		Gap(10).
		Items(ui.Center).
		Pad(8).
		PadX(12).
		Background(a.theme.Card).
		Border(1, a.theme.Border).
		Radius(8).
		Children(func() {
			ui.Text(text).Small().Color(a.theme.Warning)
			ui.Spacer()
			if hidden {
				if ui.Button(action).Small().Primary().Clicked() {
					a.updateSettings(func(st *model.Settings) { st.ShowNSFW = true })
				}
			} else if ui.Button(action).Small().Outline().Clicked() {
				a.updateSettings(func(st *model.Settings) { st.ShowNSFW = false })
			}
		})
}

func (a *App) localSources() []model.Source {
	if a.ctl == nil {
		return nil
	}
	return a.ctl.LocalSources()
}

// visibleSources 按"隐藏 NSFW / 分组 / 搜索"过滤当前源列表。
func (a *App) visibleSources() []model.Source {
	q := strings.ToLower(strings.TrimSpace(a.home.query))
	out := make([]model.Source, 0, len(a.sources))
	for _, s := range a.sources {
		if s.NSFW && !a.st.ShowNSFW {
			continue
		}
		if a.home.filterGroup != "" && s.Group != a.home.filterGroup {
			continue
		}
		if q != "" {
			hay := strings.ToLower(s.Name + "\n" + s.URL + "\n" + s.Group)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, s)
	}
	return out
}

// selectedSourceKeys 返回已选中的源 Key（排序后）。
func (a *App) selectedSourceKeys() []string {
	keys := make([]string, 0, len(a.home.selected))
	for k := range a.home.selected {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// selectedSources 返回已选中的源（按源列表顺序）。
func (a *App) selectedSources() []model.Source {
	out := []model.Source{}
	for _, s := range a.sources {
		if a.home.selected[s.Key()] {
			out = append(out, s)
		}
	}
	return out
}

// testTargets 返回"测试"对话框要测试的源：优先选中的源，否则当前可见的源。
func (a *App) testTargets() []model.Source {
	if sel := a.selectedSources(); len(sel) > 0 {
		return sel
	}
	return a.visibleSources()
}

// sourceCard 是源网格里的一张卡片：名称、NSFW 标记、分组/方式与启用开关。
func (a *App) sourceCard(s model.Source) {
	key := s.Key()
	sel := a.home.selected[key]
	bg := a.theme.Card
	border := a.theme.Border
	if sel {
		bg = a.theme.Secondary
		border = a.theme.Primary
	}
	ui.Key(key)
	card := ui.Column().
		FillWidth().
		Height(74).
		Gap(4).
		Pad(10).
		Radius(10).
		Background(bg).
		Border(1, border).
		HitWith(ui.ID(), s.Name, gfx.HitOptions{Selected: sel})
	card.Children(func() {
		ui.Row().FillWidth().Items(ui.Center).Gap(8).Children(func() {
			ui.Column().Grow(1).Gap(2).Children(func() {
				ui.Row().Gap(6).Items(ui.Center).Children(func() {
					ui.Text(s.Name).Bold().Ellipsis()
					if s.NSFW {
						ui.Badge(a.t("home.source.nsfw"))
					}
				})
				meta := ""
				if s.Local() {
					meta = a.t("home.source.meta", s.Group, a.t(methodKey(s.Method)))
				} else {
					meta = a.t("home.source.subMeta", s.Group, s.OriginName)
				}
				ui.Text(meta).Muted().Small().Ellipsis()
			})
			on := s.Enabled
			if ui.Checkbox(&on, "").Label(a.t("home.source.toggle", s.Name)).Changed() {
				if err := a.ctl.ToggleSource(s.Key(), on); err != nil {
					a.toastErr(a.t("toast.opFailed"), err)
				}
			}
		})
	})
	if card.DoubleClicked() {
		if s.Local() {
			a.openEditSource(s)
		} else {
			a.toast(a.t("app.name"), a.t("toast.sourceReadonly"), ui.ToastInfo)
		}
	} else if card.Clicked() {
		a.clickSource(s, card.ClickModifiers())
	}
	ui.ContextMenu(card, func(m *ui.MenuItems) {
		a.sourceContextMenu(m, s)
	})
}

func (a *App) clickSource(s model.Source, mods gfx.Modifiers) {
	key := s.Key()
	if mods&(gfx.ModifierControl|gfx.ModifierMeta) != 0 {
		if a.home.selected[key] {
			delete(a.home.selected, key)
		} else {
			a.home.selected[key] = true
		}
		return
	}
	a.home.selected = map[string]bool{key: true}
	if a.st.SelectedSourceID != key {
		a.updateSettings(func(st *model.Settings) { st.SelectedSourceID = key })
	}
}

func (a *App) sourceContextMenu(m *ui.MenuItems, s model.Source) {
	if m.Item(a.t("home.ctx.edit")).Clicked() {
		if s.Local() {
			a.openEditSource(s)
		} else {
			a.toast(a.t("app.name"), a.t("toast.sourceReadonly"), ui.ToastInfo)
		}
	}
	enabledLabel := a.t("home.ctx.enable")
	if s.Enabled {
		enabledLabel = a.t("home.ctx.disable")
	}
	if m.Item(enabledLabel).Clicked() {
		if err := a.ctl.ToggleSource(s.Key(), !s.Enabled); err != nil {
			a.toastErr(a.t("toast.opFailed"), err)
		}
	}
	if s.Local() {
		nsfwLabel := a.t("home.ctx.markNsfw")
		if s.NSFW {
			nsfwLabel = a.t("home.ctx.unmarkNsfw")
		}
		if m.Item(nsfwLabel).Clicked() {
			src := s
			src.NSFW = !s.NSFW
			if err := a.ctl.UpdateLocalSource(src); err != nil {
				a.toastErr(a.t("toast.opFailed"), err)
			} else {
				a.toast(a.t("toast.sourceSaved"), "", ui.ToastSuccess)
			}
		}
	}
	if !s.Local() {
		if m.Item(a.t("home.ctx.copyLocal")).Clicked() {
			cp, err := a.ctl.CopySourceAsLocal(s.Key(), a.t("copy.suffix"))
			if err != nil {
				a.toastErr(a.t("toast.opFailed"), err)
			} else {
				a.toast(a.t("toast.copiedLocal", cp.Name), "", ui.ToastSuccess)
			}
		}
	}
	if m.Item(a.t("home.ctx.copy")).Clicked() {
		if err := ui.SetClipboardText(s.URL); err != nil {
			a.toastErr(a.t("toast.opFailed"), err)
		} else {
			a.toast(a.t("toast.copied"), "", ui.ToastSuccess)
		}
	}
	m.Separator()
	if m.Item(a.t("home.ctx.delete")).Destructive().Clicked() {
		a.requestDeleteSources([]string{s.Key()})
	}
}

// editSelectedSource 编辑唯一选中的源（订阅源只读，仅提示）。
func (a *App) editSelectedSource() {
	sel := a.selectedSources()
	if len(sel) != 1 {
		return
	}
	s := sel[0]
	if s.Local() {
		a.openEditSource(s)
		return
	}
	a.toast(a.t("app.name"), a.t("toast.sourceReadonly"), ui.ToastInfo)
}

// requestDeleteSources 确认后删除选中的本地源；包含订阅源时只提示不可删除。
func (a *App) requestDeleteSources(keys []string) {
	if len(keys) == 0 {
		return
	}
	want := map[string]bool{}
	for _, k := range keys {
		want[k] = true
	}
	names := []string{}
	hasSub := false
	for _, s := range a.sources {
		if !want[s.Key()] {
			continue
		}
		if !s.Local() {
			hasSub = true
			break
		}
		names = append(names, s.Name)
	}
	if hasSub {
		a.toast(a.t("app.name"), a.t("toast.subReadonlyDelete"), ui.ToastInfo)
		return
	}
	if len(names) == 0 {
		return
	}
	msg := ""
	if len(names) == 1 {
		msg = a.t("dlg.delSources.msgOne", names[0])
	} else {
		msg = a.t("dlg.delSources.msgMany", len(names))
	}
	localKeys := []string{}
	for _, s := range a.sources {
		if want[s.Key()] {
			localKeys = append(localKeys, s.Key())
		}
	}
	a.openConfirm(a.t("dlg.delSources.title"), msg, a.t("btn.delete"), true, func() {
		if err := a.ctl.DeleteSources(localKeys); err != nil {
			a.toastErr(a.t("toast.opFailed"), err)
		}
	})
}
