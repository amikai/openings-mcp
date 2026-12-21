package ats

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseCareersInput(t *testing.T) {
	for _, tt := range []struct {
		in       string
		wantHost string
		ok       bool
	}{
		{"https://jobs.lever.co/acme", "jobs.lever.co", true},
		{"jobs.lever.co/acme", "jobs.lever.co", true},
		{"  https://jobs.ashbyhq.com/acme  ", "jobs.ashbyhq.com", true},
		{"nvidia", "", false},
		{"NVIDIA Corp", "", false},
		{"acme.io", "", false},
		{"ftp://x.co/acme", "", false},
		{"", "", false},
	} {
		u, ok := parseCareersInput(tt.in)
		require.Equalf(t, tt.ok, ok, "parseCareersInput(%q)", tt.in)
		if ok {
			assert.Equal(t, tt.wantHost, u.Hostname())
		}
	}
}

func TestSlugAdaptersParseCareersURL(t *testing.T) {
	gh, err := NewGreenhouseAdapter("https://example.invalid", http.DefaultClient, nil)
	require.NoError(t, err)
	lv, err := NewLeverAdapter("https://example.invalid", http.DefaultClient, nil)
	require.NoError(t, err)
	ab, err := NewAshbyAdapter("https://example.invalid", http.DefaultClient, nil)
	require.NoError(t, err)

	assertParseURLs(t, gh, []urlCase{
		{"https://job-boards.greenhouse.io/acme", "acme"},
		{"https://boards.greenhouse.io/acme/jobs/123", "acme"},
		{"https://job-boards.eu.greenhouse.io/acme", "acme"},
		{"https://jobs.lever.co/acme", ""},
		{"https://job-boards.greenhouse.io/", ""},
		{"https://job-boards.greenhouse.io//acme", ""},
	})
	assertParseURLs(t, lv, []urlCase{
		{"https://jobs.lever.co/acme", "acme"},
		{"https://jobs.eu.lever.co/acme", "acme"},
		{"https://jobs.lever.co/acme/00000000-0000", "acme"},
		{"https://job-boards.greenhouse.io/acme", ""},
		{"https://jobs.lever.co//acme", ""},
	})
	assertParseURLs(t, ab, []urlCase{
		{"https://jobs.ashbyhq.com/acme", "acme"},
		{"https://jobs.ashbyhq.com/Acme%20Inc", "Acme Inc"},
		{"https://jobs.lever.co/acme", ""},
		{"https://jobs.ashbyhq.com//acme", ""},
	})
}
