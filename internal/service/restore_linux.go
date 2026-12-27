package service

import (
	"easytier.desktop/internal/configstore"
	"easytier.desktop/internal/domain"
	"easytier.desktop/internal/platform"
	"encoding/json"
	"path/filepath"
)

type desired struct {
	Networks map[string]bool `json:"networks"`
	BootID   string          `json:"boot_id"`
}

// Each saved intent applies to its own network. An explicit stop survives
// helper restarts until reboot, without suppressing other boot preferences.
func recoveryTargets(profiles []domain.Profile, saved desired, boot string) []domain.Profile {
	var out []domain.Profile
	if boot == "" {
		return nil
	}
	for _, p := range profiles {
		enabled := p.Autoconnect
		if run, ok := saved.Networks[p.ID]; ok && saved.BootID == boot {
			enabled = run
		}
		if enabled {
			out = append(out, p)
		}
	}
	return out
}

func (s *Service) restore() {
	if !s.startAllowed() || s.adapterErr != nil {
		return
	}
	profiles := s.store.List()
	if s.opts.Profiles != nil {
		// Each GUI launch owns a fresh helper. Only explicit profile preferences
		// carry across launches, even within the same OS boot.
		for _, p := range profiles {
			if p.Autoconnect {
				s.restoreProfile(p)
			}
		}
		return
	}
	var saved desired
	path := filepath.Join(s.opts.StateDir, "desired.json")
	if err := readPrivateJSON(path, 16<<10, &saved); err != nil || (saved.BootID != "" && saved.Networks == nil) {
		s.log("error", "恢复记录不可读，已禁止自动启动")
		return
	}
	for _, p := range recoveryTargets(profiles, saved, platform.BootIdentity()) {
		s.restoreProfile(p)
	}
}

func (s *Service) persistLocked(id string, enabled bool) error {
	if s.opts.Profiles != nil {
		return nil
	}
	d := desired{Networks: map[string]bool{}, BootID: platform.BootIdentity()}
	for k, n := range s.networks {
		d.Networks[k] = n.state.DesiredState == "Running"
	}
	d.Networks[id] = enabled
	b, _ := json.Marshal(d)
	return configstore.AtomicWrite(filepath.Join(s.opts.StateDir, "desired.json"), b)
}
