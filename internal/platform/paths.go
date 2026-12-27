// Package platform isolates service lifecycle and protected installation paths.
package platform

// Paths describes administrator-owned service storage and executable directories.
type Paths struct{ State, Binaries, Runtime, Operator string }

// Operator identifies the one installation-authorized local account.
type Operator struct {
	UID uint32 `json:"uid"`
	SID string `json:"sid,omitempty"`
}
