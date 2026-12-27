// Package diagnostics bounds and redacts child output before it enters product state.
package diagnostics

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// Writer splits concurrent stdout/stderr safely without exposing partial secret fragments.
type Writer struct {
	mu            sync.Mutex
	buffer        []byte
	dropping      bool
	configuration bool
	secrets       []string
	emit          func(string)
}

// NewWriter creates a redacting, bounded line collector for the current instance.
func NewWriter(secret string, emit func(string), other ...string) *Writer {
	return &Writer{secrets: append([]string{secret}, other...), emit: emit}
}

// Write drops oversized lines in their entirety and emits only sanitized complete lines.
func (w *Writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, c := range p {
		if c == '\n' {
			if w.dropping {
				w.emit("[省略超长核心日志]")
			} else if len(w.buffer) > 0 {
				w.line(string(w.buffer))
			}
			w.buffer = w.buffer[:0]
			w.dropping = false
			continue
		}
		if w.dropping {
			continue
		}
		if len(w.buffer) >= 8192 {
			w.buffer = w.buffer[:0]
			w.dropping = true
			continue
		}
		w.buffer = append(w.buffer, c)
	}
	return len(p), nil
}
func (w *Writer) redact(s string) string {
	if strings.Contains(strings.ToLower(s), "network_secret") {
		return "[网络密钥字段已隐藏]"
	}
	for _, field := range []string{"private_key", "group_secret", "privatekey", "client_config"} {
		if strings.Contains(strings.ToLower(s), field) {
			return "[密钥字段已隐藏]"
		}
	}
	for _, secret := range w.secrets {
		if secret == "" {
			continue
		}
		s = strings.ReplaceAll(s, secret, "[已隐藏]")
		escaped, _ := json.Marshal(secret)
		s = strings.ReplaceAll(s, string(escaped[1:len(escaped)-1]), "[已隐藏]")
		quoted := strconv.Quote(secret)
		s = strings.ReplaceAll(s, quoted[1:len(quoted)-1], "[已隐藏]")
	}
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\t' {
			return -1
		}
		return r
	}, s)
	if len(s) > 512 {
		s = string(bytes.ToValidUTF8([]byte(s[:512]), nil)) + "…"
	}
	return s
}

// line suppresses the fixed upstream startup TOML dump as a whole, not only its secret line.
func (w *Writer) line(s string) {
	if strings.TrimSpace(s) == "############### TOML ###############" {
		w.configuration = true
		w.emit("[运行配置已省略]")
		return
	}
	if w.configuration {
		if strings.HasPrefix(strings.TrimSpace(s), "--------------------------------") {
			w.configuration = false
		}
		return
	}
	w.emit(w.redact(s))
}
