package desktop

import (
	"github.com/Cyenoch/mygoicons/lucide"
	kit "github.com/Cyenoch/mygoui"
	"github.com/Cyenoch/mygoui/theme"
	"github.com/egoist/mygo/ui"
)

const (
	minWindowWidth  = 520
	minWindowHeight = 460
	railWidth       = 60
)

func compactNavigation(c *ui.Context) bool { w, _ := c.Size(); return w < 900 }

// Use the space left after navigation and gutters for content breakpoints.
func navigationWidth(c *ui.Context) float32 {
	w, _ := c.Size()
	if compactNavigation(c) {
		return max(railWidth, c.TitleBar().Left+8)
	}
	if w < 1024 {
		return 178
	}
	return sidebarWidth
}
func gutter(c *ui.Context) float32 {
	w, _ := c.Size()
	if w < 760 {
		return 12
	}
	if w < 1024 {
		return 16
	}
	return pad
}
func contentWidth(c *ui.Context) float32 {
	w, _ := c.Size()
	return w - navigationWidth(c) - 2*gutter(c)
}
func stacked(c *ui.Context) bool { return contentWidth(c) < 630 }

func (a *App) navigation(c *ui.Context, rail bool) {
	t := theme.Colors(c)
	for _, nav := range []struct {
		id, label string
		icon      *ui.SVG
	}{
		{"overview", "连接概览", lucide.LayoutDashboard()}, {"networks", "我的网络", lucide.Network()},
		{"nodes", "在线节点", lucide.Users()}, {"logs", "运行日志", lucide.ScrollText()}, {"settings", "设置与关于", lucide.Settings()},
	} {
		opts := kit.ButtonOptions{Label: nav.label, Icon: nav.icon, FullWidth: true, Align: kit.ButtonAlignStart, Variant: kit.ButtonGhost}
		if rail {
			opts.IconOnly = true
			opts.Tooltip = nav.label
			opts.Align = kit.ButtonAlignCenter
		}
		if nav.id == a.page {
			opts.Variant = kit.ButtonOutline
		}
		b := kit.Button(c.Key("nav-"+nav.id), opts).Height(40)
		if nav.id == a.page {
			b.TextColor(t.Primary)
		}
		if b.Clicked() {
			a.revealSecret = false
			a.page = nav.id
			a.deleting = deleteTarget{}
		}
	}
}
