package xray

import (
	"testing"
	"time"

	xrayCore "github.com/xtls/xray-core/core"
)

// An old listener can still have connections during a reload. Stopping the
// node must close it before returning, even if its reload grace period is long.
func TestNodeStopJoinsRetiredInstance(t *testing.T) {
	x, _ := newStatsBackedXray(t, nil, nil)
	ld := newTestDispatcher()
	ld.connCount.Store(1)
	x.stopRetired = make(chan struct{})
	stop := x.stopRetired
	x.retiring.Add(1)
	closed := make(chan struct{})
	go func() {
		defer x.retiring.Done()
		drainAndClose(new(xrayCore.Instance), ld, time.Minute, stop)
		close(closed)
	}()
	done := make(chan struct{})
	go func() { x.Stop(); close(done) }()
	select {
	case <-done:
		select {
		case <-closed:
		default:
			t.Fatal("stop returned before older instance closed")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stop waited for reload grace period")
	}
}
