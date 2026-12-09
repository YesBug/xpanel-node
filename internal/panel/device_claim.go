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

func (c *Client) DeviceClaim(ctx context.Context, action, owner string, uid int, ip, id string) (bool, error) {
	m := map[string]interface{}{"action": action, "owner": owner}
	if action != "start" {
		m["user_id"] = uid
		m["ip"] = ip
		m["claim_id"] = id
	}
	c.injectAuth(m)
	b, err := json.Marshal(m)
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/v2/server/device-claim", bytes.NewReader(b))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false, err
	}
	defer drainAndClose(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("device claim request returned %d", resp.StatusCode)
	}
	var result struct {
		Granted *bool `json:"granted"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return false, err
	}
	if result.Granted == nil {
		return false, errors.New("invalid device claim response")
	}
	return *result.Granted, nil
}
