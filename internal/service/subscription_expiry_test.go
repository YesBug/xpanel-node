package service

import (
	"context"
	"testing"
	"time"

	"github.com/cedar2025/xboard-node/internal/controlplane"
	"github.com/cedar2025/xboard-node/internal/model"
)

func TestNaturalExpiryAndRenewal(t *testing.T) {
	k := &fakeKernel{running: true}
	s := newTestService(k)
	now := time.Now().UnixMilli()
	users := []model.UserSpec{{ID: 1, UUID: "finite", ExpiresAtMs: now + 10_000}, {ID: 2, UUID: "lifetime"}}
	ctx := context.Background()
	s.handleWSEvent(ctx, controlplane.Event{Type: controlplane.EventSyncUsers, Users: users})
	renewed := append([]model.UserSpec(nil), users...)
	renewed[0].ExpiresAtMs += 10_000
	s.applyPullResult(ctx, pullResult{users: renewed, userHash: computeUserHash(renewed)})
	s.expireLocalUsers(ctx, users[0].ExpiresAtMs)
	if len(s.lastUsers) != 2 || s.nextUserExpiryMs != renewed[0].ExpiresAtMs {
		t.Fatal("renewal did not replace the old expiry")
	}
	s.expireLocalUsers(ctx, renewed[0].ExpiresAtMs)
	if len(s.lastUsers) != 1 || s.lastUsers[0].ID != 2 || s.nextUserExpiryMs != 0 {
		t.Fatal("wrong users at expiry")
	}
	renewed[0].ExpiresAtMs = now - 1
	s.handleWSEvent(ctx, controlplane.Event{Type: controlplane.EventSyncUsers, Users: renewed})
	s.applyUserDelta(ctx, "add", renewed[:1])
	s.applyPullResult(ctx, pullResult{users: renewed, userHash: computeUserHash(renewed)})
	if len(s.lastUsers) != 1 || s.lastUsers[0].ID != 2 || len(renewed) != 2 || renewed[0].ID != 1 {
		t.Fatal("stale users reactivated or source mutated")
	}
}
