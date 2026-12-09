package crmclient

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lib/pq"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// captureLog sends the standard logger's output to a buffer for one test.
func captureLog(t *testing.T) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	log.SetOutput(buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return buf
}

func TestSendCallbackLogsRejection(t *testing.T) {
	fastRetry(t)
	var requests int
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests++
		mu.Unlock()
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, strings.Repeat("ş", 500))
	}))
	t.Cleanup(srv.Close)
	logs := captureLog(t)

	New("secret-key").sendCallback(map[string]interface{}{"id_in_project": "1"}, srv.URL+"/cb", "secret-key")

	out := logs.String()
	want := "Callback reddedildi: durum 400, cevap: " + strings.Repeat("ş", 200) + "\n"
	if !strings.HasSuffix(out, want) {
		t.Fatalf("log = %q, want suffix %q", out, want)
	}
	if strings.Contains(out, "secret-key") {
		t.Fatal("log contains the project key")
	}
	mu.Lock()
	defer mu.Unlock()
	if requests != 1 {
		t.Fatalf("requests = %d, want 1 (400 is not retried)", requests)
	}
}

func TestSendCallbackRetries(t *testing.T) {
	fastRetry(t)
	c, reqs := fakeCRM(t, 500, 200)
	logs := captureLog(t)

	c.sendCallback(map[string]interface{}{"id_in_project": "1"}, c.BaseURL+"/cb", "listener-key")

	got := reqs()
	if len(got) != 2 {
		t.Fatalf("requests = %d, want 2", len(got))
	}
	if got[1].secret != "listener-key" || got[1].body != `{"id_in_project":"1"}` {
		t.Fatalf("retried request = %+v", got[1])
	}
	if out := logs.String(); out != "" {
		t.Fatalf("unexpected log: %q", out)
	}
}

func TestSendCallbackUsesClientTimeout(t *testing.T) {
	fastRetry(t)
	c, reqs := fakeCRM(t, 0)
	c.httpClient.Timeout = 50 * time.Millisecond
	logs := captureLog(t)

	c.sendCallback(map[string]interface{}{"id_in_project": "1"}, c.BaseURL+"/cb", "secret-key")

	out := logs.String()
	if !strings.Contains(out, "Callback isteği başarısız") || !strings.Contains(out, "Client.Timeout exceeded") {
		t.Fatalf("log = %q, want a timeout failure", out)
	}
	if strings.Contains(out, "secret-key") {
		t.Fatal("log contains the project key")
	}
	if n := len(reqs()); n != 3 {
		t.Fatalf("requests = %d, want 3 (timeouts are retried)", n)
	}
}

// specialFields returns the special_fields of a callback body as field → value.
func specialFields(t *testing.T, body string) (map[string]any, map[string]string) {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	fields := map[string]string{}
	list, _ := got["special_fields"].([]any)
	for _, f := range list {
		m := f.(map[string]any)
		fields[m["field"].(string)] = m["value"].(string)
	}
	return got, fields
}

func TestHandleDynamicNotifyNumbers(t *testing.T) {
	c, reqs := fakeCRM(t, 200)
	var extra map[string]interface{} // decoded like StartDatabaseListener does: numbers are float64
	payload := `{"table":"users","id":1234567,"credit":1500000,"price":12.5,"rate":0.00001,` +
		`"max_exact":9007199254740991,"rounded":9007199254740993,"neg_rounded":-9007199254740993}`
	if err := json.Unmarshal([]byte(payload), &extra); err != nil {
		t.Fatal(err)
	}
	tableData := TableData{"users": {
		"id":          "id_in_project",
		"credit":      "special_fields.sms_credit",
		"price":       "special_fields.price",
		"rate":        "special_fields.rate",
		"max_exact":   "special_fields.max_exact",
		"rounded":     "special_fields.rounded",
		"neg_rounded": "special_fields.neg_rounded",
	}}

	c.handleDynamicNotify(extra, tableData, c.BaseURL+"/cb", "k")

	got := reqs()
	if len(got) != 1 {
		t.Fatalf("requests = %d, want 1", len(got))
	}
	body, fields := specialFields(t, got[0].body)
	if body["id_in_project"] != "1234567" {
		t.Fatalf("id_in_project = %v, want 1234567", body["id_in_project"])
	}
	want := map[string]string{
		"sms_credit": "1500000", "price": "12.5", "rate": "0.00001",
		"max_exact": "9007199254740991",
		// Already rounded by json.Unmarshal: keep the v0.4.3 form, which matches no record,
		// instead of 9007199254740992, which could be another record's ID.
		"rounded":     "9.007199254740992e+15",
		"neg_rounded": "-9.007199254740992e+15",
	}
	if !reflect.DeepEqual(fields, want) {
		t.Fatalf("special_fields = %v, want %v", fields, want)
	}
}

