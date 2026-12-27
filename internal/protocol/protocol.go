// Package protocol defines the versioned product API independently of upstream output.
package protocol

import "encoding/json"

const Major = 1
const Minor = 1
const MaxMessage = 256 << 10

// Request is one bounded, authenticated local request. ID is also its idempotency key.
type Request struct {
	Major  int             `json:"protocol_major"`
	Minor  int             `json:"protocol_minor"`
	ID     string          `json:"request_id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// Error exposes stable codes without underlying command output or secrets.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Response carries product models, never raw upstream configuration.
type Response struct {
	ID     string `json:"request_id"`
	Result any    `json:"result,omitempty"`
	Error  *Error `json:"error,omitempty"`
}
