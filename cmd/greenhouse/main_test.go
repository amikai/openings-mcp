package main

import (
	"net/url"
	"testing"
	"time"

	greenhouse "github.com/amikai/openings-mcp/internal/provider/greenhouse"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSummarizeAndHelpers(t *testing.T) {
	u, err := url.Parse("https://boards.greenhouse.io/acme/jobs/4425455")
	require.NoError(t, err)
	assert.Equal(t, jobSummaryJSON{
		ID:        4425455,
		Title:     "Staff Engineer",
		Location:  "Taipei, Taiwan",
		PostedAt:  "2026-05-01",
		UpdatedAt: "2026-06-20",
		URL:       "https://boards.greenhouse.io/acme/jobs/4425455",
	}, summarize(greenhouse.JobSummary{
		ID:             greenhouse.NewOptInt(4425455),
		Title:          greenhouse.NewOptNilString("Staff Engineer"),
		FirstPublished: greenhouse.NewOptNilDateTime(time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)),
		UpdatedAt:      greenhouse.NewOptNilDateTime(time.Date(2026, 6, 20, 9, 0, 0, 0, time.UTC)),
		Location:       greenhouse.NewOptLocation(greenhouse.Location{Name: greenhouse.NewOptNilString("Taipei, Taiwan")}),
		AbsoluteURL:    greenhouse.NewOptNilURI(*u),
	}))
	assert.Equal(t, jobSummaryJSON{
		ID:    1,
		Title: "X",
	}, summarize(greenhouse.JobSummary{
		ID:    greenhouse.NewOptInt(1),
		Title: greenhouse.NewOptNilString("X"),
	}))
	nulls := summarize(greenhouse.JobSummary{
		ID:             greenhouse.NewOptInt(1),
		Title:          greenhouse.NewOptNilString("X"),
		FirstPublished: greenhouse.OptNilDateTime{Set: true, Null: true},
		UpdatedAt:      greenhouse.OptNilDateTime{Set: true, Null: true},
		AbsoluteURL:    greenhouse.OptNilURI{Set: true, Null: true},
	})
	assert.Empty(t, nulls.PostedAt+nulls.UpdatedAt+nulls.URL)

	s := jobSummaryJSON{Title: "Senior Software Engineer", Location: "Taipei, Taiwan"}
	for _, tc := range []struct {
		q, loc string
		want   bool
	}{
		{"", "", true},
		{"software", "", true},
		{"", "taipei", true},
		{"engineer", "taiwan", true},
		{"manager", "", false},
		{"engineer", "london", false},
	} {
		assert.Equal(t, tc.want, matches(s, tc.q, tc.loc))
	}

	assert.Equal(t, "136000", formatCents(13600000))
	assert.Equal(t, "1359.99", formatCents(135999))
	assert.Equal(t, "Base Salary: 136000 – 200000 USD", payRangeLine(greenhouse.PayInputRange{
		MinCents:     greenhouse.NewOptInt(13600000),
		MaxCents:     greenhouse.NewOptInt(20000000),
		CurrencyType: greenhouse.NewOptString("USD"),
		Title:        greenhouse.NewOptString("Base Salary"),
	}))
	assert.Equal(t, "50000 – 70000 EUR", payRangeLine(greenhouse.PayInputRange{
		MinCents:     greenhouse.NewOptInt(5000000),
		MaxCents:     greenhouse.NewOptInt(7000000),
		CurrencyType: greenhouse.NewOptString("EUR"),
	}))

	got := renderDescription("&lt;p&gt;Build &amp;amp; ship things.&lt;/p&gt;")
	assert.Contains(t, got, "Build & ship things.")
	assert.NotContains(t, got, "<p>")
}

func TestCommandValidation(t *testing.T) {
	assert.ErrorContains(t, runSearch(t.Context(), searchFlags{timeout: time.Second, format: "text"}), "--board is required")
	err := runSearch(t.Context(), searchFlags{board: "doesnotexist-board-xyz", timeout: time.Second, format: "text"})
	require.ErrorContains(t, err, `board "doesnotexist-board-xyz" not found`)
	assert.ErrorContains(t, err, "greenhouse companies")

	assert.ErrorContains(t, runGet(t.Context(), getFlags{board: "anthropic", timeout: time.Second, format: "text"}), "--id is required")
	assert.ErrorContains(t, runGet(t.Context(), getFlags{timeout: time.Second, jobID: 123, format: "text"}), "--board is required")
	err = runGet(t.Context(), getFlags{board: "doesnotexist-board-xyz", timeout: time.Second, jobID: 123, format: "text"})
	require.ErrorContains(t, err, `board "doesnotexist-board-xyz" not found`)
	assert.ErrorContains(t, err, "greenhouse companies")
}
