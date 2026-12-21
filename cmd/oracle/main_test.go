package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/amikai/openings-mcp/internal/provider/oracle"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func careersURL(baseURL string) string {
	return baseURL + "/hcmUI/CandidateExperience/en/sites/Mayo-US/jobs"
}

func TestParseFilters(t *testing.T) {
	for _, tt := range []struct {
		name    string
		values  []string
		want    map[oracle.Facet][]string
		wantErr string
	}{
		{
			"repeat same facet",
			[]string{"location=1", "location=2", "workplace-type=ORA_REMOTE"},
			map[oracle.Facet][]string{oracle.FacetLocation: {"1", "2"}, oracle.FacetWorkplaceType: {"ORA_REMOTE"}},
			"",
		},
		{"trim whitespace", []string{" category = 42 "}, map[oracle.Facet][]string{oracle.FacetCategory: {"42"}}, ""},
		{"missing equals", []string{"location"}, nil, "must be name=id"},
		{"empty value", []string{"location="}, nil, "must be name=id"},
		{"unknown facet", []string{"salary=high"}, nil, "unknown facet"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseFilters(tt.values)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestCompaniesAndResolve(t *testing.T) {
	var out bytes.Buffer
	require.NoError(t, runCompanies("json", commandEnv{out: &out}))
	var companies []oracle.Company
	require.NoError(t, json.Unmarshal(out.Bytes(), &companies))
	assert.Equal(t, oracle.Companies, companies)

	require.NotEmpty(t, oracle.Companies)
	c := oracle.Companies[0]
	site, name, err := resolveCompany(t.Context(), strings.ToLower(c.Name), nil)
	require.NoError(t, err)
	assert.Equal(t, []string{c.Name, c.Site, c.SiteNumber, c.CareersURL()}, []string{name, site.Site, site.SiteNumber, site.CareersURL})

	srv := oracle.NewMockServer()
	defer srv.Close()
	site, name, err = resolveCompany(t.Context(), careersURL(srv.URL), srv.Client())
	require.NoError(t, err)
	assert.Equal(t, []string{"Mayo-US", "Mayo-US", "CX_1", srv.URL}, []string{name, site.Site, site.SiteNumber, site.APIBaseURL})
}

func TestRunCommandsEndToEnd(t *testing.T) {
	srv := oracle.NewMockServer()
	defer srv.Close()
	common := func(format string) commonFlags {
		return commonFlags{
			company: careersURL(srv.URL),
			timeout: time.Second,
			format:  format,
		}
	}

	var out bytes.Buffer
	require.NoError(t, runSearch(t.Context(), searchFlags{commonFlags: common("json"), limit: 3}, commandEnv{httpClient: srv.Client(), out: &out}))
	var res oracle.SearchResult
	require.NoError(t, json.Unmarshal(out.Bytes(), &res))
	assert.Equal(t, 1330, res.Total)
	require.Len(t, res.Jobs, 3)
	assert.Equal(t, "361564", res.Jobs[0].ID)
	assert.Equal(t, "Cardiologist - Echo / Imaging", res.Jobs[0].Title)

	out.Reset()
	require.NoError(t, runFacets(t.Context(), facetsFlags{commonFlags: common("json")}, commandEnv{httpClient: srv.Client(), out: &out}))
	var facets map[oracle.Facet][]oracle.FacetOption
	require.NoError(t, json.Unmarshal(out.Bytes(), &facets))
	assert.Equal(t, []string{
		"7",
		"300000034547579",
		"1",
	}, []string{
		facets[oracle.FacetPostingDate][0].ID,
		facets[oracle.FacetWorkLocation][0].ID,
		facets[oracle.FacetOrganization][0].ID,
	})

	out.Reset()
	require.NoError(t, runDetail(t.Context(), detailFlags{
		commonFlags: common("text"),
		jobID:       "386920",
	}, commandEnv{
		httpClient: srv.Client(),
		out:        &out,
	}))
	for _, want := range []string{"Senior Analyst - ATS", "Access Technologies and Systems", "/job/386920"} {
		assert.Contains(t, out.String(), want)
	}

	err := runDetail(t.Context(), detailFlags{
		commonFlags: common("json"),
		jobID:       "999999999999",
	}, commandEnv{
		httpClient: srv.Client(),
		out:        &bytes.Buffer{},
	})
	assert.True(t, errors.Is(err, oracle.ErrJobNotFound))
}

func TestCommandValidation(t *testing.T) {
	env := commandEnv{out: &bytes.Buffer{}}
	assert.ErrorContains(t, runSearch(t.Context(), searchFlags{commonFlags: commonFlags{timeout: time.Second}, limit: 20}, env), "--company is required")
	assert.ErrorContains(t, runDetail(t.Context(), detailFlags{commonFlags: commonFlags{
		company: "Mayo Clinic",
		timeout: time.Second,
	}}, env), "--id is required")
	assert.ErrorContains(t, runSearch(t.Context(), searchFlags{
		commonFlags: commonFlags{company: "Mayo Clinic", timeout: 0},
		limit:       20,
	}, env), "--timeout must be greater than zero")
	assert.ErrorContains(t, runSearch(t.Context(), searchFlags{
		commonFlags: commonFlags{company: "Mayo Clinic", timeout: time.Second},
		limit:       101,
	}, env), "--limit must be between 1 and 100")
}