// Runs only with CRMCLIENT_TEST_PG_DSN: real trigger → NOTIFY → StartDatabaseListener → callback.
func TestStartDatabaseListenerEndToEnd(t *testing.T) {
	dsn := os.Getenv("CRMCLIENT_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("CRMCLIENT_TEST_PG_DSN verilmedi")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	table := fmt.Sprintf("crmclient_e2e_%d", time.Now().UnixNano())
	if err := db.Exec(fmt.Sprintf("CREATE TABLE %s (id bigint PRIMARY KEY, name text, credit bigint)", table)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Exec(fmt.Sprintf("DROP TABLE IF EXISTS %s; DROP FUNCTION IF EXISTS notify_%s_change();", table, table))
	})

	tableData := TableData{table: {"id": "id_in_project", "name": "name", "credit": "special_fields.sms_credit"}}
	c, reqs := fakeCRM(t, 200)
	c.ProjectKey = "default-key"
	var conditionCalls atomic.Int32
	if err := c.SetupTriggersFromTableData(db, tableData); err != nil {
		t.Fatal(err)
	}
	c.StartDatabaseListener(tableData, dsn, "/api/v1/customer/callback", func(extra map[string]interface{}) string {
		conditionCalls.Add(1)
		return "tenant-key"
	})

	if err := db.Exec(fmt.Sprintf("INSERT INTO %s VALUES (1234567, 'Okul', 1500000)", table)).Error; err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for len(reqs()) == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	got := reqs()
	if len(got) != 1 {
		t.Fatalf("requests = %d, want 1", len(got))
	}
	body, fields := specialFields(t, got[0].body)
	if body["id_in_project"] != "1234567" || body["name"] != "Okul" || fields["sms_credit"] != "1500000" {
		t.Fatalf("body = %s", got[0].body)
	}
	if got[0].secret != "tenant-key" {
		t.Fatalf("ProjectSecretKey = %q, want the keyCondition key", got[0].secret)
	}
	if n := conditionCalls.Load(); n != 1 {
		t.Fatalf("keyCondition calls = %d, want 1", n)
	}
	if c.ProjectKey != "default-key" {
		t.Fatalf("c.ProjectKey = %q, the listener must not change it", c.ProjectKey)
	}
}

func TestNotifyLoop(t *testing.T) {
	logs := captureLog(t)
	ch := make(chan *pq.Notification, 10)
	ch <- &pq.Notification{Channel: "schools", Extra: `{"table":"schools","id":1}`}
	ch <- &pq.Notification{Channel: "schools", Extra: `not json`}
	ch <- &pq.Notification{Channel: "schools", Extra: `null`}
	ch <- &pq.Notification{Channel: "schools", Extra: `{"id":2} trailing`}
	ch <- nil
	ch <- &pq.Notification{Channel: "users", Extra: `{"id":12345678901234567890}`}
	close(ch)

	type call struct {
		channel string
		payload map[string]any
	}
	var calls []call
	notifyLoop(ch, func(channel string, payload map[string]any) {
		calls = append(calls, call{channel, payload})
	})

	want := []call{
		{"schools", map[string]any{"table": "schools", "id": json.Number("1")}},
		{"users", map[string]any{"id": json.Number("12345678901234567890")}},
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %#v, want %#v", calls, want)
	}
	out := logs.String()
	if n := strings.Count(out, "Bozuk bildirim atlandı (kanal schools)"); n != 3 {
		t.Fatalf("malformed log lines = %d, want 3\n%s", n, out)
	}
	if !strings.Contains(out, "Dinleyici yeniden bağlandı, aradaki bildirimler kaybolmuş olabilir") {
		t.Fatalf("reconnect not logged\n%s", out)
	}
}

// pqListeners counts the running pq.Listener goroutines in this process.
func pqListeners() int {
	buf := make([]byte, 1<<20)
	n := runtime.Stack(buf, true)
	return strings.Count(string(buf[:n]), "(*Listener).listenerMain")
}

