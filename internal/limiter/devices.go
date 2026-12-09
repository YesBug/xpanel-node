package limiter

import (
	"net/netip"
	"sync"
	"time"
)

// DeviceSlots counts distinct authenticated source IPs. Every accepted stream or
// datagram session owns a reference until close. Peer snapshots are read-only.
type DeviceSlots struct {
	Claims  *DeviceClaims
	mu      sync.Mutex
	local   map[int]map[string]int
	count   int
	peers   map[int]map[string]bool
	updated time.Time
}

func deviceIP(ip string) string {
	if addr, err := netip.ParseAddr(ip); err == nil {
		return addr.Unmap().String()
	}
	return ip
}

func (d *DeviceSlots) Acquire(uid int, ip string, limit int) bool {
	ip = deviceIP(ip)
	if limit > 0 && d.Claims != nil && !d.Claims.Acquire(uid, ip) {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	local := d.local[uid]
	if d.Claims == nil && limit > 0 && local[ip] == 0 {
		var remote map[string]bool
		if time.Since(d.updated) < 5*time.Minute {
			remote = d.peers[uid]
		}
		if !remote[ip] {
			used := len(local)
			for other := range remote {
				if local[other] == 0 {
					used++
				}
			}
			if used >= limit {
				return false
			}
		}
	}
	if local == nil {
		if d.local == nil {
			d.local = make(map[int]map[string]int)
		}
		local = make(map[string]int)
		d.local[uid] = local
	}
	local[ip]++
	d.count++
	return true
}

func (d *DeviceSlots) Release(uid int, ip string) {
	ip = deviceIP(ip)
	d.mu.Lock()
	defer d.mu.Unlock()
	local := d.local[uid]
	if local[ip] == 0 {
		return
	}
	d.count--
	local[ip]--
	if local[ip] == 0 {
		delete(local, ip)
	}
	if len(local) == 0 {
		delete(d.local, uid)
	}
}

func (d *DeviceSlots) Snapshot() (map[int]map[string]bool, int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	active := make(map[int]map[string]bool, len(d.local))
	for uid, refs := range d.local {
		ips := make(map[string]bool, len(refs))
		for ip := range refs {
			ips[ip] = true
		}
		active[uid] = ips
	}
	return active, d.count
}

func (d *DeviceSlots) Count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.count
}

func (d *DeviceSlots) UpdatePeers(users map[int][]string) {
	peers := make(map[int]map[string]bool, len(users))
	for uid, ips := range users {
		set := make(map[string]bool, len(ips))
		for _, ip := range ips {
			set[deviceIP(ip)] = true
		}
		peers[uid] = set
	}
	d.mu.Lock()
	d.peers = peers
	d.updated = time.Now()
	d.mu.Unlock()
}

func (d *DeviceSlots) End(uid int, ip string, claimed bool) {
	d.Release(uid, ip)
	if claimed {
		d.Claims.Release(uid, deviceIP(ip))
	}
}
