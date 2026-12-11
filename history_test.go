package crmclient

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Golden output of json.Marshal on v0.5.0's TransactionPayload: a payload without ActionTakenBy must not change.
const goldenTransactionV050 = `{"customer_id":"42","amount":10.5,"transaction_id_in_project":"t-1","note":"n","currency":"TRY"}`

func TestTransactionPayloadMatchesV050(t *testing.T) {
	p := TransactionPayload{CustomerID: "42", Amount: 10.5, TransactionIdInProject: "t-1", Note: "n", Currency: "TRY"}
	got, _ := json.Marshal(p)
	if string(got) != goldenTransactionV050 {
		t.Fatalf("\n got: %s\nwant: %s", got, goldenTransactionV050)
	}
	p.ActionTakenBy = 52
	got, _ = json.Marshal(p)
	want := goldenTransactionV050[:len(goldenTransactionV050)-1] + `,"action_taken_by":52}`
	if string(got) != want {
		t.Fatalf("\n got: %s\nwant: %s", got, want)
	}
}

func TestCreateHistory(t *testing.T) {
	var path, key, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		path, key, body = r.Method+" "+r.URL.Path, r.Header.Get("ProjectSecretKey"), string(b)
	}))
	t.Cleanup(srv.Close)
	c := New("default-key")
	c.BaseURL = srv.URL

	cases := map[string]struct {
		payload HistoryPayload
		key     string
		want    string
		wantKey string
	}{
		"operator": {HistoryPayload{CustomerID: "42", Action: HistoryImpersonated, Note: "giriş", ActionTakenBy: 52}, "project-key",
			`{"customer_id":"42","action":21,"note":"giriş","action_taken_by":52}`, "project-key"},
		"no operator, client key": {HistoryPayload{CustomerID: "42", Note: "n"}, "",
			`{"customer_id":"42","action":0,"note":"n"}`, "default-key"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if err := c.CreateHistory(tc.payload, tc.key); err != nil {
				t.Fatal(err)
			}
			if path != "POST /api/v1/customer/history/callback" {
				t.Fatalf("path = %q", path)
			}
			if key != tc.wantKey {
				t.Fatalf("ProjectSecretKey = %q, want %q", key, tc.wantKey)
			}
			if body != tc.want {
				t.Fatalf("\n got: %s\nwant: %s", body, tc.want)
			}
		})
	}
}
