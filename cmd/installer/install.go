package main

import (
	"context"
	"crypto/sha256"
	"easytier.desktop/internal/ipc"
	"easytier.desktop/internal/platform"
	"easytier.desktop/internal/protocol"
	"easytier.desktop/internal/supervisor"
	"easytier.desktop/internal/update"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

// PublisherKey is the immutable Ed25519 verification key embedded by a trusted release build.
// Empty development builds cannot install. No environment or command-line override exists.
var PublisherKey string

// PersonalKey is a per-build Ed25519 public key, never an environment or CLI option.
var PersonalKey string

func personalKey() []byte {
	if runtime.GOOS != "windows" || PersonalKey == "" {
		return nil
	}
	key, e := hex.DecodeString(PersonalKey)
	if e != nil {
		return []byte{}
	}
	return key
}

// AppleTeamID is the release publisher's Developer ID team identifier, fixed at build time.
var AppleTeamID string
var errRebootRequired = errors.New("REBOOT_REQUIRED: service removed; locked recovery files are scheduled for deletion at reboot")

type installPaths struct{ Install, Work, Recovery string }

func locations() installPaths {
	switch runtime.GOOS {
	case "windows":
		return installPaths{`C:\Program Files\EasyTierDesktop`, `C:\ProgramData\EasyTierDesktop\update`, `C:\ProgramData\EasyTierDesktop\update\recovery\easytier-installer.exe`}
	case "darwin":
		return installPaths{"/Library/Application Support/EasyTierDesktop/app", "/Library/Application Support/EasyTierDesktop/update", "/Library/Application Support/EasyTierDesktop/update/recovery/easytier-installer"}
	default:
		return installPaths{"/opt/easytier-desktop", "/opt/.easytier-desktop-update", "/opt/.easytier-desktop-update/recovery/easytier-installer"}
	}
}

// run exposes only finite package-management actions, never executable or state paths.
func run(args []string) error { return runFrom(args, "") }
func runFrom(args []string, embeddedRoot string) error {
	action, identity, err := parseAction(args)
	if err != nil {
		return err
	}
	if err = requireAdmin(); err != nil {
		return err
	}
	p := platform.SystemPaths()
	loc := locations()
	if action == "install" || action == "upgrade" || action == "repair" {
		source := embeddedRoot
		var e error
		if source == "" {
			source, e = sourceRoot()
		}
		if e != nil {
			return e
		}
		if e = verifyCandidate(source); e != nil {
			return e
		}
		if e = prepareDirectory(loc.Work, false); e != nil {
			return e
		}
		unlock, e := supervisor.AcquireLock(filepath.Join(loc.Work, "installer.lock"))
		if e != nil {
			return e
		}
		defer unlock()
		var operator platform.Operator
		if action == "install" {
			operator, e = parseOperator(identity)
			if e != nil {
				return e
			}
			if _, e = os.Lstat(p.Operator); e == nil {
				return errors.New("already installed; use repair or upgrade")
			}
			if !os.IsNotExist(e) {
				return e
			}
		} else {
			if _, e = platform.SecureOperator(p.Operator); e != nil {
				return e
			}
		}
		m := manager()
		// Only clean up fresh registrations created by this personal installer.
		// Never discard recovery data for a pending transaction.
		fresh := false
		registered := false
		m.Hooks.Prepared = func(stage string) error {
			if personalKey() != nil && action == "install" {
				if _, err := os.Lstat(loc.Install); !os.IsNotExist(err) {
					return errors.New("安装目录已存在，不能覆盖未识别的安装")
				}
				fresh = true
			}
			if e := installRecovery(stage, loc.Recovery); e != nil {
				return e
			}
			if action == "install" {
				if e := prepareDirectory(filepath.Dir(p.Operator), false); e != nil {
					return e
				}
				b, _ := json.Marshal(operator)
				if e := writeProtected(p.Operator, b, 0600, false); e != nil {
					return e
				}
			}
			if err := registerRecovery(); err != nil {
				return err
			}
			registered = true
			return nil
		}
		if e = m.Apply(source); e != nil {
			if fresh {
				_, journalErr := os.Lstat(filepath.Join(loc.Work, "journal.json"))
				_, installedErr := os.Lstat(loc.Install)
				if os.IsNotExist(journalErr) && os.IsNotExist(installedErr) {
					if registered {
						e = errors.Join(e, nativeUnregister(), unregisterRecovery())
					}
					for _, path := range []string{p.Operator, loc.Recovery} {
						if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
							e = errors.Join(e, err)
						}
					}
				}
			}
			return e
		}
		fmt.Println("Whole bundle committed after signature, protocol and Core health validation.")
		return nil
	}
	if err = platform.SecureDirectory(loc.Work); err != nil {
		return err
	}
	unlock, err := supervisor.AcquireLock(filepath.Join(loc.Work, "installer.lock"))
	if err != nil {
		if action == "launch" || action == "preflight" {
			if e := update.AllowActiveLaunch(loc.Work); e != nil {
				return e
			}
			if e := verifyCandidate(loc.Install); e != nil {
				return e
			}
			if action == "preflight" {
				return nil
			}
			return launchHelper()
		}
		return err
	}
	var once sync.Once
	releaseInstaller := func() { once.Do(unlock) }
	defer releaseInstaller()
	if action == "launch" || action == "preflight" {
		if runtime.GOOS == "windows" {
			releaseInstaller()
			return errors.New("launch is reserved for Unix service managers")
		}
		if err = prepareDirectory(p.State, false); err != nil {
			releaseInstaller()
			return err
		}
		release, e := supervisor.AcquireLock(filepath.Join(p.State, "helper.lock"))
		if e != nil {
			releaseInstaller()
			return errors.New("cannot recover while Helper owns configuration")
		}
		m := manager()
		m.Hooks.Stop = nil
		m.Hooks.Start = nil
		m.Hooks.Health = nil
		err = m.Recover()
		release()
		releaseInstaller()
		if err != nil {
			return err
		}
		if err = verifyCandidate(loc.Install); err != nil {
			return err
		}
		if action == "preflight" {
			return nil
		}
		return launchHelper()
	}
	if action == "recover" {
		m := manager()
		m.Hooks.Start = nil
		m.Hooks.Health = nil
		if err = m.Recover(); err != nil {
			return err
		}
		if err = verifyCandidate(loc.Install); err != nil {
			return err
		}
		if err = nativeRegister(); err != nil {
			return err
		}
		releaseInstaller()
		return nativeStart()
	}
	if action == "uninstall" || action == "purge" {
		m := manager()
		m.Hooks.Start = nil
		m.Hooks.Health = nil
		if err = m.Recover(); err != nil {
			return err
		}
		if err = nativeStop(); err != nil {
			return err
		}
		if err = nativeUnregister(); err != nil {
			return err
		}
		if err = unregisterRecovery(); err != nil {
			return err
		}
		if err = os.RemoveAll(loc.Install); err != nil {
			return err
		}
		if err = os.RemoveAll(p.Runtime); err != nil {
			return err
		}
		if action == "purge" {
			if err = os.RemoveAll(p.State); err != nil {
				return err
			}
			if err = os.Remove(p.Operator); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		// The running recovery executable may be locked on Windows; native deferred cleanup removes it.
		return removeRecovery()
	}
	return errors.New("unsupported installation action")
}
func parseAction(args []string) (string, string, error) {
	if len(args) == 0 {
		return "", "", errors.New("usage: install <UID-or-SID> | upgrade | repair | recover | uninstall | purge")
	}
	a := args[0]
	switch a {
	case "install":
		if len(args) != 2 {
			return "", "", errors.New("install requires exactly one operator identity")
		}
		return a, args[1], nil
	case "upgrade", "repair", "recover", "launch", "preflight", "uninstall", "purge":
		if len(args) != 1 {
			return "", "", errors.New("this action accepts no arguments")
		}
		return a, "", nil
	default:
		return "", "", errors.New("unknown installation action")
	}
}
func sourceRoot() (string, error) {
	e, err := os.Executable()
	if err != nil {
		return "", err
	}
	e, err = filepath.EvalSymlinks(e)
	if err != nil {
		return "", err
	}
	return filepath.Dir(filepath.Dir(e)), nil
}
func verifyCandidate(root string) error {
	if key := personalKey(); key != nil {
		return update.VerifyPersonalBundle(root, key)
	}
	if err := update.VerifyBundle(root); err != nil {
		return err
	}
	key, err := hex.DecodeString(PublisherKey)
	if err != nil {
		return errors.New("invalid compiled publisher key")
	}
	if err = update.VerifySignature(root, key); err != nil {
		return err
	}
	return nativeVerify(root)
}
func manager() *update.Manager {
	p := platform.SystemPaths()
	l := locations()
	return &update.Manager{InstallDir: l.Install, StateDir: p.State, WorkDir: l.Work, Hooks: update.Hooks{PersonalKey: personalKey(), Stop: nativeStop, Start: func() error {
		if e := protectTree(l.Install, true); e != nil {
			return e
		}
		if e := nativeRegister(); e != nil {
			return e
		}
		return nativeStart()
	}, Health: health, Verify: verifyCandidate}}
}
func health() error {
	deadline := time.Now().Add(35 * time.Second)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		var h struct {
			Product       string `json:"product_version"`
			Core          string `json:"core_version"`
			Major         int    `json:"protocol_major"`
			Available     bool   `json:"core_available"`
			Ready         bool   `json:"production_ready"`
			Authenticated bool   `json:"rpc_authenticated"`
			NoTUN         bool   `json:"test_no_tun"`
		}
		e := ipc.New(ipc.HealthEndpoint()).Call(ctx, "Hello", struct{}{}, &h)
		cancel()
		if e == nil {
			b, e := os.ReadFile(filepath.Join(locations().Install, "manifest.json"))
			if e != nil {
				return e
			}
			var m struct {
				Product string `json:"product_version"`
				Core    struct {
					Version string `json:"version"`
				} `json:"easytier"`
			}
			if e = json.Unmarshal(b, &m); e != nil {
				return e
			}
			if personalKey() != nil && (!h.Authenticated || h.NoTUN || !h.Ready) {
				return errors.New("Windows 服务未通过 Core、CLI、Wintun 文件校验或本地 RPC 认证自检")
			}
			if h.Major != protocol.Major || h.Product != m.Product || h.Core != m.Core.Version || !h.Available || !h.Ready {
				return errors.New("Helper health rejected: product/protocol/Core/security mismatch")
			}
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return errors.New("Helper readiness timeout")
}
func installRecovery(stage, target string) error {
	if err := prepareDirectory(filepath.Dir(target), false); err != nil {
		return err
	}
	name := "easytier-installer"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	source := filepath.Join(stage, "bin", name)
	in, e := os.Open(source)
	if e != nil {
		return e
	}
	defer in.Close()
	f, e := os.OpenFile(target+".next", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if os.IsExist(e) {
		if e = os.Remove(target + ".next"); e != nil {
			return e
		}
		f, e = os.OpenFile(target+".next", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	}
	if e != nil {
		return e
	}
	h := sha256.New()
	_, e = io.Copy(io.MultiWriter(f, h), in)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	if e = protectFile(target+".next", false); e != nil {
		return e
	}
	if personalKey() != nil {
		// The source was verified in the administrator-only stage. Recheck the copy.
		b, err := os.ReadFile(target + ".next")
		if err != nil {
			return err
		}
		if fmt.Sprintf("%x", sha256.Sum256(b)) != hex.EncodeToString(h.Sum(nil)) {
			return errors.New("recovery copy checksum mismatch")
		}
	} else if e = nativeVerifyExecutable(target + ".next"); e != nil {
		return e
	}
	if e = replaceFile(target+".next", target); e != nil {
		return e
	}
	return platform.SecurePath(target)
}
func writeProtected(path string, data []byte, mode os.FileMode, public bool) error {
	f, e := os.OpenFile(path+".next", os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if e != nil {
		return e
	}
	if _, e = f.Write(data); e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	if e = protectFile(path+".next", public); e != nil {
		return e
	}
	return replaceFile(path+".next", path)
}
