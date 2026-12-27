// Package ipc provides authenticated, bounded, local-only Helper transport.
package ipc

import (
	"bytes"
	"context"
	"easytier.desktop/internal/protocol"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

const MaxMessage = 256 * 1024
const timeout = 10 * time.Second

// Options binds a protected endpoint to the one installed operator identity.
type Options struct {
	Endpoint   string
	AllowedUID uint32
	AllowedSID string
	Handler    func(context.Context, protocol.Request) protocol.Response
}

// Client speaks only the product IPC protocol; it never starts child processes.
type Client struct {
	endpoint string
	connect  func(context.Context, string) (net.Conn, error)
	seq      atomic.Uint64
}

// New constructs a local Helper client.
func New(endpoint string) *Client { return &Client{endpoint: endpoint, connect: dial} }

// Call sends one bounded request on a fresh authenticated connection.
func (c *Client) Call(ctx context.Context, method string, params any, result any) error {
	b, err := json.Marshal(params)
	if err != nil {
		return err
	}
	conn, err := c.connect(ctx, c.endpoint)
	if err != nil {
		return fmt.Errorf("HELPER_UNAVAILABLE: %w", err)
	}
	defer conn.Close()
	deadline := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	id := fmt.Sprintf("%d-%d", time.Now().UnixNano(), c.seq.Add(1))
	req := protocol.Request{Major: protocol.Major, Minor: protocol.Minor, ID: id, Method: method, Params: b}
	if err = writeFrame(conn, req); err != nil {
		return err
	}
	var envelope struct {
		ID     string          `json:"request_id"`
		Result json.RawMessage `json:"result"`
		Error  *protocol.Error `json:"error"`
	}
	if err = readFrame(conn, &envelope); err != nil {
		return err
	}
	if envelope.ID != id {
		return errors.New("INVALID_RESPONSE: request ID mismatch")
	}
	if envelope.Error != nil {
		return fmt.Errorf("%s: %s", envelope.Error.Code, envelope.Error.Message)
	}
	if result != nil {
		return json.Unmarshal(envelope.Result, result)
	}
	return nil
}

// Serve accepts at most 32 active requests and authorizes before reading bytes.
func Serve(ctx context.Context, opts Options) error {
	if opts.Handler == nil {
		return errors.New("missing IPC handler")
	}
	ln, cleanup, err := listen(opts)
	if err != nil {
		return err
	}
	defer cleanup()
	return serveConnections(ctx, opts, ln, authorize)
}
func serveConnections(ctx context.Context, opts Options, ln net.Listener, check func(net.Conn, Options) error) error {
	defer ln.Close()
	stop := context.AfterFunc(ctx, func() { ln.Close() })
	defer stop()
	var workers sync.WaitGroup
	defer workers.Wait()
	slots := make(chan struct{}, 32)
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if err = check(conn, opts); err != nil {
			conn.Close()
			continue
		}
		select {
		case slots <- struct{}{}:
		default:
			conn.Close()
			continue
		}
		workers.Add(1)
		go func() {
			defer workers.Done()
			cancelRead := context.AfterFunc(ctx, func() { conn.Close() })
			defer cancelRead()
			defer func() { <-slots; conn.Close() }()
			_ = conn.SetDeadline(time.Now().Add(timeout))
			var req protocol.Request
			if err := readFrame(conn, &req); err != nil {
				return
			}
			result := opts.Handler(ctx, req)
			_ = writeFrame(conn, result)
		}()
	}
}

// readFrame rejects oversized, truncated, trailing and unknown JSON fields.
func readFrame(r io.Reader, v any) error {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return err
	}
	n := binary.BigEndian.Uint32(header[:])
	if n == 0 || n > MaxMessage {
		return errors.New("message size exceeds bound")
	}
	data := make([]byte, int(n))
	if _, err := io.ReadFull(r, data); err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("trailing JSON")
	}
	return nil
}

// writeFrame emits a length-prefixed JSON message without unbounded buffering.
func writeFrame(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(b) > MaxMessage {
		return errors.New("response exceeds bound")
	}
	var h [4]byte
	binary.BigEndian.PutUint32(h[:], uint32(len(b)))
	if _, err = w.Write(h[:]); err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// localConnection is shared by Unix implementations.
func localConnection(ctx context.Context, endpoint string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, "unix", endpoint)
}
