//go:build windows

package main

import (
	"context"
	"easytier.desktop/internal/platform"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unsafe"
)

const serviceName = "EasyTierDesktop"
const recoveryTask = "EasyTierDesktopRecovery"

func requireAdmin() error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("elevated administrator-approved signed package required")
	}
	return nil
}
func parseOperator(s string) (platform.Operator, error) {
	sid, e := windows.StringToSid(s)
	if e != nil {
		return platform.Operator{}, e
	}
	_, _, kind, e := sid.LookupAccount("")
	if e != nil {
		return platform.Operator{}, e
	}
	if kind != windows.SidTypeUser || sid.IsWellKnown(windows.WinLocalSystemSid) {
		return platform.Operator{}, errors.New("operator SID must identify a user account")
	}
	return platform.Operator{SID: sid.String()}, nil
}
func prepareDirectory(path string, public bool) error {
	path = filepath.Clean(path)
	base := `C:\ProgramData\EasyTierDesktop`
	if strings.HasPrefix(strings.ToLower(path), strings.ToLower(`C:\Program Files\EasyTierDesktop`)) {
		base = `C:\Program Files\EasyTierDesktop`
	}
	if path != base && !strings.HasPrefix(strings.ToLower(path), strings.ToLower(base+`\`)) {
		return errors.New("directory outside fixed product roots")
	}
	if e := platform.SecureContainer(filepath.Dir(base)); e != nil {
		return e
	}
	if e := platform.CreateProtectedDirectory(base, base == `C:\Program Files\EasyTierDesktop`); e != nil {
		return e
	}
	rel, e := filepath.Rel(base, path)
	if e != nil {
		return e
	}
	current := base
	if rel != "." {
		for _, part := range strings.Split(rel, `\`) {
			current = filepath.Join(current, part)
			if e = platform.CreateProtectedDirectory(current, public); e != nil {
				return e
			}
		}
	}
	return platform.SecureDirectory(path)
}
func protectFile(path string, public bool) error { return platform.ProtectPath(path, public) }
func protectTree(path string, public bool) error {
	return filepath.WalkDir(path, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		return platform.ProtectPath(p, public)
	})
}
func replaceFile(a, b string) error {
	s, e := windows.UTF16PtrFromString(a)
	if e != nil {
		return e
	}
	d, e := windows.UTF16PtrFromString(b)
	if e != nil {
		return e
	}
	return windows.MoveFileEx(s, d, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}
func nativeVerify(root string) error {
	for _, n := range []string{"easytier-installer", "easytier-helper", "easytier-healthcheck", "easytier-desktop", "easytier-core", "easytier-cli"} {
		if e := nativeVerifyExecutable(filepath.Join(root, "bin", n+".exe")); e != nil {
			return e
		}
	}
	return nil
}
func nativeVerifyExecutable(path string) error {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return e
	}
	file := windows.WinTrustFileInfo{Size: uint32(unsafe.Sizeof(windows.WinTrustFileInfo{})), FilePath: p}
	data := windows.WinTrustData{Size: uint32(unsafe.Sizeof(windows.WinTrustData{})), UIChoice: windows.WTD_UI_NONE, RevocationChecks: windows.WTD_REVOKE_WHOLECHAIN, UnionChoice: windows.WTD_CHOICE_FILE, StateAction: windows.WTD_STATEACTION_VERIFY, ProvFlags: windows.WTD_REVOCATION_CHECK_CHAIN_EXCLUDE_ROOT | windows.WTD_CACHE_ONLY_URL_RETRIEVAL, FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(&file)}
	e = windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &data)
	data.StateAction = windows.WTD_STATEACTION_CLOSE
	closeErr := windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &data)
	if e != nil {
		return fmt.Errorf("Authenticode trust rejected %s: %w", filepath.Base(path), e)
	}
	return closeErr
}
func openService() (*mgr.Mgr, *mgr.Service, error) {
	m, e := mgr.Connect()
	if e != nil {
		return nil, nil, e
	}
	s, e := m.OpenService(serviceName)
	if e != nil {
		m.Disconnect()
		return nil, nil, e
	}
	return m, s, nil
}
func nativeStop() error {
	m, s, e := openService()
	if errors.Is(e, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return nil
	}
	if e != nil {
		return e
	}
	defer m.Disconnect()
	defer s.Close()
	status, e := s.Query()
	if e != nil {
		return e
	}
	if status.State == svc.Stopped {
		return nil
	}
	if status.State != svc.StopPending {
		if _, e = s.Control(svc.Stop); e != nil && !errors.Is(e, windows.ERROR_SERVICE_NOT_ACTIVE) {
			return e
		}
	}
	return waitService(s, svc.Stopped)
}
func waitService(s *mgr.Service, want svc.State) error {
	end := time.Now().Add(30 * time.Second)
	for time.Now().Before(end) {
		status, e := s.Query()
		if e != nil {
			return e
		}
		if status.State == want {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return errors.New("service transition timed out; files remain untouched")
}
func nativeRegister() error {
	m, e := mgr.Connect()
	if e != nil {
		return e
	}
	defer m.Disconnect()
	exe := filepath.Join(platform.SystemPaths().Binaries, "easytier-helper.exe")
	return registerService(m, exe)
}
func registerService(m *mgr.Mgr, exe string) error {
	cfg := mgr.Config{DisplayName: "EasyTier Desktop Helper", Description: "Authenticated local EasyTier lifecycle service", StartType: mgr.StartManual, ServiceType: windows.SERVICE_WIN32_OWN_PROCESS, ServiceStartName: "LocalSystem", ErrorControl: mgr.ErrorNormal, SidType: windows.SERVICE_SID_TYPE_UNRESTRICTED}
	s, e := m.OpenService(serviceName)
	if errors.Is(e, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		s, e = m.CreateService(serviceName, exe, cfg)
	} else if e == nil {
		cfg.BinaryPathName = `"` + exe + `"`
		e = s.UpdateConfig(cfg)
	}
	if e != nil {
		if s != nil {
			s.Close()
		}
		return e
	}
	defer s.Close()
	if e = s.SetRecoveryActions([]mgr.RecoveryAction{{Type: mgr.ServiceRestart, Delay: 5 * time.Second}, {Type: mgr.ServiceRestart, Delay: 10 * time.Second}, {Type: mgr.NoAction}}, 120); e != nil {
		return e
	}
	return s.SetRecoveryActionsOnNonCrashFailures(true)
}
func nativeStart() error {
	m, s, e := openService()
	if e != nil {
		return e
	}
	defer m.Disconnect()
	defer s.Close()
	status, e := s.Query()
	if e != nil {
		return e
	}
	if status.State == svc.Running {
		return nil
	}
	if e = s.Start(); e != nil && !errors.Is(e, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return e
	}
	return waitService(s, svc.Running)
}
func nativeUnregister() error {
	if e := nativeStop(); e != nil {
		return e
	}
	m, s, e := openService()
	if errors.Is(e, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return nil
	}
	if e != nil {
		return e
	}
	defer m.Disconnect()
	defer s.Close()
	return s.Delete()
}
func taskCommand(args ...string) error {
	sys, e := windows.GetSystemDirectory()
	if e != nil {
		return e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, filepath.Join(sys, "schtasks.exe"), args...)
	c.Env = []string{"SystemRoot=" + filepath.Dir(sys), "PATH=" + sys}
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	return c.Run()
}
func registerRecovery() error {
	return taskCommand("/Create", "/TN", recoveryTask, "/SC", "ONSTART", "/RU", "SYSTEM", "/RL", "HIGHEST", "/TR", `"`+locations().Recovery+`" recover`, "/F")
}
func unregisterRecovery() error { return taskCommand("/Delete", "/TN", recoveryTask, "/F") }
func removeRecovery() error {
	var paths []string
	e := filepath.WalkDir(locations().Work, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.Type()&os.ModeSymlink != 0 {
			return errors.New("unexpected reparse item in recovery cleanup")
		}
		paths = append(paths, p)
		return nil
	})
	if e != nil {
		return e
	}
	pending := false
	for i := len(paths) - 1; i >= 0; i-- {
		p := paths[i]
		if e = os.Remove(p); e == nil || os.IsNotExist(e) {
			continue
		}
		u, err := windows.UTF16PtrFromString(p)
		if err != nil {
			return err
		}
		if err = windows.MoveFileEx(u, nil, windows.MOVEFILE_DELAY_UNTIL_REBOOT); err != nil {
			return err
		}
		pending = true
	}
	if pending {
		return errRebootRequired
	}
	return nil
}
func launchHelper() error {
	return errors.New("Windows uses the fixed SCM service and boot recovery task")
}
