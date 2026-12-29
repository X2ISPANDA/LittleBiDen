package appui

import (
	"os"
	"path/filepath"

	"github.com/X2ISPANDA/LittleBiDen/internal/imagex"
	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// favoritesTab 是收藏页：顶部是路径与文件夹操作，中间是收藏舞台（预览 + 信息），
// 下方是文件夹与收藏的卡片网格。
func (a *App) favoritesTab() {
	ui.Column().Fill().Gap(14).Children(func() {
		a.favToolbar()
		a.favStage()
		a.favGrid()
	})
}

// navFolder 切换当前浏览的收藏文件夹并清空选择与预览。
func (a *App) navFolder(full string) {
	a.fav.curFolder = full
	a.fav.selectedFolder = ""
	a.fav.selectedItems = map[string]bool{}
	a.fav.previewFile = ""
	a.fav.previewBmp = nil
	a.fav.previewMiss = false
	a.fav.previewKey = ""
}

// favToolbar 是收藏页顶部的面包屑与文件夹操作行。
func (a *App) favToolbar() {
	ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Flow().Gap(4).Items(ui.Center).Children(func() {
			if ui.Button(a.t("fav.breadcrumbRoot")).Link().Clicked() {
				a.navFolder("")
			}
			prefix := ""
			for _, seg := range folderSegments(a.fav.curFolder) {
				if prefix == "" {
					prefix = seg
				} else {
					prefix = prefix + "/" + seg
				}
				ui.Text("/").Muted()
				ui.Key("crumb:" + prefix)
				if ui.Button(seg).Link().Clicked() {
					a.navFolder(prefix)
				}
			}
		})
		ui.Spacer()
		if ui.Button(a.t("fav.back")).Disabled(a.fav.curFolder == "").Clicked() {
			a.navFolder(parentFolder(a.fav.curFolder))
		}
		if ui.Button(a.t("fav.newFolder")).Clicked() {
			a.openNewFolder(a.fav.curFolder, false)
		}
		delFolder := a.fav.selectedFolder
		if ui.Button(a.t("fav.deleteFolder")).Disabled(delFolder == "").Clicked() {
			if delFolder != "" {
				base := folderBase(delFolder)
				cnt := a.favCountIn(delFolder)
				a.openConfirm(a.t("dlg.delFolder.title"), a.t("dlg.delFolder.msg", base, cnt), a.t("btn.delete"), true, func() {
					if err := a.ctl.DeleteFavoriteFolder(delFolder); err != nil {
						a.toastErr(a.t("toast.opFailed"), err)
					} else {
						a.fav.selectedFolder = ""
					}
				})
			}
		}
	})
}

// favStage 是收藏舞台：左侧预览框，右侧名称、添加时间、位置与来源。
func (a *App) favStage() {
	ui.Column().
		FillWidth().
		Height(248).
		Background(a.theme.Card).
		Border(1, a.theme.Border).
		Radius(12).
		Items(ui.Center).
		Justify(ui.Center).
		Children(func() {
			f := &a.fav
			if f.previewFile == "" {
				ui.Text(a.t("fav.preview.empty")).Muted()
				return
			}
			found := false
			var item model.Favorite
			for _, it := range a.favItems() {
				if it.File == f.previewFile {
					item = it
					found = true
					break
				}
			}
			if !found {
				ui.Text(a.t("fav.preview.empty")).Muted()
				return
			}
			ui.Row().FillWidth().FillHeight().Gap(18).Pad(16).Items(ui.Center).Children(func() {
				ui.Column().
					Width(340).
					Height(216).
					Background(a.theme.Background).
					Border(1, a.theme.Border).
					Radius(10).
					Items(ui.Center).
					Justify(ui.Center).
					Clip().
					Children(func() {
						if f.previewMiss {
							ui.Column().Gap(8).Items(ui.Center).Children(func() {
								ui.Text(a.t("fav.missing")).Color(a.theme.Danger).Bold()
								ui.Text(a.t("fav.missingHint")).Muted()
								if ui.Button(a.t("fav.removeRecord")).Clicked() {
									folder := a.fav.curFolder
									file := f.previewFile
									if err := a.ctl.RemoveFavorites(folder, []string{file}); err != nil {
										a.toastErr(a.t("toast.opFailed"), err)
									}
								}
							})
						} else if f.previewBmp != nil {
							w, h := fitPreview(f.previewBmp, 324, 200)
							ui.Image(*f.previewBmp).Width(w).Height(h).Radius(6).Clip()
						}
					})
				ui.Column().Grow(1).Gap(8).Children(func() {
					a.infoRow(a.t("fav.info.name"), item.Name)
					a.infoRow(a.t("fav.info.added"), item.Added)
					a.infoRow(a.t("fav.info.location"), a.folderLabel(a.fav.curFolder))
					a.infoRow(a.t("fav.info.source"), item.Source)
				})
			})
		})
}

