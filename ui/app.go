package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"easytier.desktop/internal/protocol"
	"easytier.desktop/internal/version"

	"github.com/Cyenoch/mygoicons/lucide"
	kit "github.com/Cyenoch/mygoui"
	"github.com/Cyenoch/mygoui/form"
	"github.com/Cyenoch/mygoui/theme"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// App owns view state only; its fields are mutated on the window thread.
type App struct {
	startup                                   startupPreferences
	login                                     loginItems
	openAtLogin                               bool
	scope                                     string
	trayNetworks                              string
	stats                                     statistics
	features                                  featureDraft
	featureTab                                int
	reviewFeatures, portalInitialized         bool
	derp                                      derpDraft
	launchFailure                             string
	confirmExit, exitApproved, confirmDiscard bool
	confirmExport                             bool
	exportProfile                             Profile
	original                                  Profile
	savedIP                                   string
	revealSecret, submitted                   bool
	tray                                      *mygo.Tray
	windowsCaption                            bool
	trayTip                                   string
	refreshing                                atomic.Bool
	foreground                                atomic.Bool
	sessionID                                 string
	preferences                               Preferences
	preferenceDir                             string
	connectionStatus                          string
	client                                    Caller
	win                                       *mygo.Window
	cancel                                    context.CancelFunc
	ctx                                       context.Context
	test, portable                            bool
	page                                      string
	connected, busy                           bool
	hello                                     Hello
	snapshot                                  Snapshot
	profiles                                  []Profile
	notice, problem                           string
	connectionProblem                         string
	lastContact                               time.Time
	editing                                   bool
	draft                                     Profile
	services                                  servicesDraft
	reviewGateway                             bool
	editorPage                                string
	advanced                                  advancedDraft
	secret, peerText, listenText, importText  string
	importReviewed                            bool
	deleting                                  deleteTarget
	logFilter, peerFilter                     string
	theme                                     *ui.Theme
}

const (
	pad          float32 = 22
	gap          float32 = 16
	sidebarWidth float32 = 196
)

// Open creates the native window and starts bounded background IPC sampling.
func Open(client Caller, test bool) *App { return openWindow(client, test, false) }

// OpenPortable opens the encrypted-profile edition without an installed service.
func OpenPortable(client Caller) *App { return openWindow(client, false, true) }

func openWindow(client Caller, test, portable bool) *App {
	ctx, cancel := context.WithCancel(context.Background())
	dir, dirErr := preferenceDirectory()
	title := "EasyTier Desktop"
	stateKey := "main"
	if portable {
		title += " " + version.Desktop
		stateKey = ""
	}
	prefs := Preferences{Theme: "system"}
	var prefErr error
	if dirErr == nil && !portable {
		prefs, prefErr = loadPreferences(dir)
	}
	a := &App{client: client, portable: portable, ctx: ctx, cancel: cancel, test: test, page: "overview", preferences: prefs, preferenceDir: dir, sessionID: newSessionID(), theme: appearanceTheme(prefs.Theme, mygo.Theme.IsDark())}
	if portable {
		a.login = mygo.App
		a.openAtLogin = a.login.OpenAtLogin()
		if dirErr == nil {
			var err error
			a.startup, err = loadStartup(dir)
			if err != nil {
				a.problem = "启动设置不可用，已显示主窗口。可在设置中重新保存。"
			}
		}
	}
	if dirErr != nil {
		a.preferenceDir = ""
		a.problem = "用户配置目录不可用，窗口设置暂不保存。"
	} else if !portable {
		mygo.App.SetWindowStateStore(windowPreferenceStore{dir: dir})
	}
	if prefErr != nil && dirErr == nil {
		a.problem = "本地外观设置损坏，已恢复默认外观；网络配置不受影响。"
	}
	a.windowsCaption = runtime.GOOS == "windows"
	options := mygo.WindowOptions{Title: title, Hidden: a.startup.Hidden, Width: 1180, Height: 820, MinWidth: minWindowWidth, MinHeight: minWindowHeight, StateKey: stateKey, Content: ui.View(a.view),
		TitleBarStyle: mygo.TitleBarHidden, HideWindowButtons: a.windowsCaption}
	if runtime.GOOS == "darwin" {
		options.TitleBarStyle = mygo.TitleBarHiddenInset
	}
	a.win = mygo.NewWindow(options)
	a.win.OnMaximize(a.win.Invalidate)
	a.win.OnUnmaximize(a.win.Invalidate)
	if portable {
		a.installExitConfirmation()
		a.installTray()
	}
	a.foreground.Store(!options.Hidden)
	a.win.OnFocus(func() {
		a.foreground.Store(true)
		if a.login != nil {
			a.openAtLogin = a.login.OpenAtLogin()
		}
	})
	a.win.OnBlur(func() { a.foreground.Store(false); a.revealSecret = false; a.win.Invalidate() })
	a.win.OnHide(func() { a.foreground.Store(false); a.revealSecret = false })
	a.win.OnMinimize(func() { a.foreground.Store(false); a.revealSecret = false })
	a.win.OnRestore(func() { a.foreground.Store(true) })
	offTheme := mygo.Theme.OnUpdated(func() { a.win.Update(func() { a.theme = appearanceTheme(a.preferences.Theme, mygo.Theme.IsDark()) }) })
	a.win.OnClosed(func() { a.secret = ""; a.importText = ""; a.foreground.Store(false); offTheme(); cancel() })
	if options.Hidden {
		a.startInTray()
	}
	go a.presence()
	go a.poll()
	return a
}

