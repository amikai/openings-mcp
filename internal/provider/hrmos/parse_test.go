package hrmos

import (
	"bytes"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mustDoc(t *testing.T, raw []byte) *goquery.Document {
	t.Helper()
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(raw))
	require.NoError(t, err)
	return doc
}

func TestParseJobsHTML(t *testing.T) {
	got, err := parseJobsHTML(mustDoc(t, mustMock("jobs_p1_rsp.html")))
	require.NoError(t, err)
	assert.Equal(t, [3]int{203, 100, 3}, [3]int{got.Total, len(got.Jobs), got.MaxPage})
	// A NAMED fixture job: locations must equal the sg-tag-location chip
	// verbatim, including the 他(N) suffix — never collapsed to a bare facet
	// chip like "東京" alone (fact 17).
	job := got.Jobs[0]
	assert.Equal(t, "00000des01", job.ID)
	assert.Equal(t, "https://hrmos.co/pages/moneyforward/jobs/00000des01", job.URL)
	assert.NotEmpty(t, job.Title)
	assert.NotEmpty(t, job.Description)
	assert.Contains(t, job.Chips, "東京")
	assert.Equal(t, "東京都港区芝浦3-1-21 msb Tamachi 田町ステーションタワーS 21F 他(3)", job.Location)

	p4, err := parseJobsHTML(mustDoc(t, mustMock("jobs_p4_rsp.html")))
	require.NoError(t, err)
	assert.Equal(t, [3]int{0, 0, 3}, [3]int{p4.Total, len(p4.Jobs), p4.MaxPage})

	nf, err := parseJobsHTML(mustDoc(t, mustMock("jobs_nofacets_rsp.html")))
	require.NoError(t, err)
	assert.Equal(t, [3]int{86, 86, 0}, [3]int{nf.Total, len(nf.Jobs), len(nf.Facets)})
	// Fact 17: the sg-tag-location chip occurs exactly once per job. Its text is
	// normally a full address, but at least one live posting in this capture has
	// the chip present with empty text (an employer left the address field
	// blank) — the parser must not error or drop the job over that, so most
	// jobs still carry a non-empty location.
	nonEmpty := 0
	for _, j := range nf.Jobs {
		if j.Location != "" {
			nonEmpty++
		}
	}
	assert.Greater(t, nonEmpty, len(nf.Jobs)-2)

	doc := mustDoc(t, []byte(`<li class="pg-list-cassette"><a href="https://hrmos.co/other/path"><h2>t</h2></a></li>`))
	_, err = parseJobCassette(doc.Find("li.pg-list-cassette").First())
	assert.Error(t, err)
}

func TestParseJobDetailHTML(t *testing.T) {
	got, err := parseJobDetailHTML(
		mustDoc(t, mustMock("job_detail_salary_rsp.html")),
		MockJobIDSalary,
		"https://hrmos.co/pages/visional/jobs/0000381",
	)
	require.NoError(t, err)
	assert.Equal(t, [4]string{"JPY", "6000000", "10000000", "YEAR"}, [4]string{got.SalaryCurrency, got.SalaryMin, got.SalaryMax, got.SalaryUnit})
	require.Len(t, got.Locations, 1)
	// visional's addressLocality retains the bracketed office label prefix
	// (fact 17's detail-page counterpart).
	assert.Contains(t, got.Locations[0].Locality, "［渋谷本社］")
	assert.NotEmpty(t, got.JobInfo)
	assert.NotEmpty(t, got.CompanyInfo)

	got2, err := parseJobDetailHTML(
		mustDoc(t, mustMock("job_detail_rsp.html")),
		MockJobID,
		"https://hrmos.co/pages/moneyforward/jobs/0000265",
	)
	require.NoError(t, err)
	assert.Equal(t, [4]string{}, [4]string{got2.SalaryCurrency, got2.SalaryMin, got2.SalaryMax, got2.SalaryUnit})
}
