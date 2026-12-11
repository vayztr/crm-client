package crmclient

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// fastRetry shortens the waits between retries for one test.
func fastRetry(t *testing.T) {
	t.Helper()
	old := retryDelays
	retryDelays = []time.Duration{time.Millisecond, time.Millisecond}
	t.Cleanup(func() { retryDelays = old })
}

type recorded struct {
	method, body, secret, ticketKey, contentType string
}

// fakeCRM answers the n-th request with statuses[n] (the last one repeats) and the
// status text as body. Status 0 means: hang until the client gives up.
func fakeCRM(t *testing.T, statuses ...int) (*Client, func() []recorded) {
	t.Helper()
	var mu sync.Mutex
	var reqs []recorded
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		reqs = append(reqs, recorded{r.Method, string(b), r.Header.Get("ProjectSecretKey"), r.Header.Get("TicketKey"), r.Header.Get("Content-Type")})
		i := len(reqs) - 1
		mu.Unlock()
		if i >= len(statuses) {
			i = len(statuses) - 1
		}
		if statuses[i] == 0 {
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
			return
		}
		w.WriteHeader(statuses[i])
		fmt.Fprint(w, http.StatusText(statuses[i]))
	}))
	t.Cleanup(srv.Close)

	c := New("secret-key")
	c.BaseURL = srv.URL
	return c, func() []recorded {
		mu.Lock()
		defer mu.Unlock()
		return append([]recorded(nil), reqs...)
	}
}

func TestNewSetsTimeout(t *testing.T) {
	if got := New("k").httpClient.Timeout; got != 15*time.Second {
		t.Fatalf("timeout = %v, want 15s", got)
	}
}

func TestTimeoutStopsHangingCall(t *testing.T) {
	c, reqs := fakeCRM(t, 0)
	c.httpClient.Timeout = 50 * time.Millisecond

	start := time.Now()
	err := c.SendTransaction(TransactionPayload{CustomerID: "42"}, "")

	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() {
		t.Fatalf("want timeout error, got %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("call took %v, timeout did not apply", d)
	}
	if n := len(reqs()); n != 1 {
		t.Fatalf("requests = %d, want 1", n)
	}
}

func TestDefaultRetryDelays(t *testing.T) {
	want := []time.Duration{time.Second, 3 * time.Second}
	if !reflect.DeepEqual(retryDelays, want) {
		t.Fatalf("retryDelays = %v, want %v", retryDelays, want)
	}
}

func TestUpsertCustomerRetry(t *testing.T) {
	fastRetry(t)
	cases := []struct {
		name       string
		statuses   []int
		wantStatus int // 0: success
		wantReqs   int
	}{
		{"500 then 200 is retried", []int{500, 200}, 0, 2},
		{"429 then 200 is retried", []int{429, 200}, 0, 2},
		{"400 is not retried", []int{400, 200}, 400, 1},
		{"at most 3 attempts", []int{500, 502, 503, 200}, 503, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, reqs := fakeCRM(t, tc.statuses...)
			err := c.UpsertCustomer(CustomerPayload{IDInProject: "42", Name: "Ayşe"}, "")

			if tc.wantStatus == 0 && err != nil {
				t.Fatalf("want success, got %v", err)
			}
			var se *StatusError
			if tc.wantStatus != 0 && (!errors.As(err, &se) || se.StatusCode != tc.wantStatus) {
				t.Fatalf("want StatusError %d, got %v", tc.wantStatus, err)
			}
			got := reqs()
			if len(got) != tc.wantReqs {
				t.Fatalf("requests = %d, want %d", len(got), tc.wantReqs)
			}
			for i, r := range got {
				if r != got[0] || r.body == "" || r.secret != "secret-key" {
					t.Fatalf("request %d = %+v, want same as first %+v", i, r, got[0])
				}
			}
		})
	}
}

func TestUpsertCustomerRetriesTimeout(t *testing.T) {
	fastRetry(t)
	c, reqs := fakeCRM(t, 0)
	c.httpClient.Timeout = 50 * time.Millisecond

	var ne net.Error
	if err := c.UpsertCustomer(CustomerPayload{IDInProject: "42"}, ""); !errors.As(err, &ne) || !ne.Timeout() {
		t.Fatalf("want timeout error, got %v", err)
	}
	if n := len(reqs()); n != 3 {
		t.Fatalf("requests = %d, want 3", n)
	}
}

