package main

import (
	"testing"
	"time"

	smartrecruiters "github.com/amikai/openings-mcp/internal/provider/smartrecruiters"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSummarizeAndNormalize(t *testing.T) {
	assert.Equal(t, postingSummaryJSON{
		ID:         "744000137225639",
		Title:      "Female Locker Room Associate, Houston",
		Location:   "Houston, TX, United States",
		Department: "Club - Staff",
		PostedAt:   "2026-07-10",
	}, summarize(smartrecruiters.PostingItem{
		ID:           smartrecruiters.NewOptString("744000137225639"),
		Name:         smartrecruiters.NewOptString("Female Locker Room Associate, Houston"),
		Location:     smartrecruiters.NewOptPostingLocation(smartrecruiters.PostingLocation{FullLocation: smartrecruiters.NewOptString("Houston, TX, United States")}),
		Department:   smartrecruiters.NewOptDepartment(smartrecruiters.Department{Label: smartrecruiters.NewOptString("Club - Staff")}),
		ReleasedDate: smartrecruiters.NewOptDateTime(time.Date(2026, 7, 10, 23, 49, 3, 0, time.UTC)),
	}))
	assert.Equal(t, postingSummaryJSON{ID: "1", Title: "X"}, summarize(smartrecruiters.PostingItem{
		ID: smartrecruiters.NewOptString("1"), Name: smartrecruiters.NewOptString("X"),
	}))

	got, err := normalizeCompany("equinox")
	require.NoError(t, err)
	assert.Equal(t, "Equinox", got)
	_, err = normalizeCompany("doesnotexist-company-xyz")
	require.ErrorContains(t, err, `company "doesnotexist-company-xyz" not found`)
	assert.ErrorContains(t, err, "smartrecruiters companies")
}

func TestCommandValidation(t *testing.T) {
	assert.ErrorContains(t, runSearch(t.Context(), searchFlags{timeout: time.Second, limit: 20, format: "text"}), "--company is required")
	assert.ErrorContains(t, runGet(t.Context(), getFlags{
		timeout:   time.Second,
		postingID: "744000137225639",
		format:    "text",
	}), "--company is required")
	assert.ErrorContains(t, runGet(t.Context(), getFlags{company: "equinox", timeout: time.Second, format: "text"}), "--id is required")
	for _, limit := range []int{0, -1, 101} {
		assert.ErrorContainsf(t, runSearch(t.Context(), searchFlags{
			company: "equinox",
			timeout: time.Second,
			limit:   limit,
			format:  "text",
		}), "--limit must be between 1 and 100", "limit=%d", limit)
	}
	assert.ErrorContains(t, runSearch(t.Context(), searchFlags{
		company: "equinox",
		timeout: time.Second,
		limit:   20,
		offset:  -1,
		format:  "text",
	}), "--offset must be >= 0")

	for _, err := range []error{
		runSearch(t.Context(), searchFlags{company: "doesnotexist-company-xyz", timeout: time.Second, limit: 20, format: "text"}),
		runGet(t.Context(), getFlags{company: "doesnotexist-company-xyz", timeout: time.Second, postingID: "744000137225639", format: "text"}),
	} {
		require.ErrorContains(t, err, `company "doesnotexist-company-xyz" not found`)
		assert.ErrorContains(t, err, "smartrecruiters companies")
	}
}