// refresh converts a lost or incompatible connection into an explicitly stale view.
func (a *App) refresh() {
	if !a.refreshing.CompareAndSwap(false, true) {
		return
	}
	defer a.refreshing.Store(false)
	ctx, cancel := context.WithTimeout(a.ctx, 4*time.Second)
	defer cancel()
	var hello Hello
	var snap Snapshot

	var profiles struct {
		Profiles []Profile `json:"profiles"`
	}
	err := a.client.Call(ctx, "Hello", struct{}{}, &hello)
	if err == nil && hello.Major != protocol.Major {
		err = errors.New("客户端与系统服务版本不兼容，请使用完整安装包更新")
	}
	if err == nil {
		err = a.client.Call(ctx, "Snapshot", struct{}{}, &snap)
	}
	if err == nil {
		err = a.client.Call(ctx, "ListProfiles", struct{}{}, &profiles)
	}
	if a.ctx.Err() != nil {
		return
	}
	a.win.Update(func() {
		defer a.updateTray()
		a.connected = err == nil
		a.connectionStatus = connectionKind(err)
		if err != nil {
			for _, h := range a.stats.histories {
				h.missed = true
			}
			a.connectionProblem = friendlyError(err)
			if a.launchFailure != "" {
				a.connectionProblem = a.launchFailure
			}
			return
		}
		a.connectionProblem = ""
		a.hello = hello
		a.snapshot = snap
		a.stats.track(snap)
		a.profiles = profiles.Profiles
		a.lastContact = time.Now()
	})
}

// friendlyError presents actionable messages while preserving stable failure distinctions.
func friendlyError(err error) string {
	s := err.Error()
	switch {
	case strings.Contains(s, "PORTABLE_HELPER_EXITED"):
		return "临时网络进程已退出，请根据错误弹窗检查后重新打开应用。"
	case strings.Contains(s, "UNAUTHORIZED") || strings.Contains(s, "permission denied"):
		return "当前账户未获管理授权。请由管理员修复安装或重新授权。"
	case strings.Contains(s, "VERSION_MISMATCH") || strings.Contains(s, "版本不兼容"):
		return "客户端与系统服务版本不兼容，请使用完整安装包更新。"
	case strings.Contains(s, "EXPORT_TOO_LARGE"):
		return "导出的 TOML 超过 64 KiB，请精简配置后重试。"
	case strings.Contains(s, "PORTAL_RESTART"):
		return "请保存并重新连接当前网络，再导出客户端配置。"
	case strings.Contains(s, "PORTAL_PENDING"):
		return "客户端尚未就绪，请稍后重试并检查门户监听和客户端地址。"
	case strings.Contains(s, "NETWORK_RESOURCE_BUSY"):
		_, reason, _ := strings.Cut(s, "NETWORK_RESOURCE_BUSY: ")
		return reason
	case strings.Contains(s, "REVISION") || strings.Contains(s, "CONFLICT"):
		return "配置已被其他操作修改。请重新打开编辑器后再保存。"
	case strings.Contains(s, "STORAGE_ERROR"):
		return "保存失败，请检查本机存储空间、账户和目录权限后重试。"
	case strings.Contains(s, "DERP_IDENTITY"):
		return "DERP 需要安全模式和非常用网络名。请在基本配置中重新输入至少 16 字节、含两种字符类别的密钥。"
	case strings.Contains(s, "CONFIG_INVALID"):
		return "配置未通过校验。请检查地址、节点协议、私网段及 TOML 中是否有不支持的字段。"
	case strings.Contains(s, "context deadline") || strings.Contains(s, "OPERATION_TIMEOUT"):
		return "系统服务响应超时。请稍后刷新状态，避免重复提交。"
	case strings.Contains(s, "SECURITY_BLOCKED"):
		return "生产启动已阻止。请在设置与关于页查看 Core RPC 认证状态及发布验收要求，勿绕过安全门槛。"
	case strings.Contains(s, "CORE_UNAVAILABLE"):
		return "核心暂不可用。请检查安装完整性并查看脱敏日志。"
	case strings.Contains(s, "dial") || strings.Contains(s, "no such file") || strings.Contains(s, "connection refused"):
		return "无法连接系统服务。请确认已安装并授权 Helper，然后重新检查。"
	default:
		return "操作未完成，请查看日志或导出诊断后检查系统服务。"
	}
}

