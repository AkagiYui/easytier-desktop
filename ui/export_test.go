package desktop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

type exportStub struct{ t *testing.T }

func (e exportStub) Call(_ context.Context, method string, params any, dest any) error {
	p := params.(map[string]any)
	if method != "ExportTOML" || len(p) != 3 || p["profile_id"] != "test" || p["expected_revision"] != uint64(3) || p["include_secrets"] != true {
		e.t.Fatal("wrong export request")
	}
	b, _ := json.Marshal(map[string][]byte{"toml": []byte("dhcp = true\n")})
	return json.Unmarshal(b, dest)
}
func TestExportTOMLFile(t *testing.T) {
	p := Profile{ID: "test", Revision: 3, Name: "../a:b"}
	name := exportName(p.Name)
	if strings.ContainsAny(name, `/\:`) || !strings.HasSuffix(name, ".toml") {
		t.Fatal(name)
	}
	path := filepath.Join(t.TempDir(), name)
	if msg := saveTOML(context.Background(), exportStub{t}, p, path); msg != "" {
		t.Fatal(msg)
	}
	stat, err := os.Stat(path)
	if err != nil || runtime.GOOS != "windows" && stat.Mode().Perm()&0077 != 0 {
		t.Fatal("not private")
	}
	if err := os.WriteFile(path, []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	if saveTOML(context.Background(), exportStub{t}, p, path) == "" {
		t.Fatal("overwrote existing file")
	}
	if b, _ := os.ReadFile(path); string(b) != "unchanged" {
		t.Fatal("existing file changed")
	}
}
func TestExportConfirmation(t *testing.T) {
	a := peerExample()
	a.page = "networks"
	tt := ui.NewTester(a.view, minWindowWidth, minWindowHeight)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
	if err := tt.Click("导出 TOML"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.confirmExport || a.exportProfile.ID != "test" || !tt.HasText("选择保存位置") {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if a.confirmExport || a.busy {
		t.Fatal("cancel did not close dialog")
	}
}
func TestResponsiveViews(t *testing.T) {
	a := peerExample()
	a.edit(a.profiles[0])
	a.secret = "draft-value"
	tt := ui.NewTester(a.view, 1180, 820)
	for _, w := range []int{minWindowWidth, 640, 720, 899, 900, 1024, 1180, 1440} {
		tt.SetSize(w, minWindowHeight)
		for _, label := range []string{"基本配置", "网络服务", "取消", "保存配置", "保存并重连"} {
			r, ok := tt.Find(label)
			if !ok || r.X < 0 || r.X+r.W > float32(w)+1 || r.Y < 0 || r.Y+r.H > minWindowHeight+1 {
				t.Errorf("%d: %s out of bounds: %+v", w, label, r)
			}
		}
		if a.secret != "draft-value" {
			t.Fatal("resize lost draft")
		}
	}
	a.page = "nodes"
	tt.SetSize(minWindowWidth, minWindowHeight)
	tt.Frame()
	if err := tt.Click("10.126.0.2"); err != nil || tt.Clipboard() != "10.126.0.2" {
		t.Fatal("compact IP copy failed", err)
	}
}
