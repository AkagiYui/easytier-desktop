package desktop

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

// Ask for the destination before retrieving any secrets. The helper never sees
// the path, and the plaintext is never put into the editor or view state.
func (a *App) exportTOML(p Profile) {
	a.busy = true
	a.problem, a.notice = "", ""
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent: a.win, Title: "导出网络配置（含密钥）", DefaultPath: exportName(p.Name),
			Filters: []mygo.FileFilter{{Name: "TOML 配置", Extensions: []string{"toml"}}},
		})
		var problem, notice string
		switch {
		case err != nil:
			problem = "无法打开保存对话框。"
		case path != "" && a.ctx.Err() == nil:
			if !strings.EqualFold(filepath.Ext(path), ".toml") {
				path += ".toml"
			}
			problem = saveTOML(a.ctx, a.client, p, path)
			if problem == "" {
				notice = "已导出 " + filepath.Base(path) + "。文件包含明文密钥，请妥善保管。"
			}
		}
		if a.ctx.Err() == nil {
			a.win.Update(func() {
				a.busy = false
				a.notice, a.problem = notice, problem
			})
		}
	}()
}

func exportName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '-'
		}
		return r
	}, name)
	return "EasyTier-" + strings.Trim(name, " .") + ".toml"
}

func saveTOML(ctx context.Context, client Caller, p Profile, path string) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var result struct {
		TOML []byte `json:"toml"`
	}
	params := map[string]any{"profile_id": p.ID, "expected_revision": p.Revision, "include_secrets": true}
	err := client.Call(ctx, "ExportTOML", params, &result)
	defer clear(result.TOML)
	if err != nil {
		return friendlyError(err)
	}
	if len(result.TOML) == 0 || ctx.Err() != nil {
		return "未取得配置，导出已取消。"
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if os.IsExist(err) {
		return "文件已存在，为避免覆盖原配置，请换一个文件名。"
	}
	if err == nil {
		_, err = f.Write(result.TOML)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			_ = os.Remove(path)
		}
	}
	if err != nil {
		return "无法写入 TOML，请检查保存位置及可用空间。"
	}
	return ""
}
