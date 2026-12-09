package store

import (
	"errors"
	"fmt"
	"strings"

	"github.com/alexlm78/compte/internal/money"
)

// chargeConversion is a billed amount expressed in the account's currency.
type chargeConversion struct {
	AccountMinor int64
	Charged      bool       // false when the billed currency is the account's own
	Rate         string     // units of account currency per 1 billed currency, as shown to the user
	Source       string     // manual | banguat | ecb
	NewRate      *RateInput // a typed/fetched rate to remember; nil when a stored one was used
}

func wantsCharge(t Transaction) bool {
	return t.ChargedCurrency != nil && strings.TrimSpace(*t.ChargedCurrency) != ""
}

// convertCharge converts chargedMinor (in currency charged) into the currency of
// accountID. The rate is the typed one, or else the newest stored rate for the pair
// (or its inverse). It must run outside a database transaction: it reads rates.
func (s *Store) convertCharge(accountID int64, charged string, chargedMinor int64, rate, rateSource, date string) (chargeConversion, error) {
	if chargedMinor <= 0 {
		return chargeConversion{}, fmt.Errorf("%w: charged_minor must be > 0", ErrInvalid)
	}
	charged = strings.ToUpper(strings.TrimSpace(charged))
	var accCur string
	var accUnit int
	if err := s.DB.QueryRow(`SELECT a.currency_code, c.minor_unit FROM accounts a
		JOIN currencies c ON c.code = a.currency_code WHERE a.id = ?`, accountID).Scan(&accCur, &accUnit); err != nil {
		return chargeConversion{}, fmt.Errorf("%w: unknown account", ErrInvalid)
	}
	if charged == accCur {
		return chargeConversion{AccountMinor: chargedMinor}, nil
	}
	var chUnit int
	if err := s.DB.QueryRow(`SELECT minor_unit FROM currencies WHERE code = ?`, charged).Scan(&chUnit); err != nil {
		return chargeConversion{}, fmt.Errorf("%w: unknown currency %q", ErrInvalid, charged)
	}

	var rateE8 int64
	inverse := false
	out := chargeConversion{Charged: true}
	if strings.TrimSpace(rate) != "" {
		var err error
		if rateE8, err = money.ParseRate(rate); err != nil {
			return chargeConversion{}, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		if rateSource == "" {
			rateSource = "manual"
		}
		if !validSource(rateSource) {
			return chargeConversion{}, fmt.Errorf("%w: rate_source must be manual, banguat or ecb", ErrInvalid)
		}
		out.Source = rateSource
		out.NewRate = &RateInput{From: charged, To: accCur, Rate: rate, Source: rateSource, Date: date}
	} else {
		stored, inv, err := latestRate(s.DB, charged, accCur)
		if errors.Is(err, ErrNotFound) {
			return chargeConversion{}, fmt.Errorf("%w: no exchange rate for %s → %s; provide rate", ErrInvalid, charged, accCur)
		}
		if err != nil {
			return chargeConversion{}, err
		}
		rateE8, inverse, out.Source = stored.RateE8, inv, stored.Source
	}
	out.AccountMinor = money.Convert(chargedMinor, chUnit, accUnit, rateE8, inverse)
	if out.AccountMinor <= 0 {
		return chargeConversion{}, fmt.Errorf("%w: amount is too small to convert to %s", ErrInvalid, accCur)
	}
	shown := rateE8
	if inverse {
		shown = (money.RateScale*money.RateScale + rateE8/2) / rateE8
	}
	out.Rate = money.FormatRate(shown)
	return out, nil
}
