package google

import (
	"os"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func gJob(id, title, loc, level string, quals ...string) Job {
	return Job{
		ID:                    id,
		Title:                 title,
		Company:               "Google",
		Location:              loc,
		ExperienceLevel:       level,
		MinimumQualifications: quals,
	}
}

const (
	locTPE = "Taipei, Taiwan"
	locNT  = "New Taipei, Banqiao District, New Taipei City, Taiwan"
	locZHU = "Zhubei, Zhubei City, Hsinchu County, Taiwan"
)

var wantJobs = []Job{
	gJob("106863362666570438", "Software Engineer, GPU System Software", locTPE, "Mid",
		"Bachelor's degree in Electrical Engineering, Computer Science, a related technical field, or equivalent practical experience.",
		"2 years of experience in software, firmware and driver development in languages such as C/C++."),
	gJob("82975510480462534", "SoC Product Engineer, Google Cloud", locZHU+"; "+locTPE, "Mid",
		"Bachelor's degree in Electrical Engineering, Computer Engineering, Computer Science, or a related field, or equivalent practical experience.",
		"8 years of experience with industry-standard tools, languages and methodologies relevant to the production Silicon SoC’s or ASIC’s, including product engineering or test engineering."),
	gJob("81991011634422470", "Silicon Physical Design CAD Engineer", locNT+"; "+locZHU, "Mid",
		"Bachelor's degree in Electrical Engineering, a similar field, or equivalent practical experience.",
		"4 years of experience in scripting languages such as Perl, TCL, Shell, or Python."),
	gJob("143985660506579654", "Senior Signal and Power Integrity Engineer, Pixel", locNT, "Mid",
		"Bachelor’s degree in Electrical Engineering, Computer Engineering, or related field or equivalent practical experience.",
		"4 years of work experience in Consumer Electronics/embedded system design or electrical systems development.",
		"4 years of experience with signal and power integrity simulation of system boards, including SoC/chipset, Memory technology, and other communication interfaces."),
	gJob("78019461818262214", "Software Engineering Manager, Release Engineering, Google Cloud Platforms", locTPE, "Advanced",
		"Bachelor’s degree, or equivalent practical experience.", "8 years of experience in software development in C++, GO, or Python.",
		"3 years of experience across testing, maintaining, or launching software products.", "3 years of experience in a technical leadership role.",
		"2 years of experience in a people management or team leadership role."),
	gJob("112498222319968966", "Firmware Engineer, Pixel Systems Power", locNT, "Mid",
		"Bachelor's degree in Computer Science, Electrical Engineering, Computer Engineering, a related technical field, or equivalent practical experience.",
		"5 years of experience in embedded development.", "Experience in programming in C or C++."),
	gJob("123677700068909766", "Supplier Quality Engineer, Memory", locTPE, "Mid",
		"Bachelor's degree in Engineering (e.g., Quality, Electrical) or equivalent practical experience.",
		"5 years of experience in quality, reliability, product, or test engineering, specifically focused on DRAM technologies (e.g., DDR and LPDDR components, and DIMM modules).",
		"Ability to travel up to 20% of the time as needed."),
	gJob("77507329917887174", "Software Engineering Manager, Pixel Camera", locNT, "Advanced",
		"Bachelor’s degree, or equivalent practical experience.", "8 years of experience in software development.",
		"3 years of experience in a technical leadership role.", "2 years of experience in a people management or team leadership role.",
		"Experience with Andriod or mobile app development.", "Experience using Java or Kotlin programming language."),
	gJob("126487124076569286", "Developer Relations Engineer, Android, Play, Games", locTPE, "Mid",
		"Bachelor's degree in Computer Science, a similar technical field, or equivalent practical experience.",
		"3 years of work experience in a technical role (e.g., software engineering, solutions consultant, etc.) or equivalent technical experience."),
	gJob("110315781933146822", "Software Engineer, Android Apps, Pixel", locNT, "Mid",
		"Bachelor’s degree or equivalent practical experience.", "2 years of experience with Android software development in Kotlin or Java."),
	gJob("120702421604147910", "Firmware Engineer, Wi-Fi, Pixel Connectivity", locNT, "Mid",
		"Bachelor's degree in Computer Science, Electrical Engineering, Computer Engineering, or a related technical field, or equivalent practical experience.",
		"5 years of experience in coding with a general purpose programming language (e.g., C/C++).", "Experience with Wi-Fi drivers, firmware or framework development."),
	gJob("84295530024182470", "Senior Product Design Engineer, Trackers and Home", locNT, "Mid",
		"Bachelor's degree in Mechanical Engineering, Product Design, or a related field, or equivalent practical experience.",
		"5 years of experience designing mechanical components such as plastic or metal parts, mechanical assemblies, printed circuit boards, or flexes.",
		"5 years of experience using computer-aided design (CAD) tools such as 3D MCAD, NX, Creo, or Solidworks."),
	gJob("76806086312501958", "Software Engineer, Apps, Pixel", locNT, "Early",
		"Bachelor’s degree or equivalent practical experience.",
		"1 year of experience with software development in one or more programming languages (e.g., Java, Kotlin, C++, Python).",
		"1 year of experience with data structures or algorithms."),
	gJob("92642283567882950", "Test Engineer, User Experience Quality", locNT, "Mid",
		"Bachelor's degree in computer science, electrical engineering, or equivalent practical experience.",
		"3 years of experience in coding (e.g., Python or Java), developing test methodologies, writing test plans, creating test cases, and debugging.",
		"2 years of experience with developing infrastructure, or experience with compute technologies, mobile application development."),
	gJob("74113863372415686", "Staff Hardware System Engineer, Home and Health", locNT, "Advanced",
		"Bachelor's degree in Electrical Engineering, Computer Engineering, Physics, a related field, or equivalent practical experience.",
		"6 years of experience working in consumer electronics system design.",
		"Experience in one of the following domains, such as architecture, power/battery/Soc, interfaces, or analog/camera/display engineering."),
	gJob("103770758580183750", "CPU RTL Design Engineer", locNT+"; "+locZHU, "Mid",
		"Bachelor’s degree in Electrical Engineering, Computer Engineering, Computer Science, or a related field, or equivalent practical experience.",
		"4 years of experience in high-performance CPU or AI accelerator logic design, RTL design or integration, including microarchitecture definition and PPA optimizations.",
		"Experience in CPU, and cache subsystem integration with SOCs."),
	gJob("87506232826307270", "Software Engineer Manager II, Silicon Tools", locNT, "Advanced",
		"Bachelor's degree or equivalent practical experience.",
		"8 years of experience in software development, with experience in building and scaling internal/external tools within a engineering organization.",
		"2 years of experience in a people management or team leadership role."),
	gJob("109039274703102662", "Product Quality Engineer, Global Hardware Quality and Reliability", locTPE, "Mid",
		"Bachelor's degree in Mechanical Engineering, Industrial Engineering, Materials Engineering, a related engineering discipline, or equivalent practical experience.",
		"5 years of experience in Quality/Reliability/Production operation, with direct experience in New Product development and qualification."),
	gJob("107666671874777798", "Test Development Engineer, Global Manufacturing Engineering", locTPE, "Mid",
		"Bachelor’s degree in Electrical Engineering, Computer Science, or a related technical field, or equivalent practical experience.",
		"5 years of experience in software development.", "Experience developing and validating Python scripts to automate manufacturing test processes."),
	gJob("141781579927036614", "Senior Software Engineer, Emerging On-prem AI Infrastructure", locTPE, "Mid",
		"Bachelor’s degree or equivalent practical experience.",
		"5 years of experience in software engineering, and with building tools focused on infrastructure operations, reliability, and architectural integrity.",
		"2 years of experience in software design and architecture, within a large-scale cloud infrastructure provider.",
		"Experience in testing, maintaining, and launching software products or infrastructure systems, and in debugging, troubleshooting, and diagnosing issues within distributed systems."),
}

var wantDetail = &JobDetailResponse{
	ID:       "106863362666570438",
	Title:    "Software Engineer, GPU System Software",
	Company:  "Google",
	Location: locTPE,
	About: "About the job\n\n" +
		"Google's software engineers develop the next-generation technologies that change how billions of users connect, explore, and interact with information and one another. Our products need to handle information at massive scale, and extend well beyond web search. We're looking for engineers who bring fresh ideas from all areas, including information retrieval, distributed computing, large-scale system design, networking and data storage, security, artificial intelligence, natural language processing, UI design and mobile; the list goes on and is growing every day. As a software engineer, you will work on a specific project critical to Google’s needs with opportunities to switch teams and projects as you and our fast-paced business grow and evolve. We need our engineers to be versatile, display leadership qualities and be enthusiastic to take on new problems across the full-stack as we continue to push technology forward.\n\n" +
		"The GPU System Software team is responsible for building GPU compute solutions that power various Google services like Google Cloud, YouTube, Deep Mind, etc. We also maintain the systems deployed in the data centers with reliability monitoring services, kernel rollouts, firmware and driver upgrades.\n" +
		"As a Software Engineering Manager for the Graphics Processing Unit (GPU) Platforms Software team, you will lead the team and work with many cross-functional teams (e.g., hardware, system, data center deployment) to provide the foundational AI infrastructure that enables the AI applications for Google and Cloud customers.",
	Qualifications: strings.Join([]string{
		"Minimum qualifications:\n",
		"Bachelor's degree in Electrical Engineering, Computer Science, a related technical field, or equivalent practical experience.",
		"2 years of experience in software, firmware and driver development in languages such as C/C++.",
		"Preferred qualifications:\n",
		"Master's degree or PhD in Electrical Engineering, Computer Science, or a related technical field.",
		"Experience designing and developing device drivers for peripherals like GPUs, PCIe Switches and connectivity buses like I2C, USB, PCIe.",
		"Experience using revision control systems like Git and Perforce.",
		"Experience in doing the debug, development, and testing work in the linux environment.",
		"Expertise in server system architecture, networking or embedded system.",
		"Expertise in problem-solving technical innovation.",
	}, "\n\n"),
	Responsibilities: strings.Join([]string{
		"Responsibilities\n",
		"Design, develop and maintain the system software stack for GPU system software.",
		"Help identify dependencies in cross-functional teams and drive NPI execution with a peculiar focus on development velocity and quality.",
		"Drive system software integration to enable next generation GPU accelerators for Google data center.",
		"Manage data center GPUs software/kernel driver/firmware development, integration and validation.",
		"Develop test suites that enable unit, integration and system level testing of our system software.",
	}, "\n\n"),
}

func mustDoc(t *testing.T, raw string) *goquery.Document {
	t.Helper()
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(raw))
	require.NoError(t, err)
	return doc
}

