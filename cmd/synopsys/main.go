package main

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/amikai/openings-mcp/internal/provider/synopsys"
)

func main() {
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Scan()
	keyword := strings.TrimSpace(scanner.Text())
	if keyword == "" {
		fmt.Fprintln(os.Stderr, "keyword is required")
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	c := synopsys.NewClient(synopsys.Config{HTTPClient: http.DefaultClient})
	results, err := c.Jobs(ctx, &synopsys.JobsRequest{Keywords: keyword, RecordsPerPage: 15})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("Synopsys Jobs — keyword: %q\nFound %d jobs (page %d/%d); showing %d\n\n",
		keyword, results.TotalResults, results.CurrentPage, results.TotalPages, len(results.Jobs))

	for i, job := range results.Jobs {
		detail, err := c.JobDetail(ctx, job.City, job.Slug, job.JobID)
		if err != nil {
			fmt.Fprintf(os.Stderr, "job detail %s: %v\n", job.JobID, err)
			os.Exit(1)
		}
		desc := "   " + strings.ReplaceAll(strings.TrimRight(detail.Description, "\n"), "\n", "\n   ")
		fmt.Printf("%d. [%s] %s\n   Location: %s\n   Posted: %s\n   URL: %s\n   Description:\n%s\n\n",
			i+1, job.DisplayID, job.Title, job.Location, job.Posted, job.URL(), desc)
	}
}
