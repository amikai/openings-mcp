package main

import (
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/amikai/openings-mcp/internal/ats"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/peterbourgon/ff/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// update regenerates testdata/company_collisions.txt from the current
// production rosters. Run with:
//
//	go test ./cmd/openings-mcp -run TestCompanyCollisionReport -update
var update = flag.Bool("update", false, "regenerate the collision-report golden file")

// collisionGoldenPath is the golden file TestCompanyCollisionReport compares
// against. NewRegistry no longer fails on a cross-adapter slug or name
// collision, so this report is what keeps new ones visible.
const collisionGoldenPath = "testdata/company_collisions.txt"

type writeCloser struct{ io.Writer }

func (writeCloser) Close() error { return nil }

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func listServerTools(t *testing.T, server *mcp.Server) map[string]*mcp.Tool {
	t.Helper()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), st, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "smoke", Version: "v0"}, nil).Connect(t.Context(), ct, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cs.Close() })
	res, err := cs.ListTools(t.Context(), nil)
	require.NoError(t, err)
	got := make(map[string]*mcp.Tool, len(res.Tools))
	for _, tool := range res.Tools {
		got[tool.Name] = tool
	}
	return got
}

// Flags must beat the environment, and an unparseable env value must fail
// startup rather than silently falling back to the default.
func TestFlagsBeatEnvVars(t *testing.T) {
	const envKey = envVarPrefix + "_ENABLE_COMMAND_LOGGING"
	for _, tc := range []struct {
		name    string
		args    []string
		env     string
		want    bool
		wantErr bool
	}{
		{name: "unset", want: false},
		{name: "flag only", args: []string{"--enable-command-logging"}, want: true},
		{name: "env true", env: "true", want: true},
		{name: "env 1", env: "1", want: true},
		{name: "env false", env: "false", want: false},
		{name: "flag false overrides env true", args: []string{"--enable-command-logging=false"}, env: "true", want: false},
		{name: "flag true overrides env false", args: []string{"--enable-command-logging"}, env: "false", want: true},
		{name: "unparseable env fails", env: "on", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.env != "" {
				t.Setenv(envKey, tc.env)
			}
			fs := ff.NewFlagSet("openings-mcp")
			got := fs.BoolLong("enable-command-logging", "usage")
			err := (&ff.Command{Name: "openings-mcp", Flags: fs}).Parse(tc.args, ff.WithEnvVarPrefix(envVarPrefix))
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, *got)
		})
	}
}

func TestServerListsJobTools(t *testing.T) {
	server, err := newProviderServer(discardLogger(), nil)
	require.NoError(t, err)
	got := listServerTools(t, server)

	for _, name := range []string{
		"amazon_search_jobs", "amazon_get_job_detail", "104_search_jobs", "104_get_job_detail",
		"apple_search_jobs", "apple_get_job_detail", "cake_search_jobs", "cake_get_job_detail",
		"tsmc_search_jobs", "tsmc_get_job_detail", "google_search_jobs", "google_get_job_detail",
		"linkedin_search_jobs", "linkedin_get_job_detail", "indeed_search_jobs", "indeed_get_job_detail",
		"jobindex_search_jobs", "jobindex_get_job_detail", "mynavi_search_jobs", "mynavi_get_job_detail",
		"freehire_search_jobs", "freehire_get_job_facets", "freehire_search_companies", "freehire_get_job_detail",
		"search_jobs_by_company", "get_filters_by_company", "get_job_detail_by_company",
	} {
		tool := got[name]
		require.NotNil(t, tool, name)
		assert.NotEmpty(t, tool.Description, name)
		assert.NotNil(t, tool.InputSchema, name)
		assert.NotNil(t, tool.OutputSchema, name)
		require.NotNil(t, tool.Annotations, name)
		assert.NotEmpty(t, tool.Annotations.Title, name)
		assert.True(t, tool.Annotations.ReadOnlyHint, name)
	}

	companyTool := got["search_jobs_by_company"]
	assert.Equal(t, "Search official job postings for a specific company.", companyTool.Description)
	assert.Equal(t, "Get company-specific filters when a job search needs narrowing beyond query and location.", got["get_filters_by_company"].Description)
	companyProps := companyTool.InputSchema.(map[string]any)["properties"].(map[string]any)
	companyProp := companyProps["company"].(map[string]any)
	assert.Equal(t, float64(1), companyProp["minLength"])
	for _, s := range []string{
		"recognized public careers-page URL",
		"Other careers URLs are unsupported",
		"some career systems accept URLs only for companies in the curated roster",
	} {
		assert.Contains(t, companyProp["description"], s)
	}
	assert.NotContains(t, companyProp["description"], "Eightfold")
	assert.NotContains(t, companyProp["description"], "SuccessFactors")
	filterValues := companyProps["filters"].(map[string]any)["additionalProperties"].(map[string]any)
	assert.Equal(t, float64(1), filterValues["minItems"])
	assert.Equal(t, true, filterValues["uniqueItems"])
	assert.Equal(t, float64(1), companyProps["page"].(map[string]any)["default"])
	assert.NotContains(t, companyTool.OutputSchema.(map[string]any)["properties"].(map[string]any), "next_cursor")

	const retryInstruction = "If the company is ambiguous, retry with one of the careers URLs listed in the error."
	for _, name := range []string{"search_jobs_by_company", "get_filters_by_company", "get_job_detail_by_company"} {
		desc := got[name].InputSchema.(map[string]any)["properties"].(map[string]any)["company"].(map[string]any)["description"]
		assert.Contains(t, desc, retryInstruction, name)
	}

	indeedTool := got["indeed_search_jobs"]
	assert.Equal(t, "Search job postings on Indeed.", indeedTool.Description)
	assert.Equal(t, "Get full details for an Indeed job posting.", got["indeed_get_job_detail"].Description)
	indeedProps := indeedTool.InputSchema.(map[string]any)["properties"].(map[string]any)
	assert.Equal(t, "Taiwan", indeedProps["country"].(map[string]any)["default"])
	assert.Equal(t, float64(25), indeedProps["radius_miles"].(map[string]any)["default"])
}

