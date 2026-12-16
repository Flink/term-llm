package mcpbridge

import (
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/term-llm/term-llm/internal/filelock"
)

func openTestLease(t *testing.T, dir string) *Lease {
	t.Helper()
	l, err := OpenLease(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := l.Close(); err != nil {
			t.Error(err)
		}
	})
	return l
}

func TestLeaseWriterLifetime(t *testing.T) {
	dir := t.TempDir()
	a, b := openTestLease(t, dir), openTestLease(t, dir)
	if err := a.Startup(func() (bool, error) { return false, nil }); err != nil {
		t.Fatal(err)
	}
	if err := a.Startup(func() (bool, error) { return true, nil }); !errors.Is(err, filelock.ErrContended) {
		t.Fatalf("startup with peer: %v", err)
	}
	if err := b.Exclusive(); !errors.Is(err, filelock.ErrContended) {
		t.Fatalf("lost shared lease on failed upgrade: %v", err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if err := b.Exclusive(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed lease: %v", err)
	}
	for range 2 {
		if err := a.Exclusive(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := OpenLease(dir); !errors.Is(err, filelock.ErrContended) {
		t.Fatalf("shared open under exclusive owner: %v", err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if err := openTestLease(t, dir).Startup(func() (bool, error) { return true, nil }); err != nil {
		t.Fatal(err)
	}
}

func TestLeaseConcurrentUpgrade(t *testing.T) {
	dir := t.TempDir()
	a, b := openTestLease(t, dir), openTestLease(t, dir)
	var wg sync.WaitGroup
	for _, l := range []*Lease{a, b, a, b} {
		wg.Go(func() {
			for range 10 {
				if err := l.Exclusive(); !errors.Is(err, filelock.ErrContended) {
					t.Errorf("upgrade with live peer: %v", err)
					return
				}
			}
		})
	}
	wg.Wait()
}

func TestLeaseStartupGate(t *testing.T) {
	dir := t.TempDir()
	l := openTestLease(t, dir)
	checkErr := errors.New("state unreadable")
	err := l.Startup(func() (bool, error) {
		if unlock, err := filelock.TryLock(l.path + ".gate"); !errors.Is(err, filelock.ErrContended) {
			if unlock != nil {
				_ = unlock()
			}
			t.Fatalf("state check outside gate: %v", err)
		}
		return true, checkErr
	})
	if !errors.Is(err, checkErr) {
		t.Fatal(err)
	}
	if err := openTestLease(t, dir).Exclusive(); !errors.Is(err, filelock.ErrContended) {
		t.Fatalf("shared lock lost: %v", err)
	}
}

func TestLeaseFailedRestoreKeepsGate(t *testing.T) {
	l := openTestLease(t, t.TempDir())
	// Simulate a filesystem error on both lock opens after releasing shared.
	release := l.release
	l.release = func() error {
		if err := release(); err != nil {
			return err
		}
		if err := os.Remove(l.path); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(l.path, 0700); err != nil {
			t.Fatal(err)
		}
		return nil
	}
	for range 2 {
		if err := l.Exclusive(); err == nil || errors.Is(err, filelock.ErrContended) {
			t.Fatalf("broken lock: %v", err)
		}
	}
	if unlock, err := filelock.TryLock(l.path + ".gate"); !errors.Is(err, filelock.ErrContended) {
		if unlock != nil {
			_ = unlock()
		}
		t.Fatalf("gate not retained: %v", err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	unlock, err := filelock.TryLock(l.path + ".gate")
	if err != nil {
		t.Fatal(err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
}

func TestLeaseOpenRacingActivation(t *testing.T) {
	dir := t.TempDir()
	owner := openTestLease(t, dir)
	start := make(chan struct{})
	activated := make(chan error, 1)
	go func() {
		<-start
		activated <- owner.Exclusive()
	}()
	close(start)
	peer, openErr := OpenLease(dir)
	activateErr := <-activated
	if openErr == nil {
		defer peer.Close()
		if !errors.Is(activateErr, filelock.ErrContended) {
			t.Fatalf("activation with concurrent writer: %v", activateErr)
		}
	} else if !errors.Is(openErr, filelock.ErrContended) || activateErr != nil {
		t.Fatalf("open: %v, activation: %v", openErr, activateErr)
	}
}
