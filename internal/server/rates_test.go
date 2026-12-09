package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/alexlm78/compte/internal/banguat"
	"github.com/alexlm78/compte/internal/ecb"
)

type fakeRates struct {
	rate banguat.Rate
	err  error
}

func (f fakeRates) Today(context.Context) (banguat.Rate, error) { return f.rate, f.err }

func TestBanguatEndpoints(t *testing.T) {
	ok := fakeRates{rate: banguat.Rate{From: "USD", To: "GTQ", Rate: "7.6529", Date: "2026-12-09"}}
	h := newTestServerWith(t, Options{Rates: ok})
	c := login(t, h)

	// preview does not save
	rec := do(h, "GET", "/api/exchange-rates/banguat", "", c)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"rate":"7.6529"`) {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body)
	}
	var list []map[string]any
	json.Unmarshal(do(h, "GET", "/api/exchange-rates", "", c).Body.Bytes(), &list)
	if len(list) != 0 {
		t.Fatalf("preview must not save: %v", list)
	}

	// save stores it as source banguat
	rec = do(h, "POST", "/api/exchange-rates/banguat", `{}`, c)
	if rec.Code != 201 || !strings.Contains(rec.Body.String(), `"source":"banguat"`) {
		t.Fatalf("save: %d %s", rec.Code, rec.Body)
	}

	// manual endpoint ignores a claimed source
	rec = do(h, "POST", "/api/exchange-rates", `{"from":"USD","to":"EUR","rate":"0.92","source":"banguat"}`, c)
	if rec.Code != 201 || !strings.Contains(rec.Body.String(), `"source":"manual"`) {
		t.Fatalf("manual: %d %s", rec.Code, rec.Body)
	}
	if rec = do(h, "POST", "/api/exchange-rates", `{"from":"USD","to":"USD","rate":"1"}`, c); rec.Code != 400 {
		t.Fatalf("same currency: %d", rec.Code)
	}
	if rec = do(h, "POST", "/api/exchange-rates", `{"from":"USD","to":"EUR","rate":"abc"}`, c); rec.Code != 400 {
		t.Fatalf("bad rate: %d", rec.Code)
	}
	if rec = do(h, "DELETE", "/api/exchange-rates/1", "{}", c); rec.Code != 204 {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec = do(h, "DELETE", "/api/exchange-rates/1", "{}", c); rec.Code != 404 {
		t.Fatalf("delete twice: %d", rec.Code)
	}
}

func TestBanguatUpstreamFailure(t *testing.T) {
	h := newTestServerWith(t, Options{Rates: fakeRates{err: errors.New("dial tcp: secret-internal-detail")}})
	c := login(t, h)
	rec := do(h, "GET", "/api/exchange-rates/banguat", "", c)
	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "secret-internal-detail") {
		t.Fatalf("upstream failure: %d %s", rec.Code, rec.Body)
	}
	// without a provider the endpoint is unavailable, manual rates still work
	h = newTestServer(t)
	c = login(t, h)
	if rec = do(h, "GET", "/api/exchange-rates/banguat", "", c); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no provider: %d", rec.Code)
	}
}

type fakeECB struct {
	rates []ecb.Rate
	err   error
}

func (f fakeECB) Latest(context.Context) ([]ecb.Rate, error) { return f.rates, f.err }

func TestECBEndpoints(t *testing.T) {
	feed := fakeECB{rates: []ecb.Rate{
		{From: "EUR", To: "USD", Rate: "1.0832", Date: "2026-12-09"},
		{From: "EUR", To: "MXN", Rate: "21.50", Date: "2026-12-09"},
		{From: "EUR", To: "JPY", Rate: "163.45", Date: "2026-12-09"}, // not an app currency
	}}
	h := newTestServerWith(t, Options{ECB: feed})
	c := login(t, h)

	// preview keeps only the app's currencies and saves nothing
	rec := do(h, "GET", "/api/exchange-rates/ecb", "", c)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"USD"`) || strings.Contains(rec.Body.String(), "JPY") {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body)
	}
	var list []map[string]any
	json.Unmarshal(do(h, "GET", "/api/exchange-rates", "", c).Body.Bytes(), &list)
	if len(list) != 0 {
		t.Fatalf("preview must not save: %v", list)
	}

	// save stores each pair with source ecb
	rec = do(h, "POST", "/api/exchange-rates/ecb", `{}`, c)
	if rec.Code != 201 || strings.Count(rec.Body.String(), `"source":"ecb"`) != 2 {
		t.Fatalf("save: %d %s", rec.Code, rec.Body)
	}
	json.Unmarshal(do(h, "GET", "/api/exchange-rates", "", c).Body.Bytes(), &list)
	if len(list) != 2 {
		t.Fatalf("history: %v", list)
	}

	// without EUR as a currency the feed is useless: say so
	if rec = do(h, "DELETE", "/api/currencies/EUR", "{}", c); rec.Code != 204 {
		t.Fatalf("delete EUR: %d %s", rec.Code, rec.Body)
	}
	if rec = do(h, "GET", "/api/exchange-rates/ecb", "", c); rec.Code != 400 {
		t.Fatalf("no EUR: %d %s", rec.Code, rec.Body)
	}
}

func TestECBFailures(t *testing.T) {
	h := newTestServerWith(t, Options{ECB: fakeECB{err: errors.New("dial tcp: secret-internal-detail")}})
	c := login(t, h)
	rec := do(h, "GET", "/api/exchange-rates/ecb", "", c)
	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "secret-internal-detail") {
		t.Fatalf("upstream failure: %d %s", rec.Code, rec.Body)
	}
	h = newTestServer(t)
	c = login(t, h)
	if rec = do(h, "GET", "/api/exchange-rates/ecb", "", c); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no provider: %d", rec.Code)
	}
}

func TestCrossCurrencyTransferOverHTTP(t *testing.T) {
	h := newTestServer(t)
	c := login(t, h)
	do(h, "POST", "/api/accounts", `{"name":"USD","currency_code":"USD","opening_minor":100000}`, c)
	do(h, "POST", "/api/accounts", `{"name":"GTQ","currency_code":"GTQ"}`, c)

	rec := do(h, "POST", "/api/transfers", `{"from_account_id":1,"to_account_id":2,"amount_minor":10000}`, c)
	if rec.Code != 400 {
		t.Fatalf("no rate: %d %s", rec.Code, rec.Body)
	}
	rec = do(h, "POST", "/api/transfers",
		`{"from_account_id":1,"to_account_id":2,"amount_minor":10000,"rate":"7.6529","rate_source":"banguat"}`, c)
	if rec.Code != 201 || !strings.Contains(rec.Body.String(), `"to_amount_minor":76529`) {
		t.Fatalf("transfer: %d %s", rec.Code, rec.Body)
	}
}
