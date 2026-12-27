package service

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"

	"easytier.desktop/internal/configstore"
)

// Only the Wintun driver callback for a failed AddDevice with a missing
// object ID qualifies. Peer timeouts, missing DLLs and access errors do not.
const adapterProblem = "WinTun: Failed to setup adapter (problem code: 0x1F, ntstatus: 0xC00002F0)"

var errAdapterIdentity = errors.New("Wintun AddDevice failed: 0x1F/0xC00002F0")

type adapterReport struct{ failed atomic.Bool }

func (r *adapterReport) observe(line string) {
	if _, msg, ok := strings.Cut(line, "ERROR wintun::log: "); ok && strings.HasPrefix(msg, adapterProblem) {
		r.failed.Store(true)
	}
}

// startAttempt returns only after the failed process and its job have exited.
// The replacement is committed only after RPC identity and NIC/IP checks pass.
func withAdapterRecovery(ctx context.Context, store *configstore.Store, id string, attempt func(string) error, log func(string, string)) error {
	seed := store.AdapterSeed(id)
	if err := attempt(seed); !errors.Is(err, errAdapterIdentity) {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	log("warning", "Windows 虚拟网卡标识异常，正在使用新标识重试一次（0x1F / 0xC00002F0）")
	seed = configstore.NewID()
	if err := attempt(seed); err != nil {
		return err
	}
	if err := store.RememberAdapter(id, seed); err != nil {
		log("warning", "虚拟网卡已恢复，但无法保存新标识，下次连接可能需要重新恢复")
	} else {
		log("info", "虚拟网卡已恢复，已保存新标识")
	}
	return nil
}
