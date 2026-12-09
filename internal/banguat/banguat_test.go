package banguat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

const sample = `<?xml version="1.0" encoding="utf-8"?>
<soap:Envelope xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:xsd="http://www.w3.org/2001/XMLSchema" xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
  <soap:Body>
    <TipoCambioDiaResponse xmlns="http://www.banguat.gob.gt/variables/ws/">
      <TipoCambioDiaResult>
        <CambioDolar><VarDolar><fecha>09/12/2026</fecha><referencia>7.65432</referencia></VarDolar></CambioDolar>
        <TotalItems>1</TotalItems>
      </TipoCambioDiaResult>
    </TipoCambioDiaResponse>
  </soap:Body>
</soap:Envelope>`

func TestToday(t *testing.T) {
	var gotAction, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAction = r.Header.Get("SOAPAction")
		b := make([]byte, 512)
		n, _ := r.Body.Read(b)
		gotBody = string(b[:n])
		w.Header().Set("Content-Type", "text/xml")
		w.Write([]byte(sample))
	}))
	defer srv.Close()

	r, err := New(srv.URL).Today(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r.From != "USD" || r.To != "GTQ" || r.Rate != "7.65432" || r.Date != "2026-12-09" {
		t.Fatalf("rate: %+v", r)
	}
	if !strings.Contains(gotAction, "TipoCambioDia") || !strings.Contains(gotBody, "TipoCambioDia") {
		t.Fatalf("request: action=%q body=%q", gotAction, gotBody)
	}
}

func TestTodayErrors(t *testing.T) {
	cases := map[string]struct {
		status int
		body   string
	}{
		"http error":  {500, "boom"},
		"not xml":     {200, "<html"},
		"no items":    {200, `<Envelope><Body><TipoCambioDiaResponse><TipoCambioDiaResult><CambioDolar/></TipoCambioDiaResult></TipoCambioDiaResponse></Body></Envelope>`},
		"bad rate":    {200, strings.Replace(sample, "7.65432", "abc", 1)},
		"zero rate":   {200, strings.Replace(sample, "7.65432", "0", 1)},
		"bad date":    {200, strings.Replace(sample, "09/12/2026", "2026-12-09", 1)},
		"rate absurd": {200, strings.Replace(sample, "7.65432", "99999999", 1)},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(c.status)
				w.Write([]byte(c.body))
			}))
			defer srv.Close()
			if _, err := New(srv.URL).Today(context.Background()); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

// TestLive hits the real service; run with COMPTE_LIVE=1 go test ./internal/banguat -run Live -v
func TestLive(t *testing.T) {
	if os.Getenv("COMPTE_LIVE") == "" {
		t.Skip("set COMPTE_LIVE=1 to call the real Banguat service")
	}
	r, err := New("").Today(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("live rate: %+v", r)
}
