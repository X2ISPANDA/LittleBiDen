package updater

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vivaui/viva/update"
)

func makeZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, content := range files {
		hdr := &zip.FileHeader{Name: name, Method: zip.Deflate}
		hdr.SetMode(0o644)
		f, err := w.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := f.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

type feedServer struct {
	srv      *httptest.Server
	mu       sync.Mutex
	feedJSON []byte
	sig      string
	zipBytes []byte
	zipPath  string
}

func newFeedServer(t *testing.T, key ed25519.PrivateKey, makeFeed func(baseURL string) update.Feed, zipBytes []byte) *feedServer {
	t.Helper()
	fs := &feedServer{zipBytes: zipBytes, zipPath: "/littleBiden-0.9.0-windows-amd64.zip"}
	fs.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fs.mu.Lock()
		body := fs.feedJSON
		sig := fs.sig
		zipData := fs.zipBytes
		fs.mu.Unlock()
		switch {
		case r.URL.Path == "/latest.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(body)
		case r.URL.Path == "/latest.json.sig":
			_, _ = w.Write([]byte(sig))
		case strings.HasPrefix(r.URL.Path, "/littleBiden-"):
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(zipData)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(fs.srv.Close)
	fs.setFeed(t, key, makeFeed(fs.srv.URL))
	return fs
}

func (fs *feedServer) setFeed(t *testing.T, key ed25519.PrivateKey, feed update.Feed) {
	t.Helper()
	body, err := json.Marshal(feed)
	if err != nil {
		t.Fatalf("marshal feed: %v", err)
	}
	sig, err := update.Sign(body, key)
	if err != nil {
		t.Fatalf("sign feed: %v", err)
	}
	fs.mu.Lock()
	fs.feedJSON = body
	fs.sig = sig
	fs.mu.Unlock()
}

func newTestKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	return pub, priv
}

func testFeed(baseURL string, version string, assets []update.Asset) update.Feed {
	return update.Feed{
		Schema:  update.SchemaVersion,
		App:     "littleBiden",
		Channel: "stable",
		Latest: update.Release{
			Version:  version,
			Date:     time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC),
			NotesURL: baseURL + "/notes",
			Assets:   assets,
		},
	}
}

