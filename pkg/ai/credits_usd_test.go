package ai

import "testing"

// 1 USD is 1000 credits, the same rate CalculateCreditCost uses.
func TestCreditsFromUSD(t *testing.T) {
	for _, tc := range []struct {
		usd  float64
		want int
	}{
		{1, 1000},
		{0.0123, 12},
		{0.0125, 13},
		{0.0004, 1}, // a paid call never rounds down to free
		{0.00000001, 1},
		{2.5, 2500},
	} {
		if got := CreditsFromUSD(tc.usd); got != tc.want {
			t.Errorf("CreditsFromUSD(%v) = %d, want %d", tc.usd, got, tc.want)
		}
	}
}
