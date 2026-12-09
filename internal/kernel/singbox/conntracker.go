package singbox

import (
	"context"
	"github.com/xtls/xray-core/features/bandwidth"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing/common/buf"
	singM "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"golang.org/x/time/rate"

	"github.com/cedar2025/xboard-node/internal/limiter"
)

type userStats struct {
	upload   atomic.Int64
	download atomic.Int64
}

// ─── ConnTracker ────────────────────────────────────────────────────────────

// Traffic counters are per account. DeviceSlots tracks source IPs across all
// transports, while connMap retains the handles needed to revoke an account.
type sessionConn struct {
	uuid string
	io.Closer
}

type ConnTracker struct {
	usersMu sync.RWMutex
	totals  *trafficTotals
	uuidMap map[string]int         // UUID → userID (for lookup in RoutedConnection)
	connMap map[string]sessionConn // connID → owner and transport

	idCounter atomic.Int64

	// speedLimitFunc resolves a user UUID to a *bandwidth.Gate.
	speedLimitFunc atomic.Pointer[func(uuid string) *bandwidth.Gate]

	// deviceLimitFunc resolves a user UUID to their device limit.
	deviceLimitFunc atomic.Pointer[func(uuid string) (int, bool)]

	devices *limiter.DeviceSlots
}

// NewConnTracker creates a tracker.
func NewConnTracker(_ int) *ConnTracker {
	return newConnTracker(&trafficTotals{})
}

func newConnTracker(totals *trafficTotals) *ConnTracker {
	return &ConnTracker{
		totals:  totals,
		uuidMap: make(map[string]int),
		connMap: make(map[string]sessionConn),
		devices: new(limiter.DeviceSlots),
	}
}

// SetSpeedLimitFunc configures the per-user speed limit lookup.
func (t *ConnTracker) SetSpeedLimitFunc(fn func(uuid string) *bandwidth.Gate) {
	t.speedLimitFunc.Store(&fn)
}

// SetDeviceLimitFunc configures the per-user device limit lookup for gate-keeping.
func (t *ConnTracker) SetDeviceLimitFunc(fn func(uuid string) (int, bool)) {
	t.deviceLimitFunc.Store(&fn)
}

// SetUserMap replaces the active roster and revokes sessions whose credentials changed.
func (t *ConnTracker) SetUserMap(m map[string]int) {
	t.usersMu.Lock()
	var revoked []io.Closer
	for id, session := range t.connMap {
		if session.uuid != "" && t.uuidMap[session.uuid] != m[session.uuid] {
			revoked = append(revoked, session.Closer)
			delete(t.connMap, id)
		}
	}
	t.uuidMap = m
	t.usersMu.Unlock()
	for _, conn := range revoked {
		conn.Close()
	}
}

// ─── adapter.ConnectionTracker ──────────────────────────────────────────────

// RoutedConnection wraps a TCP conn to count bytes per-user, track IPs,
// and optionally rate-limit. Gate-keeps device limits at connection time.
func (t *ConnTracker) RoutedConnection(
	ctx context.Context, conn net.Conn,
	metadata adapter.InboundContext,
	_ adapter.Rule, _ adapter.Outbound,
) net.Conn {
	uuid := metadata.User
	sourceIP := metadata.Source.Addr.String()

	connID := t.nextID()
	uid, us, claimed, ok := t.registerSession(connID, uuid, sourceIP, conn)
	if !ok {
		conn.Close()
		return conn
	}

	var lim *bandwidth.Gate
	if slf := t.speedLimitFunc.Load(); slf != nil {
		lim = (*slf)(uuid)
	}

	tracked := &trackedConn{
		Conn:     conn,
		tracker:  t,
		us:       us,
		userID:   uid,
		connID:   connID,
		claimed:  claimed,
		sourceIP: sourceIP,
		limiter:  lim,
		ctx:      ctx,
	}
	if lim != nil {
		// Keep every limited transfer on the gate, including optimized copies.
		return struct{ net.Conn }{tracked}
	}
	return tracked
}

