// Package configstore owns protected configuration and separately stored network secrets.
package configstore

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"

	"easytier.desktop/internal/domain"
	"github.com/pelletier/go-toml/v2"
)

var ErrStorage = errors.New("protected profile storage unavailable")
var ErrConflict = errors.New("revision conflict")
var ErrNotFound = errors.New("profile not found")
var ErrDERP = fmt.Errorf("%w: DERP identity requirements", ErrInvalid)
var ErrInvalid = errors.New("configuration invalid")
var idPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)

// ValidID ensures identifiers can never become paths or command options.
func ValidID(s string) bool { return idPattern.MatchString(s) }

// NewID uses an operating-system cryptographic random source.
func NewID() string {
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b[:])
}

// Store serializes revisions and writes its state atomically.
type Store struct {
	mu              sync.Mutex
	dir             string
	profiles        map[string]domain.Profile
	secrets         map[string]string
	generation      string
	adapters        map[string]string
	commitProtected func([]byte, []byte) error
}
type disk struct {
	Adapters map[string]string         `json:"adapters,omitempty"`
	Schema   int                       `json:"schema"`
	Profiles map[string]domain.Profile `json:"profiles"`
}

// New opens a protected existing store or creates an empty one; corruption is fatal.
func New(dir string) (*Store, error) {
	if !filepath.IsAbs(dir) {
		return nil, errors.New("state directory must be absolute")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !PrivatePermissions(dir, info) {
		return nil, errors.New("state directory permissions must be 0700")
	}
	s := &Store{dir: dir, profiles: map[string]domain.Profile{}, secrets: map[string]string{}}
	var pointer struct {
		Generation string `json:"generation"`
	}
	sourceDir := dir
	if e := readJSON(filepath.Join(dir, "current.json"), &pointer); e == nil {
		if !ValidID(pointer.Generation) {
			return nil, errors.New("invalid configuration generation")
		}
		s.generation = pointer.Generation
		genRoot := filepath.Join(dir, "generations")
		parent, e := os.Lstat(genRoot)
		if e != nil || !parent.IsDir() || parent.Mode()&os.ModeSymlink != 0 || !PrivatePermissions(genRoot, parent) {
			return nil, errors.New("unsafe generation parent")
		}
		sourceDir = filepath.Join(genRoot, pointer.Generation)
		info, e := os.Lstat(sourceDir)
		if e != nil || !info.IsDir() || !PrivatePermissions(sourceDir, info) {
			return nil, errors.New("unsafe configuration generation")
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	var d disk
	if err := readJSON(filepath.Join(sourceDir, "profiles.json"), &d); err != nil && (s.generation != "" || !errors.Is(err, os.ErrNotExist)) {
		return nil, err
	}
	if (s.generation != "" && (d.Schema != 1 || d.Profiles == nil)) || (d.Schema != 0 && d.Schema != 1) {
		return nil, errors.New("unsupported configuration schema")
	}
	s.adapters = d.Adapters
	if d.Profiles != nil {
		s.profiles = d.Profiles
	}
	if err := readJSON(filepath.Join(sourceDir, "secrets.json"), &s.secrets); err != nil && (s.generation != "" || !errors.Is(err, os.ErrNotExist)) {
		return nil, err
	}
	if s.secrets == nil || !validSecrets(s.profiles, s.secrets) {
		return nil, errors.New("stored secrets are invalid")
	}
	for id, p := range s.profiles {
		if !ValidID(id) || id != p.ID || Validate(p, s.secrets[id]) != nil {
			return nil, errors.New("stored configuration is invalid")
		}
		p.HasSecret = s.secrets[id] != ""
		s.profiles[id] = p
	}
	return s, nil
}
func readJSON(path string, v any) error {
	info, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if !info.Mode().IsRegular() || !PrivatePermissions(path, info) || info.Size() > 1<<20 {
		return errors.New("unsafe state file")
	}
	b, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if e = d.Decode(v); e != nil {
		return e
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return errors.New("trailing state data")
	}
	return nil
}

// AtomicWrite commits a mode-0600 file and syncs both file and parent directory.
func AtomicWrite(path string, b []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".write-*")
	if e != nil {
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(b)
	}
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	if e = os.Rename(name, path); e != nil {
		return e
	}
	d, e := os.Open(filepath.Dir(path))
	if e == nil {
		defer d.Close()
		_ = d.Sync()
	}
	return nil
}

// persist uses an atomic pointer to a complete immutable metadata+secret generation.
// A crash before pointer replacement leaves the prior committed pair authoritative.
func (s *Store) persist(p map[string]domain.Profile, secrets map[string]string) error {
	if len(p) > 64 {
		return ErrInvalid
	}
	adapters := make(map[string]string)
	for id, seed := range s.adapters {
		if _, ok := p[id]; ok {
			adapters[id] = seed
		}
	}
	pb, e := json.Marshal(disk{Schema: 1, Profiles: p, Adapters: adapters})
	if e != nil {
		return e
	}
	sb, e := json.Marshal(secrets)
	if e != nil {
		return e
	}
	if len(pb) > 128<<10 || len(sb) > 1<<20 {
		return ErrInvalid
	}
	if s.commitProtected != nil {
		defer clear(sb)
		if err := s.commitProtected(pb, sb); err != nil {
			return fmt.Errorf("%w: %w", ErrStorage, err)
		}
		return nil
	}
	root := filepath.Join(s.dir, "generations")
	if e = os.MkdirAll(root, 0700); e != nil {
		return e
	}
	st, e := os.Lstat(root)
	if e != nil || !st.IsDir() || !PrivatePermissions(root, st) {
		return errors.New("unsafe generation directory")
	}
	id := NewID()
	dest := filepath.Join(root, id)
	if e = os.Mkdir(dest, 0700); e != nil {
		return e
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(dest)
		}
	}()
	if e = AtomicWrite(filepath.Join(dest, "profiles.json"), pb); e != nil {
		return e
	}
	if e = AtomicWrite(filepath.Join(dest, "secrets.json"), sb); e != nil {
		return e
	}
	r, e := os.Open(root)
	if e != nil {
		return e
	}
	_ = r.Sync()
	_ = r.Close()
	pointer, _ := json.Marshal(map[string]string{"generation": id})
	if e = AtomicWrite(filepath.Join(s.dir, "current.json"), pointer); e != nil {
		return e
	}
	committed = true
	prior := s.generation
	s.generation = id
	// Retain one protected previous generation for recovery, bound disk use across edits.
	if entries, e := os.ReadDir(root); e == nil {
		for _, entry := range entries {
			if entry.IsDir() && ValidID(entry.Name()) && entry.Name() != id && entry.Name() != prior {
				_ = os.RemoveAll(filepath.Join(root, entry.Name()))
			}
		}
	}
	return nil
}
func copyProfile(p domain.Profile) domain.Profile {
	p.Features = p.Features.Clone()
	p.Policy = p.Policy.Clone()
	p.Forwards = slices.Clone(p.Forwards)
	p.MappedListeners = slices.Clone(p.MappedListeners)
	p.ProxyNetworks = slices.Clone(p.ProxyNetworks)
	p.Routes = slices.Clone(p.Routes)
	p.Peers = append([]string{}, p.Peers...)
	p.Listeners = append([]string{}, p.Listeners...)
	return p
}

// List returns sorted copies without any network secret.
func (s *Store) List() []domain.Profile {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := make([]domain.Profile, 0, len(s.profiles))
	for _, v := range s.profiles {
		p = append(p, copyProfile(v))
	}
	sort.Slice(p, func(i, j int) bool {
		if p[i].Name == p[j].Name {
			return p[i].ID < p[j].ID
		}
		return p[i].Name < p[j].Name
	})
	return p
}

// Get reads a public profile and its private secret only inside Helper.
func (s *Store) Get(id string) (domain.Profile, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.profiles[id]
	if !ok {
		return p, "", ErrNotFound
	}
	return copyProfile(p), s.secrets[id], nil
}

// Save validates a complete business model, applies an optimistic revision and commits it.
func (s *Store) Save(p domain.Profile, secret string, revision uint64) (domain.Profile, error) {
	return s.SaveWithKeys(p, secret, revision, FeatureKeys{})
}
func (s *Store) SaveWithKeys(p domain.Profile, secret string, revision uint64, updates FeatureKeys) (domain.Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, exists := s.profiles[p.ID]
	if p.ID == "" {
		if len(s.profiles) >= 64 {
			return p, ErrInvalid
		}
		if revision != 0 {
			return p, ErrConflict
		}
		p.ID = NewID()
	} else if !ValidID(p.ID) {
		return p, ErrInvalid
	} else if !exists {
		return p, ErrNotFound
	}
	if exists && old.Revision != revision {
		return p, ErrConflict
	}
	if secret == "" && exists {
		secret = s.secrets[p.ID]
	}
	if e := Validate(p, secret); e != nil {
		return p, e
	}
	p.Revision = revision + 1
	p.HasSecret = true
	p.Autoconnect = old.Autoconnect
	np := map[string]domain.Profile{}
	ns := map[string]string{}
	for k, v := range s.profiles {
		np[k] = v
	}
	for k, v := range s.secrets {
		ns[k] = v
	}
	np[p.ID] = copyProfile(p)
	ns[p.ID] = secret
	if err := saveKeys(ns, p, updates); err != nil {
		return p, err
	}
	if e := s.persist(np, ns); e != nil {
		return p, e
	}
	s.profiles = np
	s.secrets = ns
	return copyProfile(p), nil
}

// Delete removes a profile only if the caller observed its current revision.
func (s *Store) Delete(id string, revision uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.profiles[id]
	if !ok {
		return ErrNotFound
	}
	if p.Revision != revision {
		return ErrConflict
	}
	np := map[string]domain.Profile{}
	ns := map[string]string{}
	for k, v := range s.profiles {
		if k != id {
			np[k] = v
		}
	}
	for k, v := range s.secrets {
		if k != id && k != keyName(id) {
			ns[k] = v
		}
	}
	if e := s.persist(np, ns); e != nil {
		return e
	}
	s.profiles = np
	s.secrets = ns
	delete(s.adapters, id)
	return nil
}

// SetAutoconnect changes the startup preference of exactly one profile.
func (s *Store) SetAutoconnect(id string, enabled bool, revision uint64) (domain.Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.profiles[id]
	if !ok {
		return p, ErrNotFound
	}
	if p.Revision != revision {
		return p, ErrConflict
	}
	np := map[string]domain.Profile{}
	for k, v := range s.profiles {
		np[k] = v
	}
	p.Autoconnect = enabled
	p.Revision++
	np[id] = p
	if e := s.persist(np, s.secrets); e != nil {
		return p, e
	}
	s.profiles = np
	return p, nil
}

// Validate restricts fields that influence privileged networking to the supported options.
func Validate(p domain.Profile, secret string) error {
	if strings.TrimSpace(p.Name) == "" || !domain.SafeText(p.Name, 100) || strings.TrimSpace(p.NetworkName) == "" || !domain.SafeText(p.NetworkName, 100) || !domain.SafeText(p.Hostname, 63) || len(secret) < 1 || len(secret) > 256 || !domain.SafeText(secret, 256) {
		return ErrInvalid
	}
	if p.IPv4 != "" && !domain.ValidVirtualIPv4(p.IPv4) {
		return ErrInvalid
	}
	if p.DHCP && p.IPv4 != "" {
		return ErrInvalid
	}
	if !p.Features.Valid(p.IPv4) || !p.Policy.Valid() || !p.ValidGateway() {
		return ErrInvalid
	}
	if !p.Flags.Valid() || !domain.ValidSubnets(p.Routes) || !domain.ValidSubnets(p.ProxyNetworks) ||
		domain.SubnetsOverlap(p.Routes, p.ProxyNetworks) || (!p.ManualRoutes && len(p.Routes) > 0) || len(p.MappedListeners) > 8 {
		return ErrInvalid
	}
	for _, v := range p.MappedListeners {
		if !domain.ValidEndpoint(v, false) {
			return ErrInvalid
		}
	}
	if domain.HasDERP(p.Peers) && (!p.SecureMode || !domain.ValidDERPName(p.NetworkName) || !domain.ValidDERPSecret(secret)) {
		return ErrDERP
	}
	if len(p.Peers) > domain.MaxPeers || len(p.Listeners) > 8 {
		return ErrInvalid
	}
	for _, v := range p.Peers {
		if !domain.ValidEndpoint(v, false) && domain.DERPKey(v) == "" {
			return ErrInvalid
		}
	}
	for _, v := range p.Listeners {
		if !domain.ValidEndpoint(v, true) {
			return ErrInvalid
		}
	}
	return nil
}

// Flag defaults with inverted UI switches are normalized at the TOML boundary.
type fileFlags struct {
	domain.NetworkFlags
	domain.TrafficPolicy
	DisableTCP      *bool  `toml:"disable_tcp_hole_punching,omitempty"`
	DefaultProtocol string `toml:"default_protocol,omitempty"`
	EnableIPv6      *bool  `toml:"enable_ipv6,omitempty"`
	BindDevice      *bool  `toml:"bind_device,omitempty"`
	MultiThread     *bool  `toml:"multi_thread,omitempty"`
	ExitNode        bool   `toml:"enable_exit_node,omitempty"`
	AcceptDNS       bool   `toml:"accept_dns"`
	DisableUPnP     bool   `toml:"disable_upnp,omitempty"`
}

// Import strictly decodes the supported TOML surface; privileged fields are rejected.
func Import(text string) (domain.Profile, string, error) {
	if len(text) > 64<<10 {
		return domain.Profile{}, "", ErrInvalid
	}
	var d struct {
		fileFeatures
		Secure *struct {
			Enabled bool `toml:"enabled"`
		} `toml:"secure_mode"`
		DHCPv6          bool                 `toml:"dhcpv6"`
		Name            string               `toml:"instance_name"`
		Hostname        string               `toml:"hostname"`
		IPv4            string               `toml:"ipv4"`
		DHCP            bool                 `toml:"dhcp"`
		Listeners       []string             `toml:"listeners"`
		SOCKS           *string              `toml:"socks5_proxy"`
		Forwards        []domain.PortForward `toml:"port_forward"`
		Flags           fileFlags            `toml:"flags"`
		MappedListeners []string             `toml:"mapped_listeners"`
		Routes          *[]string            `toml:"routes"`
		Proxy           []struct {
			CIDR string `toml:"cidr"`
		} `toml:"proxy_network"`
		Network struct {
			Name   string `toml:"network_name"`
			Secret string `toml:"network_secret"`
		} `toml:"network_identity"`
		Peers []struct {
			URI string `toml:"uri"`
		} `toml:"peer"`
	}
	dec := toml.NewDecoder(strings.NewReader(text))
	dec.DisallowUnknownFields()
	if dec.Decode(&d) != nil {
		return domain.Profile{}, "", ErrInvalid
	}
	p := domain.Profile{Name: d.Name, NetworkName: d.Network.Name, Hostname: d.Hostname, IPv4: d.IPv4, DHCP: d.DHCP, Listeners: d.Listeners}
	f := d.Flags
	features, _, err := d.fileFeatures.decode()
	if err != nil {
		return domain.Profile{}, "", err
	}
	p.Features = features
	p.Features.AcceptDNS = f.AcceptDNS
	p.Features.ExitNode = f.ExitNode
	if f.DefaultProtocol != "" && f.DefaultProtocol != "tcp" && f.DefaultProtocol != "udp" {
		return domain.Profile{}, "", ErrInvalid
	}
	p.Policy = f.TrafficPolicy
	if p.Policy.Receive != nil && *p.Policy.Receive == 0 {
		p.Policy.Receive = nil
	}
	if p.Policy.Relay != nil && *p.Policy.Relay == 0 {
		p.Policy.Relay = nil
	}
	p.Forwards = d.Forwards
	if d.SOCKS != nil {
		addr, ok := strings.CutPrefix(*d.SOCKS, "socks5://")
		port, valid := domain.LocalPort(addr)
		if !ok || !valid {
			return domain.Profile{}, "", ErrInvalid
		}
		p.SOCKS5Port = port
	}
	p.DHCPv6 = d.DHCPv6
	p.Flags = f.NetworkFlags
	p.Flags.SingleThread = f.MultiThread != nil && !*f.MultiThread
	if p.Flags.Compression == "None" {
		p.Flags.Compression = ""
	}
	p.Flags.EnableTCP = f.DisableTCP != nil && !*f.DisableTCP
	p.Flags.PreferUDP = f.DefaultProtocol == "udp"
	p.Flags.DisableIPv6 = f.EnableIPv6 != nil && !*f.EnableIPv6
	p.Flags.NoBindDevice = f.BindDevice != nil && !*f.BindDevice
	p.MappedListeners = d.MappedListeners
	if d.Routes != nil {
		p.ManualRoutes = true
		p.Routes = *d.Routes
	}
	for _, item := range d.Proxy {
		p.ProxyNetworks = append(p.ProxyNetworks, item.CIDR)
	}
	if p.Name == "" {
		p.Name = p.NetworkName
	}
	for _, v := range d.Peers {
		p.Peers = append(p.Peers, v.URI)
	}
	p.SecureMode = domain.HasDERP(p.Peers)
	if d.Secure != nil {
		p.SecureMode = d.Secure.Enabled
	}
	p.HasSecret = d.Network.Secret != ""
	if e := Validate(p, d.Network.Secret); e != nil {
		return p, "", e
	}
	return p, d.Network.Secret, nil
}

// Render produces a fresh allowlisted runtime config; the caller stores it in a private directory.
func Render(p domain.Profile, secret, instanceID, rpc string, noTUN bool) ([]byte, error) {
	return (FeatureKeys{}).Render(p, secret, instanceID, rpc, noTUN)
}
func (keys FeatureKeys) Render(p domain.Profile, secret, instanceID, rpc string, noTUN bool) ([]byte, error) {
	return keys.encode(p, secret, instanceID, true)
}

// ExportTOML takes one revision-consistent snapshot. The result is sensitive:
// never place it in the request ledger, diagnostics or a runtime directory.
func (s *Store) ExportTOML(id string, revision uint64) ([]byte, error) {
	p, secret, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	if p.Revision != revision {
		return nil, ErrConflict
	}
	keys, err := s.Keys(p)
	if err != nil {
		return nil, err
	}
	return keys.encode(p, secret, "", false)
}

func (keys FeatureKeys) encode(p domain.Profile, secret, instanceID string, runtime bool) ([]byte, error) {
	if e := Validate(p, secret); e != nil {
		return nil, e
	}
	v := map[string]any{"instance_name": p.Name, "hostname": p.Hostname, "dhcp": p.DHCP, "listeners": p.Listeners, "network_identity": map[string]any{"network_name": p.NetworkName, "network_secret": secret}}
	if p.IPv4 != "" {
		v["ipv4"] = p.IPv4
	}
	if p.SecureMode {
		v["secure_mode"] = map[string]bool{"enabled": true}
	}
	if p.DHCPv6 {
		v["dhcpv6"] = true
	}
	if err := keys.addTo(v, p.Features); err != nil {
		return nil, err
	}
	if runtime {
		v["instance_id"] = instanceID
	} else if portal := p.Features.Portal; !portal.Enabled && portal.Listen != "" {
		// Preserve disabled portal settings without enabling them at runtime.
		v["vpn_portal_config"] = portalConfig{new(false), portal.Listen, keys.Portal, portal.Clients}
	}
	flags := fileFlags{MultiThread: new(!p.Flags.SingleThread), ExitNode: p.Features.ExitNode, AcceptDNS: p.Features.AcceptDNS, NetworkFlags: p.Flags, TrafficPolicy: p.Policy, DisableTCP: new(!p.Flags.EnableTCP)}
	if p.SOCKS5Port != 0 {
		v["socks5_proxy"] = fmt.Sprintf("socks5://127.0.0.1:%d", p.SOCKS5Port)
	}
	if len(p.Forwards) > 0 {
		v["port_forward"] = p.Forwards
	}
	if p.Flags.PreferUDP {
		flags.DefaultProtocol = "udp"
	}
	if p.Flags.DisableIPv6 {
		flags.EnableIPv6 = new(bool)
	}
	if p.Flags.NoBindDevice {
		flags.BindDevice = new(bool)
	}
	if len(p.MappedListeners) > 0 {
		v["mapped_listeners"] = p.MappedListeners
	}
	if p.ManualRoutes {
		v["routes"] = append([]string{}, p.Routes...)
	}
	if len(p.ProxyNetworks) > 0 {
		var proxy []map[string]string
		for _, cidr := range p.ProxyNetworks {
			proxy = append(proxy, map[string]string{"cidr": cidr})
		}
		v["proxy_network"] = proxy
	}
	peers := []map[string]string{}
	for _, uri := range p.Peers {
		peers = append(peers, map[string]string{"uri": uri})
	}
	// Windows cannot route loopback traffic through a physical NIC. Keep
	// explicitly local-only profiles, including the desktop test, on the host.
	endpoints := append(append([]string{}, p.Listeners...), p.Peers...)
	local := runtime && len(endpoints) > 0
	for _, endpoint := range endpoints {
		u, _ := url.Parse(endpoint) // validated above
		if !net.ParseIP(u.Hostname()).IsLoopback() {
			local = false
			break
		}
	}
	if local {
		flags.BindDevice = new(bool)
		flags.DisableP2P = true
		flags.DisableTCP = new(true)
		flags.Broadcast = false
		flags.P2POnly, flags.LazyP2P, flags.NeedP2P = false, false, false
		flags.DisableUPnP = true
		v["stun_servers"] = []string{}
		v["tcp_stun_servers"] = []string{}
		v["stun_servers_v6"] = []string{}
	}
	v["flags"] = flags
	v["peer"] = peers
	return toml.Marshal(v)
}
