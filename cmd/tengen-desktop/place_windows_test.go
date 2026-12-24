package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestBestPlace(t *testing.T) {
	for name, c := range map[string]struct {
		work       rect
		dpi        int32
		wide, high int32
	}{
		"full hd":          {rect{0, 0, 1920, 1032}, 96, 1559, 877},
		"full hd at 125 %": {rect{0, 0, 1920, 1020}, 120, 1541, 867},
		"4k at 150 %":      {rect{0, 0, 3840, 2088}, 144, 2640, 1650},
		"laptop at 150 %":  {rect{0, 0, 1920, 1128}, 144, 1574, 958},
		"very wide":        {rect{0, 0, 3440, 1392}, 96, 1760, 1100},
		"upright":          {rect{0, 0, 1080, 1872}, 96, 885, 560},
		"tiny":             {rect{0, 0, 800, 540}, 96, 800, 540},
	} {
		r := bestPlace(c.work, c.dpi)
		if r.Right-r.Left != c.wide || r.Bottom-r.Top != c.high {
			t.Errorf("%s: %d x %d", name, r.Right-r.Left, r.Bottom-r.Top)
		}
		if left, right := r.Left-c.work.Left, c.work.Right-r.Right; left-right > 1 || right-left > 1 || r.Top < c.work.Top || r.Bottom > c.work.Bottom {
			t.Errorf("%s is not in the middle: %+v", name, r)
		}
	}
}

func TestFitPlace(t *testing.T) {
	work, second := rect{0, 0, 1920, 1032}, rect{1920, 0, 5760, 2088}
	for name, c := range map[string]struct {
		saved  rect
		before int32
		work   rect
		dpi    int32
		want   rect
	}{
		"as it was":     {rect{100, 50, 1400, 850}, 96, work, 96, rect{100, 50, 1400, 850}},
		"from before":   {rect{100, 50, 1380, 910}, 0, second, 144, bestPlace(second, 144)},
		"too small":     {rect{100, 50, 800, 450}, 96, work, 96, rect{100, 50, 960, 610}},
		"half outside":  {rect{1500, 600, 2800, 1400}, 96, work, 96, rect{620, 232, 1920, 1032}},
		"another scale": {rect{2000, 100, 3000, 800}, 96, second, 144, rect{2000, 100, 3500, 1150}},
		"too large":     {rect{0, 0, 2500, 900}, 96, work, 96, bestPlace(work, 96)},
		"nothing":       {rect{}, 96, work, 96, bestPlace(work, 96)},
	} {
		if got := fitPlace(c.saved, c.before, c.work, c.dpi); got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

func TestHitTest(t *testing.T) {
	area := rect{0, 0, 1000, 700}
	for _, c := range []struct {
		at   point
		dpi  int32
		max  bool
		want uintptr
	}{
		{point{2, 2}, 96, false, 13}, {point{998, 2}, 96, false, 14}, {point{2, 698}, 96, false, 16}, {point{998, 698}, 96, false, 17},
		{point{500, 2}, 96, false, 12}, {point{500, 698}, 96, false, 15}, {point{2, 300}, 96, false, 10}, {point{998, 300}, 96, false, 11},
		{point{500, 20}, 96, false, 2}, {point{500, 45}, 96, false, 1}, {point{500, 45}, 144, false, 2}, {point{8, 300}, 96, false, 1}, {point{8, 300}, 144, false, 10},
		{point{2, 2}, 96, true, 2}, {point{2, 300}, 96, true, 1},
	} {
		if got := hitTest(c.at, area, c.dpi, c.max); got != c.want {
			t.Errorf("%+v: %d", c, got)
		}
	}
}

func TestDataFolder(t *testing.T) {
	home := t.TempDir()
	first, second := filepath.Join(home, "webview"), filepath.Join(home, "webview2")
	if dataFolder(home, false) != first || dataFolder(home, true) != second {
		t.Error("wrong folders")
	}
	keepFolder(home, first)
	if _, err := os.Stat(filepath.Join(home, folderFile)); err == nil {
		t.Error("nothing had to be written down")
	}
	if keepFolder(home, second); dataFolder(home, false) != second || dataFolder(home, true) != first {
		t.Error("the one that worked is not kept")
	}
}

func TestKeptPlace(t *testing.T) {
	old := `{"Length":44,"Flags":0,"Show":3,"Min":{"X":-1,"Y":-1},"Max":{"X":-1,"Y":-1},"Normal":{"Left":1,"Top":2,"Right":1301,"Bottom":802}}`
	var p, q keptPlace
	if err := json.Unmarshal([]byte(old), &p); err != nil || p.Show != 3 || p.Normal != (rect{1, 2, 1301, 802}) || p.DPI != 0 {
		t.Fatalf("%+v %v", p, err)
	}
	p.DPI = 144
	raw, _ := json.Marshal(p)
	if json.Unmarshal(raw, &q); p != q {
		t.Errorf("%s", raw)
	}
}