// RoutedPacketConnection wraps a UDP session for tracking and revocation.
func (t *ConnTracker) RoutedPacketConnection(
	ctx context.Context, conn N.PacketConn,
	metadata adapter.InboundContext,
	_ adapter.Rule, _ adapter.Outbound,
) N.PacketConn {
	uuid := metadata.User
	sourceIP := metadata.Source.Addr.String()

	connID := t.nextID()
	uid, us, claimed, ok := t.registerSession(connID, uuid, sourceIP, conn)
	if !ok {
		conn.Close()
		return conn
	}

	var lim *bandwidth.Gate
	if slf := t.speedLimitFunc.Load(); slf != nil {
		lim = (*slf)(uuid)
	}

	tracked := &trackedPacketConn{
		PacketConn: conn,
		tracker:    t,
		us:         us,
		userID:     uid,
		connID:     connID,
		claimed:    claimed,
		sourceIP:   sourceIP,
		limiter:    lim,
		ctx:        ctx,
	}
	if lim != nil {
		// Keep every limited transfer on the gate, including optimized copies.
		return limitedPacketConn{PacketConn: tracked, transport: conn}
	}
	return tracked
}

// Packet copiers inspect the underlying protocol for required buffer headroom
// and MTU. Expose that metadata while keeping all reads and writes on the gate.
type limitedPacketConn struct {
	N.PacketConn
	transport N.PacketConn
}

func (c limitedPacketConn) Upstream() any { return c.transport }

func (t *ConnTracker) nextID() string {
	return "sb-" + formatInt36(t.idCounter.Add(1))
}

func formatInt36(n int64) string {
	const digits = "0123456789abcdefghijklmnopqrstuvwxyz"
	if n == 0 {
		return "0"
	}
	var buf [13]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = digits[n%36]
		n /= 36
	}
	return string(buf[i:])
}

// ─── Public API ─────────────────────────────────────────────────────────────

// GetUserTraffic returns per-user cumulative traffic and alive IPs.
// This is O(users), not O(connections).
func (t *ConnTracker) GetUserTraffic() (traffic map[int][2]int64, aliveIPs map[int]map[string]bool, connCount int) {
	traffic = t.totals.snapshot()
	aliveIPs, connCount = t.devices.Snapshot()
	return
}

// CloseByID force-closes a connection by its ID.
func (t *ConnTracker) CloseByID(id string) bool {
	t.usersMu.RLock()
	conn, ok := t.connMap[id]
	t.usersMu.RUnlock()
	if !ok {
		return false
	}
	if conn.Closer != nil {
		conn.Close()
	}
	return true
}

func (t *ConnTracker) registerSession(id, uuid, ip string, conn io.Closer) (int, *userStats, bool, bool) {
	t.usersMu.RLock()
	uid := t.uuidMap[uuid]
	t.usersMu.RUnlock()
	if uuid != "" && uid == 0 {
		return 0, nil, false, false
	}
	limit := 0
	if fn := t.deviceLimitFunc.Load(); fn != nil {
		limit, _ = (*fn)(uuid)
	}
	claimed := limit > 0 && t.devices.Claims != nil
	if uid != 0 && !t.devices.Acquire(uid, ip, limit) {
		return 0, nil, false, false
	}
	t.usersMu.Lock()
	defer t.usersMu.Unlock()
	if t.uuidMap[uuid] != uid {
		t.devices.End(uid, ip, claimed)
		return 0, nil, false, false
	}
	t.connMap[id] = sessionConn{uuid: uuid, Closer: conn}
	return uid, t.totals.forUser(uid), claimed, true
}

// CloseByUUID closes only the named user's sessions.
func (t *ConnTracker) CloseByUUID(uuid string) int {
	if uuid == "" {
		return 0
	}
	var conns []io.Closer
	t.usersMu.Lock()
	for id, session := range t.connMap {
		if session.uuid == uuid {
			conns = append(conns, session.Closer)
			delete(t.connMap, id)
		}
	}
	t.usersMu.Unlock()
	for _, conn := range conns {
		conn.Close()
	}
	return len(conns)
}

