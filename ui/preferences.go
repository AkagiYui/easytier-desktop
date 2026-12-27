package desktop

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Preferences contains only presentation choices, never profiles, secrets or runtime state.
type Preferences struct {
	Theme string `json:"theme"`
}

// preferenceDirectory uses the ordinary user's platform-specific configuration directory.
func preferenceDirectory() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "easytier-desktop"), nil
}

// readPreferenceJSON bounds user-controlled input and rejects malformed/trailing documents.
func readPreferenceJSON(path string, value any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 16385))
	if err != nil {
		return err
	}
	if len(b) > 16384 {
		return errors.New("preferences exceed limit")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err = dec.Decode(value); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("trailing preference data")
	}
	return nil
}

// writePreferenceJSON replaces a bounded presentation document without following a destination symlink.
func writePreferenceJSON(path string, value any) error {
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if len(b) > 16384 {
		return errors.New("preferences exceed limit")
	}
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".preferences-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err = f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// loadPreferences tolerates absence but reports corruption instead of treating it as saved state.
func loadPreferences(dir string) (Preferences, error) {
	p := Preferences{Theme: "system"}
	err := readPreferenceJSON(filepath.Join(dir, "appearance.json"), &p)
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return Preferences{Theme: "system"}, err
	}
	switch p.Theme {
	case "system", "light", "dark":
		return p, nil
	default:
		return Preferences{Theme: "system"}, errors.New("unsupported theme")
	}
}

// windowPreferenceStore stores only the framework's whitelisted geometry structure.
type windowPreferenceStore struct{ dir string }

func (s windowPreferenceStore) LoadWindowStates() (map[string]mygo.WindowState, error) {
	var states map[string]mygo.WindowState
	err := readPreferenceJSON(filepath.Join(s.dir, "windows.json"), &states)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for key, st := range states {
		if key != "main" || st.Width < minWindowWidth || st.Height < minWindowHeight || st.Width > 16384 || st.Height > 16384 || st.X < -1000000 || st.X > 1000000 || st.Y < -1000000 || st.Y > 1000000 {
			delete(states, key)
		}
	}
	return states, nil
}
func (s windowPreferenceStore) SaveWindowStates(states map[string]mygo.WindowState) error {
	safe := map[string]mygo.WindowState{}
	if st, ok := states["main"]; ok {
		safe["main"] = st
	}
	return writePreferenceJSON(filepath.Join(s.dir, "windows.json"), safe)
}

// mygoui applies the palette for the chosen native appearance in App.view.
func appearanceTheme(mode string, systemDark bool) *ui.Theme {
	if mode == "dark" || (mode == "system" && systemDark) {
		return ui.DarkTheme()
	}
	return ui.LightTheme()
}

// chooseTheme changes only a local appearance preference and persists it atomically.
func (a *App) chooseTheme(mode string) {
	a.preferences.Theme = mode
	a.theme = appearanceTheme(mode, mygo.Theme.IsDark())
	if a.preferenceDir == "" {
		a.problem = "无法取得用户配置目录，外观设置仅在本次运行生效。"
		return
	}
	if err := writePreferenceJSON(filepath.Join(a.preferenceDir, "appearance.json"), a.preferences); err != nil {
		a.problem = "无法保存外观设置；当前窗口已应用，但下次启动可能恢复默认。"
	}
}
