package xray

import (
	"context"
	"errors"
	"testing"

	"github.com/cedar2025/xboard-node/internal/limiter"
	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/features/routing"
	"github.com/xtls/xray-core/transport"
)

func newTestDispatcher() *LimitDispatcher { return &LimitDispatcher{devices: new(limiter.DeviceSlots)} }

type nopReader struct{}

func (nopReader) ReadMultiBuffer() (buf.MultiBuffer, error) { return nil, nil }

type testDeviceDispatcher struct {
	routing.Dispatcher
	err error
}

func (s testDeviceDispatcher) Dispatch(context.Context, net.Destination) (*transport.Link, error) {
	if s.err != nil {
		return nil, s.err
	}
	return &transport.Link{Reader: nopReader{}, Writer: buf.Discard}, nil
}
func (s testDeviceDispatcher) DispatchLink(context.Context, net.Destination, *transport.Link) error {
	return s.err
}

func deviceContext(email, ip string) context.Context {
	return session.ContextWithInbound(context.Background(), &session.Inbound{
		User:   &protocol.MemoryUser{Email: email},
		Source: net.TCPDestination(net.ParseAddress(ip), 15000),
	})
}

func TestDeviceSlotsPreserveActiveClient(t *testing.T) {
	d := newTestDispatcher()
	d.innerDisp = testDeviceDispatcher{}
	d.UpdateLimits(map[string]int{"email": 1, "uuid": 1}, map[string]int{"email": 1, "uuid": 1}, nil)
	tcp := net.TCPDestination(net.ParseAddress("192.0.2.1"), 80)
	udp := net.UDPDestination(net.ParseAddress("192.0.2.1"), 53)
	first := deviceContext("email", "192.0.2.80")
	alias := deviceContext("uuid", "192.0.2.80")
	other := deviceContext("uuid", "192.0.2.10")
	link, err := d.Dispatch(first, udp)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := link.Reader.(nopReader); !ok {
		t.Fatal("XUDP reader replaced")
	}
	second, err := d.Dispatch(alias, tcp)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Dispatch(other, tcp); err == nil {
		t.Fatal("second device admitted over limit")
	}
	w := link.Writer.(*closeTrackingWriter)
	w.Close()
	w.Interrupt()
	if err := d.DispatchLink(other, tcp, &transport.Link{}); err == nil {
		t.Fatal("still active via TCP")
	}
	second.Writer.(*closeTrackingWriter).Interrupt()
	if err := d.DispatchLink(other, udp, &transport.Link{}); err != nil {
		t.Fatal(err)
	}
	if _, count := d.GetConnectionState(); count != 0 {
		t.Fatal("device leak after close", count)
	}

	d.innerDisp = testDeviceDispatcher{err: errors.New("test transport closed")}
	if _, err := d.Dispatch(first, udp); err == nil {
		t.Fatal("missing dispatch error")
	}
	if _, count := d.GetConnectionState(); count != 0 {
		t.Fatal("device leak after error", count)
	}
}
func TestRemovingUserCancelsOnlyTheirSessions(t *testing.T) {
	d := newTestDispatcher()
	d.UpdateLimits(map[string]int{"expired": 1, "active": 2}, nil, nil)
	a, releaseA, err := d.openSession(context.Background(), "expired")
	if err != nil {
		t.Fatal(err)
	}
	defer releaseA()
	b, releaseB, err := d.openSession(context.Background(), "active")
	if err != nil {
		t.Fatal(err)
	}
	defer releaseB()
	d.UpdateLimits(map[string]int{"active": 2}, nil, nil)
	if a.Err() != context.Canceled || b.Err() != nil {
		t.Fatal("incorrect session cancellation")
	}
	if _, _, err := d.openSession(context.Background(), "expired"); err == nil {
		t.Fatal("stale session registered after removal")
	}
}
