package singbox

import "sync"

// A node owns these totals. Old and new routers can write concurrently while
// existing connections drain, even after the active user roster changes.
type trafficTotals struct {
	mu    sync.Mutex
	users map[int]*userStats
}

func (t *trafficTotals) forUser(uid int) *userStats {
	if uid == 0 {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.users == nil {
		t.users = make(map[int]*userStats)
	}
	stats := t.users[uid]
	if stats == nil {
		stats = &userStats{}
		t.users[uid] = stats
	}
	return stats
}

func (t *trafficTotals) snapshot() map[int][2]int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	traffic := make(map[int][2]int64, len(t.users))
	for uid, stats := range t.users {
		values := [2]int64{stats.upload.Load(), stats.download.Load()}
		if values != [2]int64{} {
			traffic[uid] = values
		}
	}
	return traffic
}
