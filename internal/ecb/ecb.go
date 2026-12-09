// Package ecb reads the European Central Bank euro foreign exchange reference
// rates (the daily eurofxref XML). Every rate is "units of currency per 1 EUR".
package ecb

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
	DefaultURL = "https://www.ecb.europa.eu/stats/eurofxref/eurofxref-daily.xml"
	maxBody    = 1 << 20 // the real answer is about 2 KB
)

// Rate is how many units of To one EUR is worth on Date.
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

type response struct {
	Days []struct {
		Time  string `xml:"time,attr"`
		Cubes []struct {
			Currency string `xml:"currency,attr"`
			Rate     string `xml:"rate,attr"`
		} `xml:"Cube"`
	} `xml:"Cube>Cube"`
}

// Latest fetches the newest published EUR→X rates. Entries the app can't represent
// (unparsable or absurd numbers) are skipped; an answer with none is an error.
func (c *Client) Latest(ctx context.Context) ([]Rate, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ecb: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, fmt.Errorf("ecb: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ecb: unexpected status %d", resp.StatusCode)
	}
	return parse(body)
}

func parse(body []byte) ([]Rate, error) {
	var r response
	if err := xml.NewDecoder(bytes.NewReader(body)).Decode(&r); err != nil {
		return nil, fmt.Errorf("ecb: bad response: %w", err)
	}
	if len(r.Days) == 0 {
		return nil, errors.New("ecb: response has no rates")
	}
	day := r.Days[0]
	if _, err := time.Parse("2006-01-02", day.Time); err != nil {
		return nil, fmt.Errorf("ecb: bad date %q", day.Time)
	}
	out := []Rate{}
	for _, cube := range day.Cubes {
		code := strings.ToUpper(strings.TrimSpace(cube.Currency))
		e8, err := money.ParseRate(strings.TrimSpace(cube.Rate))
		if code == "" || err != nil {
			continue
		}
		out = append(out, Rate{From: "EUR", To: code, Rate: money.FormatRate(e8), Date: day.Time})
	}
	if len(out) == 0 {
		return nil, errors.New("ecb: response has no usable rates")
	}
	return out, nil
}
