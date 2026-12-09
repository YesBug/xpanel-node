package limiter

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDeviceClaimsOutageAndAmbiguousReplies(t *testing.T) {
	var offline, loseReply, dropRelease atomic.Bool
	var mu sync.Mutex
	reservations := make(map[string]string)
	claims := NewDeviceClaims(func(_ context.Context, action, owner string, _ int, ip, id string) (bool, error) {
		mu.Lock()
		defer mu.Unlock()
		if offline.Load() {
			return false, errors.New("offline")
		}
		switch action {
		case "start":
			return true, nil
		case "acquire":
			if len(reservations) > 0 && reservations[ip] == "" {
				return false, nil
			}
			reservations[ip] = id
			if loseReply.Swap(false) {
				return false, errors.New("acknowledgement lost")
			}
		case "release":
			if dropRelease.Swap(false) {
				return false, errors.New("release unavailable")
			}
			if reservations[ip] == id {
				delete(reservations, ip)
			}
		}
		return true, nil
	})
	if !claims.Acquire(7, "a") {
		t.Fatal("initial device declined")
	}
	offline.Store(true)
	if !claims.Acquire(7, "a") || claims.Acquire(7, "b") {
		t.Fatal("offline admission")
	}
	claims.Release(7, "a")
	claims.Release(7, "a")
	if claims.Acquire(7, "a") {
		t.Fatal("disconnected IP treated as active offline")
	}
	claims.flush(context.Background(), false)
	offline.Store(false)
	claims.flush(context.Background(), false)
	if len(reservations) != 0 {
		t.Fatal("offline release did not reconcile")
	}
	loseReply.Store(true)
	if claims.Acquire(7, "b") {
		t.Fatal("unconfirmed claim accepted")
	}
	dropRelease.Store(true)
	claims.flush(context.Background(), false)
	claims.flush(context.Background(), false)
	if !claims.Acquire(7, "c") {
		t.Fatal("ambiguous response leaked a slot")
	}
	claims.Close()
	if len(reservations) != 0 {
		t.Fatal("shutdown leaked a slot")
	}
}

func TestActiveDeviceReconnectsWhilePanelUnresponsive(t *testing.T) {
	started := make(chan struct{})
	unblock := make(chan struct{})
	var calls atomic.Int32
	claims := NewDeviceClaims(func(_ context.Context, action, owner string, uid int, ip, id string) (bool, error) {
		if action == "acquire" && ip == "new" {
			close(started)
			<-unblock
			return false, errors.New("panel unavailable")
		}
		calls.Add(1)
		return true, nil
	})
	if !claims.Acquire(7, "active") {
		t.Fatal("initial admission failed")
	}
	newResult := make(chan bool, 1)
	go func() { newResult <- claims.Acquire(7, "new") }()
	<-started
	knownResult := make(chan bool, 1)
	go func() { knownResult <- claims.Acquire(7, "active") }()
	select {
	case ok := <-knownResult:
		close(unblock)
		if !ok {
			t.Fatal("active device refused")
		}
	case <-time.After(time.Second):
		close(unblock)
		t.Fatal("active device waited for an unrelated panel request")
	}
	if <-newResult || calls.Load() != 1 {
		t.Fatal("unexpected admission or panel round trip")
	}
	claims.Release(7, "active")
	claims.flush(context.Background(), false)
	if !claims.Acquire(7, "active") || calls.Load() != 2 {
		t.Fatal("releasing one of two active streams lost the reservation")
	}
}
