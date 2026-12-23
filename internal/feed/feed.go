// Package feed holds the messages sent between the partner rate feed and the API.
package feed

import "time"

// Pair is the only currency pair the feed carries.
const Pair = "MYR/IDR"

// Scale is the number of decimals in every rate: 44139300 means 4413.9300.
const Scale = 4

// Subscribe is the first message a client sends after it connects.
type Subscribe struct {
	Type string `json:"type"` // always "subscribe"
	Pair string `json:"pair"`
}

// Tick is one rate update from the partner.
type Tick struct {
	Pair        string    `json:"pair"`
	Scale       int       `json:"scale"`
	MarketRate  int64     `json:"market_rate"`
	PartnerRate int64     `json:"partner_rate"`
	BaseDate    string    `json:"base_date"` // date of the daily Frankfurter rate, YYYY-MM-DD
	At          time.Time `json:"at"`
}
