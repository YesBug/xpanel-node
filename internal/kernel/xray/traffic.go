package xray

import (
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// Writers can outlive a roster entry or a draining Xray instance. Give both
// generations the same accounting totals, independent of manager-local resets.
type userTrafficCounters struct {
	mu    sync.RWMutex
	users map[int]*[2]atomic.Int64
}

func (t *userTrafficCounters) counter(name string) *atomic.Int64 {
	user, ok := strings.CutPrefix(name, "user>>>user@")
	if !ok {
		return nil
	}
	idText, direction, ok := strings.Cut(user, ">>>traffic>>>")
	if !ok {
		return nil
	}
	id, err := strconv.Atoi(idText)
	if err != nil || id <= 0 {
		return nil
	}
	index := 0
	switch direction {
	case "uplink":
	case "downlink":
		index = 1
	default:
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.users == nil {
		t.users = make(map[int]*[2]atomic.Int64)
	}
	pair := t.users[id]
	if pair == nil {
		pair = new([2]atomic.Int64)
		t.users[id] = pair
	}
	return &pair[index]
}

func (t *userTrafficCounters) snapshot() map[int][2]int64 {
	t.mu.RLock()
	defer t.mu.RUnlock()
	result := make(map[int][2]int64, len(t.users))
	for id, pair := range t.users {
		values := [2]int64{pair[0].Load(), pair[1].Load()}
		if values != [2]int64{} {
			result[id] = values
		}
	}
	return result
}
