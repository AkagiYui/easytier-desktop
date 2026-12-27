// Package domain contains safe public models shared by Helper and GUI.
package domain

// Profile is configuration metadata; the network secret is never returned.
type Profile struct {
	Features        Features      `json:"features,omitzero"`
	ID              string        `json:"id"`
	Name            string        `json:"name"`
	NetworkName     string        `json:"network_name"`
	Hostname        string        `json:"hostname"`
	IPv4            string        `json:"ipv4"`
	DHCP            bool          `json:"dhcp"`
	Peers           []string      `json:"peers"`
	Listeners       []string      `json:"listeners"`
	SecureMode      bool          `json:"secure_mode,omitempty"`
	DHCPv6          bool          `json:"dhcpv6,omitempty"`
	Flags           NetworkFlags  `json:"flags,omitzero"`
	Policy          TrafficPolicy `json:"traffic,omitzero"`
	SOCKS5Port      uint16        `json:"socks5_port,omitempty"`
	Forwards        []PortForward `json:"port_forward,omitempty"`
	MappedListeners []string      `json:"mapped_listeners,omitempty"`
	ProxyNetworks   []string      `json:"proxy_networks,omitempty"`
	ManualRoutes    bool          `json:"manual_routes,omitempty"`
	Routes          []string      `json:"routes,omitempty"`
	Revision        uint64        `json:"revision"`
	HasSecret       bool          `json:"has_secret"`
	Autoconnect     bool          `json:"autoconnect"`
}

// Node deliberately excludes the raw upstream Config field.
type Node struct {
	InstanceID string `json:"instance_id"`
	Hostname   string `json:"hostname"`
	IPv4       string `json:"ipv4"`
	PeerID     string `json:"peer_id"`
}

// Peer is a sanitized connected peer summary.
type Peer struct {
	Route        string  `json:"route,omitempty"`
	Protocol     string  `json:"protocol,omitempty"`
	Loss         string  `json:"loss,omitempty"`
	NAT          string  `json:"nat,omitempty"`
	Version      string  `json:"version,omitempty"`
	LatencyKnown bool    `json:"latency_known,omitempty"`
	ID           string  `json:"id"`
	Hostname     string  `json:"hostname"`
	IPv4         string  `json:"ipv4"`
	LatencyMS    float64 `json:"latency_ms"`
	RXBytes      uint64  `json:"rx_bytes"`
	TXBytes      uint64  `json:"tx_bytes"`
}

// Traffic holds monotonically sampled byte counters, not fabricated rates.
type Traffic struct {
	RXBytes uint64 `json:"rx_bytes"`
	TXBytes uint64 `json:"tx_bytes"`
}

// Log records only fixed product events and never raw Core stdout.
type Log struct {
	ProfileID string `json:"profile_id,omitempty"`
	Time      string `json:"time"`
	Level     string `json:"level"`
	Message   string `json:"message"`
}

// Snapshot is a single consistent view of the helper, keyed by saved profile ID.
type Snapshot struct {
	EventEpoch              string                  `json:"event_epoch"`
	SamplingIntervalSeconds int                     `json:"sampling_interval_seconds"`
	Networks                map[string]NetworkState `json:"networks"`
	LogsTruncated           bool                    `json:"logs_truncated"`
	LogPersistenceError     string                  `json:"log_persistence_error,omitempty"`
	Logs                    []Log                   `json:"logs"`
	Sequence                uint64                  `json:"sequence"`
	Operations              map[string]Operation    `json:"operations"`
}

// NetworkState contains evidence from exactly one supervised network.
type NetworkState struct {
	ConfigPending  bool    `json:"config_pending,omitempty"`
	PeersTotal     int     `json:"peers_total"`
	PeersTruncated bool    `json:"peers_truncated"`
	DesiredState   string  `json:"desired_state"`
	ObservedState  string  `json:"observed_state"`
	Node           Node    `json:"node"`
	Peers          []Peer  `json:"peers"`
	Traffic        Traffic `json:"traffic"`
	LastError      string  `json:"last_error"`
	SampledAt      string  `json:"sampled_at"`
}

// Operation is a bounded long-operation record surviving GUI disconnection.
type Operation struct {
	ProfileID  string `json:"profile_id"`
	ID         string `json:"id"`
	Method     string `json:"method"`
	Status     string `json:"status"`
	Error      string `json:"error,omitempty"`
	StartedAt  string `json:"started_at"`
	FinishedAt string `json:"finished_at,omitempty"`
}

// Event is an ordered invalidation notice; clients use its accompanying authoritative snapshot.
type Event struct {
	Sequence uint64 `json:"sequence"`
	Kind     string `json:"kind"`
	Time     string `json:"time"`
}

// EventBatch supports bounded long-poll subscription and explicit loss/restart recovery.
type EventBatch struct {
	Epoch          string    `json:"epoch"`
	NextSequence   uint64    `json:"next_sequence"`
	Events         []Event   `json:"events"`
	ResyncRequired bool      `json:"resync_required"`
	Snapshot       *Snapshot `json:"snapshot,omitempty"`
}