// call submits one mutation in the background; GUI closure does not cancel accepted service operations.
func (a *App) call(method string, params any, done func(json.RawMessage)) {
	if a.busy {
		return
	}
	a.busy = true
	a.problem = ""
	a.notice = ""
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
		defer cancel()
		var result json.RawMessage
		err := a.client.Call(ctx, method, params, &result)
		if a.ctx.Err() != nil {
			return
		}
		a.win.Update(func() {
			a.busy = false
			if err != nil {
				a.problem = friendlyError(err)
				return
			}
			if done != nil {
				done(result)
			}
		})
		a.refresh()
	}()
}

// edit creates a temporary form without requesting a stored network secret.
func (a *App) edit(p Profile) {
	a.editorPage = basicPage
	a.advanced = advancedFor(p)
	a.features = featuresFor(p.Features)
	a.featureTab = dnsTab
	a.reviewFeatures = false
	a.portalInitialized = a.features.listen != ""
	a.services = servicesFor(p)
	a.reviewGateway = false
	a.derp = derpDraft{}
	a.original = p
	a.draft = p
	a.savedIP = p.IPv4
	a.revealSecret = false
	a.submitted = false
	a.notice = ""
	a.secret = ""
	a.peerText = strings.Join(p.Peers, "\n")
	a.listenText = strings.Join(p.Listeners, "\n")
	a.importText = ""
	a.importReviewed = false
	a.editing = true
	a.deleting = deleteTarget{}
	a.page = "networks"
	a.problem = ""
}

// save submits only whitelisted model fields and clears entered secrets on success.
func (a *App) save() { a.saveProfile(false) }

func (a *App) saveProfile(reconnect bool) {
	if a.busy || (reconnect && !a.editingActive()) {
		return
	}
	a.submitted = true
	p := a.draft
	p.Peers = splitLines(a.peerText)
	p.Listeners = splitLines(a.listenText)
	a.advanced.apply(&p)
	a.features.apply(&p, a.original)
	a.services.apply(&p)
	if page := a.validateDraft().page(); page != "" {
		a.editorPage = page
		if page == featuresPage {
			a.featureTab, _ = a.validateDraft().features.first()
		}
		a.problem = "" // Inline errors update on each keystroke.
		return
	}
	p.IPv4 = strings.TrimSpace(p.IPv4)
	if a.importText != "" && !a.importReviewed {
		a.problem = "请先预览并校验导入配置。"
		return
	}
	params := struct {
		Profile  Profile           `json:"profile"`
		Secret   string            `json:"secret"`
		Expected uint64            `json:"expected_revision"`
		Import   string            `json:"import_toml,omitempty"`
		Groups   map[string]string `json:"group_secrets,omitempty"`
	}{p, a.secret, p.Revision, a.importText, a.features.groupKeys()}
	a.call("SaveProfile", params, func(raw json.RawMessage) {
		var r struct {
			Profile       Profile `json:"profile"`
			ConfigPending bool    `json:"config_pending"`
		}
		if json.Unmarshal(raw, &r) != nil || r.Profile.ID == "" || r.Profile.Revision == 0 {
			a.problem = "无法核实保存结果，请重新检查网络列表。"
			return
		}
		active := a.editingActive() && a.draft.ID == r.Profile.ID
		a.endEdit()
		if reconnect && active {
			a.lifecycle("RestartNetwork", r.Profile)
			return
		}
		a.notice = "配置已保存。"
		if active && r.ConfigPending {
			a.notice += " 点击「应用并重启」使修改生效。"
		} else if !active && a.portable {
			a.notice = "已在本机加密保存。下次打开后可直接连接。"
		}
	})
}

// lifecycle addresses a profile by identity and revision, never by a path or command.
func (a *App) lifecycle(method string, p Profile) {
	params := any(struct {
		ProfileID string `json:"profile_id"`
		Expected  uint64 `json:"expected_revision"`
	}{p.ID, p.Revision})
	if method == "StopNetwork" {
		params = map[string]string{"profile_id": p.ID}
	}
	a.call(method, params, func(json.RawMessage) {
		if (method == "StartNetwork" || method == "RestartNetwork") && a.page == "networks" && !a.editing {
			a.page = "overview"
			a.scope = ""
			a.peerFilter = ""
		}
	})
}

// previewImport validates the entire document at the service before enabling its save action.
func (a *App) previewImport() {
	text := a.importText
	a.call("ImportPreview", map[string]string{"toml": text}, func(raw json.RawMessage) {
		var r struct {
			Profile  Profile  `json:"profile"`
			Warnings []string `json:"warnings"`
		}
		if json.Unmarshal(raw, &r) != nil {
			a.problem = "导入预览响应无效。"
			return
		}
		r.Profile.ID = ""
		r.Profile.Revision = 0
		a.edit(r.Profile)
		a.importText = text
		a.importReviewed = true
		a.notice = "已导入 TOML，请核对后保存。"
		if len(r.Profile.ProxyNetworks) > 0 {
			a.editorPage = routingPage
			a.advanced.share = false
			a.notice = "导入文件包含子网共享。核对网段后，如需共享，请手动开启。"
		}
		if r.Profile.SOCKS5Port != 0 || len(r.Profile.Forwards) > 0 {
			a.reviewGateway = true
			a.editorPage = gatewayPage
			a.notice += " 请核对并确认本机代理和转发规则。"
		}
		if a.draft.Flags.Broadcast {
			a.draft.Flags.Broadcast = false
			a.notice += " 已关闭导入的 UDP 广播转发，如需使用请手动打开。"
		}
		if f := r.Profile.Features; f.AcceptDNS || f.ExitNode || len(f.ExitNodes) > 0 || f.Portal.Enabled || len(f.Chains) > 0 {
			a.reviewFeatures = true
			a.editorPage = featuresPage
		}
		if len(r.Warnings) > 0 {
			a.notice += " " + strings.Join(r.Warnings, "；")
		}
	})
}

