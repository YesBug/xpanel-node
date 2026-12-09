package singbox

import (
	"context"
	"io"
	"testing"

	"github.com/cedar2025/xboard-node/internal/config"
	"github.com/cedar2025/xboard-node/internal/kernel"
	"github.com/cedar2025/xboard-node/internal/model"
)

// Keep a writer from the retiring router to cover writes which finish after
// the next router has started. Both generations belong to the same node.
func TestCumulativeTrafficAcrossKernelStarts(t *testing.T) {
	s := New(config.KernelConfig{Type: "singbox", ConfigDir: t.TempDir()})
	users := []model.UserSpec{{ID: 7, UUID: "subscriber"}}
	start := func() {
		t.Helper()
		if err := s.Start(&model.NodeSpec{Protocol: "socks", ServerPort: 0}, users, kernel.TLSCert{}); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	start()
	defer s.Stop()
	previous := s.connTracker
	old := previous.RoutedConnection(ctx, &testConn{}, testInboundContext("subscriber", "192.0.2.7"), nil, nil)
	defer old.Close()
	write := func(conn io.Writer, size int) {
		t.Helper()
		if n, err := conn.Write(make([]byte, size)); n != size || err != nil {
			t.Fatalf("write %d: n=%d err=%v", size, n, err)
		}
	}
	check := func(want int64) {
		t.Helper()
		usage, _, _, err := s.GetUserTraffic(ctx)
		if err != nil || usage[7] != [2]int64{0, want} {
			t.Fatalf("usage %v, want download %d, err=%v", usage, want, err)
		}
	}
	write(old, 41)
	check(41)
	write(old, 7)
	start()
	check(48)
	current := s.connTracker.RoutedConnection(ctx, &testConn{}, testInboundContext("subscriber", "192.0.2.7"), nil, nil)
	defer current.Close()
	write(current, 67)
	write(old, 5)
	check(120)
	if previous == s.connTracker {
		t.Fatal("router session maps should be independent")
	}
	if got, _, _, _ := New(config.KernelConfig{}).GetUserTraffic(ctx); len(got) != 0 {
		t.Fatalf("second node inherited usage: %v", got)
	}
}
