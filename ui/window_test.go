package desktop

import (
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestWindowsHeader(t *testing.T) {
	for _, width := range []int{520, 900, 1180} {
		a := statsExample()
		a.windowsCaption = true
		a.tray = new(mygo.Tray)
		tt := ui.NewTester(a.view, width, 820)
		tt.Frame()
		title, ok := tt.Find(a.pageTitle())
		if !ok {
			t.Fatal("missing title")
		}
		right := title.X + title.W
		for _, name := range []string{"重新检查", trayLabel, "最小化", "最大化", "关闭"} {
			r, ok := tt.Find(name)
			if !ok || r.X < right || r.Y < 0 || r.Y+r.H > 50 {
				t.Fatalf("%d: %s bounds %v after %v", width, name, r, right)
			}
			right = r.X + r.W
		}
		if right != float32(width) {
			t.Fatalf("close button ends at %v, want %d", right, width)
		}
		if width == 1180 {
			savePreview(t, tt, "window-windows")
			a.theme = appearanceTheme("dark", false)
			tt.Frame()
			savePreview(t, tt, "window-windows-dark")
		}
		a.tray = nil
		tt.Frame()
		if tt.HasText(trayLabel) || !tt.HasText("关闭") {
			t.Fatal("invalid buttons without tray")
		}
	}
}

func TestCaptionButtons(t *testing.T) {
	var got captionAction
	maximized := false
	tt := ui.NewTester(func(c *ui.Context) {
		if cmd := captionButtons(c, maximized, true); cmd != "" {
			got = cmd
		}
	}, 520, 100)
	for _, tc := range []struct {
		label string
		want  captionAction
	}{{trayLabel, trayButton}, {"最小化", minimizeButton}, {"最大化", zoomButton}, {"还原", zoomButton}, {"关闭", closeButton}} {
		got = ""
		tt.Frame()
		if err := tt.Click(tc.label); err != nil || got != tc.want {
			t.Fatal(tc.label, err, got)
		}
		if got == zoomButton {
			maximized = !maximized
		}
	}
}

func TestInsetHeader(t *testing.T) {
	a := statsExample()
	a.tray = new(mygo.Tray)
	tt := ui.NewTester(a.view, 520, 460)
	tt.SetTitleBar(ui.TitleBar{Height: 40, Left: 84, Bottom: 27})
	tt.Frame()
	if title, ok := tt.Find(a.pageTitle()); !ok || title.X < 84 || tt.HasText("最大化") || tt.HasText(trayLabel) || tt.HasText("收起到菜单栏") {
		t.Fatal(title)
	}
}
