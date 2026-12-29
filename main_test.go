package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestParseArgs(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want launchOpts
	}{
		{"empty", nil, launchOpts{}},
		{"minimize long", []string{"--minimize"}, launchOpts{minimize: true}},
		{"minimize single dash", []string{"-minimize"}, launchOpts{minimize: true}},
		{"minimize slash", []string{"/minimize"}, launchOpts{minimize: true}},
		{"debug long", []string{"--debug"}, launchOpts{debug: true}},
		{"debug single dash", []string{"-debug"}, launchOpts{debug: true}},
		{"debug slash", []string{"/debug"}, launchOpts{debug: true}},
		{"data dir space", []string{"--data-dir", `D:\data`}, launchOpts{dataDir: `D:\data`}},
		{"data dir single dash", []string{"-data-dir", "rel/path"}, launchOpts{dataDir: "rel/path"}},
		{"data dir equals", []string{`--data-dir=C:\x y`}, launchOpts{dataDir: `C:\x y`}},
		{"data dir single dash equals", []string{"-data-dir=abc"}, launchOpts{dataDir: "abc"}},
		{"combined", []string{"--minimize", "--data-dir", "/tmp/x", "--debug"}, launchOpts{minimize: true, dataDir: "/tmp/x", debug: true}},
		{"unknown ignored", []string{"--unknown", "--minimize", "value", "positional"}, launchOpts{minimize: true}},
		{"unknown keeps following value", []string{"--unknown", "--data-dir", "d"}, launchOpts{dataDir: "d"}},
		{"last data dir wins", []string{"--data-dir", "a", "--data-dir=b"}, launchOpts{dataDir: "b"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseArgs(tc.args)
			if err != nil {
				t.Fatalf("parseArgs(%v) error: %v", tc.args, err)
			}
			if got != tc.want {
				t.Fatalf("parseArgs(%v) = %+v, want %+v", tc.args, got, tc.want)
			}
		})
	}
}

func TestParseArgsErrors(t *testing.T) {
	cases := [][]string{
		{"--data-dir"},
		{"-data-dir"},
		{"--data-dir", ""},
		{"--data-dir", "   "},
		{"--data-dir="},
		{"-data-dir=   "},
		{"--minimize", "--data-dir"},
	}
	for _, args := range cases {
		if _, err := parseArgs(args); err == nil {
			t.Errorf("parseArgs(%v) = nil error, want error", args)
		}
	}
}

func TestRunRejectsBadArgs(t *testing.T) {
	if code := run([]string{"--data-dir"}); code != 2 {
		t.Fatalf("run with missing --data-dir value = %d, want 2", code)
	}
}

func TestDefaultDataDir(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("default data dir uses %APPDATA% on Windows only")
	}
	tmp := t.TempDir()
	t.Setenv("APPDATA", tmp)
	got, err := defaultDataDir()
	if err != nil {
		t.Fatalf("defaultDataDir() error: %v", err)
	}
	want := filepath.Join(tmp, "littleBiden")
	if got != want {
		t.Fatalf("defaultDataDir() = %q, want %q", got, want)
	}
}

func TestLoadWindowIcon(t *testing.T) {
	icon, err := loadWindowIcon()
	if err != nil {
		t.Fatalf("loadWindowIcon() error: %v", err)
	}
	if icon.Size != iconLimit {
		t.Fatalf("icon.Size = %d, want %d", icon.Size, iconLimit)
	}
	if len(icon.RGBA) != iconLimit*iconLimit*4 {
		t.Fatalf("len(icon.RGBA) = %d, want %d", len(icon.RGBA), iconLimit*iconLimit*4)
	}
	opaque := 0
	for i := 3; i < len(icon.RGBA); i += 4 {
		if icon.RGBA[i] != 0 {
			opaque++
		}
	}
	if opaque == 0 {
		t.Fatal("embedded icon has no opaque pixels")
	}

	status := icon.StatusIcon(32)
	if status.Size < 1 || status.Size > 1024 {
		t.Fatalf("status icon size = %d, want within 1..1024", status.Size)
	}
	if len(status.RGBA) != status.Size*status.Size*4 {
		t.Fatalf("len(status.RGBA) = %d, want %d", len(status.RGBA), status.Size*status.Size*4)
	}
}

func TestEmbeddedIconPresent(t *testing.T) {
	if len(iconPNG) == 0 {
		t.Fatal("embedded icon.png is empty")
	}
	if _, err := os.Stat("assets/icon.png"); err != nil {
		t.Fatalf("assets/icon.png is missing: %v", err)
	}
}
