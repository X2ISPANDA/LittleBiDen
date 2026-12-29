package appui

import (
	"errors"
	"sort"
	"strconv"
	"strings"

	"github.com/X2ISPANDA/LittleBiDen/internal/model"
	"github.com/X2ISPANDA/LittleBiDen/internal/pack"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// card 创建一个带标题的卡片容器。
func (a *App) card(title string, body func()) {
	ui.Column().
		FillWidth().
		Gap(10).
		Pad(16).
		Background(a.theme.Card).
		Border(1, a.theme.Border).
		Radius(10).
		Children(func() {
			if title != "" {
				ui.Text(title).FontSize(16).Bold()
			}
			body()
		})
}

func (a *App) toast(title, desc string, kind ui.ToastKind) {
	a.toaster.Show(title, desc, kind)
}

func (a *App) toastErr(title string, err error) {
	if err == nil {
		return
	}
	a.toast(title, a.lang.ErrorText(err), ui.ToastError)
}

// openExternalURL 在系统默认浏览器中打开外部链接，失败时弹出提示并记录日志。
func (a *App) openExternalURL(target string) {
	if target == "" || a.openURL == nil {
		return
	}
	if err := a.openURL(target); err != nil {
		a.logf("open url %s: %v", target, err)
		a.toastErr(a.t("toast.opFailed"), err)
	}
}

// updateSettings 修改并保存设置，失败时提示"保存失败"。
func (a *App) updateSettings(mutate func(*model.Settings)) {
	if a.ctl == nil {
		return
	}
	if err := a.ctl.UpdateSettings(func(st *model.Settings) error {
		mutate(st)
		return nil
	}); err != nil {
		a.toastErr(a.t("toast.saveFailed"), err)
	}
}

// 动态文案 key 的构造函数（避免在源码中出现不完整的字面量 key）。
func intervalKey(v string) string     { return "interval." + v }
func methodKey(m model.Method) string { return "method." + string(m) }
func stageKey(stage string) string    { return "stage." + stage }
func notifyKey(v string) string       { return "notify." + v }
func modeKey(v string) string         { return "home.mode." + v }

// truncateRunes 按字符截断文本，超出时追加省略号。
func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

// errorCode 提取错误中的语言无关错误码；没有时返回空字符串。
func errorCode(err error) string {
	var ce *model.CodedError
	if errors.As(err, &ce) && ce != nil {
		return ce.Code
	}
	var ec model.ErrorCoder
	if errors.As(err, &ec) && ec != nil {
		return ec.Code()
	}
	return ""
}

func strArgsToAny(args []string) []any {
	out := make([]any, len(args))
	for i, s := range args {
		out[i] = s
	}
	return out
}

func (a *App) folderLabel(folder string) string {
	if folder == "" {
		return a.t("dlg.addFav.root")
	}
	return folder
}

func parentFolder(p string) string {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[:i]
	}
	return ""
}

func folderBase(p string) string {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

func folderSegments(p string) []string {
	if p == "" {
		return nil
	}
	return strings.Split(p, "/")
}

// directSubfolders 返回 dir 下的直接子文件夹（完整相对路径，已排序去重）。
func directSubfolders(folders map[string][]model.Favorite, dir string) []string {
	seen := map[string]bool{}
	out := []string{}
	prefix := ""
	if dir != "" {
		prefix = dir + "/"
	}
	for p := range folders {
		if dir == "" {
			if p == "" {
				continue
			}
		} else if !strings.HasPrefix(p, prefix) {
			continue
		}
		rest := strings.TrimPrefix(p, prefix)
		if rest == "" {
			continue
		}
		name, _, _ := strings.Cut(rest, "/")
		full := prefix + name
		if !seen[full] {
			seen[full] = true
			out = append(out, full)
		}
	}
	sort.Strings(out)
	return out
}

func sortedFolderPaths(folders map[string][]model.Favorite) []string {
	out := make([]string, 0, len(folders))
	for p := range folders {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// favCountIn 统计文件夹（含子文件夹）中的收藏数量。
func (a *App) favCountIn(folder string) int {
	n := 0
	prefix := folder + "/"
	for p, items := range a.favs.Folders {
		if p == folder || strings.HasPrefix(p, prefix) {
			n += len(items)
		}
	}
	return n
}

// parseDays 解析缓存保留天数：正整数且不超过 36500。
func parseDays(s string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n <= 0 || n > 36500 {
		return 0, false
	}
	return n, true
}

// deliverPost 把 fn 投递到窗口线程；没有 Delivery 时直接执行并请求重绘。
// 有 Delivery 时投递本身会唤起重绘；投递失败（队列已满或窗口循环已结束）时
// 丢弃并记录日志。
func (a *App) deliverPost(fn func()) {
	if fn == nil {
		return
	}
	if a.deliver == nil {
		fn()
		a.requestRedraw()
		return
	}
	if !a.deliver.Post(fn) {
		a.logf("ui update dropped: delivery is not accepting updates")
	}
}

// fitPreview 按位图宽高比把预览缩进 maxW×maxH 的范围内（不放大）。
func fitPreview(bmp *gfx.Bitmap, maxW, maxH float32) (float32, float32) {
	if bmp == nil || bmp.Width <= 0 || bmp.Height <= 0 {
		return maxW, maxH
	}
	w := float32(bmp.Width)
	h := float32(bmp.Height)
	scale := float32(1)
	if w > maxW {
		scale = maxW / w
	}
	if h*scale > maxH {
		scale = maxH / h
	}
	return w * scale, h * scale
}

func (a *App) hasOfficialSub() bool {
	for _, s := range a.subs {
		if s.RawURL == pack.OfficialRawURL {
			return true
		}
	}
	return false
}

// groupNames 返回当前源列表中出现的分组名（去重排序）。
func (a *App) groupNames() []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range a.sources {
		g := s.Group
		if g == "" {
			g = model.DefaultGroup
		}
		if !seen[g] {
			seen[g] = true
			out = append(out, g)
		}
	}
	sort.Strings(out)
	return out
}
