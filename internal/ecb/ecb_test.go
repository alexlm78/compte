package ecb

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

const sample = `<?xml version="1.0" encoding="UTF-8"?>
<gesmes:Envelope xmlns:gesmes="http://www.gesmes.org/xml/2002-08-01" xmlns="http://www.ecb.int/vocabulary/2002-08-01/eurofxref">
  <gesmes:subject>Reference rates</gesmes:subject>
  <Cube>
    <Cube time="2026-12-09">
      <Cube currency="USD" rate="1.0832"/>
      <Cube currency="JPY" rate="163.45"/>
      <Cube currency="BAD" rate="abc"/>
    </Cube>
  </Cube>
</gesmes:Envelope>`

func TestLatest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(sample))
	}))
	defer srv.Close()

	rates, err := New(srv.URL).Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rates) != 2 { // BAD skipped
		t.Fatalf("rates: %+v", rates)
	}
	if r := rates[0]; r.From != "EUR" || r.To != "USD" || r.Rate != "1.0832" || r.Date != "2026-12-09" {
		t.Fatalf("first: %+v", r)
	}
	if rates[1].To != "JPY" || rates[1].Rate != "163.45" {
		t.Fatalf("second: %+v", rates[1])
	}
}

func TestLatestErrors(t *testing.T) {
	cases := map[string]struct {
		status int
		body   string
	}{
		"http error": {500, "boom"},
		"not xml":    {200, "<html"},
		"no days":    {200, `<Envelope><Cube></Cube></Envelope>`},
		"bad date":   {200, strings.Replace(sample, "2026-12-09", "09/12/2026", 1)},
		"no usable":  {200, `<Envelope><Cube><Cube time="2026-12-09"><Cube currency="USD" rate="0"/></Cube></Cube></Envelope>`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(c.status)
				w.Write([]byte(c.body))
			}))
			defer srv.Close()
			if _, err := New(srv.URL).Latest(context.Background()); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

// TestLive hits the real service; run with COMPTE_LIVE=1 go test ./internal/ecb -run Live -v
func TestLive(t *testing.T) {
	if os.Getenv("COMPTE_LIVE") == "" {
		t.Skip("set COMPTE_LIVE=1 to call the real ECB feed")
	}
	rates, err := New("").Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d rates, first: %+v", len(rates), rates[0])
}