func TestDeleteCustomerRetry(t *testing.T) {
	fastRetry(t)
	c, reqs := fakeCRM(t, 503, 200)

	if err := c.DeleteCustomer(CustomerDeletePayload{IDInProject: "42"}, ""); err != nil {
		t.Fatalf("want success, got %v", err)
	}
	got := reqs()
	if len(got) != 2 {
		t.Fatalf("requests = %d, want 2", len(got))
	}
	for _, r := range got {
		if r.method != http.MethodDelete || r.body != `{"id_in_project":"42"}` {
			t.Fatalf("request = %+v", r)
		}
	}
}

func TestNotFound(t *testing.T) {
	fastRetry(t)
	c, reqs := fakeCRM(t, 404)

	err := c.DeleteCustomer(CustomerDeletePayload{IDInProject: "42"}, "")

	if !IsNotFound(err) {
		t.Fatalf("IsNotFound(%v) = false", err)
	}
	if want := "unexpected response code: 404, message: Not Found"; err.Error() != want {
		t.Fatalf("message = %q, want %q", err.Error(), want)
	}
	if !IsNotFound(fmt.Errorf("wrapped: %w", err)) {
		t.Fatal("IsNotFound on wrapped error = false")
	}
	if IsNotFound(nil) || IsNotFound(&StatusError{StatusCode: 500}) {
		t.Fatal("IsNotFound true for nil or 500")
	}
	if n := len(reqs()); n != 1 {
		t.Fatalf("requests = %d, want 1 (404 is not retried)", n)
	}
}

func TestNonIdempotentCallsAreNotRetried(t *testing.T) {
	fastRetry(t)
	calls := map[string]func(c *Client) error{
		"SendTransaction":  func(c *Client) error { return c.SendTransaction(TransactionPayload{CustomerID: "42", Amount: 10}, "") },
		"CreateHistory":    func(c *Client) error { return c.CreateHistory(HistoryPayload{CustomerID: "42", Note: "n"}, "") },
		"CreateTicket":     func(c *Client) error { return c.CreateTicket(TicketPayload{CustomerIDInProject: "42"}, "") },
		"UpsertSenderName": func(c *Client) error { return c.UpsertSenderName(SenderNamePayload{SenderName: "OKUL"}, "") },
		"UpsertSmsCancel":  func(c *Client) error { return c.UpsertSmsCancel(SmsCancelPayload{CustomerID: "42"}, "") },
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			c, reqs := fakeCRM(t, 500, 200)
			var se *StatusError
			if err := call(c); !errors.As(err, &se) || se.StatusCode != 500 {
				t.Fatalf("want StatusError 500, got %v", err)
			}
			if n := len(reqs()); n != 1 {
				t.Fatalf("requests = %d, want 1", n)
			}
		})
	}
}

func TestUnencodableBodyIsNotSent(t *testing.T) {
	c, reqs := fakeCRM(t, 200)
	cases := map[string]func() error{
		"SendTransaction NaN": func() error {
			return c.SendTransaction(TransactionPayload{CustomerID: "42", Amount: math.NaN()}, "")
		},
		"SendTransaction func in special_fields": func() error {
			return c.SendTransaction(TransactionPayload{CustomerID: "42", SpecialFields: map[string]interface{}{"f": func() {}}}, "")
		},
		// No public retried call has a body that can fail to encode, so test the helper itself.
		"sendJSONWithRetry": func() error {
			return c.sendJSONWithRetry(c.BaseURL+"/x", map[string]any{"v": math.Inf(1)}, "")
		},
	}
	for name, call := range cases {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			err := call()
			var ve *json.UnsupportedValueError
			var te *json.UnsupportedTypeError
			if !errors.As(err, &ve) && !errors.As(err, &te) {
				t.Fatalf("want a json encode error, got %v", err)
			}
			if d := time.Since(start); d > 500*time.Millisecond {
				t.Fatalf("took %v: an encode error must not be retried", d)
			}
		})
	}
	if n := len(reqs()); n != 0 {
		t.Fatalf("requests = %d, want 0", n)
	}
}