// importFile opens a user-selected TOML document without sending its filesystem path to Helper.
func (a *App) importFile() {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.win, Title: "导入网络配置", Filters: []mygo.FileFilter{{Name: "TOML 配置", Extensions: []string{"toml"}}}})
		if err != nil || len(paths) == 0 {
			return
		}
		f, err := os.Open(paths[0])
		if err != nil {
			a.win.Update(func() { a.problem = "无法读取所选文件。" })
			return
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, 65537))
		if err != nil || len(b) > 65536 {
			a.win.Update(func() { a.problem = "导入文件必须是 64 KiB 以内的 TOML 文本。" })
			return
		}
		a.win.Update(func() {
			a.edit(Profile{Name: "导入的网络", DHCP: true})
			a.importText = string(b)
			a.previewImport()
		})
	}()
}

// exportDiagnostics writes a sanitized service response to a path chosen by the ordinary user.
func (a *App) exportDiagnostics() {
	a.call("Diagnostics", struct{}{}, func(raw json.RawMessage) {
		data := append([]byte(nil), raw...)
		go func() {
			path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: a.win, Title: "导出安全诊断", DefaultPath: "easytier-diagnostics.json", Filters: []mygo.FileFilter{{Name: "JSON 诊断", Extensions: []string{"json"}}}})
			if err != nil || path == "" {
				return
			}
			var value any
			if json.Unmarshal(data, &value) == nil {
				data, _ = json.MarshalIndent(value, "", "  ")
			}
			err = os.WriteFile(path, append(data, '\n'), 0600)
			a.win.Update(func() {
				if err != nil {
					a.problem = "无法写入诊断文件。"
				} else {
					a.notice = "安全诊断已导出，不包含网络密钥。"
				}
			})
		}()
	})
}

// view renders the current state without making any blocking service calls.
var desktopTheme = func() theme.Preferences {
	indigo, lavender := ui.RGB(69, 78, 201), ui.RGB(164, 174, 255)
	white, dark := ui.RGB(255, 255, 255), ui.RGB(20, 24, 60)
	return theme.Preferences{FontSize: 15, Radius: 9, Palette: theme.PaletteOverrides{
		Light: &theme.PalettePatch{Primary: &indigo, PrimaryForeground: &white, Ring: &indigo},
		Dark:  &theme.PalettePatch{Primary: &lavender, PrimaryForeground: &dark, Ring: &lavender},
	}}
}()

func (a *App) view(c *ui.Context) {
	theme.Configure(desktopTheme)
	theme.ApplyMode(c, a.theme.Dark)
	ui.Row(c).Fill().Background(c.Theme().Background).Children(func() {
		a.sidebar(c)
		ui.Column(c).Grow(1).MinWidth(0).FillHeight().Children(func() {
			a.topbar(c)
			body := a.page
			editing := a.page == "networks" && a.editing
			if editing {
				a.editorHeader(c)
				body = "editor-" + a.editorPage
				if a.editorPage == featuresPage {
					body += strconv.Itoa(a.featureTab)
				}
			}
			ui.Scroll(c.Key("body-" + body)).Grow(1).MinHeight(0).Padding(gutter(c)).Gap(gap).Children(func() {
				if a.portable && !a.connected && a.connectionStatus == "exited" {
					a.banner(c, "网络进程已退出", a.connectionProblem, kit.ColorWarning)
				} else if a.portable && !a.connected {
					message := "首次启动需解压组件并检查本地连接。如有错误，请关闭窗口后重新启动。"
					if macPortable {
						message = "请在 macOS 授权框中允许创建虚拟网卡，随后会自动检查网络组件。"
					}
					a.banner(c, "等待网络进程启动", message, kit.ColorWarning)
				} else if !a.connected {
					message := a.connectionProblem
					if message == "" {
						message = "当前信息不是实时状态。请完成安装、授权或修复后重新检查。"
					}
					a.banner(c, "系统服务不可用", message, kit.ColorWarning)
				}
				if a.problem != "" {
					a.banner(c, "需要处理", a.problem, kit.ColorDanger)
				}
				if a.notice != "" {
					a.banner(c, "操作提示", a.notice, kit.ColorSuccess)
				}
				for _, p := range a.profiles {
					op := a.snapshot.Operations[p.ID]
					if !a.connected || op.ID == "" || strings.EqualFold(op.Status, "succeeded") {
						continue
					}
					title, body := operationPresentation(op)
					title = p.Name + " · " + title
					if a.portable {
						body = strings.ReplaceAll(body, "系统服务", "临时网络进程")
						if !macPortable {
							body = strings.ReplaceAll(body, "关闭窗口不会取消已提交的操作。", "请等待操作完成后再退出应用。")
						}
					}
					color := kit.ColorSuccess
					if op.Status == "Failed" || op.Status == "Interrupted" {
						color = kit.ColorWarning
					}
					a.banner(c, title, body, color)
				}
				if a.test {
					a.banner(c, "隔离验证构建", "此窗口连接 no-TUN 测试 Helper；不会创建虚拟网卡，不代表系统服务或真实 VPN 验收。", kit.ColorWarning)
				}
				switch a.page {
				case "networks":
					a.networks(c)
				case "nodes":
					a.nodes(c)
				case "logs":
					a.logs(c)
				case "settings":
					a.settings(c)
				default:
					a.overview(c)
				}
			})
			if editing && a.editing {
				a.editorActions(c)
			}
		})
	})
	a.confirmations(c)
}

