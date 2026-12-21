package synopsys

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const wantDescription = `We Are:

At Synopsys, we drive the innovations that shape the way we live and connect. Our technology is central to the Era of Pervasive Intelligence, from self-driving cars to learning machines. We lead in chip design, verification, and IP integration, empowering the creation of high-performance silicon chips and software content. Join us to transform the future through continuous technological innovation.

You Are:

You are a passionate and driven R&D Engineer with a deep understanding of data structures, algorithms, and their applications. You have a strong background in software development, particularly with C/C++ on UNIX/Linux platforms, and are eager to tackle complex, large-scale software code-based tool development. With a minimum of 8 years of related experience, you have honed your analytical, debugging, and problem-solving skills. You thrive in both self-directed and collaborative environments and are committed to continuous learning and exploration of new technologies. Your excellent communication skills in English enable you to effectively collaborate with team members and present your ideas clearly.

What You’ll Be Doing:

Supporting the existing functionality of our tools and continually enhancing their versatility, performance, and memory utilization while improving software quality.
Applying extensive knowledge of algorithms and data structure design to develop robust and efficient implementations that improve tool performance and customer adoption.
Interacting with other Synopsys R&D members and customers to understand their needs and product goals.
Contributing to the development of complex software code-based tools in a multi-person product development environment with high dependencies and tight schedules.
Exercising judgment in developing methods, techniques, and evaluation criteria to meet project goals.
Collaborating with a team of enthusiastic and creative engineers to drive innovation and excellence.
The Impact You Will Have:

Enhancing the performance and quality of our verification tools, leading to increased customer satisfaction and adoption.
Driving continuous improvement in software development processes and practices.
Contributing to the development of cutting-edge technologies that power innovations in various industries.
Helping Synopsys maintain its leadership position in the market by delivering high-performance solutions.
Influencing the direction and success of our hardware verification tools through your expertise and innovation.
Fostering a collaborative and innovative work environment that encourages growth and learning.
What You’ll Need:

A Bachelor’s degree in Electrical/Electronics/Computer-Science Engineering with a minimum of 5 years of related experience, or a Master’s degree with 3 years of relevant experience.
In-depth understanding of data structures, algorithms, and their applications.
Excellent software development experience with C/C++ on UNIX/Linux platforms.
Exposure to Python, TCL, and shell scripting languages is preferable.
Exposure to HDL languages like Verilog or System Verilog is desirable, with a willingness to learn their nuances.
Demonstrated history of good analytical, debugging, and problem-solving skills.
Experience with complex and large software code-based tool development.
Who You Are:

You are a motivated and enthusiastic engineer who excels in both independent and collaborative settings. You have a solid desire to learn and explore new technologies, and you exercise good judgment in developing methods and techniques to meet project goals. Your excellent written and oral communication skills in English enable you to collaborate effectively and present your ideas clearly. Special consideration will be given to candidates with a background in hardware functional verification and/or synthesis techniques, as well as knowledge of software specification, design processes, and regression testing.

The Team You’ll Be A Part Of:

You will join the Hardware Assisted Verification team at Synopsys, a group of dedicated and innovative engineers focused on developing and enhancing our verification tools. Our team is committed to pushing the boundaries of technology and delivering high-performance solutions that meet the needs of our customers. We work in a collaborative and dynamic environment, where creativity and innovation are encouraged and valued.

Rewards and Benefits:

We offer a comprehensive range of health, wellness, and financial benefits to cater to your needs. Our total rewards include both monetary and non-monetary offerings. Your recruiter will provide more details about the salary range and benefits during the hiring process.



#TPG

            
                    


At Synopsys, we want talented people of every background to feel valued and supported to do their best work. Synopsys considers all applicants for employment without regard to race, color, religion, national origin, gender, sexual orientation, age, military veteran status, or disability.`