func TestServerInstructionsDisambiguateCompanyAndSourceRouting(t *testing.T) {
	for _, s := range []string{
		"A company name by itself is not a source selection.",
		"recognized public careers-page URLs from the career systems this server supports",
		"some career systems accept URLs only for companies already in the curated roster",
		"never let it stand in for a first-party source that exists",
		"freehire_search_jobs can return the same posting as search_jobs_by_company or as a company's own tool",
		"dedupe by URL and keep the first-party row",
		"retry the same tool with one of the listed careers URLs, not with the original name",
	} {
		assert.Contains(t, serverInstructions, s)
	}
	for _, s := range []string{"Eightfold", "SuccessFactors", "When the user names a site or company, use that provider's tools."} {
		assert.NotContains(t, serverInstructions, s)
	}
	// Company routing is ordered first-party first: a company's own tools,
	// then the unified roster, then freehire, then the keyword boards.
	// freehire crawls the same employer boards, so a company that has a
	// first-party tool here must not be answered from freehire's snapshot.
	firstParty := strings.Index(serverInstructions, "If that company has its own tools here")
	unified := strings.Index(serverInstructions, "Otherwise try search_jobs_by_company")
	freehire := strings.Index(serverInstructions, "Only if neither covers the company, try freehire")
	boards := strings.Index(serverInstructions, "Fall back to the keyword boards")
	require.Positive(t, firstParty)
	assert.Less(t, firstParty, unified)
	assert.Less(t, unified, freehire)
	assert.Less(t, freehire, boards)
}

func TestRunStdioAndStreamableHTTP(t *testing.T) {
	err := runStdio(&mcp.IOTransport{Reader: io.NopCloser(strings.NewReader("")), Writer: writeCloser{io.Discard}}, discardLogger(), nil)
	require.NoError(t, err)

	server, err := newProviderServer(discardLogger(), nil)
	require.NoError(t, err)
	httpServer := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true}))
	defer httpServer.Close()

	session, err := mcp.NewClient(&mcp.Implementation{
		Name:    "smoke",
		Version: "v0",
	}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: httpServer.URL}, nil)
	require.NoError(t, err)
	defer session.Close()
	res, err := session.ListTools(t.Context(), nil)
	require.NoError(t, err)
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	assert.Contains(t, names, "search_jobs_by_company")
	assert.Contains(t, names, "linkedin_search_jobs")
}

func TestATSRegistryIncludesAdapters(t *testing.T) {
	registry, err := newATSRegistry(http.DefaultClient, http.DefaultClient, nil)
	require.NoError(t, err)
	for _, tc := range []struct{ input, adapter, slug string }{
		{"Teamtailor", "teamtailor", "career.teamtailor.com"},
		{"https://unlisted.na.teamtailor.com/jobs", "teamtailor", "unlisted.na.teamtailor.com"},
		{"Mayo Clinic", "oracle", "fa-euwp-saasfaprod1.fa.ocs.oraclecloud.com/CX_1"},
		{
			"https://fa-example.fa.us2.oraclecloud.com/hcmUI/CandidateExperience/en/sites/Acme/jobs",
			"oracle",
			"https://fa-example.fa.us2.oraclecloud.com/hcmUI/CandidateExperience/en/sites/Acme/jobs",
		},
		{"Routine Labs", "join", "routinelabs"},
		{"https://join.com/companies/routinelabs", "join", "routinelabs"},
		{"Concept2", "bamboohr", "concept2"},
		{"https://unlisted.bamboohr.com/careers", "bamboohr", "unlisted"},
	} {
		res, err := registry.Resolve(tc.input)
		require.NoError(t, err, tc.input)
		a, slug, ok := res.Single()
		require.True(t, ok, tc.input)
		assert.Equal(t, tc.adapter, a.Name(), tc.input)
		assert.Equal(t, tc.slug, slug, tc.input)
	}
}