func action(c *ui.Context, key, label string, variant kit.ButtonVariant, icon *ui.SVG, disabled bool) bool {
	return kit.Button(c.Key(key), kit.ButtonOptions{Label: label, Variant: variant, Icon: icon, Disabled: disabled}).AlignSelf(ui.Center).Clicked()
}

func (a *App) sidebar(c *ui.Context) {
	t := theme.Colors(c)
	width := navigationWidth(c)
	top := c.TitleBar().Bottom
	if compactNavigation(c) {
		ui.Column(c).Width(width).FillHeight().Background(t.MutedBackground).BorderWidth(0, 1, 0, 0).BorderColor(t.Border).Padding(max(12, top+8), 9, 12, 9).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Box(c).DragWindow().Size(36, 36).Radius(11).Background(t.Primary).Center().Children(func() {
				ui.Icon(c, lucide.Waypoints()).Size(23, 23).TextColor(t.PrimaryForeground)
			})
			a.navigation(c, true)
			ui.Spacer(c)
			color, label := c.Theme().Warning, "等待网络进程"
			if a.connected {
				color, label = c.Theme().Success, "网络进程就绪"
			}
			ui.Icon(c, lucide.Activity()).Size(18, 18).TextColor(color).Tooltip(label)
		})
		return
	}
	ui.Column(c).Width(width).FillHeight().Background(t.MutedBackground).BorderWidth(0, 1, 0, 0).BorderColor(t.Border).Padding(max(22, top+12), 13, 16).Gap(5).Children(func() {
		ui.Row(c).DragWindow().AlignItems(ui.Center).Gap(10).Padding(0, 6, 23).Children(func() {
			ui.Box(c).DragWindow().Size(36, 36).Radius(11).Background(t.Primary).Center().Children(func() {
				ui.Icon(c, lucide.Waypoints()).Size(23, 23).TextColor(t.PrimaryForeground)
			})
			ui.Column(c).Gap(1).Children(func() {
				ui.Text(c, "EasyTier").FontSize(19).Bold().TextColor(t.Foreground)
				ui.Text(c, "Desktop").FontSize(12).TextColor(t.MutedForeground)
			})
		})
		a.navigation(c, false)
		ui.Spacer(c)
		ui.Column(c).FillWidth().Padding(6).Gap(9).Children(func() {
			label, color := "等待网络进程", kit.ColorWarning
			if a.connected {
				label, color = "网络进程就绪", kit.ColorSuccess
			}
			kit.Chip(c, kit.ChipOptions{Label: label, Color: color, Icon: lucide.Activity(), Variant: kit.ChipSoft})
			hint := "关闭窗口后，网络继续运行"
			if a.portable {
				hint = "退出后断网，保留配置"
				if macPortable {
					hint = "关窗保持连接，退出则断网"
				} else if a.tray != nil {
					hint = "收起保持连接，退出则断网"
				}
			}
			ui.Text(c, hint).FontSize(11).TextColor(t.MutedForeground)
			if a.portable {
				ui.Text(c, "v"+version.Desktop).FontSize(11).TextColor(t.MutedForeground)
			}
		})
	})
}

// The overview count replaces the static page title.
func (a *App) pageTitle() string {
	title := map[string]string{"networks": "我的网络", "nodes": "在线节点", "logs": "运行日志", "settings": "设置与关于"}[a.page]
	if a.page == "overview" {
		title = "等待同步"
		if a.connected {
			count, _ := a.runningTotals()
			title = strconv.Itoa(count) + " 个网络运行中"
			if count == 0 {
				title = "暂无网络运行"
			}
		}
	}
	return title
}

