package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// TestAppearancePersistenceIsBoundedAndPresentationOnly exercises real disk round trips.
func TestAppearancePersistenceIsBoundedAndPresentationOnly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "appearance.json")
	if err := writePreferenceJSON(path, Preferences{Theme: "dark"}); err != nil {
		t.Fatal(err)
	}
	p, err := loadPreferences(dir)
	if err != nil || p.Theme != "dark" {
		t.Fatalf("load: %+v %v", p, err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err = json.Unmarshal(b, &fields); err != nil {
		t.Fatal(err)
	}
	if len(fields) != 1 || fields["theme"] != "dark" {
		t.Fatalf("unexpected persisted data: %s", b)
	}
	for _, bad := range []string{`{"theme":"dark","network_secret":"must-not-be-accepted"}`, `{"theme":"unrecognized"}`, `{"theme":"light"} {}`, strings.Repeat("x", 16385)} {
		if err = os.WriteFile(path, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		p, err = loadPreferences(dir)
		if err == nil || p.Theme != "system" {
			t.Fatalf("corruption accepted: theme=%q error=%v", p.Theme, err)
		}
	}
}

// TestWindowGeometryStore excludes unknown windows and unreasonable persisted dimensions.
func TestWindowGeometryStore(t *testing.T) {
	store := windowPreferenceStore{dir: t.TempDir()}
	want := mygo.WindowState{X: 25, Y: 40, Width: 1180, Height: 820, Maximized: true}
	if err := store.SaveWindowStates(map[string]mygo.WindowState{"main": want, "untrusted": {Width: 2000, Height: 1200}}); err != nil {
		t.Fatal(err)
	}
	got, err := store.LoadWindowStates()
	if err != nil || len(got) != 1 || got["main"] != want {
		t.Fatalf("geometry: %+v %v", got, err)
	}
	if err = writePreferenceJSON(filepath.Join(store.dir, "windows.json"), map[string]mygo.WindowState{"main": {Width: 999999, Height: 820}}); err != nil {
		t.Fatal(err)
	}
	got, err = store.LoadWindowStates()
	if err != nil || len(got) != 0 {
		t.Fatal("unsafe geometry retained")
	}
}

// TestCanonicalOperationResults catches the uppercase service-state regression.
func TestCanonicalOperationResults(t *testing.T) {
	for _, tc := range []struct{ state, want string }{{"Running", "正在执行"}, {"Succeeded", "已完成"}, {"Failed", "失败"}, {"Interrupted", "中断"}, {"unknown", "核对"}} {
		title, _ := operationPresentation(Operation{ID: "op-1", Method: "StartNetwork", Status: tc.state})
		if !strings.Contains(title, tc.want) {
			t.Fatalf("%s: %s", tc.state, title)
		}
	}
}

// TestThemePagesRender checks real native view layout under both semantic palettes.
func TestThemePagesRender(t *testing.T) {
	for _, mode := range []string{"light", "dark"} {
		a := &App{page: "settings", theme: appearanceTheme(mode, false), preferences: Preferences{Theme: mode}}
		tt := ui.NewTester(a.view, 1180, 1000)
		if !tt.HasText("外观与窗口") || !tt.HasText("管理接口") || tt.HasText("重新检查服务") {
			t.Fatalf("%s: settings missing", mode)
		}
		a.page = "networks"
		a.edit(Profile{DHCP: true})
		tt.Frame()
		if !tt.HasText("保存配置") {
			t.Fatalf("%s: form missing", mode)
		}
	}
	if !appearanceTheme("system", true).Dark || appearanceTheme("system", false).Dark {
		t.Fatal("system appearance ignored")
	}
}

// presenceRecorder records one lease without needing a desktop or a real Helper.
type presenceRecorder struct {
	cancel context.CancelFunc
	method string
	params map[string]any
}

func (r *presenceRecorder) Call(_ context.Context, method string, params any, _ any) error {
	r.method = method
	r.params = params.(map[string]any)
	r.cancel()
	return nil
}

// TestPresenceUsesEphemeralLease ensures foreground signalling cannot become a network action.
func TestPresenceUsesEphemeralLease(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	r := &presenceRecorder{cancel: cancel}
	a := &App{ctx: ctx, client: r, sessionID: newSessionID()}
	a.foreground.Store(true)
	a.presence()
	if len(a.sessionID) != 32 || r.method != "SetPresence" || r.params["foreground"] != true || r.params["session_id"] != a.sessionID {
		t.Fatalf("bad lease: %+v", r)
	}
	for _, tc := range []struct {
		err  error
		want string
	}{{errors.New("UNAUTHORIZED"), "unauthorized"}, {errors.New("VERSION_MISMATCH"), "incompatible"}, {context.DeadlineExceeded, "timeout"}, {nil, "ready"}} {
		if got := connectionKind(tc.err); got != tc.want {
			t.Fatalf("repair state %s != %s", got, tc.want)
		}
	}
}