// favGrid 是收藏页的卡片网格：子文件夹在前，收藏项在后；没有内容时给出空状态。
func (a *App) favGrid() {
	ui.Scroll().Grow(1).Scrollbars().Children(func() {
		ui.Column().FillWidth().Gap(10).Children(func() {
			if len(a.favs.Root) == 0 && len(a.favs.Folders) == 0 {
				ui.Column().FillWidth().Pad(24).Gap(8).Items(ui.Center).Children(func() {
					ui.Text(a.t("fav.empty")).Bold()
					ui.Text(a.t("fav.emptyHint")).Muted()
				})
				return
			}
			dirs := directSubfolders(a.favs.Folders, a.fav.curFolder)
			items := a.favItems()
			if len(dirs) == 0 && len(items) == 0 {
				ui.Text(a.t("fav.folderEmpty")).Muted()
				return
			}
			ui.Grid(200).FillWidth().Gap(10).Children(func() {
				for _, full := range dirs {
					a.folderCard(full)
				}
				for _, f := range items {
					a.favCard(f)
				}
			})
		})
	})
}

// folderCard 是网格里的文件夹卡片：单击选中，双击进入，右键可删除。
func (a *App) folderCard(full string) {
	base := folderBase(full)
	sel := a.fav.selectedFolder == full
	bg := a.theme.Card
	border := a.theme.Border
	if sel {
		bg = a.theme.Secondary
		border = a.theme.Primary
	}
	ui.Key("dir:" + full)
	card := ui.Column().
		FillWidth().
		Height(62).
		Pad(10).
		Radius(10).
		Background(bg).
		Border(1, border).
		HitWith(ui.ID(), base, gfx.HitOptions{Selected: sel})
	card.Children(func() {
		ui.Row().FillWidth().FillHeight().Items(ui.Center).Gap(6).Children(func() {
			ui.Text("📁 " + base).Bold().Ellipsis()
		})
	})
	if card.DoubleClicked() {
		a.navFolder(full)
	} else if card.Clicked() {
		a.fav.selectedFolder = full
		a.fav.selectedItems = map[string]bool{}
	}
	ui.ContextMenu(card, func(m *ui.MenuItems) {
		if m.Item(a.t("fav.ctx.deleteFolder")).Destructive().Clicked() {
			cnt := a.favCountIn(full)
			a.openConfirm(a.t("dlg.delFolder.title"), a.t("dlg.delFolder.msg", base, cnt), a.t("btn.delete"), true, func() {
				if err := a.ctl.DeleteFavoriteFolder(full); err != nil {
					a.toastErr(a.t("toast.opFailed"), err)
				} else {
					a.fav.selectedFolder = ""
				}
			})
		}
	})
}