func (a *App) banner(c *ui.Context, title, body string, status kit.StatusColor) {
	kit.Alert(c, kit.AlertOptions{Title: title, Description: body, Status: status, ShowIcon: true})
}
func card(c *ui.Context, body func()) {
	kit.Card(c, kit.CardOptions{}, func() { ui.Column(c).FillWidth().Padding(19).Gap(14).Children(body) })
}
func section(c *ui.Context, title, subtitle string) {
	kit.CardTitle(c, title)
	if subtitle != "" {
		kit.CardDescription(c, subtitle)
	}
}

// detail keeps labels and read-only values aligned.
func (a *App) detail(c *ui.Context, k, v string) {
	ui.Row(c).FillWidth().Gap(20).Children(func() {
		ui.Text(c, k).Width(140).FontSize(13).TextColor(c.Theme().TextMuted)
		ui.Text(c, v).Grow(1).MinWidth(0).FontSize(13).TextColor(c.Theme().Text)
	})
}
func placeholder(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

type deleteTarget struct {
	id       string
	revision uint64
}

// Keep service settings on the identity line, even when several are enabled.
func networkDetails(c *ui.Context, p Profile) {
	info := p.NetworkName + "  ·  " + placeholder(p.Hostname)
	subnets, forwards := len(p.ProxyNetworks), len(p.Forwards)
	compact := stacked(c) && (forwards > 0 || (subnets > 0 && p.SOCKS5Port != 0))
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).TextColor(c.Theme().TextMuted).Children(func() {
		ui.Text(c, info).Grow(1).MinWidth(0).MaxLines(1).Ellipsis("…").Tooltip(info)
		detail := func(icon *ui.SVG, label, tip string) {
			ui.Row(c).AlignItems(ui.Center).Gap(5).Tooltip(tip).Children(func() {
				if !compact {
					ui.Icon(c, icon).Size(14, 14)
				}
				ui.Text(c, label).FontSize(13).MaxLines(1)
			})
		}
		if subnets > 0 {
			label := "共享子网  " + p.ProxyNetworks[0]
			if compact || subnets > 1 {
				label = strconv.Itoa(subnets) + " 个子网"
			}
			detail(lucide.Network(), label, "连接时共享子网  "+strings.Join(p.ProxyNetworks, "、"))
		}
		if p.SOCKS5Port != 0 {
			port := strconv.Itoa(int(p.SOCKS5Port))
			address := "SOCKS5  127.0.0.1:" + port
			label := address
			if compact {
				label = "SOCKS5 " + port
			}
			detail(lucide.Router(), label, address)
		}
		if forwards > 0 {
			count := strconv.Itoa(forwards)
			detail(lucide.ArrowRightLeft(), "转发 "+count+" 条", count+" 条本机转发规则")
		}
	})
}

