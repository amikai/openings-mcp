package main

import (
	"testing"
	"time"

	lever "github.com/amikai/openings-mcp/internal/provider/lever"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestToPostingJSON(t *testing.T) {
	assert.Equal(t, postingJSON{
		ID:          "id-1",
		Title:       "Backend Engineer",
		URL:         "https://jobs.lever.co/leverdemo/id-1",
		CreatedAt:   "2019-03-21",
		Location:    "Taipei",
		Locations:   []string{"Taipei", "Tokyo"},
		Team:        "Engineering",
		Commitment:  "Full-time",
		Description: "plain description",
	}, toPostingJSON(&lever.Posting{
		ID:               "id-1",
		Text:             lever.NewNilString("Backend Engineer"),
		CreatedAt:        lever.NewOptNilInt64(1553186035299),
		HostedUrl:        lever.NewOptNilString("https://jobs.lever.co/leverdemo/id-1"),
		DescriptionPlain: lever.NewOptNilString("plain description"),
		Categories: lever.NewOptPostingCategories(lever.PostingCategories{
			Location:     lever.NewOptNilString("Taipei"),
			Team:         lever.NewOptNilString("Engineering"),
			Commitment:   lever.NewOptNilString("Full-time"),
			AllLocations: []string{"Taipei", "Tokyo"},
		}),
	}))
	assert.Equal(t, postingJSON{
		ID:       "id-2",
		Title:    "Designer",
		Location: "Remote",
	}, toPostingJSON(&lever.Posting{
		ID:         "id-2",
		Text:       lever.NewNilString("Designer"),
		Categories: lever.NewOptPostingCategories(lever.PostingCategories{Location: lever.NewOptNilString("Remote")}),
	}))
	assert.Equal(t, postingJSON{ID: "id-3", Title: "PM"}, toPostingJSON(&lever.Posting{ID: "id-3", Text: lever.NewNilString("PM")}))
}

func TestCommandValidation(t *testing.T) {
	assert.ErrorContains(t, runSearch(t.Context(), searchFlags{timeout: time.Second, limit: 20, format: "text"}), "--site is required")
	err := runSearch(t.Context(), searchFlags{site: "doesnotexist-site-xyz", timeout: time.Second, limit: 20, format: "text"})
	require.ErrorContains(t, err, `site "doesnotexist-site-xyz" not found`)
	assert.ErrorContains(t, err, "lever companies")

	assert.ErrorContains(t, runGet(t.Context(), getFlags{timeout: time.Second, postingID: "some-id", format: "text"}), "--site is required")
	err = runGet(t.Context(), getFlags{site: "doesnotexist-site-xyz", timeout: time.Second, postingID: "some-id", format: "text"})
	require.ErrorContains(t, err, `site "doesnotexist-site-xyz" not found`)
	assert.ErrorContains(t, err, "lever companies")
	assert.ErrorContains(t, runGet(t.Context(), getFlags{site: "leverdemo", timeout: time.Second, format: "text"}), "posting id argument is required")
}
