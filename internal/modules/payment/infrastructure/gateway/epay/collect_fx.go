package epay

import (
	"context"
	"net/http"
	"regexp"
	"time"

	"github.com/shopspring/decimal"
)

var collectRate = regexp.MustCompile("^(0|[1-9][0-9]?)[.][0-9]{1,8}$")

func CollectEURRate(ctx context.Context, cfg *Config) (decimal.Decimal, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.GatewayURL+"/fx/eur", nil)
	if err != nil {
		return decimal.Zero, "", ErrConfigInvalid
	}
	var quote struct {
		Currency string `json:"currency"`
		USD      string `json:"usd"`
		Date     string `json:"date"`
	}
	if err := doCollectRequest(req, &quote); err != nil {
		return decimal.Zero, "", err
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	day, err := time.Parse(time.DateOnly, quote.Date)
	if err != nil || day.After(today) || day.Before(today.AddDate(0, 0, -4)) || quote.Currency != "EUR" || !collectRate.MatchString(quote.USD) {
		return decimal.Zero, "", ErrResponseInvalid
	}
	rate, err := decimal.NewFromString(quote.USD)
	if err != nil || !rate.IsPositive() {
		return decimal.Zero, "", ErrResponseInvalid
	}
	return rate, quote.Date, nil
}
