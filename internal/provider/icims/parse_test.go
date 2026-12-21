package icims

import (
	"bytes"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func parseDoc(t *testing.T, html []byte) *goquery.Document {
	t.Helper()
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(html))
	require.NoError(t, err)
	return doc
}

func TestParseSearchFixtures(t *testing.T) {
	res, err := parseSearchHTML(parseDoc(t, mustMock("search_rsp.html")))
	require.NoError(t, err)
	assert.Equal(t, [3]int{1, 3, 3}, [3]int{res.TotalPages, res.PageSize, len(res.Jobs)})
	assert.Equal(t, Job{ID: "1977", Slug: "senior-product-manager", Title: "Senior Product Manager", Location: "US-TX-Austin"}, res.Jobs[0])
	require.NotEmpty(t, res.Locations)
	assert.Equal(t, "12781-12827-Austin", res.Locations[0].Value)
	assert.Contains(t, res.Locations[0].Label, "Austin")
	assert.Contains(t, res.Categories, SelectOption{Value: "36942", Label: "Technology - Product Management"})
	assert.Contains(t, res.PositionTypes, SelectOption{Value: "2049", Label: "Full-Time"})

	// The date span's title attribute carries the absolute timestamp; the
	// visible text is only relative ("3 weeks ago").
	posted, err := parseSearchHTML(parseDoc(t, mustMock("search_posted_rsp.html")))
	require.NoError(t, err)
	require.Len(t, posted.Jobs, 1)
	assert.Equal(t, [2]string{"167924", "6/25/2026 4:15 PM"}, [2]string{posted.Jobs[0].ID, posted.Jobs[0].PostedAt})

	empty, err := parseSearchHTML(parseDoc(t, mustMock("search_no_results_rsp.html")))
	require.NoError(t, err)
	assert.Equal(t, [3]int{0, 0, 1}, [3]int{len(empty.Jobs), empty.PageSize, empty.TotalPages})
}

func TestMatchLocationOptions(t *testing.T) {
	opts := []SelectOption{{"12781-12827-Austin", "TX Austin US"}, {"12781-12830-Lorton", "VA Lorton US"}}
	realistic := []SelectOption{
		{"1-1-Titusville", "FL,Titusville"}, {"1-2-Columbus", "OH,Columbus"},
		{"1-3-King-of-Prussia", "PA,King of Prussia"}, {"1-4-Los-Angeles", "CA,Los Angeles"}, {"1-5-Indianapolis", "IN,Indianapolis"},
	}
	for _, tc := range []struct {
		opts []SelectOption
		text string
		want []string
	}{
		{opts, "Austin", []string{"12781-12827-Austin"}},
		{opts, "12781-12830-Lorton", []string{"12781-12830-Lorton"}},
		// Broad country match must retain every US option, not collapse to one city.
		{opts, "US", []string{"12781-12827-Austin", "12781-12830-Lorton"}},
		{opts, "Seattle", nil},
		// Substring trap: "us" is embedded in "Austin" but must not match the
		// value alone when the label has no separate US token.
		{[]SelectOption{{"1-1-Austin", "Austin TX"}}, "US", nil},
		// State code must be a full token, not a substring of a city name.
		{[]SelectOption{{"1-1-Orlando", "Orlando FL"}}, "OR", nil},
		{realistic, "US", nil},
		{realistic, "CA", []string{"1-4-Los-Angeles"}},
		{realistic, "IN", []string{"1-5-Indianapolis"}},
		{realistic, "Los Angeles", []string{"1-4-Los-Angeles"}},
	} {
		assert.Equal(t, tc.want, MatchLocationOptions(tc.opts, tc.text), tc.text)
	}
	assert.True(t, LooksLikeLocationValue("12781-12827-Austin"))
	assert.False(t, LooksLikeLocationValue("Austin"))
	assert.False(t, LooksLikeLocationValue("TX Austin US"))
}

func TestParseJobDetailCases(t *testing.T) {
	d, ok := parseJobDetailHTML(parseDoc(t, mustMock("job_detail_rsp.html")), "1977")
	require.True(t, ok)
	assert.Equal(t, [2]string{"Senior Product Manager", "FULL_TIME"}, [2]string{d.Title, d.EmploymentType})
	assert.Contains(t, d.Location, "Austin")
	assert.Contains(t, d.DescriptionHTML, "Overview")

	// Mirrors live Peraton job 168635: two jobLocation entries must both
	// survive, not just the first.
	multiPage := `<html><head><script type="application/ld+json">{"@context":"https://schema.org","@type":"JobPosting","title":"Systems Engineer","jobLocation":[{"@type":"Place","address":{"addressLocality":"Herndon","addressRegion":"VA","addressCountry":"US"}},{"@type":"Place","address":{"addressLocality":"Annapolis Junction","addressRegion":"MD","addressCountry":"US"}}]}</script></head><body></body></html>`
	d2, ok := parseJobDetailHTML(parseDoc(t, []byte(multiPage)), "168635")
	require.True(t, ok)
	assert.Equal(t, "Herndon, VA, US; Annapolis Junction, MD, US", d2.Location)

	nfDoc := parseDoc(t, mustMock("job_detail_not_found_rsp.html"))
	_, ok = parseJobDetailHTML(nfDoc, "999999999")
	assert.False(t, ok)
	assert.True(t, isSearchLikeDetailBody(nfDoc))

	// Portals without JobPosting JSON-LD still render the iframe chrome
	// (h1.iCIMS_Header + expandable description sections).
	portalPage := `<html><body><div class="container-fluid iCIMS_JobsTable"><div class="row"><div class="col-xs-12 title"><h1 class="iCIMS_Header">Event Bartender | Part-Time</h1></div><div class="col-xs-6 header left"><span class="sr-only field-label">Location</span><span>US-TX-Lubbock</span></div><div class="col-xs-6 header right"><span title="7/16/2026 5:21 PM">15 minutes ago</span></div></div><div class="iCIMS_Expandable_Text"><p>Oak View Group (OVG) is the global leader.</p></div><div class="iCIMS_Expandable_Text"><p>Responsibilities include setup.</p></div></div></body></html>`
	d3, ok := parseJobDetailHTML(parseDoc(t, []byte(portalPage)), "33322")
	require.True(t, ok)
	assert.Equal(t, [3]string{"Event Bartender | Part-Time", "US-TX-Lubbock", "7/16/2026 5:21 PM"}, [3]string{d3.Title, d3.Location, d3.PostedAtRaw})
	assert.Contains(t, d3.DescriptionHTML, "Oak View Group")
	assert.Contains(t, d3.DescriptionHTML, "Responsibilities include setup")

	id, slug := jobIDAndSlugFromHref("https://careers-buspatrol.icims.com/jobs/1977/senior-product-manager/job?in_iframe=1")
	assert.Equal(t, [2]string{"1977", "senior-product-manager"}, [2]string{id, slug})
	assert.False(t, strings.Contains(id, "/"))
}
