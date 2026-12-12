package engage

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/amikai/openings-mcp/internal/provider/roster"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestClient(t *testing.T) *Client {
	t.Helper()
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	return NewClient(srv.URL, srv.Client())
}

func parseDoc(t *testing.T, html string) *goquery.Document {
	t.Helper()
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	require.NoError(t, err)
	return doc
}

func TestBoardJobAndCompanies(t *testing.T) {
	c, ctx := newTestClient(t), t.Context()

	got, err := c.Board(ctx, MockSlug)
	require.NoError(t, err)
	assert.Equal(t, MockSlug, got.Slug)
	require.Len(t, got.Categories, 2)
	assert.Equal(t, "中途採用", got.Categories[0].Name)
	assert.True(t, got.Categories[0].AtCap)
	assert.True(t, got.AnyAtCap())
	assert.Len(t, got.Categories[0].Jobs, CategoryCap)
	assert.Equal(t, "アルバイト・パート採用", got.Categories[1].Name)
	assert.False(t, got.Categories[1].AtCap)
	assert.Len(t, got.Categories[1].Jobs, 7)
	job := got.Categories[0].Jobs[0]
	assert.Equal(t, []string{"17046487", "中途採用"}, []string{job.WorkID, job.EmploymentType})
	assert.NotEmpty(t, job.Title)
	assert.NotEmpty(t, job.Salary)
	assert.NotEmpty(t, job.Area)
	assert.False(t, job.LastUpdated.IsZero())
	assert.Len(t, got.Jobs(), 107)

	capBoard, err := c.Board(ctx, MockCapSlug)
	require.NoError(t, err)
	assert.True(t, capBoard.Categories[0].AtCap)
	assert.True(t, capBoard.AnyAtCap())
	assert.Equal(t, CategoryCap, len(capBoard.Categories[0].Jobs))

	minBoard, err := c.Board(ctx, MockMinimalSlug)
	require.NoError(t, err)
	assert.False(t, minBoard.Categories[0].AtCap || minBoard.AnyAtCap())
	assert.Len(t, minBoard.Jobs(), 1)

	_, err = c.Board(ctx, MockUnknownSlug)
	require.ErrorIs(t, err, ErrBoardNotFound)

	d, err := c.Job(ctx, MockSlug, MockWorkID)
	require.NoError(t, err)
	assert.Equal(t, []string{MockWorkID, "FULL_TIME"}, []string{d.WorkID, d.EmploymentType})
	assert.Contains(t, d.DescriptionHTML, "NOVA")
	assert.False(t, d.DatePosted.IsZero())
	assert.NotEmpty(t, d.Organization.Name)
	assert.NotEmpty(t, d.Location.Region)
	assert.True(t, d.DirectApply)
	assert.Equal(t, []Salary{{Currency: "JPY", UnitText: "YEAR", MinValue: "3600000"}}, d.Salaries)
	assert.True(t, slices.ContainsFunc(d.Sections, func(s Section) bool { return s.Heading == "応募資格・条件" && s.Text != "" }))

	_, err = c.Job(ctx, MockSlug, MockUnknownWorkID)
	require.ErrorIs(t, err, ErrJobNotFound)
	_, err = c.Job(ctx, MockSlug, "")
	require.Error(t, err)

	// A posting rendered without a JSON-LD block: the HTML fallback must still
	// recover the headline, employer, and section bodies. Fields that exist only
	// in the JSON-LD have no HTML equivalent and stay zero.
	d2, err := c.Job(ctx, MockNoJSONLDSlug, MockNoJSONLDWorkID)
	require.NoError(t, err)
	assert.Equal(t, []string{MockNoJSONLDWorkID, "コーダーエンジニア", "株式会社アスパーク"}, []string{d2.WorkID, d2.Title, d2.Organization.Name})
	assert.NotEmpty(t, d2.Sections)
	assert.Empty(t, d2.DescriptionHTML)
	assert.True(t, d2.DatePosted.IsZero())
	assert.Empty(t, d2.EmploymentType)
	assert.Empty(t, d2.Salaries)

	p1, err := c.Companies(ctx, 1, 0)
	require.NoError(t, err)
	assert.Equal(t, 1031581, p1.TotalCount)
	assert.True(t, p1.HasMore)
	rec := p1.Records[0]
	assert.Equal(t, MockSlug, rec.Slug)
	assert.NotEmpty(t, rec.Name)
	assert.NotEmpty(t, rec.OfficialName)
	assert.NotZero(t, rec.CompanyID)
	assert.NotEmpty(t, rec.WorkID)
	// The p_t/f_t stitch: page 2 requires the previous page's TotalCount, not a
	// caller-chosen offset (see API.md).
	p2, err := c.Companies(ctx, 2, p1.TotalCount)
	require.NoError(t, err)
	assert.NotEmpty(t, p2.Records)
	_, err = c.Companies(ctx, 2, 0)
	require.Error(t, err)
}