// ActiveCount returns the total number of active connections.
func (t *ConnTracker) ActiveCount() int {
	return t.devices.Count()
}

// removeConnRef removes the connection reference from connMap on close.
func (t *ConnTracker) removeConnRef(connID string) {
	t.usersMu.Lock()
	delete(t.connMap, connID)
	t.usersMu.Unlock()
}

// ─── trackedConn (TCP) ──────────────────────────────────────────────────────

// RateLimitedWriter waits for capacity before each write.
type RateLimitedWriter struct {
	writer  io.Writer
	limiter *rate.Limiter
	ctx     context.Context
}

// Write implements io.Writer with rate limiting.
func (w *RateLimitedWriter) Write(b []byte) (int, error) {
	return writeLimitedStream(w.ctx, w.writer, bandwidth.Local(w.limiter), b, nil)
}

// Deliver each local burst as it becomes available. If a later burst is canceled,
// return the prefix the underlying connection accepted.
func writeLimitedStream(ctx context.Context, w io.Writer, gate *bandwidth.Gate, data []byte, counter *atomic.Int64) (int, error) {
	written := 0
	for len(data) > 0 {
		chunk := data
		if gate != nil {
			if gate.SharedWait == nil {
				if burst := gate.Burst(); burst > 0 && len(chunk) > burst {
					chunk = chunk[:burst]
				}
			}
			if err := gate.WaitBytes(ctx, true, len(chunk)); err != nil {
				return written, err
			}
		}
		n, err := w.Write(chunk)
		written += n
		if n > 0 && counter != nil {
			counter.Add(int64(n))
		}
		if err != nil {
			return written, err
		}
		if n != len(chunk) {
			return written, io.ErrShortWrite
		}
		data = data[n:]
	}
	return written, nil
}

// RateLimitedReadCloser wraps a Reader with non-blocking rate limiting.
type RateLimitedReadCloser struct {
	reader  io.Reader
	limiter *rate.Limiter
	ctx     context.Context
}

// Read implements io.Reader with rate limiting.
func (r *RateLimitedReadCloser) Read(b []byte) (int, error) {
	// Truncate to burst size
	if burst := r.limiter.Burst(); len(b) > burst {
		b = b[:burst]
	}

	n, err := r.reader.Read(b)
	if n > 0 && r.limiter != nil {
		// Fast path: check if tokens available
		if !r.limiter.AllowN(time.Now(), n) {
			// Slow path: wait with context cancellation
			resv := r.limiter.ReserveN(time.Now(), n)
			if delay := resv.Delay(); delay > 0 {
				timer := time.NewTimer(delay)
				defer timer.Stop()
				select {
				case <-timer.C:
					// Tokens available
				case <-r.ctx.Done():
					resv.Cancel()
					return n, r.ctx.Err()
				}
			}
		}
	}
	return n, err
}

type trackedConn struct {
	net.Conn
	tracker  *ConnTracker
	us       *userStats // per-user stats (upload/download atomics + IP tracking)
	userID   int        // user ID for device tracking
	connID   string
	sourceIP string
	limiter  *bandwidth.Gate
	ctx      context.Context
	claimed  bool
	closed   atomic.Bool
}

func (c *trackedConn) Read(b []byte) (int, error) {
	if c.limiter != nil {
		if burst := c.limiter.Burst(); burst > 0 && len(b) > burst {
			b = b[:burst]
		}
	}
	n, err := c.Conn.Read(b)
	if n > 0 {
		if c.limiter != nil {
			if waitErr := c.limiter.WaitBytes(c.ctx, false, n); waitErr != nil {
				return 0, waitErr
			}
		}
		if c.us != nil {
			c.us.upload.Add(int64(n))
		}
	}
	return n, err
}

