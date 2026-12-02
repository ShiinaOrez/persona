//go:build unix

package hubedge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type errWriter struct{ err error }

func (w errWriter) Write([]byte) (int, error) { return 0, w.err }

func TestSlotSwitchFailsWhenEdgePipeBreaksOrClosesWithoutRelease(t *testing.T) {
	t.Run("write_error", func(t *testing.T) {
		writeErr := errors.New("broken pipe")
		s := &Slot{
			Name:     "a",
			out:      &lineWriter{w: errWriter{err: writeErr}},
			activate: make(chan struct{}),
			released: make(chan struct{}),
			failed:   make(chan string, 1),
		}
		err := s.Switch(context.Background(), "/bin/true", "", KindUpdate, 2)
		if err == nil {
			t.Fatal("Switch returned nil when writing MsgSwitch failed")
		}
		if !errors.Is(err, writeErr) {
			t.Fatalf("Switch error = %v, want %v", err, writeErr)
		}
		select {
		case <-s.Released():
		default:
			t.Fatal("slot was not marked released after edge write failure")
		}
	})

	t.Run("eof_without_release", func(t *testing.T) {
		var out bytes.Buffer
		msgs := make(chan Msg, 2)
		s := &Slot{
			Name:     "a",
			out:      &lineWriter{w: &out},
			activate: make(chan struct{}),
			released: make(chan struct{}),
			failed:   make(chan string, 1),
		}
		go s.dispatch(msgs)

		done := make(chan error, 1)
		go func() {
			done <- s.Switch(context.Background(), "/bin/true", "", KindUpdate, 2)
		}()

		// Closing msgs without MsgRelease simulates the edge dying before approving the handover.
		close(msgs)

		select {
		case err := <-done:
			if err == nil {
				t.Fatal("Switch returned nil when edge closed pipe without MsgRelease")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Switch did not return after edge EOF")
		}
	})

	t.Run("explicit_release_succeeds", func(t *testing.T) {
		var out bytes.Buffer
		msgs := make(chan Msg, 2)
		s := &Slot{
			Name:     "a",
			out:      &lineWriter{w: &out},
			activate: make(chan struct{}),
			released: make(chan struct{}),
			failed:   make(chan string, 1),
		}
		go s.dispatch(msgs)

		done := make(chan error, 1)
		go func() {
			done <- s.Switch(context.Background(), "/bin/true", "", KindUpdate, 2)
		}()

		msgs <- Msg{T: MsgRelease}
		close(msgs)

		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("Switch returned %v after explicit MsgRelease, want nil", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Switch did not return after MsgRelease")
		}
	})
}

func TestUnconfirmedPropagatesUpdateRecoveryFailure(t *testing.T) {
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	badActivate := filepath.Join(dir, "bad-activate")
	if err := os.Symlink(self, badActivate); err != nil {
		t.Fatal(err)
	}
	v1Bin := filepath.Join(dir, "v1")
	if err := os.Symlink(self, v1Bin); err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	t.Setenv(envTestPort, port)

	old := &proc{name: "a", binary: v1Bin, exited: make(chan struct{})}
	close(old.exited)

	admitErr := errors.New("recovery journal mismatch")
	gate := make(chan struct{})
	close(gate)
	e := &edge{
		ctx:          context.Background(),
		active:       old,
		gate:         gate,
		served:       "a",
		confirmBuild: 2,
		confirmBy:    time.NewTimer(time.Hour),
		o: Options{
			Listeners:    []net.Listener{ln},
			RunDir:       filepath.Join(dir, "run"),
			Logf:         func(string, ...any) {},
			StandbyWait:  10 * time.Second,
			ReleaseWait:  5 * time.Second,
			ActivateWait: 10 * time.Second,
			RestoreUpdate: func(build int64, cause error) (string, bool, error) {
				if build != 2 || cause != nil {
					t.Errorf("RestoreUpdate(%d, %v), want (2, nil)", build, cause)
				}
				return badActivate, true, nil
			},
			AdmitStart: func(string) (bool, error) { return false, admitErr },
		},
	}
	if err := os.MkdirAll(e.o.RunDir, 0o700); err != nil {
		t.Fatal(err)
	}

	err = e.unconfirmed()
	if !errors.Is(err, errUpdateRecovery) || !errors.Is(err, admitErr) {
		t.Fatalf("unconfirmed() = %v, want errUpdateRecovery wrapping %v", err, admitErr)
	}
}

func TestFromActiveRejectsInvalidPrevBinary(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "ok-bin")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	p := &proc{name: "a", binary: bin, out: &lineWriter{w: &out}, exited: make(chan struct{})}
	gate := make(chan struct{})
	close(gate)
	e := &edge{
		ctx:    context.Background(),
		active: p,
		gate:   gate,
		o:      Options{Logf: func(string, ...any) {}},
	}

	if err := e.fromActive(p, Msg{T: MsgSwitch, Binary: bin, Prev: "relative/prev", Kind: KindDeploy}); err != nil {
		t.Fatalf("fromActive returned %v, want nil (with MsgSwitchFailed sent)", err)
	}
	var reply Msg
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &reply); err != nil {
		t.Fatalf("expected MsgSwitchFailed reply, got %q (%v)", out.String(), err)
	}
	if reply.T != MsgSwitchFailed || !strings.Contains(reply.Reason, "not an absolute path") {
		t.Fatalf("reply = %+v, want MsgSwitchFailed for relative Prev path", reply)
	}
}
