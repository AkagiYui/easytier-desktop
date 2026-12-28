package macservice

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"easytier.desktop/internal/configstore"
)

func TestApproval(t *testing.T) {
	for _, tc := range []struct {
		name    string
		before  Status
		changed bool
		after   Status
		calls   []bool
		fail    bool
	}{
		{"first launch", NotRegistered, false, RequiresApproval, []bool{false}, false},
		{"approved", Enabled, false, Enabled, nil, false},
		{"disabled by user", RequiresApproval, true, RequiresApproval, nil, false},
		{"new component", Enabled, true, Enabled, []bool{true, false}, false},
		{"first launch before discovery", NotFound, false, RequiresApproval, []bool{false}, false},
		{"service remains unavailable", NotFound, false, NotFound, []bool{false}, true},
		{"registration denied", NotRegistered, false, NotRegistered, []bool{false}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status := tc.before
			var calls []bool
			result, err := prepare(func() Status { return status }, func(remove bool) error {
				calls = append(calls, remove)
				if remove {
					status = NotRegistered
					return nil
				}
				status = tc.after
				if status == NotRegistered {
					return errors.New("denied")
				}
				return nil
			}, tc.changed)
			if !slices.Equal(calls, tc.calls) || result != tc.after || (err != nil) != tc.fail {
				t.Fatalf("state %d, calls %v, error %v", result, calls, err)
			}
		})
	}
}

func TestSessionEndsWithGUI(t *testing.T) {
	for _, crash := range []bool{false, true} {
		t.Run(map[bool]string{false: "close", true: "process killed"}[crash], func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			gui, helper := net.Pipe()
			defer gui.Close()
			defer helper.Close()
			pid := os.Getpid()
			var child *exec.Cmd
			if crash {
				child = exec.CommandContext(ctx, "/bin/sleep", "10")
				if err := child.Start(); err != nil {
					t.Fatal(err)
				}
				pid = child.Process.Pid
				defer child.Process.Kill()
			}
			ended := make(chan error, 1)
			started := make(chan string, 1)
			go func() {
				ended <- supervise(ctx, helper, pid, uint32(os.Getuid()), func(session context.Context, _ int, _ uint32, root string) error {
					started <- root
					<-session.Done()
					return session.Err()
				})
			}()
			var id [32]byte
			gui.SetDeadline(time.Now().Add(3 * time.Second))
			if _, err := io.ReadFull(gui, id[:]); err != nil {
				t.Fatal(err)
			}
			select {
			case root := <-started:
				if !configstore.ValidID(string(id[:])) || root != filepath.Join("/private/var/db", "et-"+string(id[:])) {
					t.Fatal("bad session path")
				}
			case <-ctx.Done():
				t.Fatal("not started")
			}
			if crash {
				if err := child.Process.Kill(); err != nil {
					t.Fatal(err)
				}
				_ = child.Wait()
			} else {
				gui.Close()
			}
			select {
			case err := <-ended:
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("orphaned network session")
			}
		})
	}
}

// Only used by a disposable per-user launchd test job. Never touches the
// production socket, SMAppService registration, saved profiles or TUN.
func TestLaunchActivation(t *testing.T) {
	if os.Getenv("ET_TEST_ACTIVATION") != "1" {
		t.Skip("requires isolated launchd job")
	}
	if os.Geteuid() == 0 {
		t.Fatal("must be unprivileged")
	}
	ln, err := listener()
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ln.SetDeadline(time.Now().Add(5 * time.Second))
	peer, err := ln.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if _, _, err = verifyPeer(peer); err == nil {
		t.Fatal("accepted unsigned test peer")
	}
	if _, err = peer.Write([]byte("activated")); err != nil {
		t.Fatal(err)
	}
}
