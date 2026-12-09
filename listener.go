package crmclient

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
	"gorm.io/gorm"
)

// Postgres drops NOTIFYs sent while a listener is disconnected, so reconnect quickly;
// the cap keeps a long outage to one reconnect error log line every 5s.
const (
	minReconnectInterval = time.Second
	maxReconnectInterval = 5 * time.Second
)

// StartDatabaseListener posts each table change to c.BaseURL+crmURL. Callbacks are retried
// like UpsertCustomer, so the endpoint must be safe to repeat, and while the CRM is down
// each notification can hold the listener for up to ~49s.
func (c *Client) StartDatabaseListener(tableData TableData, dsn, crmURL string, keyCondition func(extra map[string]interface{}) string) {
	reportProblem := func(ev pq.ListenerEventType, err error) {
		if err != nil {
			log.Println("Listener hatası:", redactDSN(err))
		}
	}

	listener := pq.NewListener(dsn, minReconnectInterval, maxReconnectInterval, reportProblem)
	crmURL = c.BaseURL + crmURL

	for tableName := range tableData {
		if err := listener.Listen(fmt.Sprintf("%s_changes", tableName)); err != nil {
			log.Fatalf("Listen hatası (%s): %v", tableName, err)
		}
	}

	go func() {
		for {
			select {
			case n := <-listener.Notify:
				if n == nil {
					log.Println("Dinleyici yeniden bağlandı, aradaki bildirimler kaybolmuş olabilir")
				}
				if n != nil {
					var extra map[string]interface{}
					if err := json.Unmarshal([]byte(n.Extra), &extra); err != nil {
						log.Println("JSON parse hatası:", err)
						continue
					}

					key := c.ProjectKey
					if keyCondition != nil {
						key = keyCondition(extra)
						if key == "" {
							log.Println("Key condition sağlanmadı, atlanıyor.")
							continue
						}
					}

					c.handleDynamicNotify(extra, tableData, crmURL, key)
				}
			}
		}
	}()
}
func (c *Client) handleDynamicNotify(extra map[string]interface{}, tableData TableData, crmURL, secret string) {
	tableName, ok := extra["table"].(string)
	if !ok {
		log.Println("Tablo bilgisi yok")
		return
	}

	columns, tableExists := tableData[tableName]
	if !tableExists {
		log.Println("Desteklenmeyen tablo:", tableName)
		return
	}

	body := make(map[string]interface{})
	var specialFields []map[string]interface{}

	for column, targetField := range columns {
		v, exists := extra[column]
		if !exists {
			log.Printf("Kolon (%s) veride bulunamadı.", column)
			continue
		}

		tf := fmt.Sprintf("%v", targetField)

		// nil → "", sayılar → kayıpsız, diğerleri → string
		var valueStr string
		switch t := v.(type) {
		case nil:
			valueStr = ""
		case json.Number:
			valueStr = t.String()
		case float64:
			// %v would print 1234567 as 1.234567e+06. From 2^53 up json.Unmarshal has already rounded
			// the value, so keep the v0.4.3 form (9.007199254740992e+15) rather than a plausible but wrong integer.
			// shortcut: distinct integers from 2^53 up can become the same string and overwrite each other on an
			// upsert endpoint; sequential IDs never get there. If IDs stop being sequential, decode n.Extra again
			// with UseNumber for the body and keep the float64 map for keyCondition.
			if math.Abs(t) < 1<<53 {
				valueStr = strconv.FormatFloat(t, 'f', -1, 64)
			} else {
				valueStr = fmt.Sprintf("%v", t)
			}
		case bool:
			if t {
				valueStr = "true"
			} else {
				valueStr = "false"
			}
		default:
			valueStr = fmt.Sprintf("%v", t)
		}

		if strings.HasPrefix(tf, "special_fields.") {
			fieldName := strings.TrimPrefix(tf, "special_fields.")
			specialFields = append(specialFields, map[string]interface{}{
				"field": fieldName,
				"value": valueStr,
			})
		} else {
			body[tf] = valueStr
		}
	}

	if len(specialFields) > 0 {
		body["special_fields"] = specialFields
	}

	c.sendCallback(body, crmURL, secret)
}
func (c *Client) sendCallback(body map[string]interface{}, crmURL, secret string) {
	data, err := json.Marshal(body)
	if err != nil {
		log.Println("JSON marshal hatası:", err)
		return
	}

	header := http.Header{}
	header.Set("Content-Type", "application/json")
	header.Set("ProjectSecretKey", secret)

	err = withRetry(func() error { return c.do(http.MethodPost, crmURL, data, header) })
	var se *StatusError
	if errors.As(err, &se) {
		log.Printf("Callback reddedildi: durum %d, cevap: %s", se.StatusCode, truncate(se.Body, 200))
		return
	}
	if err != nil {
		log.Println("Callback isteği başarısız:", err)
	}
}

