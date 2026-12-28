//go:build darwin

package macservice

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"easytier.desktop/internal/configstore"
)

// Registration lasts beyond a GUI session. Only changing the registered
// executable or its launchd plist calls for replacement (SMAppService.h).
func prepare(state func() Status, change func(bool) error, changed bool) (Status, error) {
	status := state()
	switch status {
	case Enabled:
		if !changed {
			return status, nil
		}
		if err := change(true); err != nil {
			return status, err
		}
	case RequiresApproval:
		// Disabling background activity is an explicit user choice.
		return status, nil
	case NotRegistered, NotFound:
		// macOS can return NotFound before the first registration even
		// with a valid, signed plist. Prepare verifies both files first.
	default:
		return status, errors.New("无法确认网络组件的授权状态。")
	}
	err := change(false)
	status = state()
	if status == Enabled || status == RequiresApproval {
		return status, nil
	}
	if err != nil {
		return status, err
	}
	return status, errors.New("网络组件未能注册，请检查系统设置中的登录项与扩展。")
}

func Prepare(helper string) (Status, error) {
	if err := CheckBundle(); err != nil {
		return NotFound, err
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return NotFound, err
	}
	stamp := filepath.Join(dir, "easytier-desktop", "network-registration")
	h := sha256.New()
	for _, file := range []string{helper, filepath.Join(filepath.Dir(filepath.Dir(helper)), "Library", "LaunchDaemons", Plist)} {
		f, e := os.Open(file)
		if e != nil {
			return NotFound, e
		}
		_, e = io.Copy(h, f)
		f.Close()
		if e != nil {
			return NotFound, e
		}
	}
	fingerprint := fmt.Sprintf("%x", h.Sum(nil))
	prior, _ := os.ReadFile(stamp)
	registered := false
	status, err := prepare(State, func(remove bool) error {
		e := changeRegistration(remove)
		registered = !remove && e == nil
		return e
	}, len(prior) > 0 && string(prior) != fingerprint)
	if err == nil && (status == Enabled || registered) && string(prior) != fingerprint {
		// An unwritable preference directory must not make an approved service
		// register again on every launch.
		if os.MkdirAll(filepath.Dir(stamp), 0700) == nil {
			_ = configstore.AtomicWrite(stamp, []byte(fingerprint))
		}
	}
	return status, err
}