func TestParseAndCompaniesSeed(t *testing.T) {
	// A dt.category with no dd.dataArea following it: everything else being
	// equal, this still means selector drift or a genuinely job-less board, both
	// of which engage never serves live (see the package doc).
	for _, html := range []string{
		`<html><body>not a board</body></html>`,
		`<dl class="jobList"><dt class="category">中途採用</dt></dl>`,
	} {
		_, err := parseBoard(parseDoc(t, html))
		require.ErrorIs(t, err, ErrEmptyBoard)
	}
	for _, tc := range []struct {
		raw  json.RawMessage
		want []Salary
	}{
		{
			json.RawMessage(`{"@type":"MonetaryAmount","currency":"JPY","value":{"unitText":"YEAR","minValue":"3600000"}}`),
			[]Salary{{Currency: "JPY", UnitText: "YEAR", MinValue: "3600000"}},
		},
		// cookbiz_jobs publishes both an annual and a monthly figure for the same
		// posting: baseSalary is an array there, not a single object.
		{
			json.RawMessage(`[{"currency":"JPY","value":{"unitText":"YEAR","minValue":"2520000","maxValue":"4200000"}},{"currency":"JPY","value":{"unitText":"MONTH","minValue":"210000","maxValue":"350000"}}]`),
			[]Salary{{"JPY", "YEAR", "2520000", "4200000"}, {"JPY", "MONTH", "210000", "350000"}},
		},
		{nil, nil},
		{json.RawMessage(`null`), nil},
	} {
		got, err := parseSalaries(tc.raw)
		require.NoError(t, err)
		assert.Equal(t, tc.want, got)
	}
	for _, html := range []string{
		`<html><body>not a detail page</body></html>`,
		`<script type="application/ld+json">{"@type":"Organization"}</script>`,
	} {
		_, err := parseJobDetail(parseDoc(t, html))
		require.Error(t, err)
	}
	assert.False(t, parseBoardDate("2026/7/16").IsZero())
	assert.True(t, parseBoardDate("").IsZero())
	assert.True(t, parseBoardDate("not a date").IsZero())

	require.NotEmpty(t, Companies)
	seen := map[string]string{}
	for _, co := range Companies {
		assert.NotEmpty(t, co.Name)
		assert.NotEmpty(t, co.Slug)
		prev, dup := seen[strings.ToLower(co.Slug)]
		assert.False(t, dup, "duplicate slug %q: %q and %q", co.Slug, prev, co.Name)
		seen[strings.ToLower(co.Slug)] = co.Name
		assert.Equal(t, co.Name, CompaniesBySlug[co.Slug].Name)
	}
	assert.Equal(t, "https://en-gage.net/example_jobs/", Company{Name: "Example", Slug: "example_jobs"}.CareersURL())
	for _, tc := range []struct{ name, yaml, want string }{
		{"dup slug", "- {company: Acme Inc, slug: acme}\n- {company: Acme Inc Two, slug: acme}\n", "duplicate slug"},
		{"dup name", "- {company: Acme Inc, slug: acme}\n- {company: ACME INC, slug: acme-two}\n", "duplicate company name"},
		{"invalid slug", "- {company: Acme Inc, slug: Acme_Inc}\n", "invalid slug"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := roster.Load([]byte(tc.yaml), companySpec)
			require.ErrorContains(t, err, tc.want)
		})
	}
}
