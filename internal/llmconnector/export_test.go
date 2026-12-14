package llmconnector

import "time"

// SetClock replaces the client's clock in tests.
func (client *Client) SetClock(now func() time.Time) { client.now = now }
