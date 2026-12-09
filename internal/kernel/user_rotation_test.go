package kernel

import (
	"testing"

	"github.com/cedar2025/xboard-node/internal/model"
)

func TestUserDiffReplacesCredentialsOnSameAccount(t *testing.T) {
	before := []model.UserSpec{{ID: 7, UUID: "previous"}, {ID: 8, UUID: "other"}}
	after := []model.UserSpec{{ID: 7, UUID: "current"}, {ID: 8, UUID: "other", SpeedLimit: 8}}
	added, removed := UserDiff(before, after)
	if len(removed) != 1 || removed[0] != before[0] || len(added) != 1 || added[0] != after[0] {
		t.Fatalf("expected a removal and addition for account 7, got %d removed and %d added", len(removed), len(added))
	}
}
