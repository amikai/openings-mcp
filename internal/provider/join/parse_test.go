package join

import (
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveCompany(t *testing.T) {
	srv := NewMockServer()
	defer srv.Close()
	c := NewClient(srv.URL, srv.Client())

	got, err := c.ResolveCompany(t.Context(), MockJobSlug)
	require.NoError(t, err)
	assert.Equal(t, MockCompanyID, got.ID)
	assert.Equal(t, "Routine Labs", got.Name)
	assert.Equal(t, MockJobSlug, got.Slug)
}

func TestResolveCompanyNotFound(t *testing.T) {
	srv := NewMockServer()
	defer srv.Close()
	c := NewClient(srv.URL, srv.Client())

	_, err := c.ResolveCompany(t.Context(), "nonexistent-company-xyz")
	require.ErrorIs(t, err, ErrNotFound)
}

func TestBuildDescriptionLegacy(t *testing.T) {
	j := &nextDataJob{
		Intro:        "Intro text.",
		Tasks:        "Do things.",
		Requirements: "Know things.",
		Benefits:     "",
		Outro:        "",
	}
	got := buildDescription(j)
	assert.Contains(t, got, "Intro text.")
	assert.Contains(t, got, "## Tasks\n\nDo things.")
	assert.Contains(t, got, "## Skills\n\nKnow things.")
	assert.NotContains(t, got, "## Benefits")
}

func TestBuildDescriptionUnified(t *testing.T) {
	j := &nextDataJob{
		UnifiedDescription: true,
		Description:        "Whole body in one field.",
		Intro:              "should be ignored",
	}
	assert.Equal(t, "Whole body in one field.", buildDescription(j))
}

func TestParseIslandPageDataJobAndCompany(t *testing.T) {
	const html = `<!doctype html><html><head>
<script id="island-page-data" type="application/json">{
  "pageData": {
    "company": {"id": 30107, "name": "1KOMMA5˚", "domain": "1komma5grad"},
    "job": {
      "id": 17061816,
      "idParam": "17061816-ai-ops",
      "title": "AI Operations Intern",
      "companyId": 30107,
      "status": "ONLINE",
      "workplaceType": "ONSITE",
      "createdAt": "2026-12-22T10:03:40.850Z",
      "description": "<h2>About</h2><p>Build clean energy.</p>",
      "city": {"cityName": "Berlin", "countryName": "Deutschland"},
      "country": {"name": "Deutschland"},
      "category": {"name": "Engineering"},
      "employmentType": {"name": "Internship"}
    }
  }
}</script></head><body></body></html>`

	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	require.NoError(t, err)

	detail, err := parseJobDetailHTML(doc)
	require.NoError(t, err)
	assert.Equal(t, 17061816, detail.ID)
	assert.Equal(t, "17061816-ai-ops", detail.IdParam)
	assert.Equal(t, "AI Operations Intern", detail.Title)
	assert.Equal(t, "Berlin", detail.City)
	assert.Equal(t, "Deutschland", detail.Country)
	assert.Equal(t, "Engineering", detail.Category)
	assert.Equal(t, "Internship", detail.EmploymentType)
	assert.Contains(t, detail.Description, "Build clean energy.")

	company, err := parseCompanyHTML(doc)
	require.NoError(t, err)
	assert.Equal(t, 30107, company.ID)
	assert.Equal(t, "1KOMMA5˚", company.Name)
	assert.Equal(t, "1komma5grad", company.Slug)
}
