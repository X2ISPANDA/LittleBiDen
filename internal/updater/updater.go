// Package updater 实现小壁登的自动更新：读取 Ed25519 签名的更新源（viva update feed），
// 下载并校验更新包，安全解压为 payload，再交给 viva update.Install 原地替换程序并重启。
package updater

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/vivaui/viva/update"
)

// DefaultFeedURL 是官方更新源：GitHub Releases 最新正式版附带的签名 feed。
const DefaultFeedURL = "https://github.com/X2ISPANDA/LittleBiDen/releases/latest/download/latest.json"

// PublicKey 是更新源签名公钥（Ed25519，base64 编码的 32 字节）。
// 对应私钥只保存在发布者本机，用于 `viva feed` 生成 latest.json.sig。
const PublicKey = "xBaUz8sznEXgoDpajJ8l5nMoDvPJV2YEkWnobWeGPmI="

// 更新过程的阶段名。
const (
	StageDownload = "download"
	StageExtract  = "extract"
	StageInstall  = "install"
)

// ErrUnsupportedAsset 表示更新源提供的包格式不是本程序支持的类型。
var ErrUnsupportedAsset = errors.New("updater: update archive format is not supported")

// Release 是可供安装的新版本。
type Release struct {
	Version  string
	NotesURL string
	Size     int64
	Asset    update.Asset
}

// Progress 是一次安装过程中的进度事件。
// Stage 为 StageDownload 时 Done/Total 是已下载/总字节数；其余阶段只表示状态。
type Progress struct {
	Stage string
	Done  int64
	Total int64
	Step  string // 安装阶段 viva 报告的步骤名
}

// Service 是界面使用的更新服务；*Manager 是正式实现，测试可注入替身。
type Service interface {
	// Check 检查是否有比当前版本更新的版本；没有更新时返回 (nil, nil)。
	Check(ctx context.Context) (*Release, error)
	// InstallUpdate 下载、校验并安装 rel；替换程序就绪后会调用 quit 让程序退出。
	InstallUpdate(ctx context.Context, rel *Release, quit func(), progress func(Progress)) error
}

// Options 构造 Manager 所需的参数。
type Options struct {
	Current string // 当前版本，如 "0.3.0"
	AppID   string // 更新源里的 app 标识，默认 littleBiden
	FeedURL string // 更新源 latest.json 地址，默认 DefaultFeedURL
	// PublicKeys 是信任的签名公钥；为空时使用内置的 PublicKey。
	PublicKeys  []ed25519.PublicKey
	HTTP        *http.Client // 网络客户端（应带系统代理支持），为空时用默认客户端
	DownloadDir string       // 下载与解压目录，默认临时目录下的 littleBiden-updates
	Args        []string     // 新版本启动时沿用的命令行参数
	// ExecutableName 是更新包根目录里的程序文件名，默认 littleBiden.exe。
	ExecutableName string
	// InstallFn 替换安装实现，测试可注入；为空时使用 update.Install。
	InstallFn func(update.InstallOptions, func()) error
	Logf      func(string, ...any)
}

// Manager 是 Service 的正式实现。
type Manager struct {
	opts    Options
	client  *update.Client
	install func(update.InstallOptions, func()) error
}

// New 校验参数并创建更新管理器。
func New(opts Options) (*Manager, error) {
	if strings.TrimSpace(opts.AppID) == "" {
		opts.AppID = "littleBiden"
	}
	if strings.TrimSpace(opts.FeedURL) == "" {
		opts.FeedURL = DefaultFeedURL
	}
	if strings.TrimSpace(opts.ExecutableName) == "" {
		opts.ExecutableName = "littleBiden.exe"
	}
	if strings.TrimSpace(opts.DownloadDir) == "" {
		opts.DownloadDir = filepath.Join(os.TempDir(), "littleBiden-updates")
	}
	keys := opts.PublicKeys
	if len(keys) == 0 {
		key, err := update.ParsePublicKey(PublicKey)
		if err != nil {
			return nil, fmt.Errorf("updater: parse built-in public key: %w", err)
		}
		keys = []ed25519.PublicKey{key}
	}
	client, err := update.New(update.Config{
		FeedURL:    opts.FeedURL,
		PublicKeys: keys,
		App:        opts.AppID,
		Channel:    "stable",
		Current:    opts.Current,
		HTTP:       opts.HTTP,
		Now:        time.Now,
	})
	if err != nil {
		return nil, fmt.Errorf("updater: %w", err)
	}
	install := opts.InstallFn
	if install == nil {
		install = update.Install
	}
	if opts.Logf == nil {
		opts.Logf = func(string, ...any) {}
	}
	return &Manager{opts: opts, client: client, install: install}, nil
}