func TestStartNotifyListenerUnreachableDB(t *testing.T) {
	logs := captureLog(t)
	listenersBefore := pqListeners()
	noop := func(string, map[string]any) {}
	dsns := []string{
		"postgres://u:S3CRET@127.0.0.1:1/db?sslmode=disable&connect_timeout=2",
		"postgres://u:S3CRET@127.0.0.1:badport/db", // malformed: pq's parse error would include the password
	}
	for _, dsn := range dsns {
		start := time.Now()
		err := New("k").StartNotifyListener(dsn, []string{"schools_changes"}, noop)
		if err == nil {
			t.Fatalf("want error for unreachable DB %q", dsn)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Fatalf("took %v, want fast failure", d)
		}
		if strings.Contains(err.Error(), "S3CRET") {
			t.Fatalf("error contains the DB password: %v", err)
		}
	}
	if strings.Contains(logs.String(), "S3CRET") {
		t.Fatalf("log contains the DB password:\n%s", logs.String())
	}
	// A pq.Listener left running after the error would connect once the DB is back and leak that connection.
	if n := pqListeners() - listenersBefore; n != 0 {
		t.Fatalf("%d pq.Listener goroutine(s) left running after the error", n)
	}
}

func TestStartNotifyListenerNilHandle(t *testing.T) {
	listenersBefore := pqListeners()
	// The DSN is unreachable: the nil check must come first, before any DB work.
	err := New("k").StartNotifyListener("postgres://u:p@127.0.0.1:1/db?sslmode=disable", []string{"x"}, nil)
	if err == nil || err.Error() != "handle nil olamaz" {
		t.Fatalf("err = %v, want the nil handle error", err)
	}
	if n := pqListeners() - listenersBefore; n != 0 {
		t.Fatalf("%d pq.Listener goroutine(s) started", n)
	}
}

// Runs only with CRMCLIENT_TEST_PG_DSN: a LISTEN the server rejects must fail, not hang.
func TestStartNotifyListenerRejectedListen(t *testing.T) {
	dsn := os.Getenv("CRMCLIENT_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("CRMCLIENT_TEST_PG_DSN verilmedi")
	}
	listenersBefore := pqListeners()
	done := make(chan error, 1)
	go func() {
		// Postgres rejects "" as a zero-length identifier. It must be the first channel: pq
		// returns LISTEN errors once connected, but loops forever on one sent while connecting.
		done <- New("k").StartNotifyListener(dsn, []string{""}, func(string, map[string]any) {})
	}()
	select {
	case err := <-done:
		if err == nil || !strings.HasPrefix(err.Error(), `listen "": `) {
			t.Fatalf("err = %v, want a listen error for the empty channel", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("StartNotifyListener hung on a rejected LISTEN")
	}
	if n := pqListeners() - listenersBefore; n != 0 {
		t.Fatalf("%d pq.Listener goroutine(s) left running after the error", n)
	}
}

// Runs only when CRMCLIENT_TEST_PG_DSN points at a Postgres the test may NOTIFY on.
func TestStartNotifyListenerEndToEnd(t *testing.T) {
	dsn := os.Getenv("CRMCLIENT_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("CRMCLIENT_TEST_PG_DSN verilmedi")
	}
	db, err := sql.Open("postgres", dsn) // lib/pq driver
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	channel := fmt.Sprintf("crmclient_test_%d", time.Now().UnixNano())
	type call struct {
		channel string
		payload map[string]any
	}
	got := make(chan call, 10)
	err = New("k").StartNotifyListener(dsn, []string{channel}, func(ch string, p map[string]any) {
		got <- call{ch, p}
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, payload := range []string{`{"id":1,"name":"Okul"}`, `bozuk`, `{"id":12345678901234567890}`} {
		if _, err := db.Exec("SELECT pg_notify($1, $2)", channel, payload); err != nil {
			t.Fatal(err)
		}
	}

	want := []call{
		{channel, map[string]any{"id": json.Number("1"), "name": "Okul"}},
		{channel, map[string]any{"id": json.Number("12345678901234567890")}},
	}
	for i, w := range want {
		select {
		case c := <-got:
			if !reflect.DeepEqual(c, w) {
				t.Fatalf("notification %d = %#v, want %#v", i, c, w)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("notification %d did not arrive", i)
		}
	}
	select {
	case c := <-got:
		t.Fatalf("unexpected notification %#v", c)
	case <-time.After(300 * time.Millisecond):
	}
}
