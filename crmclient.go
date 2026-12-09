// crmclient.go
package crmclient

import (
	"net/http"
	"time"
)

var defaultBaseURL = "https://apicrm.vatansoft.net"

const defaultTimeout = 15 * time.Second

type Client struct {
	BaseURL    string
	ProjectKey string
	TicketKey  string
	httpClient *http.Client
}

func New(projectKey string) *Client {
	return &Client{
		ProjectKey: projectKey,
		httpClient: &http.Client{Timeout: defaultTimeout},
		BaseURL:    defaultBaseURL,
	}
}