func TestStructLiteralClient(t *testing.T) {
	srv, reqs := fakeCRM(t, 200)
	c := &Client{BaseURL: srv.BaseURL, ProjectKey: "literal-key"} // no New: httpClient is nil

	if err := c.UpsertCustomer(CustomerPayload{IDInProject: "42"}, ""); err != nil {
		t.Fatal(err)
	}
	c.sendCallback(map[string]interface{}{"id_in_project": "42"}, c.BaseURL+"/cb", "literal-key")

	got := reqs()
	if len(got) != 2 || got[0].secret != "literal-key" || got[1].secret != "literal-key" {
		t.Fatalf("requests = %+v", got)
	}
}

func TestHeadersUnchanged(t *testing.T) {
	c, reqs := fakeCRM(t, 200)

	if err := c.UpsertCustomer(CustomerPayload{}, "override-key"); err != nil {
		t.Fatal(err)
	}
	if err := c.CreateTicket(TicketPayload{TicketKey: "tk"}, ""); err != nil {
		t.Fatal(err)
	}

	got := reqs()
	if got[0].secret != "override-key" || got[0].ticketKey != "" || got[0].contentType != "application/json" || got[0].method != http.MethodPost {
		t.Fatalf("UpsertCustomer request = %+v", got[0])
	}
	if got[1].secret != "secret-key" || got[1].ticketKey != "tk" {
		t.Fatalf("CreateTicket request = %+v", got[1])
	}
}

// CreateTicket keeps its v0.4.3 signature, so interfaces and mocks written against it still compile.
var _ interface {
	CreateTicket(TicketPayload, string) error
} = (*Client)(nil)

func TestCreateTicketKey(t *testing.T) {
	create := func(c *Client, p TicketPayload) error { return c.CreateTicket(p, "") }
	withKey := func(key string) func(*Client, TicketPayload) error {
		return func(c *Client, p TicketPayload) error { return c.CreateTicketWithKey(p, "", key) }
	}
	cases := []struct {
		name       string
		clientKey  string
		payloadKey string
		call       func(*Client, TicketPayload) error
		want       string
	}{
		{"client default", "genel", "", create, "genel"},
		{"payload key overrides default (v0.4.x callers)", "genel", "eski", create, "eski"},
		{"nothing set", "", "", create, ""},
		{"WithKey overrides default", "genel", "", withKey("odeme"), "odeme"},
		{"WithKey overrides payload key", "genel", "eski", withKey("yeni"), "yeni"},
		{"WithKey empty sends no key", "genel", "eski", withKey(""), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, reqs := fakeCRM(t, 200)
			c.TicketKey = tc.clientKey

			if err := tc.call(c, TicketPayload{Title: "t", TicketKey: tc.payloadKey}); err != nil {
				t.Fatal(err)
			}
			// The key must not stick: later calls carry only the client default.
			if err := c.CreateTicket(TicketPayload{Title: "t2"}, ""); err != nil {
				t.Fatal(err)
			}
			if err := c.UpsertCustomer(CustomerPayload{IDInProject: "42"}, ""); err != nil {
				t.Fatal(err)
			}

			got := reqs()
			if got[0].ticketKey != tc.want {
				t.Fatalf("TicketKey = %q, want %q", got[0].ticketKey, tc.want)
			}
			if got[1].ticketKey != tc.clientKey || got[2].ticketKey != tc.clientKey {
				t.Fatalf("later calls sent %q and %q, want the client default %q", got[1].ticketKey, got[2].ticketKey, tc.clientKey)
			}
			if c.TicketKey != tc.clientKey {
				t.Fatalf("c.TicketKey = %q, CreateTicket must not change it", c.TicketKey)
			}
		})
	}
}

func TestCreateTicketConcurrentKeys(t *testing.T) {
	c, reqs := fakeCRM(t, 200)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(key string) {
			defer wg.Done()
			if err := c.CreateTicket(TicketPayload{Title: key, TicketKey: key}, ""); err != nil {
				t.Error(err)
			}
		}(fmt.Sprintf("key-%d", i))
	}
	wg.Wait()

	got := reqs()
	if len(got) != 20 {
		t.Fatalf("requests = %d, want 20", len(got))
	}
	for _, r := range got {
		if !strings.Contains(r.body, `"title":"`+r.ticketKey+`"`) {
			t.Fatalf("ticket %s was sent with TicketKey %q", r.body, r.ticketKey)
		}
	}
}