func TestCheckFindsNewerRelease(t *testing.T) {
	pub, priv := newTestKey(t)
	zipBytes := makeZip(t, map[string]string{"littleBiden.exe": "new-binary"})
	var fs *feedServer
	fs = newFeedServer(t, priv, func(base string) update.Feed {
		return testFeed(base, "0.9.0", []update.Asset{{
			OS: runtime.GOOS, Arch: runtime.GOARCH, Format: update.FormatZIP,
			URL: base + "/littleBiden-0.9.0-windows-amd64.zip", Size: int64(len(zipBytes)), SHA256: sha256Hex(zipBytes),
		}})
	}, zipBytes)
	m, err := New(Options{Current: "0.3.0", FeedURL: fs.srv.URL + "/latest.json", PublicKeys: []ed25519.PublicKey{pub}, HTTP: fs.srv.Client(), DownloadDir: t.TempDir()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	rel, err := m.Check(context.Background())
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if rel == nil || rel.Version != "0.9.0" || rel.Size != int64(len(zipBytes)) || rel.NotesURL != fs.srv.URL+"/notes" {
		t.Fatalf("unexpected release: %+v", rel)
	}
	if rel.Asset.Format != update.FormatZIP || rel.Asset.URL != fs.srv.URL+"/littleBiden-0.9.0-windows-amd64.zip" {
		t.Fatalf("unexpected asset: %+v", rel.Asset)
	}
}

func TestCheckUpToDateReturnsNil(t *testing.T) {
	pub, priv := newTestKey(t)
	zipBytes := makeZip(t, map[string]string{"littleBiden.exe": "x"})
	var fs *feedServer
	fs = newFeedServer(t, priv, func(base string) update.Feed {
		return testFeed(base, "0.3.0", []update.Asset{{
			OS: runtime.GOOS, Arch: runtime.GOARCH, Format: update.FormatZIP,
			URL: base + "/a.zip", Size: int64(len(zipBytes)), SHA256: sha256Hex(zipBytes),
		}})
	}, zipBytes)
	m, err := New(Options{Current: "0.3.0", FeedURL: fs.srv.URL + "/latest.json", PublicKeys: []ed25519.PublicKey{pub}, HTTP: fs.srv.Client(), DownloadDir: t.TempDir()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	rel, err := m.Check(context.Background())
	if err != nil || rel != nil {
		t.Fatalf("Check = (%+v, %v), want (nil, nil)", rel, err)
	}
}

func TestCheckRejectsBadSignatureAndWrongAppAndMissingZip(t *testing.T) {
	pub, priv := newTestKey(t)
	otherPub, _ := newTestKey(t)
	zipBytes := makeZip(t, map[string]string{"littleBiden.exe": "x"})
	var fs *feedServer
	fs = newFeedServer(t, priv, func(base string) update.Feed {
		return testFeed(base, "0.9.0", []update.Asset{{
			OS: runtime.GOOS, Arch: runtime.GOARCH, Format: update.FormatZIP,
			URL: base + "/a.zip", Size: int64(len(zipBytes)), SHA256: sha256Hex(zipBytes),
		}})
	}, zipBytes)
	// 签名不匹配（用另一把公钥验证）
	m, err := New(Options{Current: "0.3.0", FeedURL: fs.srv.URL + "/latest.json", PublicKeys: []ed25519.PublicKey{otherPub}, HTTP: fs.srv.Client(), DownloadDir: t.TempDir()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := m.Check(context.Background()); !errors.Is(err, update.ErrSignature) {
		t.Fatalf("bad key Check err = %v, want ErrSignature", err)
	}
	// 更新源签名正确但 app 不符
	badApp := fs
	badApp.setFeed(t, priv, update.Feed{
		Schema: 1, App: "someoneElse", Channel: "stable",
		Latest: update.Release{Version: "0.9.0", Date: time.Now().UTC(), Assets: []update.Asset{{
			OS: runtime.GOOS, Arch: runtime.GOARCH, Format: update.FormatZIP,
			URL: fs.srv.URL + "/a.zip", Size: int64(len(zipBytes)), SHA256: sha256Hex(zipBytes),
		}}},
	})
	m2, err := New(Options{Current: "0.3.0", FeedURL: badApp.srv.URL + "/latest.json", PublicKeys: []ed25519.PublicKey{pub}, HTTP: badApp.srv.Client(), DownloadDir: t.TempDir()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := m2.Check(context.Background()); !errors.Is(err, update.ErrManifest) {
		t.Fatalf("wrong app Check err = %v, want ErrManifest", err)
	}
	// 只有 NSIS 包：没有可用的 zip
	nsis := fs
	nsis.setFeed(t, priv, testFeed(fs.srv.URL, "0.9.0", []update.Asset{{
		OS: runtime.GOOS, Arch: runtime.GOARCH, Format: update.FormatNSIS,
		URL: fs.srv.URL + "/a.exe", Size: 10, SHA256: sha256Hex([]byte("0123456789")),
	}}))
	if _, err := m2.Check(context.Background()); !errors.Is(err, update.ErrNoAsset) {
		t.Fatalf("nsis-only Check err = %v, want ErrNoAsset", err)
	}
}

func TestInstallUpdateDownloadsExtractsAndHandsPayloadToInstall(t *testing.T) {
	pub, priv := newTestKey(t)
	zipBytes := makeZip(t, map[string]string{
		"littleBiden.exe": "new-binary",
		"data/readme.txt": "hello",
	})
	var fs *feedServer
	fs = newFeedServer(t, priv, func(base string) update.Feed {
		return testFeed(base, "0.9.0", []update.Asset{{
			OS: runtime.GOOS, Arch: runtime.GOARCH, Format: update.FormatZIP,
			URL: base + "/littleBiden-0.9.0-windows-amd64.zip", Size: int64(len(zipBytes)), SHA256: sha256Hex(zipBytes),
		}})
	}, zipBytes)
	dir := filepath.Join(t.TempDir(), "updates")
	var gotOpts update.InstallOptions
	quitCalls := 0
	m, err := New(Options{
		Current: "0.3.0", FeedURL: fs.srv.URL + "/latest.json", PublicKeys: []ed25519.PublicKey{pub},
		HTTP: fs.srv.Client(), DownloadDir: dir, Args: []string{"--minimize", "--data-dir", `C:\data`},
		InstallFn: func(opts update.InstallOptions, quit func()) error {
			gotOpts = opts
			data, err := os.ReadFile(filepath.Join(opts.Payload, "littleBiden.exe"))
			if err != nil {
				return err
			}
			if string(data) != "new-binary" {
				return errors.New("wrong payload exe content")
			}
			if _, err := os.Stat(filepath.Join(opts.Payload, "data", "readme.txt")); err != nil {
				return err
			}
			quit()
			quitCalls++
			return nil
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	rel, err := m.Check(context.Background())
	if err != nil || rel == nil {
		t.Fatalf("Check = (%+v, %v)", rel, err)
	}
	var stages []string
	var maxDone int64
	err = m.InstallUpdate(context.Background(), rel, func() {}, func(p Progress) {
		if len(stages) == 0 || stages[len(stages)-1] != p.Stage {
			stages = append(stages, p.Stage)
		}
		if p.Stage == StageDownload && p.Done > maxDone {
			maxDone = p.Done
		}
	})
	if err != nil {
		t.Fatalf("InstallUpdate: %v", err)
	}
	if quitCalls != 1 {
		t.Fatalf("quit calls = %d, want 1", quitCalls)
	}
	if strings.Join(stages, ",") != "download,extract,install" {
		t.Fatalf("progress stages = %v", stages)
	}
	if maxDone != int64(len(zipBytes)) {
		t.Fatalf("download max done = %d, want %d", maxDone, len(zipBytes))
	}
	if gotOpts.Version != "0.9.0" || gotOpts.Asset.SHA256 != sha256Hex(zipBytes) || gotOpts.App != "littleBiden" {
		t.Fatalf("install options = %+v", gotOpts)
	}
	if strings.Join(gotOpts.Args, "|") != "--minimize|--data-dir|C:\\data" {
		t.Fatalf("args = %v", gotOpts.Args)
	}
	if gotOpts.Artifact != "" {
		t.Fatalf("Artifact should be empty for payload install: %+v", gotOpts)
	}
	// 成功安装后清理下载目录（安装包与 payload 都不留下）。
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read download dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("download dir not cleaned: %v", entries)
	}
}

func TestInstallUpdateRefusesZipSlip(t *testing.T) {
	pub, priv := newTestKey(t)
	zipBytes := makeZip(t, map[string]string{
		"littleBiden.exe": "new-binary",
		"../evil.txt":     "evil",
	})
	var fs *feedServer
	fs = newFeedServer(t, priv, func(base string) update.Feed {
		return testFeed(base, "0.9.0", []update.Asset{{
			OS: runtime.GOOS, Arch: runtime.GOARCH, Format: update.FormatZIP,
			URL: base + "/littleBiden-0.9.0-windows-amd64.zip", Size: int64(len(zipBytes)), SHA256: sha256Hex(zipBytes),
		}})
	}, zipBytes)
	root := t.TempDir()
	dir := filepath.Join(root, "updates")
	installCalled := false
	m, err := New(Options{
		Current: "0.3.0", FeedURL: fs.srv.URL + "/latest.json", PublicKeys: []ed25519.PublicKey{pub},
		HTTP: fs.srv.Client(), DownloadDir: dir,
		InstallFn: func(update.InstallOptions, func()) error { installCalled = true; return nil },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	rel, err := m.Check(context.Background())
	if err != nil || rel == nil {
		t.Fatalf("Check = (%+v, %v)", rel, err)
	}
	err = m.InstallUpdate(context.Background(), rel, func() {}, nil)
	if !errors.Is(err, update.ErrUnsafeArchive) {
		t.Fatalf("InstallUpdate err = %v, want ErrUnsafeArchive", err)
	}
	if installCalled {
		t.Fatal("InstallFn must not be called for an unsafe archive")
	}
	if _, statErr := os.Stat(filepath.Join(root, "evil.txt")); !os.IsNotExist(statErr) {
		t.Fatalf("zip slip wrote outside payload: %v", statErr)
	}
	if matches, _ := filepath.Glob(filepath.Join(dir, "payload-*")); len(matches) != 0 {
		t.Fatalf("payload dir not cleaned: %v", matches)
	}
}

func TestInstallUpdateRequiresExecutableAndKeepsArchiveOnInstallFailure(t *testing.T) {
	pub, priv := newTestKey(t)
	zipBytes := makeZip(t, map[string]string{"other.txt": "no exe here"})
	var fs *feedServer
	fs = newFeedServer(t, priv, func(base string) update.Feed {
		return testFeed(base, "0.9.0", []update.Asset{{
			OS: runtime.GOOS, Arch: runtime.GOARCH, Format: update.FormatZIP,
			URL: base + "/littleBiden-0.9.0-windows-amd64.zip", Size: int64(len(zipBytes)), SHA256: sha256Hex(zipBytes),
		}})
	}, zipBytes)
	dir := t.TempDir()
	m, err := New(Options{
		Current: "0.3.0", FeedURL: fs.srv.URL + "/latest.json", PublicKeys: []ed25519.PublicKey{pub},
		HTTP: fs.srv.Client(), DownloadDir: dir,
		InstallFn: func(update.InstallOptions, func()) error { return nil },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	rel, err := m.Check(context.Background())
	if err != nil || rel == nil {
		t.Fatalf("Check = (%+v, %v)", rel, err)
	}
	if err := m.InstallUpdate(context.Background(), rel, func() {}, nil); !errors.Is(err, update.ErrManifest) {
		t.Fatalf("missing exe err = %v, want ErrManifest", err)
	}

	// 安装失败（目录不可写）：保留已校验的安装包以便重试，清理 payload，包装为 ErrNotWritable。
	zipBytes2 := makeZip(t, map[string]string{"littleBiden.exe": "new-binary"})
	fs.zipBytes = zipBytes2
	fs.setFeed(t, priv, testFeed(fs.srv.URL, "0.9.1", []update.Asset{{
		OS: runtime.GOOS, Arch: runtime.GOARCH, Format: update.FormatZIP,
		URL: fs.srv.URL + "/littleBiden-0.9.1-windows-amd64.zip", Size: int64(len(zipBytes2)), SHA256: sha256Hex(zipBytes2),
	}}))
	rel, err = m.Check(context.Background())
	if err != nil || rel == nil {
		t.Fatalf("Check second = (%+v, %v)", rel, err)
	}
	m.install = func(update.InstallOptions, func()) error {
		return errors.Join(update.ErrNotWritable, errors.New("access denied"))
	}
	quitCalls := 0
	err = m.InstallUpdate(context.Background(), rel, func() { quitCalls++ }, nil)
	if !errors.Is(err, update.ErrNotWritable) {
		t.Fatalf("install failure err = %v, want ErrNotWritable", err)
	}
	if quitCalls != 0 {
		t.Fatalf("quit called on failed install")
	}
	if matches, _ := filepath.Glob(filepath.Join(dir, "payload-*")); len(matches) != 0 {
		t.Fatalf("payload dir not cleaned after failure: %v", matches)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "littleBiden-0.9.1-windows-amd64.zip")); statErr != nil {
		t.Fatalf("verified archive should be kept for retry: %v", statErr)
	}
}

func TestInstallUpdateRejectsUnsupportedAssetAndMissingDependencies(t *testing.T) {
	m, err := New(Options{Current: "0.3.0", PublicKeys: nil, DownloadDir: t.TempDir()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := m.InstallUpdate(context.Background(), nil, func() {}, nil); err == nil {
		t.Fatal("nil release should fail")
	}
	rel := &Release{Version: "0.9.0", Asset: update.Asset{OS: runtime.GOOS, Arch: runtime.GOARCH, Format: update.FormatNSIS}}
	if err := m.InstallUpdate(context.Background(), rel, func() {}, nil); !errors.Is(err, ErrUnsupportedAsset) {
		t.Fatalf("nsis release err = %v, want ErrUnsupportedAsset", err)
	}
	rel.Asset.Format = update.FormatZIP
	if err := m.InstallUpdate(context.Background(), rel, nil, nil); err == nil {
		t.Fatal("nil quit should fail")
	}
	// 已取消的 context：下载阶段立即失败且不会调用安装。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	pub, priv := newTestKey(t)
	zipBytes := makeZip(t, map[string]string{"littleBiden.exe": "x"})
	var srv *feedServer
	srv = newFeedServer(t, priv, func(base string) update.Feed {
		return testFeed(base, "0.9.0", []update.Asset{{
			OS: runtime.GOOS, Arch: runtime.GOARCH, Format: update.FormatZIP,
			URL: base + "/a.zip", Size: int64(len(zipBytes)), SHA256: sha256Hex(zipBytes),
		}})
	}, zipBytes)
	m2, err := New(Options{Current: "0.3.0", FeedURL: srv.srv.URL + "/latest.json", PublicKeys: []ed25519.PublicKey{pub}, HTTP: srv.srv.Client(), DownloadDir: t.TempDir(), InstallFn: func(update.InstallOptions, func()) error {
		t.Fatal("InstallFn must not run with a canceled context")
		return nil
	}})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	rel2, err := m2.Check(context.Background())
	if err != nil || rel2 == nil {
		t.Fatalf("Check = (%+v, %v)", rel2, err)
	}
	if err := m2.InstallUpdate(ctx, rel2, func() {}, nil); err == nil {
		t.Fatal("canceled InstallUpdate should fail")
	}
}

func TestExtractZipRefusesUnsafeEntries(t *testing.T) {
	cases := []struct {
		name    string
		entries []struct {
			name string
			mode os.FileMode
			body string
		}
	}{
		{"parent", []struct {
			name string
			mode os.FileMode
			body string
		}{{"../x.txt", 0o644, "x"}}},
		{"absolute", []struct {
			name string
			mode os.FileMode
			body string
		}{{"/tmp/x.txt", 0o644, "x"}}},
		{"drive", []struct {
			name string
			mode os.FileMode
			body string
		}{{`C:\x.txt`, 0o644, "x"}}},
		{"symlink", []struct {
			name string
			mode os.FileMode
			body string
		}{{"link", os.ModeSymlink | 0o777, "target"}}},
		{"duplicate", []struct {
			name string
			mode os.FileMode
			body string
		}{{"a.txt", 0o644, "1"}, {"a.txt", 0o644, "2"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			w := zip.NewWriter(&buf)
			for _, e := range tc.entries {
				hdr := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
				hdr.SetMode(e.mode)
				f, err := w.CreateHeader(hdr)
				if err != nil {
					t.Fatalf("create %s: %v", e.name, err)
				}
				_, _ = f.Write([]byte(e.body))
			}
			if err := w.Close(); err != nil {
				t.Fatalf("close zip: %v", err)
			}
			archive := filepath.Join(t.TempDir(), "a.zip")
			if err := os.WriteFile(archive, buf.Bytes(), 0o600); err != nil {
				t.Fatalf("write archive: %v", err)
			}
			dest := filepath.Join(t.TempDir(), "out")
			err := extractZip(archive, dest)
			if !errors.Is(err, update.ErrUnsafeArchive) {
				t.Fatalf("extractZip err = %v, want ErrUnsafeArchive", err)
			}
		})
	}
}
