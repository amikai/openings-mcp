package mediatek

import (
	"encoding/json"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testClient(t *testing.T) *Client {
	t.Helper()
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	return NewClient(srv.URL, srv.Client())
}

func TestSearchCases(t *testing.T) {
	c := testClient(t)
	for _, tc := range []struct {
		name  string
		req   SearchRequest
		check func(*testing.T, *SearchResult)
	}{
		{"filtered", SearchRequest{Categories: []string{"9020"}, Locations: []string{"0000009256"}}, func(t *testing.T, got *SearchResult) {
			assert.Equal(t, 31, got.Pagination.TotalItems)
			require.Len(t, got.Jobs, 6)
			assert.Equal(t, "MTK120260629001", got.Jobs[0].ID)
			assert.Equal(t, "AI Software Tool Engineer", got.Jobs[0].Title)
			assert.Equal(t, "Software", got.Jobs[0].Category)
			assert.Equal(t, "9020", got.Jobs[0].CategoryCode)
			assert.Equal(t, "More than 2 Years Work Expe.", got.Jobs[0].WorkExperience)
			assert.Equal(t, "0003", got.Jobs[0].WorkExperienceCode)
			assert.Equal(t, "HsinChu", got.Jobs[0].Location)
			assert.Equal(t, "0000009256", got.Jobs[0].LocationCode)
		}},
		{"keyword", SearchRequest{Keyword: "AI"}, func(t *testing.T, got *SearchResult) {
			assert.Equal(t, 554, got.Pagination.TotalItems)
			require.Len(t, got.Jobs, 6)
			assert.Equal(t, "Sr. Manager – Data Center & B2B AI Marketing (US & Europe)", got.Jobs[0].Title)
		}},
		{"empty", SearchRequest{Keyword: "__mtk_no_such_job_20260720__"}, func(t *testing.T, got *SearchResult) {
			assert.Empty(t, got.Jobs)
			assert.Equal(t, 0, got.Pagination.TotalItems)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := c.Search(t.Context(), tc.req)
			require.NoError(t, err)
			tc.check(t, got)
		})
	}
}

func TestJobDetail(t *testing.T) {
	c := testClient(t)
	got, err := c.JobDetail(t.Context(), "MTK120220511000")
	require.NoError(t, err)
	assert.Equal(t, "MTK120220511000", got.ID)
	assert.Equal(t, JobURL("https://careers.mediatek.com/", "MTK120220511000"), "https://careers.mediatek.com/en/jobs/MTK120220511000")
	assert.Equal(t, "Web Front-End Engineer (contractor)", got.Title)
	assert.Equal(t, "Software", got.Category)
	assert.Equal(t, "HsinChu", got.Location)
	assert.Equal(t, "No Work Expe.", got.Experience)
	assert.Equal(t, "Bachelor's Degree", got.Education)
	assert.Contains(t, got.Description, "負責 Web 前端元件開發並完成交付")
	assert.Contains(t, got.Qualifications, "#必備條件")
	assert.Contains(t, got.Qualifications, "#加分條件")

	_, err = c.JobDetail(t.Context(), "MTK999999999999")
	assert.ErrorContains(t, err, "HTTP 500")
}

func TestValidationAndHelpers(t *testing.T) {
	c := NewClient("https://careers.mediatek.com", nil)
	for _, id := range []string{"", "123", "MTK-1", "MTK123/4"} {
		_, err := c.JobDetail(t.Context(), id)
		assert.ErrorContains(t, err, "expected company prefix followed by digits")
	}
	_, err := c.Search(t.Context(), SearchRequest{Page: -1})
	assert.ErrorContains(t, err, "page must be >= 1")
	_, err = c.Search(t.Context(), SearchRequest{Limit: 101})
	assert.ErrorContains(t, err, "limit must be between 1 and 100")

	raw, err := c.searchURL(searchInput{
		Locale: "en_US", Page: 2, Query: queryInput{Keywords: []string{"software", "engineer"}, Relation: "AND"},
		Filters: searchFilters{Categories: []string{"9020"}, Locations: []string{"0000009256"}}, SortBy: "publishedDate", Order: "DESC", Limit: 6,
	})
	require.NoError(t, err)
	u, err := url.Parse(raw)
	require.NoError(t, err)
	var input struct {
		JSON searchInput `json:"json"`
	}
	require.NoError(t, json.Unmarshal([]byte(u.Query().Get("input")), &input))
	assert.Equal(t, 2, input.JSON.Page)
	assert.Equal(t, []string{"software", "engineer"}, input.JSON.Query.Keywords)
	assert.Equal(t, []string{"9020"}, input.JSON.Filters.Categories)
	assert.Equal(t, []string{"0000009256"}, input.JSON.Filters.Locations)

	assert.Equal(t, queryInput{Keywords: []string{}, Relation: "AND"}, queryInfo(""))
	assert.Equal(t, queryInput{Keywords: []string{"software", "engineer"}, Relation: "AND"}, queryInfo("software AND engineer"))
	assert.Equal(t, queryInput{Keywords: []string{"software", "engineer"}, Relation: "OR"}, queryInfo("software OR engineer"))
}
