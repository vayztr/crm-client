package crmclient

import (
	"fmt"
	"net/http"
)

// UpsertCustomer retries network errors, timeouts, 5xx and 429 (3 attempts), so while the
// CRM is down a call can take up to ~49s. Keep it off paths a user waits on.
func (c *Client) UpsertCustomer(payload CustomerPayload, projectKey string) error {
	url := fmt.Sprintf("%s/api/v1/customer/callback", c.BaseURL)
	return c.sendJSONWithRetry(url, payload, projectKey)
}

// DeleteCustomer retries like UpsertCustomer and can take up to ~49s as well.
func (c *Client) DeleteCustomer(payload CustomerDeletePayload, projectKey string) error {
	url := fmt.Sprintf("%s/api/v1/customer/callback", c.BaseURL)
	return c.sendJSONWithRetry(url, payload, projectKey, http.MethodDelete)
}
