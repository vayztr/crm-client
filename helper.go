package crmclient

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// StatusError is returned when the CRM answers with a non-2xx status.
// Its message keeps the pre-v0.5.0 format; callers match on its prefix.
type StatusError struct {
	StatusCode int
	Body       string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("unexpected response code: %d, message: %s", e.StatusCode, e.Body)
}

// IsNotFound reports whether err is, or wraps, a 404 StatusError.
func IsNotFound(err error) bool {
	var se *StatusError
	return errors.As(err, &se) && se.StatusCode == http.StatusNotFound
}

// retryDelays are the waits between attempts (3 attempts in total).
var retryDelays = []time.Duration{time.Second, 3 * time.Second}

// withRetry repeats call on network errors, timeouts, 5xx and 429.
// Use it only for calls that are safe to repeat: a retried create can duplicate a record.
func withRetry(call func() error) error {
	err := call()
	for _, d := range retryDelays {
		if !retryable(err) {
			break
		}
		time.Sleep(d)
		err = call()
	}
	return err
}

func retryable(err error) bool {
	var se *StatusError
	if errors.As(err, &se) {
		return se.StatusCode >= 500 || se.StatusCode == http.StatusTooManyRequests
	}
	return err != nil
}

func (c *Client) sendJSON(url string, body any, projectKey string, methodOverride ...string) error {
	call, err := c.jsonCall(url, body, projectKey, c.TicketKey, methodOverride...)
	if err != nil {
		return err
	}
	return call()
}

// sendJSONWithRetry is sendJSON with retries; only for idempotent calls.
func (c *Client) sendJSONWithRetry(url string, body any, projectKey string, methodOverride ...string) error {
	call, err := c.jsonCall(url, body, projectKey, c.TicketKey, methodOverride...)
	if err != nil {
		return err
	}
	return withRetry(call)
}

// jsonCall returns a func so withRetry can resend the same prepared request.
// A body that cannot be encoded (e.g. a NaN amount) is an error; sending it would post an empty body.
func (c *Client) jsonCall(url string, body any, projectKey, ticketKey string, methodOverride ...string) (func() error, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	method := http.MethodPost
	if len(methodOverride) > 0 {
		method = methodOverride[0]
	}

	header := http.Header{}
	header.Set("Content-Type", "application/json")

	header.Set("ProjectSecretKey", c.ProjectKey)
	if projectKey != "" {
		header.Set("ProjectSecretKey", projectKey)
	}

	if ticketKey != "" {
		header.Set("TicketKey", ticketKey)
	}

	return func() error { return c.do(method, url, data, header) }, nil
}

// do sends one request, building it anew so a retry resends the full body.
// A non-2xx answer becomes *StatusError.
func (c *Client) do(method, url string, data []byte, header http.Header) error {
	req, err := http.NewRequest(method, url, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header = header

	hc := c.httpClient
	if hc == nil {
		// A Client built as a struct literal instead of with New has no httpClient.
		hc = &http.Client{Timeout: defaultTimeout}
	}

	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)

	if resp.StatusCode >= 300 {
		return &StatusError{StatusCode: resp.StatusCode, Body: string(respBody)}
	}

	return nil
}
