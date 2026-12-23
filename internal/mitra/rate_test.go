package mitra

import "testing"

func TestPartnerRateIsQuarterPercentBelowMarketRoundedDown(t *testing.T) {
	cases := []struct{ market, want int64 }{
		{44139300, 44028951},
		{44359996, 44249096},
		{43918604, 43808807},
	}
	for _, c := range cases {
		if got := PartnerRate(c.market); got != c.want {
			t.Errorf("PartnerRate(%d) = %d, want %d", c.market, got, c.want)
		}
	}
}
