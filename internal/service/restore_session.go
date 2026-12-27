//go:build windows || darwin

package service

// The current GUI owns every network. Only the explicit profile switch
// authorizes startup. Never replay the previous session's connection state.
func (s *Service) restore() {
	if !s.startAllowed() || s.adapterErr != nil {
		return
	}
	for _, p := range s.store.List() {
		if p.Autoconnect {
			s.restoreProfile(p)
		}
	}
}

// Start and stop requests affect this session alone.
func (s *Service) persistLocked(string, bool) error { return nil }
