package desktop

import (
	"github.com/Cyenoch/mygoicons/lucide"
	kit "github.com/Cyenoch/mygoui"
	"github.com/egoist/mygo/ui"
)

type captionAction string

const (
	captionHeight                = 50
	trayButton     captionAction = "tray"
	minimizeButton captionAction = "minimize"
	zoomButton     captionAction = "zoom"
	closeButton    captionAction = "close"
)

// The window keeps its resize borders and shadow. Only the empty parts
// of the header are drag handles; buttons retain pointer and keyboard input.
func (a *App) topbar(c *ui.Context) {
	height := float32(62)
	if _, h := c.Size(); a.windowsCaption || h < 650 || stacked(c) {
		height = captionHeight
	}
	bar := c.TitleBar()
	left := max(gutter(c), bar.Left-navigationWidth(c)+10)
	right := gutter(c)
	windows := a.windowsCaption
	if windows {
		right = 0
	} else if bar.Right > 0 {
		right += bar.Right
	}
	ui.Row(c).FillWidth().Height(height).Shrink(0).AlignItems(ui.Center).Padding(0, right, 0, left).Background(c.Theme().Surface).Gap(10).DragWindow().Children(func() {
		ui.Text(c, a.pageTitle()).FontSize(20).Bold().TextColor(c.Theme().Text).Shrink(1).MaxLines(1).Ellipsis("…")
		ui.Spacer(c)
		if !stacked(c) && (!windows || contentWidth(c) >= 740) {
			text := "等待首次同步"
			if !a.lastContact.IsZero() {
				text = "上次同步 " + a.lastContact.Format("15:04:05")
			}
			ui.Text(c, text).FontSize(12).TextColor(c.Theme().TextMuted)
		}
		if kit.Button(c.Key("refresh"), kit.ButtonOptions{Label: "重新检查", Icon: lucide.RefreshCw(), IconOnly: stacked(c), Variant: kit.ButtonOutline, Disabled: a.busy}).AlignSelf(ui.Center).Clicked() {
			go a.refresh()
		}
		maximized := windows && a.win != nil && a.win.IsMaximized()
		if command := captionButtons(c, windows, maximized, a.tray != nil); command != "" && a.win != nil {
			a.win.Update(func() { a.performCaptionAction(command) })
		}
	})
}

func captionButtons(c *ui.Context, windows, maximized, tray bool) captionAction {
	if !windows && !tray {
		return ""
	}
	var command captionAction
	width, height := float32(46), float32(40)
	if windows {
		height = captionHeight
	}
	if stacked(c) {
		width = 39
	}
	button := func(key captionAction, label string, icon *ui.SVG) {
		b := ui.ButtonBase(c.Key(key)).Size(width, height).Label(label).Tooltip(label).FocusRing(true)
		if key == zoomButton {
			b.MaximizeButton()
		}
		t := c.Theme()
		fg := t.Text
		if b.Hovered() || b.Pressed() {
			bg := t.SurfaceHover
			if b.Pressed() {
				bg = t.SurfacePressed
			}
			if key == closeButton {
				fg = ui.RGB(255, 255, 255)
				bg = ui.Hex("#C42B1C")
				if b.Pressed() {
					bg = ui.Hex("#A12316")
				}
			}
			b.Background(bg)
		}
		b.Children(func() { ui.Icon(c, icon).Size(15, 15).TextColor(fg) })
		if b.Clicked() {
			command = key
		}
	}
	ui.Row(c).Shrink(0).Children(func() {
		if tray {
			button(trayButton, trayAction(), lucide.ArrowDownToLine())
		}
		if windows {
			button(minimizeButton, "最小化", lucide.Minus())
			if maximized {
				button(zoomButton, "还原", lucide.Copy())
			} else {
				button(zoomButton, "最大化", lucide.Square())
			}
			button(closeButton, "关闭", lucide.X())
		}
	})
	return command
}

func (a *App) performCaptionAction(command captionAction) {
	switch command {
	case trayButton:
		a.hideToTray()
	case minimizeButton:
		a.win.Minimize()
	case zoomButton:
		a.win.ToggleMaximize()
	case closeButton:
		// Use the same close event (including the portable confirmation) as Alt+F4.
		a.win.Close()
	}
}
