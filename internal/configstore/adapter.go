package configstore

// AdapterSeed is private to the local machine and never enters exported TOML.
func (s *Store) AdapterSeed(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if seed := s.adapters[id]; seed != "" {
		return seed
	}
	return id
}

// RememberAdapter preserves the latest concurrent edit and its revision.
func (s *Store) RememberAdapter(id, seed string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.profiles[id]; !ok {
		return ErrNotFound
	}
	if !ValidID(seed) {
		return ErrInvalid
	}
	if s.adapters == nil {
		s.adapters = make(map[string]string)
	}
	old, exists := s.adapters[id]
	s.adapters[id] = seed
	if err := s.persist(s.profiles, s.secrets); err != nil {
		if exists {
			s.adapters[id] = old
		} else {
			delete(s.adapters, id)
		}
		return err
	}
	return nil
}