// truncate cuts s to at most n characters, counting runes so letters like "ş" stay whole.
func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// StartNotifyListener listens on the given Postgres channels and calls handle with
// each notification's JSON payload, from one goroutine, in arrival order.
// Numbers arrive as json.Number so large IDs stay exact. Malformed payloads are logged and skipped.
// It returns an error if handle is nil, or if at call time the DB cannot be reached or rejects
// a LISTEN. If the DB goes down right after that check, it waits until the DB is back.
// Later disconnects are retried in the background, and NOTIFYs sent while disconnected are lost.
func (c *Client) StartNotifyListener(dsn string, channels []string, handle func(channel string, payload map[string]any)) error {
	if handle == nil {
		return errors.New("handle nil olamaz")
	}
	if err := checkListen(dsn, channels); err != nil {
		return err
	}

	listener := pq.NewListener(dsn, minReconnectInterval, maxReconnectInterval, func(ev pq.ListenerEventType, err error) {
		if err != nil {
			log.Println("Dinleyici bağlantı hatası:", redactDSN(err))
		}
	})

	for _, ch := range channels {
		if err := listener.Listen(ch); err != nil {
			listener.Close()
			return fmt.Errorf("listen %q: %w", ch, err)
		}
	}

	go notifyLoop(listener.Notify, handle)
	return nil
}

// checkListen runs every LISTEN once on a throwaway connection before pq.Listener does.
// pq's Listen never returns while it cannot connect, or while the server rejects a LISTEN
// (an empty channel name, a read replica): it keeps reconnecting. And a pq.Listener closed
// before its first connect still connects later and leaks that connection.
// shortcut: the timeout covers DNS and the TCP connect; a server that accepts TCP but never answers
// still blocks unless the DSN sets connect_timeout. Add a deadline dialer if that is ever seen.
func checkListen(dsn string, channels []string) error {
	connector, err := pq.NewConnector(dsn)
	if err != nil {
		return fmt.Errorf("postgres bağlantısı: %w", redactDSN(err))
	}
	db := sql.OpenDB(connector)
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("postgres bağlantısı: %w", redactDSN(err))
	}
	defer conn.Close()

	for _, ch := range channels {
		// Same statement pq.Listener sends.
		if _, err := conn.ExecContext(ctx, "LISTEN "+pq.QuoteIdentifier(ch)); err != nil {
			return fmt.Errorf("listen %q: %w", ch, err)
		}
	}
	return nil
}

// redactDSN drops the DSN from URL parse errors, which would otherwise put the DB password in logs.
func redactDSN(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func notifyLoop(notify <-chan *pq.Notification, handle func(channel string, payload map[string]any)) {
	for n := range notify {
		if n == nil {
			// pq sends nil after a reconnect; NOTIFYs sent while disconnected are not redelivered.
			log.Println("Dinleyici yeniden bağlandı, aradaki bildirimler kaybolmuş olabilir")
			continue
		}
		payload, err := decodePayload(n.Extra)
		if err != nil {
			log.Printf("Bozuk bildirim atlandı (kanal %s): %v", n.Channel, err)
			continue
		}
		handle(n.Channel, payload)
	}
}

// decodePayload decodes exactly one JSON object, keeping numbers as json.Number.
func decodePayload(s string) (map[string]any, error) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var payload map[string]any
	if err := dec.Decode(&payload); err != nil {
		return nil, err
	}
	if payload == nil {
		return nil, errors.New("JSON nesnesi değil")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("JSON nesnesinden sonra fazladan veri var")
	}
	return payload, nil
}

func (c *Client) SetupTriggersFromTableData(db *gorm.DB, tableData TableData) error {
	for tableName, columns := range tableData {
		triggerFuncSQL := fmt.Sprintf(`
		CREATE OR REPLACE FUNCTION notify_%s_change()
		RETURNS TRIGGER AS $$
		DECLARE
			payload JSON;
		BEGIN
			-- DELETE işlemi
			IF TG_OP = 'DELETE' THEN
				payload := json_build_object(%s);
				PERFORM pg_notify('%s_changes', payload::text);
				RETURN OLD;
			END IF;

			-- INSERT veya UPDATE işlemi
			IF TG_OP = 'INSERT' OR TG_OP = 'UPDATE' THEN
				payload := json_build_object(%s);
				PERFORM pg_notify('%s_changes', payload::text);
				RETURN NEW;
			END IF;

			RETURN NULL;
		END;
		$$ LANGUAGE plpgsql;
		`,
			tableName,
			buildPayload(columns, "OLD"),
			tableName,
			buildPayload(columns, "NEW"),
			tableName,
		)

		if err := db.Exec(triggerFuncSQL).Error; err != nil {
			return fmt.Errorf("trigger function error on table %s: %w", tableName, err)
		}

		triggerSQL := fmt.Sprintf(`
		DO $$
			BEGIN
			IF NOT EXISTS (
				SELECT 1 FROM pg_trigger
				WHERE tgname = '%s_change_trigger'
				AND tgrelid = '%s'::regclass
				AND NOT tgisinternal
			) THEN
				CREATE TRIGGER %s_change_trigger
				AFTER INSERT OR UPDATE OR DELETE ON %s
				FOR EACH ROW EXECUTE FUNCTION notify_%s_change();
			END IF;
		END $$;
		`,
			tableName, tableName,
			tableName,
			tableName, tableName,
		)

		if err := db.Exec(triggerSQL).Error; err != nil {
			return fmt.Errorf("trigger creation error on table %s: %w", tableName, err)
		}
	}
	return nil
}

func buildPayload(columns map[string]any, scope string) string {
	var parts []string
	parts = append(parts, `'table', TG_TABLE_NAME`, `'operation', TG_OP`)

	for colName := range columns {
		parts = append(parts, fmt.Sprintf("'%s', %s.%s", colName, scope, colName))
	}

	return strings.Join(parts, ",\n")
}
