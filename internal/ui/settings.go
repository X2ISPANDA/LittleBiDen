package appui

import (
	"errors"
	"strings"

	"github.com/X2ISPANDA/LittleBiDen/internal/i18n"
	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/X2ISPANDA/LittleBiDen/internal/pack"
	"github.com/X2ISPANDA/LittleBiDen/internal/store"
	"github.com/X2ISPANDA/LittleBiDen/internal/ui/icons"
	vapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

// sourcePackDocURL 是主仓库中的源包格式说明文档。
const sourcePackDocURL = "https://github.com/X2ISPANDA/LittleBiDen/blob/main/docs/source-pack-format.md"

func (a *App) settingsTab() {
	ui.Scroll().Grow(1).Scrollbars().Children(func() {
		ui.TextSelectionArea(&a.set.textSel).FillWidth().Gap(16).Children(func() {
			a.subCard()
			a.autoCard()
			a.startupCard()
			a.pathsCard()
			a.appearanceCard()
			a.languageCard()
			a.dataCard()
			a.updateCard()
			a.aboutCard()
		})
	})
}

func (a *App) subCard() {
	a.card(a.t("settings.sub.title"), func() {
		if a.hasOfficialSub() {
			ui.Text(a.t("settings.sub.officialSubscribed")).Muted()
		} else if ui.Button(a.t("settings.sub.official")).Primary().Disabled(a.set.subBusy).Loading(a.set.subBusy).Clicked() {
			a.set.subBusy = true
			a.ctl.AddSubscriptionAsync(pack.OfficialRawURL)
		}
		ui.Wrap(a.t("settings.sub.officialDesc", pack.OfficialRepoURL)).Muted().OverflowWrap(ui.OverflowWrapAnywhere)
		if ui.Button(a.t("settings.sub.copyRepo")).Link().TextStart().Clicked() {
			if err := ui.SetClipboardText(pack.OfficialRepoURL); err != nil {
				a.toastErr(a.t("toast.opFailed"), err)
			} else {
				a.toast(a.t("toast.copied"), "", ui.ToastSuccess)
			}
		}
		ui.Row().Gap(8).Items(ui.End).Children(func() {
			ui.TextField(&a.set.subInput, a.t("settings.sub.addLabel"), a.t("settings.sub.addPlaceholder")).Grow(1)
			if ui.Button(a.t("settings.sub.addButton")).Disabled(strings.TrimSpace(a.set.subInput) == "" || a.set.subBusy).Clicked() {
				input := strings.TrimSpace(a.set.subInput)
				a.set.subInput = ""
				a.set.subBusy = true
				a.ctl.AddSubscriptionAsync(input)
			}
		})
		ui.Text(a.t("settings.sub.listTitle")).Bold()
		if len(a.subs) == 0 {
			ui.Text(a.t("settings.sub.empty")).Muted()
		}
		for _, sub := range a.subs {
			a.subRow(sub)
		}
		nsfw := a.st.ShowNSFW
		if ui.Switch(&nsfw, a.t("settings.sub.nsfwSwitch")).Changed() {
			a.updateSettings(func(st *model.Settings) { st.ShowNSFW = nsfw })
		}
		ui.Wrap(a.t("settings.sub.footerHint")).Muted().OverflowWrap(ui.OverflowWrapAnywhere)
		if ui.Button(a.t("settings.sub.footerDocLink")).Link().TextStart().Clicked() {
			a.openExternalURL(sourcePackDocURL)
		}
	})
}

func (a *App) subRow(sub model.Subscription) {
	id := sub.ID
	ui.Key("sub:" + id)
	ui.Column().
		FillWidth().
		Gap(8).
		Pad(12).
		Background(a.theme.Background).
		Border(1, a.theme.Border).
		Radius(8).
		Children(func() {
			ui.Text(sub.Name).Bold()
			meta := a.t("settings.sub.metaNever", sub.Version, len(sub.Sources))
			if sub.FetchedAt != "" {
				meta = a.t("settings.sub.meta", sub.Version, len(sub.Sources), sub.FetchedAt)
			}
			ui.Text(meta).Muted().Small()
			if sub.LastErrCode != "" {
				ui.Text(a.t("settings.sub.statusFailed", a.lang.CodedText(sub.LastErrCode, strArgsToAny(sub.LastErrArgs)...))).Color(a.theme.Danger).Small()
			} else if sub.HasUpdate {
				ui.Text(a.t("settings.sub.statusUpdate")).Color(a.theme.Success).Small()
			} else {
				ui.Text(a.t("settings.sub.statusOk")).Muted().Small()
			}
			if len(sub.Warnings) > 0 {
				if ui.Button(a.t("settings.sub.warningsLink", len(sub.Warnings))).Link().Clicked() {
					a.dlg.subWarnings.id = id
					a.dlg.subWarnings.open = true
				}
			}
			ui.Flow().Gap(8).Children(func() {
				refreshing := a.set.subRefreshing[id]
				if ui.Button(a.t("settings.sub.refresh")).Small().Disabled(a.set.subBusy || refreshing).Loading(refreshing).Clicked() {
					a.set.subRefreshing[id] = true
					a.ctl.RefreshSubscriptionAsync(id)
				}
				if ui.Button(a.t("settings.sub.viewSources")).Small().Clicked() {
					a.dlg.subSources.id = id
					a.dlg.subSources.open = true
				}
				if ui.Button(a.t("settings.sub.delete")).Small().Danger().Clicked() {
					a.openConfirm(a.t("dlg.delSub.title"), a.t("dlg.delSub.msg", sub.Name), a.t("btn.delete"), true, func() {
						if err := a.ctl.RemoveSubscription(id); err != nil {
							a.toastErr(a.t("toast.opFailed"), err)
						} else {
							a.toast(a.t("toast.subRemoved"), "", ui.ToastSuccess)
						}
					})
				}
			})
		})
}

func (a *App) autoCard() {
	a.card(a.t("settings.auto.title"), func() {
		auto := a.st.AutoEnable
		if ui.Switch(&auto, a.t("settings.auto.enable")).Changed() {
			a.updateSettings(func(st *model.Settings) { st.AutoEnable = auto })
		}
		iv := a.st.Interval
		if ui.Select(&iv, model.IntervalValues(), func(v string) string {
			return a.t(intervalKey(v))
		}).Label(a.t("settings.auto.interval")).Width(200).Changed() {
			a.updateSettings(func(st *model.Settings) { st.Interval = iv })
		}
		ui.Wrap(a.t("settings.auto.desc")).Muted().OverflowWrap(ui.OverflowWrapAnywhere)
		nt := a.st.AutoChangeNotify
		if ui.Select(&nt, []string{model.NotifyOff, model.NotifyErrors, model.NotifyAll}, func(v string) string {
			return a.t(notifyKey(v))
		}).Label(a.t("settings.auto.notify")).Width(200).Changed() {
			a.updateSettings(func(st *model.Settings) { st.AutoChangeNotify = nt })
		}
		ui.Wrap(a.t("settings.auto.notifyDesc")).Muted().OverflowWrap(ui.OverflowWrapAnywhere)
	})
}

func (a *App) startupCard() {
	a.card(a.t("settings.startup.title"), func() {
		auto := a.autostart && a.autostartKnown
		if ui.Switch(&auto, a.t("settings.startup.autostart")).Changed() {
			if a.plat != nil {
				exe, e := a.execPath()
				if e == nil {
					e = a.plat.SetAutostart(auto, exe)
				}
				if e != nil {
					a.toastErr(a.t("toast.opFailed"), e)
					a.refreshAutostart()
				} else {
					a.autostart = auto
					a.autostartKnown = true
					a.autostartErr = nil
				}
			}
		}
		if a.autostartErr != nil {
			ui.Text(a.t("settings.startup.autostartReadError", a.lang.ErrorText(a.autostartErr))).Color(a.theme.Danger).Small()
		}
		minOn := a.st.MinimizeOnStartup
		if ui.Switch(&minOn, a.t("settings.startup.minimize")).Changed() {
			a.updateSettings(func(st *model.Settings) { st.MinimizeOnStartup = minOn })
		}
	})
}

func (a *App) browseDir(title string, target *string) {
	path, err := vapp.OpenDirectoryPath(vapp.OpenDirectoryOptions{Title: title, InitialDirectory: *target})
	if err != nil {
		if errors.Is(err, vapp.ErrCanceled) {
			return
		}
		a.toastErr(a.t("toast.opFailed"), err)
		return
	}
	if strings.TrimSpace(path) != "" {
		*target = path
	}
}

func (a *App) pathsCard() {
	a.card(a.t("settings.paths.title"), func() {
		ui.Row().Gap(8).Items(ui.End).Children(func() {
			ui.TextField(&a.wallDraft, a.t("settings.paths.wallpaperDir"), "").Grow(1)
			if ui.Button(a.t("btn.browse")).Label(a.t("btn.browse") + "：" + a.t("settings.paths.wallpaperDir")).Clicked() {
				title := a.t("settings.paths.wallpaperDir")
				// 系统目录选择框是阻塞调用，必须在绘制结束之后打开（见 ui.After）。
				ui.After(func() { a.browseDir(title, &a.wallDraft) })
			}
		})
		ui.Row().Gap(8).Items(ui.End).Children(func() {
			ui.TextField(&a.favDraft, a.t("settings.paths.favoritesDir"), "").Grow(1)
			if ui.Button(a.t("btn.browse")).Label(a.t("btn.browse") + "：" + a.t("settings.paths.favoritesDir")).Clicked() {
				title := a.t("settings.paths.favoritesDir")
				ui.After(func() { a.browseDir(title, &a.favDraft) })
			}
		})
		_, daysOK := parseDays(a.daysDraft)
		ui.TextField(&a.daysDraft, a.t("settings.paths.days"), "").Width(160).Invalid(!daysOK)
		if !daysOK {
			ui.Text(a.t("settings.paths.daysInvalid")).Color(a.theme.Danger).Small()
		}
		if ui.Button(a.t("settings.paths.save")).Primary().Clicked() {
			if days, ok := parseDays(a.daysDraft); ok {
				wall := strings.TrimSpace(a.wallDraft)
				fav := strings.TrimSpace(a.favDraft)
				err := store.EnsureDirWritable(wall)
				if err == nil {
					err = store.EnsureDirWritable(fav)
				}
				if err != nil {
					a.toastErr(a.t("toast.opFailed"), err)
				} else if e := a.ctl.UpdateSettings(func(st *model.Settings) error {
					st.WallpaperDir = wall
					st.FavoritesDir = fav
					st.CacheCleanupDays = days
					return nil
				}); e != nil {
					a.toastErr(a.t("toast.saveFailed"), e)
				} else {
					a.toast(a.t("toast.pathsSaved"), "", ui.ToastSuccess)
				}
			}
		}
	})
}

func (a *App) appearanceCard() {
	a.card(a.t("settings.appearance.title"), func() {
		th := a.st.Theme
		if ui.Choice(&th, []string{model.ThemeSystem, model.ThemeDark, model.ThemeLight}, func(v string) string {
			switch v {
			case model.ThemeSystem:
				return a.t("settings.appearance.themeSystem")
			case model.ThemeLight:
				return a.t("settings.appearance.themeLight")
			default:
				return a.t("settings.appearance.themeDark")
			}
		}).Label(a.t("settings.appearance.theme")).Changed() {
			a.updateSettings(func(st *model.Settings) { st.Theme = th })
		}
		ui.Wrap(a.t("settings.appearance.themeDesc")).Muted().OverflowWrap(ui.OverflowWrapAnywhere)
	})
}

func (a *App) languageCard() {
	a.card(a.t("settings.language.title"), func() {
		lv := a.st.Language
		if ui.Select(&lv, []string{model.LangSystem, model.LangZhCN, model.LangZhTW, model.LangEn}, func(v string) string {
			if v == model.LangSystem {
				return a.t("settings.appearance.langSystem")
			}
			return i18n.LangLabel(i18n.Lang(v))
		}).Label(a.t("settings.appearance.language")).Width(200).Changed() {
			a.updateSettings(func(st *model.Settings) { st.Language = lv })
		}
		ui.Wrap(a.t("settings.language.desc")).Muted().OverflowWrap(ui.OverflowWrapAnywhere)
	})
}

func (a *App) dataCard() {
	a.card(a.t("settings.data.title"), func() {
		ui.Flow().Gap(8).Children(func() {
			if ui.Button(a.t("settings.data.openData")).Clicked() {
				if a.plat != nil {
					if err := a.plat.OpenFolder(a.ctl.DataDir()); err != nil {
						a.toastErr(a.t("toast.opFailed"), err)
					}
				}
			}
			if ui.Button(a.t("settings.data.cleanCache")).Clicked() {
				a.openConfirm(a.t("dlg.cleanCache.title"), a.t("dlg.cleanCache.msg"), a.t("dlg.cleanCache.confirm"), true, func() {
					n, err := a.ctl.CleanCache()
					if err != nil {
						a.toastErr(a.t("toast.opFailed"), err)
					} else {
						a.toast(a.t("toast.cacheCleaned", n), "", ui.ToastSuccess)
					}
				})
			}
			if ui.Button(a.t("settings.data.openLogs")).Clicked() {
				if a.plat != nil {
					if err := a.plat.OpenFolder(a.ctl.LogDir()); err != nil {
						a.toastErr(a.t("toast.opFailed"), err)
					}
				}
			}
			if ui.Button(a.t("settings.data.reset")).Clicked() {
				a.openConfirm(a.t("dlg.reset.title"), a.t("dlg.reset.msg"), a.t("dlg.reset.confirm"), true, func() {
					if err := a.ctl.ResetSettings(); err != nil {
						a.toastErr(a.t("toast.opFailed"), err)
					} else {
						a.toast(a.t("toast.settingsReset"), "", ui.ToastSuccess)
					}
				})
			}
		})
	})
}

func (a *App) aboutCard() {
	a.card(a.t("settings.about.title"), func() {
		ui.Text(a.t("app.name")).Bold()
		ui.Text(a.t("settings.about.version", "v"+a.version)).Muted()
		ui.Row().Gap(8).Items(ui.Center).Children(func() {
			ui.Text(a.t("settings.about.author")).Muted()
			if ui.Button(a.publisher).Link().Icon(icons.Github).Clicked() {
				a.openExternalURL("https://github.com/" + a.publisher)
			}
		})
	})
}
