package tracker

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestSpeedUsesElapsedSampleTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := New()
		var up, down int64
		for _, elapsed := range []time.Duration{time.Second, 3 * time.Second, 10 * time.Second, 90 * time.Second, 250 * time.Millisecond} {
			time.Sleep(elapsed)
			up += elapsed.Milliseconds() * 100
			down += elapsed.Milliseconds() * 25
			tr.Process(map[int][2]int64{1: {up, down}}, nil, 1)
			if tr.OutboundSpeed() != 100_000 || tr.InboundSpeed() != 25_000 {
				t.Errorf("after %v: upload %d B/s, download %d B/s", elapsed, tr.OutboundSpeed(), tr.InboundSpeed())
			}
		}
		time.Sleep(time.Second)
		tr.Process(map[int][2]int64{1: {up, down}}, nil, 0)
		if tr.OutboundSpeed() != 0 || tr.InboundSpeed() != 0 {
			t.Fatal("finished transfer still reports a speed")
		}
		if got := tr.FlushTraffic()[1]; got != [2]int64{up, down} {
			t.Fatalf("cumulative traffic %v, want [%d %d]", got, up, down)
		}
	})
}