func (c *trackedConn) Write(b []byte) (int, error) {
	var counter *atomic.Int64
	if c.us != nil {
		counter = &c.us.download
	}
	return writeLimitedStream(c.ctx, c.Conn, c.limiter, b, counter)
}

func (c *trackedConn) Close() error {
	if c.closed.CompareAndSwap(false, true) {
		if c.us != nil {
			c.tracker.devices.End(c.userID, c.sourceIP, c.claimed)
		}
		c.tracker.removeConnRef(c.connID)
	}
	return c.Conn.Close()
}

// Only unlimited connections expose counter callbacks for zero-copy transfers.
func countBytes(counter *atomic.Int64) N.CountFunc {
	return func(n int64) { counter.Add(n) }
}

func (c *trackedConn) UnwrapReader() (io.Reader, []N.CountFunc) {
	if c.us == nil {
		return c.Conn, nil
	}
	return c.Conn, []N.CountFunc{countBytes(&c.us.upload)} // 从入站读取 = 用户上传
}

func (c *trackedConn) UnwrapWriter() (io.Writer, []N.CountFunc) {
	if c.us == nil {
		return c.Conn, nil
	}
	return c.Conn, []N.CountFunc{countBytes(&c.us.download)} // 向入站写入 = 用户下载
}

func (c *trackedConn) Upstream() any           { return c.Conn }
func (c *trackedConn) ReaderReplaceable() bool { return true }
func (c *trackedConn) WriterReplaceable() bool { return true }

// ─── trackedPacketConn (UDP / QUIC) ─────────────────────────────────────────

type trackedPacketConn struct {
	N.PacketConn
	tracker  *ConnTracker
	us       *userStats
	userID   int
	connID   string
	sourceIP string
	limiter  *bandwidth.Gate
	ctx      context.Context
	claimed  bool
	closed   atomic.Bool
}

func (c *trackedPacketConn) ReadPacket(buffer *buf.Buffer) (singM.Socksaddr, error) {
	dest, err := c.PacketConn.ReadPacket(buffer)
	if err != nil {
		return dest, err
	}
	n := buffer.Len()
	if c.limiter != nil {
		if err := c.limiter.WaitBytes(c.ctx, false, n); err != nil {
			return dest, err
		}
	}
	if c.us != nil {
		c.us.upload.Add(int64(n))
	}
	return dest, nil
}

func (c *trackedPacketConn) WritePacket(buffer *buf.Buffer, dest singM.Socksaddr) error {
	n := buffer.Len()
	if c.limiter != nil {
		if err := c.limiter.WaitBytes(c.ctx, true, n); err != nil {
			buffer.Release()
			return err
		}
	}
	err := c.PacketConn.WritePacket(buffer, dest)
	if err == nil && c.us != nil {
		c.us.download.Add(int64(n))
	}
	return err
}

func (c *trackedPacketConn) Close() error {
	if c.closed.CompareAndSwap(false, true) {
		if c.us != nil {
			c.tracker.devices.End(c.userID, c.sourceIP, c.claimed)
		}
		c.tracker.removeConnRef(c.connID)
	}
	return c.PacketConn.Close()
}

func (c *trackedPacketConn) UnwrapPacketReader() (N.PacketReader, []N.CountFunc) {
	if c.us == nil {
		return c.PacketConn, nil
	}
	return c.PacketConn, []N.CountFunc{countBytes(&c.us.upload)}
}

func (c *trackedPacketConn) UnwrapPacketWriter() (N.PacketWriter, []N.CountFunc) {
	if c.us == nil {
		return c.PacketConn, nil
	}
	return c.PacketConn, []N.CountFunc{countBytes(&c.us.download)}
}

// Generic upstream unwrapping would bypass accounting. The explicit counter
// interfaces above still expose the underlying transport for optimized copies.
func (c *trackedPacketConn) Upstream() any           { return c.PacketConn }
func (c *trackedPacketConn) ReaderReplaceable() bool { return false }
func (c *trackedPacketConn) WriterReplaceable() bool { return false }
