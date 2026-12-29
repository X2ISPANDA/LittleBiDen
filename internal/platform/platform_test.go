package platform

import "testing"

func TestDecideStyle(t *testing.T) {
	cases := []struct {
		name           string
		iw, ih, sw, sh int
		style          string
		ws, tw         string
	}{
		{"portrait tall -> tile", 1080, 1920, 1920, 1080, StyleTile, "0", "1"},
		{"portrait borderline tile", 1000, 1301, 1920, 1080, StyleTile, "0", "1"},
		{"portrait borderline not tile, tall enough -> fill", 1000, 1300, 1920, 1080, StyleFill, "10", "0"},
		{"landscape below screen -> stretch", 600, 700, 1920, 1080, StyleStretch, "2", "0"},
		{"ultrawide -> fill", 5000, 1000, 1920, 1080, StyleFill, "10", "0"},
		{"fullhd -> fill", 1920, 1080, 1920, 1080, StyleFill, "10", "0"},
		{"wide enough only -> fill", 1920, 900, 1920, 1080, StyleFill, "10", "0"},
		{"tall enough only -> fill", 900, 1080, 1920, 1080, StyleFill, "10", "0"},
		{"small landscape -> stretch", 800, 600, 1920, 1080, StyleStretch, "2", "0"},
		{"exact ultrawide boundary -> fill via screen", 2000, 1000, 1920, 1080, StyleFill, "10", "0"},
		{"invalid dims -> stretch", 0, 0, 1920, 1080, StyleStretch, "2", "0"},
		{"unknown screen -> stretch", 800, 600, 0, 0, StyleStretch, "2", "0"},
	}
	for _, c := range cases {
		got := DecideStyle(c.iw, c.ih, c.sw, c.sh)
		if got.Style != c.style || got.WallpaperStyle != c.ws || got.TileWallpaper != c.tw {
			t.Errorf("%s: DecideStyle(%d,%d,%d,%d) = %+v; want %s %s/%s", c.name, c.iw, c.ih, c.sw, c.sh, got, c.style, c.ws, c.tw)
		}
	}
}