// Check 读取签名更新源；没有新版本时返回 (nil, nil)。
func (m *Manager) Check(ctx context.Context) (*Release, error) {
	feed, err := m.client.Check(ctx)
	if err != nil {
		return nil, fmt.Errorf("updater: check: %w", err)
	}
	if feed == nil {
		return nil, nil
	}
	asset, err := selectAsset(feed.Latest, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return nil, err
	}
	return &Release{
		Version:  feed.Latest.Version,
		NotesURL: feed.Latest.NotesURL,
		Size:     asset.Size,
		Asset:    asset,
	}, nil
}

// selectAsset 选择适合当前平台的便携 zip 包；不使用需要 NSIS 安装器的格式。
func selectAsset(rel update.Release, goos, goarch string) (update.Asset, error) {
	for _, asset := range rel.Assets {
		if asset.OS == goos && asset.Arch == goarch && asset.Format == update.FormatZIP {
			return asset, nil
		}
	}
	return update.Asset{}, fmt.Errorf("%w: no zip archive for %s/%s in %s", update.ErrNoAsset, goos, goarch, rel.Version)
}

// InstallUpdate 下载并校验更新包，解压到独立目录后交给 viva 的 payload 安装流程：
// 程序退出后由后台脚本替换当前目录里的文件并重新启动新版本。
func (m *Manager) InstallUpdate(ctx context.Context, rel *Release, quit func(), progress func(Progress)) error {
	if rel == nil {
		return errors.New("updater: no release to install")
	}
	if quit == nil {
		return errors.New("updater: install needs a quit function")
	}
	if runtime.GOOS != "windows" {
		return fmt.Errorf("%w: %s", update.ErrUnsupported, runtime.GOOS)
	}
	if rel.Asset.Format != update.FormatZIP {
		return fmt.Errorf("%w: %s", ErrUnsupportedAsset, rel.Asset.Format)
	}
	report := func(p Progress) {
		if progress != nil {
			progress(p)
		}
	}
	dir := m.opts.DownloadDir
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("updater: create download directory: %w", err)
	}
	report(Progress{Stage: StageDownload, Total: rel.Asset.Size})
	var lastReport time.Time
	archive, err := m.client.Download(ctx, rel.Asset, dir, func(done, total int64) {
		now := time.Now()
		if done < total && !lastReport.IsZero() && now.Sub(lastReport) < 100*time.Millisecond {
			return
		}
		lastReport = now
		report(Progress{Stage: StageDownload, Done: done, Total: total})
	})
	if err != nil {
		return fmt.Errorf("updater: download: %w", err)
	}
	report(Progress{Stage: StageDownload, Done: rel.Asset.Size, Total: rel.Asset.Size})

	report(Progress{Stage: StageExtract})
	if stale, gerr := filepath.Glob(filepath.Join(dir, "payload-*")); gerr == nil {
		for _, p := range stale {
			_ = os.RemoveAll(p)
		}
	}
	payload := filepath.Join(dir, "payload-"+safeVersion(rel.Version))
	if err := os.RemoveAll(payload); err != nil {
		return fmt.Errorf("updater: clean payload directory: %w", err)
	}
	if err := os.MkdirAll(payload, 0o700); err != nil {
		return fmt.Errorf("updater: create payload directory: %w", err)
	}
	if err := extractZip(archive, payload); err != nil {
		_ = os.RemoveAll(payload)
		return fmt.Errorf("updater: extract: %w", err)
	}
	exePath := filepath.Join(payload, m.opts.ExecutableName)
	if info, statErr := os.Stat(exePath); statErr != nil || info.IsDir() {
		_ = os.RemoveAll(payload)
		return fmt.Errorf("%w: archive does not contain %s", update.ErrManifest, m.opts.ExecutableName)
	}

	report(Progress{Stage: StageInstall})
	installOpts := update.InstallOptions{
		Payload: payload,
		Asset:   rel.Asset,
		Version: rel.Version,
		App:     m.opts.AppID,
		Args:    append([]string(nil), m.opts.Args...),
		Progress: func(step string) {
			report(Progress{Stage: StageInstall, Step: step})
		},
	}
	if err := m.install(installOpts, quit); err != nil {
		_ = os.RemoveAll(payload)
		return fmt.Errorf("updater: install: %w", err)
	}
	// 安装成功时 quit 已被调用，viva 已把 payload 复制到自己的临时目录；
	// 清掉本次下载的安装包与解压目录，避免在数据目录里长期堆积。
	_ = os.RemoveAll(payload)
	_ = os.Remove(archive)
	return nil
}

// safeVersion 把版本号变成安全的目录名片段（只保留字母、数字、点、横线和下划线）。
func safeVersion(v string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(v) {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "update"
	}
	return b.String()
}
