package limiter

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
)

type deviceKey struct {
	uid int
	ip  string
}
type deviceClaim struct {
	id   string
	refs int
	held bool
}

// reuse is called under DeviceClaims.mu. Only a live, confirmed claim may
// accept another stream without contacting the panel.
func (e *deviceClaim) reuse() bool {
	if e == nil || !e.held || e.refs == 0 {
		return false
	}
	e.refs++
	return true
}

type ClaimRequest func(ctx context.Context, action, owner string, uid int, ip, id string) (bool, error)

// DeviceClaims retains confirmed slots during network outages. Only first use of
// a source IP needs a panel round trip. A failed release is retried with its
// original token, so a delayed release cannot revoke a later admission.
type DeviceClaims struct {
	owner   string
	request ClaimRequest
	mu      sync.Mutex
	claims  map[deviceKey]*deviceClaim
	closed  bool
	locks   [64]sync.Mutex
	wake    chan struct{}
}

func NewDeviceClaims(request ClaimRequest) *DeviceClaims {
	return &DeviceClaims{owner: uuid.NewString(), request: request, claims: make(map[deviceKey]*deviceClaim), wake: make(chan struct{}, 1)}
}
func (c *DeviceClaims) Start(ctx context.Context) (bool, error) {
	return c.request(ctx, "start", c.owner, 0, "", "")
}
func (c *DeviceClaims) Acquire(uid int, ip string) bool {
	k := deviceKey{uid, ip}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return false
	}
	if c.claims[k].reuse() {
		c.mu.Unlock()
		return true
	}
	c.mu.Unlock()

	gate := &c.locks[uint(uid)%uint(len(c.locks))]
	gate.Lock()
	defer gate.Unlock()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return false
	}
	// Another stream may have obtained this claim while we waited.
	if c.claims[k].reuse() {
		c.mu.Unlock()
		return true
	}
	// An earlier release or acquire might not have reached the panel. Reuse
	// the same token until its absence or release has been confirmed.
	entry := c.claims[k]
	if entry == nil {
		entry = &deviceClaim{id: uuid.NewString()}
		c.claims[k] = entry
	}
	c.mu.Unlock()
	ok, err := c.request(context.Background(), "acquire", c.owner, uid, ip, entry.id)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		// A response could have been lost after the panel committed the claim.
		c.notify()
		return false
	}
	if !ok {
		delete(c.claims, k)
		return false
	}
	entry.refs = 1
	entry.held = true
	return true
}
func (c *DeviceClaims) Release(uid int, ip string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.claims[deviceKey{uid, ip}]; e != nil && e.refs > 0 {
		e.refs--
		if e.refs == 0 {
			c.notify()
		}
	}
}
func (c *DeviceClaims) notify() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}
func (c *DeviceClaims) flush(ctx context.Context, all bool) {
	c.mu.Lock()
	if all {
		c.closed = true
	}
	pending := make(map[deviceKey]string)
	for k, e := range c.claims {
		if all || e.refs == 0 {
			pending[k] = e.id
		}
	}
	c.mu.Unlock()
	for k, id := range pending {
		if ctx.Err() != nil {
			return
		}
		gate := &c.locks[uint(k.uid)%uint(len(c.locks))]
		gate.Lock()
		c.mu.Lock()
		e := c.claims[k]
		send := e != nil && e.id == id && (all || e.refs == 0)
		c.mu.Unlock()
		if send {
			ok, err := c.request(ctx, "release", c.owner, k.uid, k.ip, id)
			if err == nil && ok {
				c.mu.Lock()
				delete(c.claims, k)
				c.mu.Unlock()
			}
		}
		gate.Unlock()
	}
}
func (c *DeviceClaims) Run(ctx context.Context) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.wake:
		case <-ticker.C:
		}
		c.flush(ctx, false)
	}
}
func (c *DeviceClaims) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	c.flush(ctx, true)
}