// Each network card addresses its own profile, independently of the overview filter.
func (a *App) networks(c *ui.Context) {
	if a.editing {
		a.editor(c)
		return
	}
	ui.Row(c).FillWidth().Gap(12).Children(func() {
		ui.Column(c).Grow(1).Gap(5).Children(func() {
			if stacked(c) {
				ui.Text(c, "网络配置").FontSize(16).Bold()
			} else {
				section(c, "保存配置，按需连接", "可同时连接多个网络。请为各网络使用不同的监听端口和网段。")
			}
		})
		if action(c, "import-file", "导入 TOML", kit.ButtonOutline, lucide.FileInput(), !a.connected || a.busy) {
			a.importFile()
		}
		if action(c, "new-profile", "新建网络", kit.ButtonPrimary, lucide.Plus(), !a.connected || a.busy) {
			a.edit(Profile{DHCP: true})
		}
	})
	if len(a.profiles) == 0 {
		card(c, func() {
			ui.Text(c, "还没有网络配置").FontSize(21).Bold()
			ui.Text(c, "点击右上方「新建网络」，或导入 TOML 配置。").TextColor(c.Theme().TextMuted)
		})
		return
	}
	for _, p := range a.profiles {
		p := p
		network := a.state(p.ID)
		state := network.ObservedState
		active := isActive(state)
		pending := state == "Running" && network.ConfigPending
		target := deleteTarget{p.ID, p.Revision}
		compactActions := contentWidth(c) < 690
		card(c, func() {
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Text(c, p.Name).Grow(1).MinWidth(0).FontSize(20).Bold().TextColor(c.Theme().Text).MaxLines(1).Ellipsis("…").Tooltip(p.Name)
					if a.portable && compactActions {
						a.networkStartup(c, p)
					}
					if pending {
						kit.Chip(c, kit.ChipOptions{Label: "配置待生效", Color: kit.ColorWarning, Variant: kit.ChipSoft}).AlignSelf(ui.Center)
					}
					tag, color := stateLabel(state), kit.ColorDefault
					switch state {
					case "Stopped":
						tag = "已保存"
					case "Running":
						color = kit.ColorSuccess
					}
					kit.Chip(c, kit.ChipOptions{Label: tag, Color: color, Variant: kit.ChipSoft}).AlignSelf(ui.Center)
				})
				networkDetails(c, p)
			})
			if problem := network.LastError; problem != "" {
				ui.Text(c, problem).FontSize(13).TextColor(c.Theme().Danger)
			}
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
				if active {
					if action(c, "stop-"+p.ID, "断开网络", kit.ButtonDestructiveOutline, lucide.PowerOff(), !a.connected || a.busy || state == "Stopping") {
						a.lifecycle("StopNetwork", p)
					}
				} else if action(c, "connect-"+p.ID, "连接", kit.ButtonPrimary, lucide.Power(), !a.connected || a.busy) {
					a.deleting = deleteTarget{}
					a.lifecycle("StartNetwork", p)
				}
				if state == "Running" {
					label := "重新连接"
					if pending {
						label = "应用并重启"
					}
					if action(c, "restart-"+p.ID, label, kit.ButtonOutline, lucide.RotateCw(), !a.connected || a.busy) {
						a.lifecycle("RestartNetwork", p)
					}
				}
				if action(c, "edit-"+p.ID, "编辑配置", kit.ButtonOutline, lucide.Pencil(), !a.connected || a.busy) {
					a.edit(p)
				}
				if a.portable && action(c, "export-"+p.ID, "导出 TOML", kit.ButtonOutline, lucide.Download(), !a.connected || a.busy) {
					a.deleting = deleteTarget{}
					a.exportProfile = p
					a.confirmExport = true
				}
				ui.Spacer(c)
				if a.portable && !compactActions {
					a.networkStartup(c, p)
				}
				if action(c, "delete-"+p.ID, "删除", kit.ButtonDestructiveOutline, lucide.Trash2(), !a.connected || a.busy || active) {
					a.deleting = target
				}
			})
			if !active && a.deleting == target {
				ui.Row(c).FillWidth().Wrap().Gap(10).Children(func() {
					ui.Text(c, "确定删除此配置及其保存的密钥？").TextColor(c.Theme().Danger)
					if action(c, "cancel-delete", "取消", kit.ButtonGhost, nil, false) {
						a.deleting = deleteTarget{}
					}
					if action(c, "confirm-delete", "确认删除", kit.ButtonDanger, nil, !a.connected || a.busy) {
						a.call("DeleteProfile", map[string]any{"profile_id": p.ID, "expected_revision": p.Revision}, func(json.RawMessage) { a.deleting = deleteTarget{}; a.notice = "配置已删除。" })
					}
				})
			}
		})
	}
}

// logs shows only the service's bounded redacted event stream.
func (a *App) logs(c *ui.Context) {
	card(c, func() {
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			section(c, "运行日志", "事件在 Helper 内脱敏并限制容量。")
		})
		if a.snapshot.LogsTruncated {
			a.banner(c, "仅展示最近的日志", "为限制响应大小，较早的事件没有包含在当前视图中。", kit.ColorWarning)
		}
		if a.snapshot.LogPersistenceError != "" {
			a.banner(c, "日志持久化异常", "当前日志可能仅保存在内存中。请在「设置与关于」中导出安全诊断，并检查磁盘空间与目录权限。", kit.ColorWarning)
		}
		form.SearchField(c.Key("log-filter"), &a.logFilter, form.SearchFieldOptions{FullWidth: true, Placeholder: "筛选日志内容"})
		if len(a.snapshot.Logs) == 0 {
			ui.Text(c, "暂时没有运行事件。").TextColor(c.Theme().TextMuted)
		}
		for i := len(a.snapshot.Logs) - 1; i >= 0; i-- {
			v := a.snapshot.Logs[i]
			if name := a.profileName(v.ProfileID); name != "" {
				v.Message = "[" + name + "] " + v.Message
			}
			if a.logFilter != "" && !strings.Contains(strings.ToLower(v.Message), strings.ToLower(a.logFilter)) {
				continue
			}
			ui.Row(c).FillWidth().Gap(12).Padding(9, 0).Children(func() {
				ui.Text(c, logTime(v.Time)).Width(70).FontSize(11).TextColor(c.Theme().TextMuted)
				ui.Text(c, strings.ToUpper(v.Level)).Width(55).FontSize(10).TextColor(c.Theme().Accent)
				ui.Text(c, v.Message).Grow(1).MinWidth(0).FontSize(12).TextColor(c.Theme().Text)
			})
		}
	})
}

