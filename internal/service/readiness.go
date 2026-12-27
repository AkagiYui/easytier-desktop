package service

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"easytier.desktop/internal/configstore"
	"easytier.desktop/internal/coreadapter"
	"easytier.desktop/internal/domain"
)

// Probe the installed pair using a disposable profile. Never load a user's network
// or create a TUN device during this check.
func ProbeLocalRPC(parent context.Context, a *coreadapter.Adapter, state string) error {
	if !a.SecureRPC() || !a.NoTUN() {
		return errors.New("expected authenticated no-TUN adapter")
	}
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	defer cancel()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	rpc := l.Addr().String()
	l.Close()
	instance := UUID(configstore.NewID())
	cfg, err := configstore.Render(domain.Profile{Name: "health", Hostname: "health", NetworkName: "health-" + configstore.NewID()}, configstore.NewID(), instance, rpc, true)
	if err != nil {
		return err
	}
	filename := filepath.Join(state, "health.toml")
	if err = configstore.AtomicWrite(filename, cfg); err != nil {
		return err
	}
	defer os.Remove(filename)
	if err = a.Validate(ctx, filename); err != nil {
		return err
	}
	proc, err := a.Start(ctx, filename, rpc, io.Discard)
	if err != nil {
		return err
	}
	defer func() { _ = proc.Stop(); <-proc.Done }()
	for {
		node, _, _, err := a.Query(ctx, rpc, instance)
		if err == nil && node.Hostname == "health" {
			return nil
		}
		select {
		case <-proc.Done:
			return errors.New("health Core exited")
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (s *Service) verifyLocalRPC() error {
	a, err := coreadapter.New(s.opts.BinaryDir, true, true)
	if err != nil {
		return err
	}
	return ProbeLocalRPC(s.ctx, a, s.opts.StateDir)
}

// The management socket may be ready before the tunnel receives an address.
func interfaceReady(ipv4 string) bool {
	host, _, _ := strings.Cut(ipv4, "/")
	ip := net.ParseIP(host).To4()
	if ip == nil || ip.IsUnspecified() {
		return false
	}
	if runtime.GOOS == "darwin" {
		// macOS assigns utun numbers dynamically. Do not match Wi-Fi or Ethernet.
		all, err := net.Interfaces()
		if err != nil {
			return false
		}
		for i := range all {
			nic := &all[i]
			if strings.HasPrefix(nic.Name, "utun") && nic.Flags&net.FlagPointToPoint != 0 && hasTunnelAddress(nic, ip) {
				return true
			}
		}
		return false
	}
	nic, err := net.InterfaceByName(coreadapter.TUNName)
	return err == nil && hasTunnelAddress(nic, ip)
}

func hasTunnelAddress(nic *net.Interface, ip net.IP) bool {
	if nic.Flags&net.FlagUp == 0 {
		return false
	}
	addrs, err := nic.Addrs()
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		if n, ok := addr.(*net.IPNet); ok && n.IP.Equal(ip) {
			return true
		}
	}
	return false
}

// CheckReadiness reports startup problems to the local portable launcher only.
func (s *Service) CheckReadiness() error {
	if s.adapterErr != nil {
		return s.adapterErr
	}
	if !s.tunReady() {
		return errors.New("未加载具备管理认证和虚拟网卡支持的核心")
	}
	return nil
}
