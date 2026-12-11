package crmclient

import "fmt"

// CreateHistory adds an entry to the customer's CRM history. It is sent once: a resent entry
// would be written twice, so retrying is up to the caller.
func (c *Client) CreateHistory(payload HistoryPayload, projectKey string) error {
	url := fmt.Sprintf("%s/api/v1/customer/history/callback", c.BaseURL)
	return c.sendJSON(url, payload, projectKey)
}
