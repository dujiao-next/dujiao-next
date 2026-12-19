package epay

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCollectEURRate(t *testing.T) {
	today := time.Now().UTC().Truncate(24 * time.Hour)
	for _, tc := range []struct {
		name, currency, rate string
		offset               int
		ok                   bool
	}{
		{"today", "EUR", `"1.0710"`, 0, true},
		{"weekend", "EUR", `"1.0710"`, -4, true},
		{"stale", "EUR", `"1.0710"`, -5, false},
		{"future", "EUR", `"1.0710"`, 1, false},
		{"zero", "EUR", `"0.0"`, 0, false},
		{"negative", "EUR", `"-1.2"`, 0, false},
		{"precision", "EUR", `"1.234567891"`, 0, false},
		{"number", "EUR", `1.23`, 0, false},
		{"other", "USD", `"1.0710"`, 0, false},
		{"redirect", "EUR", `"1.0710"`, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			date := today.AddDate(0, 0, tc.offset).Format(time.DateOnly)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.RequestURI() != "/fx/eur" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				if tc.name == "redirect" {
					http.Redirect(w, r, "/redirected", http.StatusFound)
					return
				}
				fmt.Fprintf(w, `{"currency":"%s","usd":%s,"date":"%s"}`, tc.currency, tc.rate, date)
			}))
			defer server.Close()
			rate, gotDate, err := CollectEURRate(context.Background(), &Config{GatewayURL: server.URL})
			if (err == nil) != tc.ok || tc.ok && (gotDate != date || rate.StringFixed(4) != "1.0710") {
				t.Fatalf("rate=%s date=%s err=%v", rate, gotDate, err)
			}
		})
	}
}
