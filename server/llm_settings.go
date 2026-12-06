package server

import (
	"strings"

	"github.com/LCUstiEcho/suncrow/db"
)

const (
	settingLLMPriceCurrency = "llm_price_currency"
	llmPriceCurrencyDefault = "EUR"
)

// llmPriceCurrency returns the accounting currency used to interpret the four
// per-profile price fields. Prices are never converted; changing this setting
// re-labels existing numbers.
func llmPriceCurrency(pg *db.DB) string {
	if pg == nil {
		return llmPriceCurrencyDefault
	}
	raw, ok, err := pg.GetSetting(settingLLMPriceCurrency)
	if err != nil || !ok {
		return llmPriceCurrencyDefault
	}
	switch currency := strings.ToUpper(strings.TrimSpace(raw)); currency {
	case "CNY", "USD", "EUR":
		return currency
	default:
		return llmPriceCurrencyDefault
	}
}

func validLLMPriceCurrency(currency string) bool {
	switch strings.ToUpper(strings.TrimSpace(currency)) {
	case "CNY", "USD", "EUR":
		return true
	default:
		return false
	}
}
