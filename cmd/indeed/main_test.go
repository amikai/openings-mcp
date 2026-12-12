package main

import (
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/indeed"
	"github.com/stretchr/testify/assert"
)

func TestFormatCompensation(t *testing.T) {
	for _, tt := range []struct {
		name string
		comp *indeed.Compensation
		want string
	}{
		{"range", &indeed.Compensation{MinAmount: 22.5, MaxAmount: 27.5, Currency: "USD", Interval: "HOUR"}, "22.5-27.5 USD (HOUR)"},
		{"at least", &indeed.Compensation{MinAmount: 20, Currency: "USD", Interval: "HOUR"}, ">= 20 USD (HOUR)"},
		{"at most", &indeed.Compensation{MaxAmount: 30, Currency: "USD", Interval: "HOUR"}, "<= 30 USD (HOUR)"},
		{"exactly", &indeed.Compensation{MinAmount: 17.5, MaxAmount: 17.5, Currency: "USD", Interval: "HOUR"}, "17.5 USD (HOUR)"},
		{"undisclosed amounts", &indeed.Compensation{Currency: "USD", Interval: "YEAR"}, "undisclosed USD (YEAR)"},
	} {
		t.Run(tt.name, func(t *testing.T) { assert.Equal(t, tt.want, formatCompensation(tt.comp)) })
	}
}