// settings offers explicit autoconnect, repair guidance and separate product/upstream metadata.
func (a *App) settings(c *ui.Context) {
	if a.portable {
		a.startupSettings(c)
		card(c, func() {
			section(c, "EasyTier Desktop · "+portablePlatform(), "网络随应用运行，确认退出后断开所有网络。")
			if a.tray != nil {
				hint := "点「收起到托盘」保持后台连接。左键单击托盘图标恢复窗口，右键可断开或退出。"
				if macPortable {
					hint = "关闭窗口后，网络保持连接，应用仅显示在菜单栏。点击菜单栏图标可重新打开窗口、查看节点或退出。"
				}
				ui.Text(c, hint).FontSize(12)
			}
			path, detail := portableStorage()
			kit.Alert(c, kit.AlertOptions{Title: "本机加密保存", Icon: lucide.ShieldCheck(), Status: kit.ColorInfo, Description: detail})
			a.detail(c, "存储位置", path)
			a.detail(c, "桌面端版本", version.Desktop)
			a.detail(c, "EasyTier 版本", version.Core)
			status := "等待自检"
			if a.connected && a.hello.TUNReady && a.hello.RPCAuthenticated {
				status = "双向认证自检通过"
			}
			a.detail(c, "管理接口", status)
			ui.Text(c, "此版本不会自动添加防火墙放行规则。").FontSize(12)
			if action(c, "export-settings", "导出安全诊断", kit.ButtonOutline, lucide.Download(), !a.connected || a.busy) {
				a.exportDiagnostics()
			}
		})
		return
	}
	card(c, func() {
		section(c, "外观与窗口", "只在本机保存外观和窗口位置，不保存网络密钥或运行状态。")
		ui.Row(c).Gap(10).Children(func() {
			for _, choice := range []struct{ value, label string }{{"system", "跟随系统"}, {"light", "浅色"}, {"dark", "深色"}} {
				if action(c, "theme-"+choice.value, choice.label, kit.ButtonOutline, nil, a.preferences.Theme == choice.value) {
					a.chooseTheme(choice.value)
				}
			}
		})
		ui.Text(c, "窗口大小、位置及最大化状态将在关闭时保存，并在下次启动恢复。").FontSize(12).TextColor(c.Theme().TextMuted)
		if action(c, "reset-window", "恢复默认窗口大小", kit.ButtonOutline, nil, false) {
			bounds := a.win.Bounds()
			bounds.Width = 1180
			bounds.Height = 820
			a.win.SetBounds(bounds)
		}
	})
	card(c, func() {
		section(c, "系统服务与授权", "安装和修复由受信安装程序完成，桌面界面始终以普通用户运行。")
		label := "不可用或未授权"
		if a.connected {
			label = "已连接"
		}
		a.detail(c, "Helper 状态", label)
		for i, step := range repairGuidance(a.connectionStatus, runtime.GOOS) {
			ui.Textf(c, "%d. %s", i+1, step).FontSize(12).TextColor(c.Theme().TextMuted)
		}
		if action(c, "settings-refresh", "重新检查服务", kit.ButtonOutline, nil, false) {
			go a.refresh()
		}
	})
	card(c, func() {
		section(c, "开机自动连接", "只有明确启用的配置才会在机器启动后自动恢复，不依赖打开 GUI。")
		if len(a.profiles) == 0 {
			ui.Text(c, "保存网络配置后可设置。").TextColor(c.Theme().TextMuted)
		}
		for _, p := range a.profiles {
			p := p
			ui.Row(c).FillWidth().Gap(14).Children(func() {
				ui.Text(c, p.Name).Grow(1)
				enabled := p.Autoconnect
				if ui.Switch(c.Key("auto-"+p.ID), &enabled).Label("自动连接 " + p.Name).Disabled(!a.connected || a.busy).Changed() {
					a.call("SetAutoconnect", map[string]any{"profile_id": p.ID, "enabled": enabled, "expected_revision": p.Revision}, func(json.RawMessage) { a.notice = "自动连接设置已更新。" })
				}
			})
		}
	})
	card(c, func() {
		section(c, "关于 EasyTier Desktop", "产品版本与上游核心版本独立管理。")
		a.detail(c, "产品版本", placeholder(a.hello.ProductVersion))
		a.detail(c, "EasyTier 版本", placeholder(a.hello.CoreVersion))
		mode := "独立 Helper 系统服务"
		if a.test {
			mode = "独立 Helper · no-TUN 测试进程"
		}
		a.detail(c, "运行模式", mode)
		auth := "未启用"
		if !a.connected {
			auth = "状态未知"
		} else if a.hello.RPCAuthenticated {
			auth = "已启用双向认证"
		}
		a.detail(c, "管理接口认证", auth)
		if a.hello.TUNReady {
			a.detail(c, "构建类型", "Windows x64 个人版 · 本地认证自检通过")
		} else {
			a.detail(c, "发布状态", "验证构建 · 尚未通过三平台完整验收")
		}
		ui.Text(c, "关闭 GUI 不会停止网络。升级与卸载需要完整安装流程；升级可能造成短暂断网。").FontSize(12).TextColor(c.Theme().TextMuted)
		if action(c, "export-settings", "导出安全诊断", kit.ButtonOutline, lucide.Download(), !a.connected || a.busy) {
			a.exportDiagnostics()
		}
	})
	if a.hello.SecurityWarning != "" {
		a.banner(c, "Core RPC 安全说明", a.hello.SecurityWarning, kit.ColorWarning)
	}
}

// logTime tolerates unknown server timestamps without discarding valid snapshots.
func logTime(s string) string {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return "—"
	}
	return t.Local().Format("15:04:05")
}
