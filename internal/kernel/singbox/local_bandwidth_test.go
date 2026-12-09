package singbox

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/sagernet/sing/common/buf"
	"github.com/sagernet/sing/common/bufio"
	singM "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"github.com/xtls/xray-core/features/bandwidth"
	"golang.org/x/time/rate"
)

// Route through the same tracker and copy path as sing-box.
func TestPerNodeStreamTransfer(t *testing.T) {
	const burst = 125000 // 1 Mbps, one second of burst capacity
	payload := bytes.Repeat([]byte{7}, burst+3200)
	for _, mode := range []string{"large write", "canceled copy"} {
		t.Run(mode, func(t *testing.T) {
			tracker := NewConnTracker(0)
			tracker.SetUserMap(map[string]int{"account": 1})
			gate := bandwidth.Local(rate.NewLimiter(burst, burst))
			tracker.SetSpeedLimitFunc(func(string) *bandwidth.Gate { return gate })
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			sink := &testConn{}
			conn := tracker.RoutedConnection(ctx, sink, testInboundContext("account", "192.0.2.1"), nil, nil)
			defer conn.Close()
			if mode == "canceled copy" {
				cancel()
				copied, err := bufio.Copy(conn, bytes.NewReader(payload))
				if copied != 0 || len(sink.writes) != 0 || (err != nil && !errors.Is(err, context.Canceled)) {
					t.Fatalf("copy returned %v after %d writes", err, len(sink.writes))
				}
			} else {
				n, err := conn.Write(payload)
				if err != nil || n != len(payload) || !bytes.Equal(bytes.Join(sink.writes, nil), payload) {
					t.Fatalf("wrote %d of %d bytes, err %v", n, len(payload), err)
				}
			}
			traffic, _, _ := tracker.GetUserTraffic()
			var want int64
			if mode == "large write" {
				want = int64(len(payload))
			}
			if traffic[1][1] != want {
				t.Fatalf("counted %d, want %d", traffic[1][1], want)
			}
		})
	}
}

type bandwidthPacketSink struct {
	N.PacketConn
	writes int
}

func (s *bandwidthPacketSink) WritePacket(b *buf.Buffer, _ singM.Socksaddr) error {
	s.writes++
	b.Release()
	return nil
}
func (s *bandwidthPacketSink) Close() error { return nil }

func TestPerNodeCanceledPacketCopy(t *testing.T) {
	tracker := NewConnTracker(0)
	tracker.SetUserMap(map[string]int{"account": 1})
	gate := bandwidth.Local(rate.NewLimiter(125000, 125000))
	tracker.SetSpeedLimitFunc(func(string) *bandwidth.Gate { return gate })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	sink := &bandwidthPacketSink{}
	conn := tracker.RoutedPacketConnection(ctx, sink, testInboundContext("account", "192.0.2.1"), nil, nil)
	defer conn.Close()
	writer, counters := N.UnwrapCountPacketWriter(conn, nil)
	b := buf.NewSize(64)
	b.Extend(64)
	err := writer.WritePacket(b, singM.Socksaddr{})
	if err == nil {
		for _, count := range counters {
			count(64)
		}
	}
	traffic, _, _ := tracker.GetUserTraffic()
	if !errors.Is(err, context.Canceled) || sink.writes != 0 || traffic[1][1] != 0 {
		t.Fatalf("canceled packet: err=%v, writes=%d, bytes=%d", err, sink.writes, traffic[1][1])
	}
}

type cancelAfterWrite struct {
	*testConn
	cancel context.CancelFunc
}

func (s *cancelAfterWrite) Write(p []byte) (int, error) {
	n, err := s.testConn.Write(p)
	s.cancel()
	return n, err
}

func TestPerNodePartialStreamCountsOnlyAcceptedBurst(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sink := &cancelAfterWrite{testConn: &testConn{}, cancel: cancel}
	tracker := NewConnTracker(0)
	tracker.SetUserMap(map[string]int{"account": 1})
	tracker.SetSpeedLimitFunc(func(string) *bandwidth.Gate { return bandwidth.Local(rate.NewLimiter(125000, 125000)) })
	conn := tracker.RoutedConnection(ctx, sink, testInboundContext("account", "192.0.2.1"), nil, nil)
	defer conn.Close()
	n, err := conn.Write(make([]byte, 128200))
	traffic, _, _ := tracker.GetUserTraffic()
	if !errors.Is(err, context.Canceled) || n != 125000 || traffic[1][1] != 125000 || len(sink.writes) != 1 {
		t.Fatalf("partial write returned %d, %v; counted %d bytes in %d writes", n, err, traffic[1][1], len(sink.writes))
	}
}

type meteredWriteProbe struct {
	*testConn
	snapshot func() int64
	seen     []int64
}

func (s *meteredWriteProbe) Write(p []byte) (int, error) {
	s.seen = append(s.seen, s.snapshot())
	return s.testConn.Write(p)
}

func TestPerNodeCompletedBurstVisibleBeforeNextWrite(t *testing.T) {
	tracker := NewConnTracker(0)
	tracker.SetUserMap(map[string]int{"account": 1})
	tracker.SetSpeedLimitFunc(func(string) *bandwidth.Gate { return bandwidth.Local(rate.NewLimiter(125000, 125000)) })
	sink := &meteredWriteProbe{testConn: &testConn{}, snapshot: func() int64 {
		traffic, _, _ := tracker.GetUserTraffic()
		return traffic[1][1]
	}}
	conn := tracker.RoutedConnection(context.Background(), sink, testInboundContext("account", "192.0.2.1"), nil, nil)
	defer conn.Close()
	n, err := conn.Write(make([]byte, 128200))
	if n != 128200 || err != nil || len(sink.seen) != 2 || sink.seen[1] != 125000 {
		t.Fatalf("wrote %d, err %v; metered before writes %v", n, err, sink.seen)
	}
}
