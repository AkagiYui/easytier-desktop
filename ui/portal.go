package desktop

import (
	"encoding/json"
	"github.com/egoist/mygo"
	"os"
)

// The ordinary GUI owns the save dialog. The helper never receives a path.
func (a *App) exportPortal(name string) {
	profile := a.draft
	a.call("ExportPortalClient", map[string]any{"profile_id": profile.ID, "expected_revision": profile.Revision, "name": name}, func(raw json.RawMessage) {
		var result struct {
			Config string `json:"config"`
		}
		if json.Unmarshal(raw, &result) != nil || result.Config == "" {
			a.problem = "客户端尚未就绪，请稍后再试。"
			return
		}
		go func() {
			path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: a.win, Title: "导出 WireGuard 配置（含私钥）", DefaultPath: name + ".conf", Filters: []mygo.FileFilter{{Name: "WireGuard", Extensions: []string{"conf"}}}})
			if err != nil || path == "" {
				return
			}
			f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err == nil {
				_, err = f.WriteString(result.Config)
				if closeErr := f.Close(); err == nil {
					err = closeErr
				}
				if err != nil {
					_ = os.Remove(path)
				}
			}
			a.win.Update(func() {
				if err != nil {
					a.problem = "导出失败，请使用未占用的新文件名。"
				} else {
					a.notice = "已导出客户端私钥和配置。请将 Endpoint 中的通配地址改为客户端可达的主机地址。"
				}
			})
		}()
	})
}
