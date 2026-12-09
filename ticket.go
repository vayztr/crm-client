package crmclient

import "fmt"

// CreateTicket sends payload.TicketKey, or c.TicketKey if that is empty, as the TicketKey header
// (the CRM ticket type) for this call only. Unlike v0.4.x it does not write c.TicketKey, so a key
// no longer sticks to later calls.
func (c *Client) CreateTicket(payload TicketPayload, projectKey string) error {
	key := payload.TicketKey
	if key == "" {
		key = c.TicketKey
	}
	return c.CreateTicketWithKey(payload, projectKey, key)
}

// CreateTicketWithKey is CreateTicket with ticketKey as the TicketKey header, whatever
// payload.TicketKey and c.TicketKey hold. An empty ticketKey sends no header.
func (c *Client) CreateTicketWithKey(payload TicketPayload, projectKey, ticketKey string) error {
	url := fmt.Sprintf("%s/api/v1/ticket/callback", c.BaseURL)
	call, err := c.jsonCall(url, payload, projectKey, ticketKey)
	if err != nil {
		return err
	}
	return call()
}
