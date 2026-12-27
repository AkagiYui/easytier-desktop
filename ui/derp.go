package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"easytier.desktop/internal/domain"
	"github.com/Cyenoch/mygoicons/lucide"
	kit "github.com/Cyenoch/mygoui"
	"github.com/Cyenoch/mygoui/form"
	"github.com/egoist/mygo/ui"
)

const derpPage = "derp"
const maxMapSize = 1 << 20

type derpDraft struct{ source, problem, result string }

func derpMapPeers(data []byte) ([]string, error) {
	var m struct {
		Regions map[uint32]struct {
			RegionID uint32
			Nodes    []struct {
				RegionID                   uint32
				HostName                   string
				DERPPort                   uint16
				STUNOnly, InsecureForTests bool
			}
		}
	}
	if len(data) > maxMapSize || json.Unmarshal(data, &m) != nil || m.Regions == nil || len(m.Regions) > 256 {
		return nil, errors.New("请提供有效的 DERP Map JSON，最大 1 MiB")
	}
	var ids []uint32
	for id := range m.Regions {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var out []string
	for _, id := range ids {
		r := m.Regions[id]
		if id == 0 || id != r.RegionID || r.Nodes == nil || len(r.Nodes) > 32 {
			return nil, errors.New("区域编号或节点数不正确")
		}
		for _, node := range r.Nodes {
			if node.STUNOnly {
				continue
			}
			if node.RegionID != id || node.InsecureForTests || !domain.DERPHost(node.HostName) {
				return nil, fmt.Errorf("区域 %d 含无效节点或不安全的测试节点", id)
			}
			port := node.DERPPort
			if port == 0 {
				port = 443
			}
			out = append(out, fmt.Sprintf("derp://%s:%d", strings.ToLower(node.HostName), port))
		}
	}
	if len(out) == 0 {
		return nil, errors.New("没有可用的 DERP 节点")
	}
	return out, nil
}

// Run a single user-requested download in the ordinary desktop process.
// Neither URLs nor map documents are persisted or passed to the elevated helper.
func fetchMap(ctx context.Context, source string) ([]string, error) {
	u, err := url.Parse(source)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.Port() == "0" || u.Scheme != "https" && u.Scheme != "http" {
		return nil, errors.New("请粘贴 JSON 或不含账号密码的 HTTP(S) 地址")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, errors.New("节点列表地址无效")
	}
	client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) > 3 || next.URL.User != nil || next.URL.Scheme != "https" {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	r, err := client.Do(req)
	if err != nil {
		return nil, errors.New("下载失败，请检查网络、地址和证书")
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return nil, fmt.Errorf("节点列表返回 HTTP %d", r.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxMapSize+1))
	if err != nil {
		return nil, errors.New("读取节点列表失败")
	}
	return derpMapPeers(data)
}

func (a *App) mergeMap(items []string, err error) {
	a.derp.problem, a.derp.result = "", ""
	if err != nil {
		a.derp.problem = err.Error()
		return
	}
	existing := splitLines(a.peerText)
	seen := map[string]bool{}
	for _, v := range existing {
		seen[domain.DERPKey(v)] = true
	}
	var add []string
	for _, v := range items {
		key := domain.DERPKey(v)
		if key != "" && !seen[key] {
			seen[key] = true
			add = append(add, key)
		}
	}
	if len(existing)+len(add) > domain.MaxPeers {
		a.derp.problem = fmt.Sprintf("合并后超过 %d 个节点，请精简列表后再试", domain.MaxPeers)
		return
	}
	if len(add) > 0 {
		if a.peerText != "" && !strings.HasSuffix(a.peerText, "\n") {
			a.peerText += "\n"
		}
		a.peerText += strings.Join(add, "\n")
	}
	a.draft.SecureMode = true
	a.derp.source = ""
	a.derp.result = fmt.Sprintf("已添加 %d 个节点，跳过 %d 个重复地址。已开启安全模式。", len(add), len(items)-len(add))
}

func (a *App) importMap() {
	source := strings.TrimSpace(a.derp.source)
	if strings.HasPrefix(source, "{") {
		a.mergeMap(derpMapPeers([]byte(source)))
		return
	}
	a.busy = true
	go func() {
		peers, err := fetchMap(a.ctx, source)
		if a.ctx.Err() != nil {
			return
		}
		a.win.Update(func() { a.busy = false; a.mergeMap(peers, err) })
	}()
}

func (a *App) derpEditor(c *ui.Context, e draftErrors, panel func(func())) {
	d := &a.derp
	panel(func() {
		section(c, "DERP 中继组网", "没有可直连的初始节点时，可通过兼容的中继服务发现对端。请先升级同一拓扑的所有节点。")
		form.Switch(c.Key("secure-derp"), form.SwitchOptions{On: &a.draft.SecureMode, Label: "安全模式", Disabled: a.busy, Error: e.derp, Description: "DERP 要求网络名称为 3 至 64 个字符，避开常用名称。密钥至少 16 个 UTF-8 字节，含大写、小写、数字、其他字符中的两类。"})
		form.TextArea(c.Key("derp-map"), &d.source, form.TextAreaOptions{Label: "导入节点列表", Placeholder: "粘贴 DERP Map JSON 或 HTTP(S) 地址", FullWidth: true, MinLines: 2, MaxLines: 4, Disabled: a.busy, Error: d.problem})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			hint := "仅添加节点，不会立即连接。请使用可信来源。"
			if d.result != "" {
				hint = d.result
			}
			ui.Text(c, hint).Grow(1).MinWidth(0).FontSize(12).TextColor(c.Theme().TextMuted)
			if action(c, "load-map", "导入并去重", kit.ButtonPrimary, lucide.Plus(), a.busy || strings.TrimSpace(d.source) == "") {
				a.importMap()
			}
		})
	})
	panel(func() {
		section(c, "初始节点", "与基本配置同步。可直接填写 derp://主机名，默认使用 443 端口。")
		form.TextArea(c.Key("derp-peers"), &a.peerText, form.TextAreaOptions{Placeholder: "derp://relay.example.com:443", FullWidth: true, MinLines: 3, MaxLines: 8, Disabled: a.busy, Error: e.peers})
	})
}
