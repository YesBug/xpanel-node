package xray

import (
	"context"
	"errors"
	"github.com/cedar2025/xboard-node/internal/limiter"
	"reflect"
	"sync"
	"sync/atomic"
	_ "unsafe"

	xrayDispatcher "github.com/xtls/xray-core/app/dispatcher"
	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/features/routing"
	"github.com/xtls/xray-core/transport"

	"github.com/cedar2025/xboard-node/internal/nlog"
)

// Access xray's internal config creator registry so we can replace the
// default dispatcher factory with ours. This runs AFTER xray's init()
// functions because our package imports xray (dependency order guarantee).
//
//go:linkname typeCreatorRegistry github.com/xtls/xray-core/common.typeCreatorRegistry
var typeCreatorRegistry map[reflect.Type]common.ConfigCreator

var origDispatcherFactory common.ConfigCreator

// globalLimitDispatcher is set when the factory creates a LimitDispatcher.
// The Xray kernel reads it to configure limits and get connections.
var globalLimitDispatcher atomic.Pointer[LimitDispatcher]

func init() {
	configType := reflect.TypeOf((*xrayDispatcher.Config)(nil))
	origDispatcherFactory = typeCreatorRegistry[configType]
	typeCreatorRegistry[configType] = limitDispatcherFactory
}

func limitDispatcherFactory(ctx context.Context, config interface{}) (interface{}, error) {
	orig, err := origDispatcherFactory(ctx, config)
	if err != nil {
		return nil, err
	}
	inner, ok := orig.(routing.Dispatcher)
	if !ok {
		return orig, nil
	}
	ld := &LimitDispatcher{
		inner:     orig,
		innerDisp: inner,
		devices:   new(limiter.DeviceSlots),
	}
	globalLimitDispatcher.Store(ld)
	nlog.Core().Debug("xray: limit dispatcher installed")
	return ld, nil
}

// LimitDispatcher wraps xray's DefaultDispatcher to enforce per-user
// admission checks before a request is dispatched into xray-core.
//
// XUDP requires the original concrete pipe reader. For asynchronous Dispatch
// the writer's close/interrupt and context cancellation end the session.
type LimitDispatcher struct {
	inner     interface{}        // original DefaultDispatcher (Feature + Dispatcher)
	innerDisp routing.Dispatcher // same object, typed as Dispatcher

	mu           sync.RWMutex
	deviceLimits map[string]int
	emailToUID   map[string]int
	devices      *limiter.DeviceSlots

	sessions  map[string]map[*userSession]struct{}
	connCount atomic.Int64 // total active connections tracked by dispatcher
}

// Each dispatched session owns its cancellation. Close the inbound TCP stream
// as well so a blocked transport read wakes up immediately after revocation.
type userSession struct {
	cancel context.CancelFunc
}

func (d *LimitDispatcher) openSession(ctx context.Context, email string) (context.Context, func(), error) {
	if email == "" {
		return ctx, func() {}, nil
	}
	d.mu.Lock()
	if d.emailToUID != nil && d.emailToUID[email] == 0 {
		d.mu.Unlock()
		return ctx, nil, errors.New("user is no longer active")
	}
	ctx, cancel := context.WithCancel(ctx)
	in := session.InboundFromContext(ctx)
	s := &userSession{cancel: func() {
		cancel()
		if in != nil && in.Conn != nil && in.Source.Network == net.Network_TCP {
			in.Conn.Close()
		}
	}}
	if d.sessions == nil {
		d.sessions = make(map[string]map[*userSession]struct{})
	}
	if d.sessions[email] == nil {
		d.sessions[email] = make(map[*userSession]struct{})
	}
	d.sessions[email][s] = struct{}{}
	d.mu.Unlock()
	release := func() {
		d.mu.Lock()
		delete(d.sessions[email], s)
		if len(d.sessions[email]) == 0 {
			delete(d.sessions, email)
		}
		d.mu.Unlock()
	}
	stop := context.AfterFunc(ctx, release)
	return ctx, func() { stop(); release(); cancel() }, nil
}

// ─── routing.Dispatcher ──────────────────────────────────────────────────────

