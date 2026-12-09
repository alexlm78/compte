// Package banguat reads the official USD→GTQ reference rate from the Banco de
// Guatemala SOAP web service. It only knows that one pair (the service only
// publishes the quetzal against the dollar).
package banguat

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/alexlm78/compte/internal/money"
)

const (
	DefaultURL = "https://www.banguat.gob.gt/variables/ws/TipoCambio.asmx"
	soapNS     = "http://www.banguat.gob.gt/variables/ws/"
	maxBody    = 1 << 20 // the real answer is under 1 KB
)

// Rate is what the service publishes: how many GTQ one USD is worth on Date.
type Rate struct {
	From string `json:"from"`
	To   string `json:"to"`
	Rate string `json:"rate"`
	Date string `json:"rate_date"` // YYYY-MM-DD
}

type Client struct {
	URL  string
	HTTP *http.Client
}

func New(url string) *Client {
	if url == "" {
		url = DefaultURL
	}
	return &Client{URL: url, HTTP: &http.Client{Timeout: 10 * time.Second}}
}

const envelope = `<?xml version="1.0" encoding="utf-8"?>` +
	`<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">` +
	`<soap:Body><TipoCambioDia xmlns="` + soapNS + `"/></soap:Body></soap:Envelope>`

type response struct {
	Items []struct {
		Fecha      string `xml:"fecha"`
		Referencia string `xml:"referencia"`
	} `xml:"Body>TipoCambioDiaResponse>TipoCambioDiaResult>CambioDolar>VarDolar"`
}

// Today fetches the reference rate for the current day.
func (c *Client) Today(ctx context.Context) (Rate, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, strings.NewReader(envelope))
	if err != nil {
		return Rate{}, err
	}
	req.Header.Set("Content-Type", "text/xml; charset=utf-8")
	req.Header.Set("SOAPAction", `"`+soapNS+`TipoCambioDia"`)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Rate{}, fmt.Errorf("banguat: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return Rate{}, fmt.Errorf("banguat: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return Rate{}, fmt.Errorf("banguat: unexpected status %d", resp.StatusCode)
	}
	return parse(body)
}

func parse(body []byte) (Rate, error) {
	var r response
	if err := xml.NewDecoder(bytes.NewReader(body)).Decode(&r); err != nil {
		return Rate{}, fmt.Errorf("banguat: bad response: %w", err)
	}
	if len(r.Items) == 0 {
		return Rate{}, errors.New("banguat: response has no rate")
	}
	it := r.Items[0]
	t, err := time.Parse("02/01/2006", strings.TrimSpace(it.Fecha))
	if err != nil {
		return Rate{}, fmt.Errorf("banguat: bad date %q", it.Fecha)
	}
	e8, err := money.ParseRate(it.Referencia)
	if err != nil {
		return Rate{}, fmt.Errorf("banguat: %w", err)
	}
	return Rate{From: "USD", To: "GTQ", Rate: money.FormatRate(e8), Date: t.Format("2006-01-02")}, nil
}
