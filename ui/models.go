// Package desktop draws the native interface and talks only to the typed IPC client.
package desktop

import (
	"context"

	"easytier.desktop/internal/domain"
	"fmt"
	"strings"
)

// Caller is the only service dependency the GUI can use.
type Caller interface {
	Call(context.Context, string, any, any) error
}

// Profile is a secret-free projection of a Helper-owned network profile.
type Profile = domain.Profile

// Snapshot contains only current facts reported by the Helper.
type Snapshot struct {
	EventEpoch              string `json:"event_epoch"`
	SamplingIntervalSeconds int    `json:"sampling_interval_seconds"`
	PeersTotal              int    `json:"peers_total"`
	PeersTruncated          bool   `json:"peers_truncated"`
	LogsTruncated           bool   `json:"logs_truncated"`
	LogPersistenceError     string `json:"log_persistence_error"`
	DesiredState            string `json:"desired_state"`
	ObservedState           string `json:"observed_state"`
	ActiveProfileID         string `json:"active_profile_id"`
	OperationID             string `json:"operation_id"`
	Node                    struct {
		InstanceID string `json:"instance_id"`
		Hostname   string `json:"hostname"`
		IPv4       string `json:"ipv4"`
		PeerID     string `json:"peer_id"`
	} `json:"node"`
	Peers   []Peer `json:"peers"`
	Traffic struct {
		RX uint64 `json:"rx_bytes"`
		TX uint64 `json:"tx_bytes"`
	} `json:"traffic"`
	Logs      []LogEntry `json:"logs"`
	Sequence  uint64     `json:"sequence"`
	LastError string     `json:"last_error"`
	SampledAt string     `json:"sampled_at"`
}

// Peer contains a single sanitized node observation.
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
	Latency      float64 `json:"latency_ms"`
	RX           uint64  `json:"rx_bytes"`
	TX           uint64  `json:"tx_bytes"`
}

// LogEntry is a redacted Helper event.
type LogEntry struct {
	Time    string `json:"time"`
	Level   string `json:"level"`
	Message string `json:"message"`
}

// Hello provides version and security information without secret access.
type Hello struct {
	TUNReady         bool     `json:"production_ready"`
	RPCAuthenticated bool     `json:"rpc_authenticated"`
	ProductVersion   string   `json:"product_version"`
	CoreVersion      string   `json:"core_version"`
	Major            int      `json:"protocol_major"`
	Capabilities     []string `json:"capabilities"`
	SecurityWarning  string   `json:"security_warning"`
}

// Operation tracks an already committed asynchronous lifecycle operation.
type Operation struct {
	ID     string `json:"id"`
	Method string `json:"method"`
	Status string `json:"status"`
	Error  string `json:"error"`
}

// stateLabel maps product state codes to readable Chinese.
func stateLabel(s string) string {
	switch s {
	case "Stopped":
		return "已停止"
	case "Starting":
		return "正在连接"
	case "Running":
		return "网络运行中"
	case "Stopping":
		return "正在停止"
	case "Failed":
		return "连接失败"
	case "Backoff":
		return "等待恢复"
	default:
		return "状态未知"
	}
}

// byteLabel formats traffic without implying a throughput rate.
func byteLabel(n uint64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1024*1024 {
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	if n < 1024*1024*1024 {
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
	return fmt.Sprintf("%.2f GB", float64(n)/(1024*1024*1024))
}

// splitLines returns nonempty configuration entries in their original order.
func splitLines(s string) []string {
	var out []string
	for _, v := range strings.Split(s, "\n") {
		v = strings.TrimSpace(v)
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}