func TestParseSearchHTML(t *testing.T) {
	b, err := os.ReadFile("testdata/jobs_rsp.html")
	require.NoError(t, err)
	got, err := parseJobsHTML(mustDoc(t, string(b)))
	require.NoError(t, err)
	assert.Equal(t, wantJobs, got)

	// Minimal card/detail markup mirroring the live structure of a remote-eligible
	// job: the fixtures carry no remote jobs, and on the live site the "Remote
	// eligible" badge shares span.RP7SMd with the company badge.
	for _, tc := range []struct {
		name    string
		html    string
		want    []Job
		wantErr bool
	}{
		// A genuine no-results page keeps the "N jobs matched" counter
		// (span.SWhIm) with a zero count; a bot challenge or redesigned page has
		// neither cards nor the counter and must error instead of reading as an
		// empty search.
		{"no results", `<html><body><main><div class="rZt9ff"><span class="SWhIm">0</span>  jobs matched</div></main></body></html>`,
			nil, false},
		{"unknown page", `<html><body>unusual response</body></html>`, nil, true},
		{"dom remote",
			`<html><body><ul><li class="lLd3Je" ssk="18:123"><h3 class="QJPWVe">Forward Deployed Engineer</h3><span class="RP7SMd"><i class="google-material-icons">corporate_fare</i><span>Google</span></span><span class="RP7SMd"><i class="google-material-icons">laptop_windows</i><span>Remote eligible</span></span><span class="r0wTof">San Francisco, CA, USA</span></li></ul></body></html>`,
			[]Job{{ID: "123", Title: "Forward Deployed Engineer", Company: "Google", Location: "San Francisco, CA, USA", Remote: true}}, false},
		{"ds synthetic",
			`<html><head><script>AF_initDataCallback({key: 'ds:1', hash: '1', data:[[["99999", "Staff Infrastructure Engineer", "https://example.com/apply", [null, "<ul><li>Lead infra</li></ul>"], [null, "<h3>Minimum qualifications:</h3><ul><li>8+ years</li></ul>"], "projects/123", null, "YouTube", "en-US", [["Taipei, Taiwan", ["Taipei"]]], [null, "<p>Build scalable infra.</p>"], null, null, null, null, null, null, null, null, [null, "<ul><li>8+ years of Go experience.</li></ul>"], 3]], null, 1, 20], sideChannel: {}});</script></head><body></body></html>`,
			[]Job{{
				ID:                    "99999",
				Title:                 "Staff Infrastructure Engineer",
				Company:               "YouTube",
				Location:              locTPE,
				ExperienceLevel:       "Advanced",
				MinimumQualifications: []string{"8+ years of Go experience."},
			}}, false},
		{"ds remote",
			`<html><head><script>AF_initDataCallback({key: 'ds:1', hash: '1', data:[[["88888", "Senior Backend Engineer", "https://example.com/apply", [null, "<ul><li>Build APIs</li></ul>"], [null, "<h3>Minimum qualifications:</h3><ul><li>5+ years</li></ul>"], "projects/123", null, "Google", "en-US", [["San Francisco, CA, USA", ["San Francisco"]]], [null, "<p>Remote team.</p>"], null, null, null, null, null, 1, null, null, [null, "<ul><li>5+ years of Go experience.</li></ul>"], 2]], null, 1, 20], sideChannel: {}});</script></head><body></body></html>`,
			[]Job{{
				ID:                    "88888",
				Title:                 "Senior Backend Engineer",
				Company:               "Google",
				Location:              "San Francisco, CA, USA",
				Remote:                true,
				ExperienceLevel:       "Mid",
				MinimumQualifications: []string{"5+ years of Go experience."},
			}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseJobsHTML(mustDoc(t, tc.html))
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestParseDetailHTML(t *testing.T) {
	b, err := os.ReadFile("testdata/job_detail_rsp.html")
	require.NoError(t, err)
	got, ok := parseJobDetailHTML(mustDoc(t, string(b)), "106863362666570438")
	require.True(t, ok)
	assert.Equal(t, *wantDetail, *got)

	for _, tc := range []struct {
		name       string
		id         string
		html       string
		want       JobDetailResponse
		about      string
		resp       string
		qualSubstr string
	}{
		{"dom remote", "123",
			`<html><head><title>Forward Deployed Engineer — Google Careers</title></head><body><main><span class="RP7SMd"><i class="google-material-icons">corporate_fare</i><span>Google</span></span><span class="RP7SMd"><i class="google-material-icons">laptop_windows</i><span>Remote eligible</span></span><span class="r0wTof">San Francisco, CA, USA</span></main></body></html>`,
			JobDetailResponse{
				ID:       "123",
				Title:    "Forward Deployed Engineer",
				Company:  "Google",
				Location: "San Francisco, CA, USA",
				Remote:   true,
			}, "", "", ""},
		{"ds synthetic", "99999",
			`<html><head><script>AF_initDataCallback({key: 'ds:0', hash: '1', data:[["99999", "Staff Infrastructure Engineer", "https://example.com/apply", [null, "<ul><li>Lead infra</li></ul>"], [null, "<h3>Minimum qualifications:</h3><ul><li>8+ years</li></ul>"], "projects/123", null, "YouTube", "en-US", [["Taipei, Taiwan", ["Taipei"]]], [null, "<p>Build scalable infra.</p>"], null, null, null, null, null, null, null, null, [null, ""]]], sideChannel: {}});</script></head><body></body></html>`,
			JobDetailResponse{
				ID:       "99999",
				Title:    "Staff Infrastructure Engineer",
				Company:  "YouTube",
				Location: locTPE,
			}, "Build scalable infra.", "Lead infra", "Minimum qualifications"},
		{"ds remote", "88888",
			`<html><head><script>AF_initDataCallback({key: 'ds:0', hash: '1', data:[["88888", "Senior Backend Engineer", "https://example.com/apply", [null, "<ul><li>Build APIs</li></ul>"], [null, "<h3>Minimum qualifications:</h3><ul><li>5+ years</li></ul>"], "projects/123", null, "Google", "en-US", [["San Francisco, CA, USA", ["San Francisco"]]], [null, "<p>Remote team.</p>"], null, null, null, null, null, 1, null, null, [null, ""]]], sideChannel: {}});</script></head><body></body></html>`,
			JobDetailResponse{
				ID:       "88888",
				Title:    "Senior Backend Engineer",
				Company:  "Google",
				Location: "San Francisco, CA, USA",
				Remote:   true,
			}, "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseJobDetailHTML(mustDoc(t, tc.html), tc.id)
			require.True(t, ok)
			assert.Equal(t, [4]string{tc.want.ID, tc.want.Title, tc.want.Company, tc.want.Location}, [4]string{got.ID, got.Title, got.Company, got.Location})
			assert.Equal(t, tc.want.Remote, got.Remote)
			if tc.about != "" {
				assert.Contains(t, got.About, tc.about)
				assert.Contains(t, got.Responsibilities, tc.resp)
				assert.Contains(t, got.Qualifications, tc.qualSubstr)
			}
		})
	}
}