func TestClientAndParse(t *testing.T) {
	wantJobs := func(flags bool) *JobsResponse {
		return &JobsResponse{
			TotalResults: 604,
			TotalPages:   300,
			CurrentPage:  1,
			HasJobs:      flags,
			HasContent:   flags,
			Jobs: []Job{
				{Title: "Staff Software Engineer", Location: "Bengaluru, India", Category: "Engineering", Posted: "03/31/2026", DisplayID: "16567", JobID: "93498496944", City: "bengaluru", Slug: "staff-software-engineer"},
				{Title: "Staff Software Engineer", Location: "Bengaluru, India", Category: "Engineering", Posted: "03/31/2026", DisplayID: "16566", JobID: "93498496928", City: "bengaluru", Slug: "staff-software-engineer"},
			},
		}
	}
	checkDetail := func(got *JobDetailResponse) {
		assert.Equal(t, "Staff Software Engineer", got.Title)
		assert.Equal(t, "2026-4-1", got.DatePosted)
		assert.Equal(t, []string{"Bengaluru, India"}, got.Locations)
		assert.Equal(t, "16567", got.DisplayID)
		assert.Equal(t, "Engineering", got.Category)
		assert.Equal(t, "Employee", got.HireType)
		assert.Equal(t, "No", got.RemoteEligible)
		assert.Equal(t, wantDescription, got.Description)
	}

	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c := NewClient(Config{BaseURL: srv.URL, HTTPClient: srv.Client()})

	got, err := c.Jobs(t.Context(), &JobsRequest{Keywords: "software engineer"})
	require.NoError(t, err)
	assert.Equal(t, wantJobs(true), got)

	det, err := c.JobDetail(t.Context(), MockCity, MockSlug, MockJobID)
	require.NoError(t, err)
	checkDetail(det)

	locs, err := c.ResolveLocation(t.Context(), MockLocationTerm)
	require.NoError(t, err)
	require.Len(t, locs, 1)
	assert.Equal(t, "Bengaluru, Karnataka, India", locs[0].Value)
	// An unrecognized place is HTTP 200 with an empty array, not an error.
	empty, err := c.ResolveLocation(t.Context(), "not a place")
	require.NoError(t, err)
	assert.Empty(t, empty)
	assert.Equal(t, "https://careers.synopsys.com/job/bengaluru/staff-software-engineer/44408/93498496944", Job{City: MockCity, Slug: MockSlug, JobID: MockJobID}.URL())

	// hasJobs=true with zero parseable cards means the results markup changed
	// (or a challenge slipped through); that must not look like an empty search.
	emptySrv := httptest.NewServer(mockhttp.JSON([]byte(`{"filters":"","results":"<section id=\"search-results\"></section>","hasJobs":true,"hasContent":true}`)))
	t.Cleanup(emptySrv.Close)
	_, err = NewClient(Config{BaseURL: emptySrv.URL, HTTPClient: emptySrv.Client()}).Jobs(t.Context(), &JobsRequest{Keywords: "software"})
	require.Error(t, err)

	data, err := os.ReadFile("testdata/jobs_rsp.json")
	require.NoError(t, err)
	var raw struct {
		Results string `json:"results"`
	}
	require.NoError(t, json.Unmarshal(data, &raw))
	parsed, err := parseSearchResults(raw.Results)
	require.NoError(t, err)
	assert.Equal(t, wantJobs(false), parsed)

	f, err := os.Open("testdata/job_detail_rsp.html")
	require.NoError(t, err)
	defer f.Close()
	doc, err := goquery.NewDocumentFromReader(f)
	require.NoError(t, err)
	det2, err := parseJobDetail(doc)
	require.NoError(t, err)
	checkDetail(det2)

	// Pages can carry several JSON-LD blocks; parsing must pick the JobPosting
	// one, not whichever comes first.
	doc, _ = goquery.NewDocumentFromReader(strings.NewReader(`<html><head><script type="application/ld+json">{"@type":"Organization","name":"Synopsys"}</script><script type="application/ld+json">{"@type":"JobPosting","title":"Staff Engineer","datePosted":"2026-01-02","identifier":"16567"}</script></head></html>`))
	det3, err := parseJobDetail(doc)
	require.NoError(t, err)
	assert.Equal(t, "Staff Engineer", det3.Title)
	assert.Equal(t, "16567", det3.DisplayID)

	doc, _ = goquery.NewDocumentFromReader(strings.NewReader(`<html><head><script type="application/ld+json">{"@type":"Organization","name":"Synopsys"}</script></head></html>`))
	_, err = parseJobDetail(doc)
	require.Error(t, err)
}