// favCard 是网格里的收藏卡片：单击预览，右键可设为壁纸或删除。
func (a *App) favCard(f model.Favorite) {
	sel := a.fav.selectedItems[f.File] || a.fav.previewFile == f.File
	bg := a.theme.Card
	border := a.theme.Border
	if sel {
		bg = a.theme.Secondary
		border = a.theme.Primary
	}
	ui.Key("file:" + f.File)
	card := ui.Column().
		FillWidth().
		Height(62).
		Pad(10).
		Radius(10).
		Background(bg).
		Border(1, border).
		HitWith(ui.ID(), f.Name, gfx.HitOptions{Selected: sel})
	card.Children(func() {
		ui.Row().FillWidth().FillHeight().Items(ui.Center).Gap(6).Children(func() {
			ui.Text(f.Name).Ellipsis()
		})
	})
	if card.Clicked() {
		a.selectFavFile(f)
	}
	ui.ContextMenu(card, func(m *ui.MenuItems) {
		if m.Item(a.t("fav.ctx.setWallpaper")).Clicked() {
			folder := a.fav.curFolder
			if err := a.ctl.SetFavoriteAsWallpaper(folder, f.File); err != nil {
				a.toastErr(a.t("toast.opFailed"), err)
			} else {
				a.toast(a.t("toast.favWallpaperSet"), "", ui.ToastSuccess)
			}
		}
		m.Separator()
		if m.Item(a.t("fav.ctx.delete")).Destructive().Clicked() {
			a.requestDeleteFavorites([]string{f.File})
		}
	})
}

func (a *App) selectFavFile(f model.Favorite) {
	a.fav.selectedItems = map[string]bool{f.File: true}
	a.fav.selectedFolder = ""
	a.fav.previewFile = f.File
	a.ensureFavPreview()
}

// ensureFavPreview 按需读取并解码当前预览的收藏文件。
func (a *App) ensureFavPreview() {
	f := &a.fav
	if f.previewFile == "" {
		f.previewBmp = nil
		f.previewMiss = false
		f.previewKey = ""
		return
	}
	key := f.curFolder + "\x00" + f.previewFile
	if f.previewKey == key {
		return
	}
	f.previewKey = key
	found := false
	var item model.Favorite
	for _, it := range a.favItems() {
		if it.File == f.previewFile {
			item = it
			found = true
			break
		}
	}
	if !found {
		f.previewBmp = nil
		f.previewMiss = true
		return
	}
	base := ""
	if a.ctl != nil {
		base = model.FavoritesDir(a.st, a.ctl.DataDir())
	}
	abs := filepath.Join(base, filepath.FromSlash(item.File))
	data, err := os.ReadFile(abs)
	if err == nil {
		if bmp, terr := imagex.Thumbnail(data, imagex.DefaultMaxEdge); terr == nil {
			f.previewBmp = bmp
			f.previewMiss = false
			return
		}
	}
	f.previewBmp = nil
	f.previewMiss = true
}

// requestDeleteFavorites 确认后删除收藏记录（含副本文件）。
func (a *App) requestDeleteFavorites(files []string) {
	if len(files) == 0 {
		return
	}
	folder := a.fav.curFolder
	var msg string
	if len(files) == 1 {
		name := files[0]
		for _, it := range a.favItems() {
			if it.File == files[0] {
				name = it.Name
				break
			}
		}
		msg = a.t("dlg.delFav.msgOne", name)
	} else {
		msg = a.t("dlg.delFav.msgMany", len(files))
	}
	list := append([]string(nil), files...)
	a.openConfirm(a.t("dlg.delFav.title"), msg, a.t("btn.delete"), true, func() {
		if err := a.ctl.RemoveFavorites(folder, list); err != nil {
			a.toastErr(a.t("toast.opFailed"), err)
		}
	})
}

func (a *App) infoRow(label, value string) {
	if value == "" {
		value = "-"
	}
	ui.Row().FillWidth().Gap(8).Children(func() {
		ui.Text(label).Muted().Width(120)
		ui.Text(value).Ellipsis()
	})
}
