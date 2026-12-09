package limiter

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
)

func TestConcurrentDeviceAdmissionsAndSnapshots(t *testing.T) {
	var slots DeviceSlots
	var wg sync.WaitGroup
	var accepted atomic.Int32
	start := make(chan struct{})
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			if slots.Acquire(1, fmt.Sprintf("192.0.2.%d", i+1), 2) {
				accepted.Add(1)
			}
			slots.Snapshot()
		}(i)
	}
	close(start)
	wg.Wait()
	if accepted.Load() != 2 {
		t.Fatal("wrong number admitted", accepted.Load())
	}
	ips, count := slots.Snapshot()
	if count != 2 || len(ips[1]) != 2 {
		t.Fatal("wrong snapshot", count, ips)
	}
	for ip := range ips[1] {
		slots.Release(1, ip)
	}
	slots.UpdatePeers(map[int][]string{1: {"::ffff:192.0.2.1"}})
	if slots.Acquire(1, "192.0.2.2", 1) || !slots.Acquire(1, "192.0.2.1", 1) {
		t.Fatal("peer slot not respected")
	}
	if !slots.Acquire(2, "192.0.2.2", 1) {
		t.Fatal("independent users share slots")
	}
	for i := 0; i < 64; i++ {
		if !slots.Acquire(3, fmt.Sprintf("192.0.2.%d", i+1), 0) {
			t.Fatal("unlimited account rejected")
		}
	}
	slots.Release(1, "::ffff:192.0.2.1")
	slots.UpdatePeers(nil)
	if !slots.Acquire(1, "192.0.2.2", 1) {
		t.Fatal("slot not freed")
	}
}