// TestATSCareersURLRoundTripsThroughRegistry sweeps every roster entry of
// every production adapter: its rendered [ats.Adapter.CareersURL] must
// resolve, through the same registry the server actually runs, back to the
// (adapter, slug) it came from. Resolving through the registry rather than
// the originating adapter alone matters because Resolve polls every
// registered adapter's ParseCareersURL in order — a URL that round-trips
// within its own adapter could still be shadowed by a different adapter
// registered earlier.
//
// The enumerated ok=false set is asserted exactly (currently empty): every
// roster row of every adapter renders a URL today, so both a renderer
// regressing to ok=false and an unnamed new exemption fail this test rather
// than being silently absorbed.
func TestATSCareersURLRoundTripsThroughRegistry(t *testing.T) {
	adapters, err := atsAdapters(http.DefaultClient, http.DefaultClient, nil)
	require.NoError(t, err)
	registry, err := ats.NewRegistry(adapters...)
	require.NoError(t, err)
	for _, a := range adapters {
		for _, c := range a.Roster() {
			careersURL, ok := a.CareersURL(c.Slug)
			if !assert.True(t, ok, "unexpected ok=false entry %s:%s", a.Name(), c.Slug) {
				continue
			}
			res, err := registry.Resolve(careersURL)
			if !assert.NoError(t, err, "%s %q: resolve %q", a.Name(), c.Slug, careersURL) ||
				!assert.False(t, res.IsAmbiguous(), "%s %q: resolve %q", a.Name(), c.Slug, careersURL) {
				continue
			}
			gotAdapter, gotSlug, ok := res.Select(0)
			if assert.True(t, ok, "%s %q: resolve %q", a.Name(), c.Slug, careersURL) {
				assert.Equal(t, a.Name(), gotAdapter.Name(), "%s %q: resolve %q", a.Name(), c.Slug, careersURL)
				assert.Equal(t, c.Slug, gotSlug, "%s %q: resolve %q", a.Name(), c.Slug, careersURL)
			}
		}
	}
}

// TestCompanyCollisionReport walks every roster entry of every production
// adapter (the same atsAdapters enumeration TestATSCareersURLRoundTripsThroughRegistry
// uses) and resolves both its slug and its display name through the
// production registry. Any input that resolves to multiple candidates is a
// collision, recorded as one line in testdata/company_collisions.txt.
//
// It keys by Resolve rather than by a private normalizer: internal/ats is
// out of scope for this slice, and a reimplemented normalizer could drift
// from the one the resolver actually uses, pinning a baseline that
// describes collisions callers don't actually experience.
func TestCompanyCollisionReport(t *testing.T) {
	adapters, err := atsAdapters(http.DefaultClient, http.DefaultClient, nil)
	require.NoError(t, err)
	registry, err := ats.NewRegistry(adapters...)
	require.NoError(t, err)

	findings := make(map[string][]ats.CompanyCandidate)
	probed := make(map[string]bool)
	for _, a := range adapters {
		for _, c := range a.Roster() {
			for _, probe := range []string{c.Slug, c.Name} {
				if probed[probe] {
					continue
				}
				probed[probe] = true
				res, err := registry.Resolve(probe)
				require.NoError(t, err)
				if res.IsAmbiguous() {
					findings[probe] = res.Candidates()
				}
			}
		}
	}
	inputs := make([]string, 0, len(findings))
	for input := range findings {
		inputs = append(inputs, input)
	}
	slices.Sort(inputs)
	var b strings.Builder
	for _, input := range inputs {
		b.WriteString(input)
		for _, c := range findings[input] {
			fmt.Fprintf(&b, "\t%s|%s|%s", c.Provider, c.Name, c.CareersURL)
		}
		b.WriteString("\n")
	}
	got := b.String()
	if *update {
		require.NoError(t, os.WriteFile(collisionGoldenPath, []byte(got), 0o644))
		return
	}
	want, err := os.ReadFile(collisionGoldenPath)
	require.NoError(t, err)
	if got != string(want) {
		t.Errorf("%s is stale; regenerate with `go test ./cmd/openings-mcp -run TestCompanyCollisionReport -update`.\n\nExpected content:\n%s", collisionGoldenPath, got)
	}
}

func TestHTTPFlag(t *testing.T) {
	var f httpFlag
	require.Error(t, f.Set(""))
	assert.False(t, f.enabled)
	require.NoError(t, f.Set("true"))
	assert.True(t, f.enabled)
	assert.Equal(t, defaultHTTPAddr, f.addr)
	require.NoError(t, f.Set(":9000"))
	assert.True(t, f.enabled)
	assert.Equal(t, ":9000", f.addr)

	t.Setenv(envVarPrefix+"_HTTP", "")
	fs := ff.NewFlagSet("openings-mcp")
	_, err := fs.AddFlag(ff.FlagConfig{LongName: "http", Value: &httpFlag{addr: defaultHTTPAddr}, NoPlaceholder: true})
	require.NoError(t, err)
	require.ErrorContains(t, (&ff.Command{Name: "openings-mcp", Flags: fs}).Parse(nil, ff.WithEnvVarPrefix(envVarPrefix)), "empty value")
}
