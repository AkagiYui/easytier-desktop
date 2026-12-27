package configstore

import (
	"crypto/rand"
	"easytier.desktop/internal/domain"
	"encoding/base64"
	"encoding/json"
	"github.com/pelletier/go-toml/v2"
	"slices"
	"strings"
)

// Private values live only in the protected secrets store, never in a Profile.
type FeatureKeys struct {
	Portal string            `json:"portal,omitempty"`
	Groups map[string]string `json:"groups,omitempty"`
}
type portalConfig struct {
	Enabled *bool           `toml:"enabled,omitempty"`
	Listen  string          `toml:"wireguard_listen"`
	Key     string          `toml:"wireguard_private_key,omitempty"`
	Clients []domain.Client `toml:"clients"`
}
type declaration struct {
	Name   string `toml:"group_name"`
	Secret string `toml:"group_secret"`
}
type aclConfig struct {
	V1 struct {
		Chains []domain.Chain `toml:"chains"`
		Group  struct {
			Declares []declaration `toml:"declares"`
			Members  []string      `toml:"members"`
		} `toml:"group"`
	} `toml:"acl_v1"`
}
type fileFeatures struct {
	DNS       domain.DNS    `toml:"dns"`
	Portal    *portalConfig `toml:"vpn_portal_config"`
	ACL       aclConfig     `toml:"acl"`
	ExitNodes []string      `toml:"exit_nodes"`
}

func (d fileFeatures) decode() (domain.Features, FeatureKeys, error) {
	f := domain.Features{DNS: d.DNS, ExitNodes: d.ExitNodes, Chains: d.ACL.V1.Chains, Members: d.ACL.V1.Group.Members}
	k := FeatureKeys{Groups: map[string]string{}}
	if p := d.Portal; p != nil {
		f.Portal = domain.Portal{Enabled: p.Enabled == nil || *p.Enabled, Listen: p.Listen, Clients: p.Clients}
		k.Portal = p.Key
	}
	for _, g := range d.ACL.V1.Group.Declares {
		f.Groups = append(f.Groups, g.Name)
		k.Groups[g.Name] = g.Secret
	}
	if !k.valid(f, false) {
		return f, FeatureKeys{}, ErrInvalid
	}
	return f, k, nil
}
func ImportKeys(text string) (FeatureKeys, error) {
	var d fileFeatures
	if len(text) > 64<<10 || toml.Unmarshal([]byte(text), &d) != nil {
		return FeatureKeys{}, ErrInvalid
	}
	_, k, e := d.decode()
	return k, e
}
func (k FeatureKeys) valid(f domain.Features, required bool) bool {
	if k.Portal != "" || required && f.Portal.Enabled {
		b, e := base64.StdEncoding.DecodeString(k.Portal)
		if e != nil || len(b) != 32 || slices.Equal(b, make([]byte, 32)) {
			return false
		}
	}
	for _, n := range f.Groups {
		if k.Groups[n] == "" || !domain.SafeText(k.Groups[n], 256) {
			return false
		}
	}
	return true
}
func keyName(id string) string { return "features:" + id }
func keysFor(keys map[string]string, p domain.Profile) (FeatureKeys, error) {
	var k FeatureKeys
	if raw, ok := keys[keyName(p.ID)]; ok && json.Unmarshal([]byte(raw), &k) != nil {
		return FeatureKeys{}, ErrStorage
	}
	if !k.valid(p.Features, true) {
		return FeatureKeys{}, ErrStorage
	}
	return k, nil
}
func saveKeys(keys map[string]string, p domain.Profile, updates FeatureKeys) error {
	var k FeatureKeys
	if raw, ok := keys[keyName(p.ID)]; ok && json.Unmarshal([]byte(raw), &k) != nil {
		return ErrStorage
	}
	if updates.Portal != "" {
		k.Portal = updates.Portal
	}
	if p.Features.Portal.Enabled && k.Portal == "" {
		var raw [32]byte
		rand.Read(raw[:])
		k.Portal = base64.StdEncoding.EncodeToString(raw[:])
	}
	groups := map[string]string{}
	for _, n := range p.Features.Groups {
		groups[n] = k.Groups[n]
		if updates.Groups[n] != "" {
			groups[n] = updates.Groups[n]
		}
	}
	k.Groups = groups
	if !k.valid(p.Features, true) {
		return ErrInvalid
	}
	if k.Portal == "" && len(groups) == 0 {
		delete(keys, keyName(p.ID))
		return nil
	}
	b, e := json.Marshal(k)
	if e != nil {
		return e
	}
	keys[keyName(p.ID)] = string(b)
	return nil
}
func (s *Store) Keys(p domain.Profile) (FeatureKeys, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.profiles[p.ID].Revision != p.Revision {
		return FeatureKeys{}, ErrConflict
	}
	return keysFor(s.secrets, p)
}
func validSecrets(profiles map[string]domain.Profile, keys map[string]string) bool {
	for id := range keys {
		if _, ok := profiles[strings.TrimPrefix(id, "features:")]; !ok {
			return false
		}
	}
	for _, p := range profiles {
		if _, err := keysFor(keys, p); err != nil {
			return false
		}
	}
	return true
}
func (k FeatureKeys) addTo(v map[string]any, f domain.Features) error {
	if !k.valid(f, true) {
		return ErrInvalid
	}
	if len(f.ExitNodes) > 0 {
		v["exit_nodes"] = f.ExitNodes
	}
	if f.DNS.Domain != "" || len(f.DNS.Zones) > 0 {
		v["dns"] = f.DNS
	}
	if p := f.Portal; p.Enabled {
		v["vpn_portal_config"] = portalConfig{new(true), p.Listen, k.Portal, p.Clients}
	}
	if len(f.Chains)+len(f.Groups) > 0 {
		var acl aclConfig
		acl.V1.Chains = f.Chains
		acl.V1.Group.Members = f.Members
		for _, n := range f.Groups {
			acl.V1.Group.Declares = append(acl.V1.Group.Declares, declaration{n, k.Groups[n]})
		}
		v["acl"] = acl
	}
	return nil
}