func (d *LimitDispatcher) Dispatch(ctx context.Context, dest net.Destination) (*transport.Link, error) {
	ctx, finish, err := d.beginDispatch(ctx)
	if err != nil {
		return nil, err
	}
	link, err := d.innerDisp.Dispatch(ctx, dest)
	if err != nil {
		if finish != nil {
			finish()
		}
		return nil, err
	}
	if finish != nil {
		link.Writer = &closeTrackingWriter{Writer: link.Writer, onClose: finish}
	}
	return link, nil
}

func (d *LimitDispatcher) DispatchLink(ctx context.Context, dest net.Destination, link *transport.Link) error {
	ctx, finish, err := d.beginDispatch(ctx)
	if err != nil {
		return err
	}
	if finish != nil {
		defer finish()
	}
	return d.innerDisp.DispatchLink(ctx, dest, link)
}

// Keep the concrete Xray reader intact for mux and XUDP. A single release
// handles close, cancellation, dispatch errors and administrative revocation.
func (d *LimitDispatcher) beginDispatch(ctx context.Context) (context.Context, func(), error) {
	in := session.InboundFromContext(ctx)
	if in == nil || in.User == nil || in.User.Email == "" {
		return ctx, nil, nil
	}
	email := in.User.Email
	ip := in.Source.Address.IP().String()
	d.mu.RLock()
	uid := d.emailToUID[email]
	limit := d.deviceLimits[email]
	d.mu.RUnlock()
	claimed := limit > 0 && d.devices.Claims != nil
	if uid == 0 || !d.devices.Acquire(uid, ip, limit) {
		return ctx, nil, errors.New("device slot unavailable")
	}
	ctx, release, err := d.openSession(ctx, email)
	if err != nil {
		d.devices.End(uid, ip, claimed)
		return ctx, nil, err
	}
	d.connCount.Add(1)
	finish := sync.OnceFunc(func() {
		d.devices.End(uid, ip, claimed)
		d.connCount.Add(-1)
		release()
	})
	stop := context.AfterFunc(ctx, finish)
	return ctx, func() { stop(); finish() }, nil
}

// ─── features.Feature (delegated) ───────────────────────────────────────────

func (d *LimitDispatcher) Type() interface{} { return routing.DispatcherType() }

func (d *LimitDispatcher) Start() error {
	if s, ok := d.inner.(interface{ Start() error }); ok {
		return s.Start()
	}
	return nil
}

func (d *LimitDispatcher) Close() error {
	if c, ok := d.inner.(interface{ Close() error }); ok {
		return c.Close()
	}
	return nil
}

// ─── Limit management (called by Xray kernel) ──────────────────────────────

func (d *LimitDispatcher) UpdateLimits(emailToUID map[string]int, deviceLimits, _ map[string]int) {
	d.mu.Lock()
	var revoked []*userSession
	for email, sessions := range d.sessions {
		if _, ok := emailToUID[email]; !ok {
			for s := range sessions {
				revoked = append(revoked, s)
			}
			delete(d.sessions, email)
		}
	}
	d.emailToUID = emailToUID
	d.deviceLimits = deviceLimits
	d.mu.Unlock()
	for _, s := range revoked {
		s.cancel()
	}

}

func (d *LimitDispatcher) closeSessions(email string) {
	d.mu.Lock()
	sessions := d.sessions[email]
	delete(d.sessions, email)
	d.mu.Unlock()
	for session := range sessions {
		session.cancel()
	}
}

func (d *LimitDispatcher) GetConnectionState() (map[int]map[string]bool, int) {
	return d.devices.Snapshot()
}

type closeTrackingWriter struct {
	buf.Writer
	onClose func()
	closed  atomic.Bool
}

func (w *closeTrackingWriter) Close() error {
	if w.closed.CompareAndSwap(false, true) {
		w.onClose()
	}
	return common.Close(w.Writer)
}

func (w *closeTrackingWriter) Interrupt() {
	if w.closed.CompareAndSwap(false, true) {
		w.onClose()
	}
	common.Interrupt(w.Writer)
}
