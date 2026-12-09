package panel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

func (r UsersResponse) all() []User {
	for i := range r.SharedUsers {
		r.SharedUsers[i].Shared = true
	}
	return append(append(r.Users, r.SharedUsers...), r.DeviceUsers...)
}

func (c *Client) ReserveBandwidth(ctx context.Context, userID int, download bool) (int, time.Duration, error) {
	payload := map[string]interface{}{"user_id": userID, "download": download}
	c.injectAuth(payload)
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/v2/server/bandwidth", bytes.NewReader(body))
	if err != nil {
		return 0, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, 0, err
	}
	defer drainAndClose(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return 0, 0, fmt.Errorf("bandwidth coordinator returned %d", resp.StatusCode)
	}
	var grant struct {
		Bytes  int
		WaitUS *int64 `json:"wait_us"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&grant); err != nil {
		return 0, 0, err
	}
	if grant.Bytes <= 0 || grant.Bytes > 32<<20 || grant.WaitUS == nil || *grant.WaitUS < 0 || *grant.WaitUS > int64(time.Hour/time.Microsecond) {
		return 0, 0, errors.New("invalid bandwidth grant")
	}
	return grant.Bytes, time.Duration(*grant.WaitUS) * time.Microsecond, nil
}
