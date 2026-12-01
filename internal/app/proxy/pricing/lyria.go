package pricing

// MoneyUnitPrice is the frozen rate and observed quantity for a non-token estimate.
// AmountMicros is per unit, in the currency of the enclosing Money snapshot.
type MoneyUnitPrice struct {
	Unit         string `json:"unit"`
	Quantity     int64  `json:"quantity"`
	AmountMicros int64  `json:"amount_micros"`
}

// EstimatedLyriaSong prices exactly one completed song. The caller must establish
// first-party completion evidence and pay-as-you-go billing before calling it.
func EstimatedLyriaSong(model string) *Money {
	var micros int64
	switch model {
	case "lyria-3.5", "lyria-3-pro-preview":
		micros = 80000
	case "lyria-3-clip-preview":
		micros = 40000
	default:
		return nil
	}
	return &Money{
		Billing: "pay_as_you_go", Kind: "estimated", Amount: &micros, Currency: "USD",
		Source: "Google Gemini API pricing (https://ai.google.dev/gemini-api/docs/pricing)", AsOf: "2026-12-01",
		UnitPrice: &MoneyUnitPrice{Unit: "song", Quantity: 1, AmountMicros: micros},
	}
}
