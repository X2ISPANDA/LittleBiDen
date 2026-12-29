package appui

import (
	"strings"

	"github.com/vivaui/viva/ui"
)

type addFavDialog struct {
	open   bool
	folder string
}

type newFolderDialog struct {
	open   bool
	parent string
	name   string
	err    error
	forFav bool
}

// openAddFav 打开"加入收藏"对话框（选择目标文件夹）。
func (a *App) openAddFav() {
	if a.ctl == nil {
		return
	}
	a.dlg.addFav = addFavDialog{open: true}
}

func (a *App) addFavModal() {
	d := &a.dlg.addFav
	choices := append([]string{""}, sortedFolderPaths(a.favs.Folders)...)
	ui.Modal(&d.open, a.t("dlg.addFav.title"), ui.ModalSpec{Width: 440}, func() {
		ui.Select(&d.folder, choices, func(p string) string {
			if p == "" {
				return a.t("dlg.addFav.root")
			}
			return p
		}).Label(a.t("dlg.addFav.folder")).Width(300)
		if ui.Button(a.t("dlg.addFav.newFolder")).Small().Clicked() {
			a.openNewFolder("", true)
		}
	}, func() {
		if ui.Button(a.t("btn.cancel")).Outline().Clicked() {
			d.open = false
		}
		if ui.Button(a.t("dlg.addFav.confirm")).Primary().Clicked() {
			folder := d.folder
			if _, err := a.ctl.AddFavoriteFromCurrent(folder); err != nil {
				a.toastErr(a.t("toast.opFailed"), err)
			} else {
				d.open = false
				a.toast(a.t("toast.favAdded", a.folderLabel(folder)), "", ui.ToastSuccess)
			}
		}
	})
}

// openNewFolder 打开"新建文件夹"对话框；forFav 为真时从"加入收藏"进入，取消或完成后回到该对话框。
func (a *App) openNewFolder(parent string, forFav bool) {
	a.dlg.newFolder = newFolderDialog{open: true, parent: parent, forFav: forFav}
	if forFav {
		a.dlg.addFav.open = false
	}
}

// createFolder 按对话框当前输入创建收藏文件夹。
func (a *App) createFolder() {
	d := &a.dlg.newFolder
	full, err := a.ctl.CreateFavoriteFolder(d.parent, strings.TrimSpace(d.name))
	if err != nil {
		d.err = err
		return
	}
	forFav := d.forFav
	d.open = false
	d.parent = ""
	d.name = ""
	d.err = nil
	d.forFav = false
	a.toast(a.t("toast.folderCreated", full), "", ui.ToastSuccess)
	if forFav {
		a.dlg.addFav.folder = full
		a.dlg.addFav.open = true
	}
}

func (a *App) newFolderModal() {
	d := &a.dlg.newFolder
	ui.Modal(&d.open, a.t("dlg.newFolder.title"), ui.ModalSpec{Width: 420}, func() {
		if ui.TextField(&d.name, a.t("dlg.newFolder.name"), a.t("dlg.newFolder.placeholder")).AutoFocus().Submitted() {
			a.createFolder()
		}
		if d.err != nil {
			ui.Text(a.lang.ErrorText(d.err)).Color(a.theme.Danger)
		}
	}, func() {
		if ui.Button(a.t("btn.cancel")).Outline().Clicked() {
			forFav := d.forFav
			d.open = false
			d.parent = ""
			d.name = ""
			d.err = nil
			d.forFav = false
			if forFav {
				a.dlg.addFav.open = true
			}
		}
		if ui.Button(a.t("dlg.newFolder.create")).Primary().Clicked() {
			a.createFolder()
		}
	})
}
