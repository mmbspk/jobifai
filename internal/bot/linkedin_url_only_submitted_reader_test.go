package bot

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLinkedInURLOnlySubmittedReaderCannotGrantSubmitAuthority(t *testing.T) {
	for _, variant := range []string{"owned current metadata", "wrong metadata title", "wrong metadata employer", "metadata matches location", "no submitted status", "another subject", "duplicate status", "description quote", "missing banner"} {
		t.Run(variant, func(t *testing.T) {
			html := strings.Replace(standaloneSubmittedStatusHTML(), `<html>`, `<html><head><title>Coordinator | Acme Inc. | LinkedIn</title></head>`, 1)
			html = strings.Replace(html, `<p>Coordinator</p>`, `<p>Coordinator</p><p>Melbourne, Victoria, Australia</p>`, 1)
			html = strings.Replace(html, `Coordinate client projects.`, strings.Repeat(`Coordinate client projects and plan the delivery schedule. `, 8), 1)
			switch variant {
			case "wrong metadata title":
				html = strings.Replace(html, `<title>Coordinator`, `<title>Other role`, 1)
			case "wrong metadata employer":
				html = strings.Replace(html, `Coordinator | Acme Inc. | LinkedIn`, `Coordinator | Other Company | LinkedIn`, 1)
			case "metadata matches location":
				html = strings.Replace(html, `<title>Coordinator`, `<title>Melbourne, Victoria, Australia`, 1)
			case "no submitted status":
				html = strings.Replace(html, `Application submitted`, `Waiting for application`, 1)
			case "another subject":
				html = strings.Replace(html, `id=status`, `id=status data-job-id=52345679`, 1)
			case "duplicate status":
				html = strings.Replace(html, `<section id=status>`, `<section><h2>Application status</h2><p>Application submitted</p></section><section id=status>`, 1)
			case "description quote":
				html = strings.Replace(html, `<section id=status>`, `<section id=status data-job-description>`, 1)
			case "missing banner":
				html = strings.Replace(html, `id=JobDetails_ManageJobBanner_52345678`, `id=unrelated-banner`, 1)
			}
			br := workerFixtureBrowser(t, func(string) string { return html })
			page := navigateAndWait(t, br, "https://www.linkedin.com/jobs/view/52345678/")
			r, err := evalLinkedInReadingJob(page, "52345678", false, linkedInJob{})
			require.NoError(t, err)
			if variant == "owned current metadata" {
				require.True(t, r.IdentityVerified)
				require.Equal(t, "Coordinator", r.Title)
				require.Equal(t, "Acme Inc", r.Company)
				description, readErr := readLinkedInDescription(context.Background(), page, linkedInJob{ID: "52345678", URL: "https://www.linkedin.com/jobs/view/52345678/"})
				require.NoError(t, readErr)
				require.Contains(t, description.Description, "Coordinate client projects")
			} else {
				require.False(t, r.IdentityVerified)
			}
			require.False(t, linkedInSubmissionConfirmed(page, "52345678", ""), "read-only metadata discovery must not authorize confirmation without declared applicant-attempt metadata")
			unsafe, err := page.Eval(jsLinkedInResolve, "52345678", true, false, "", "", false, false, true)
			require.NoError(t, err)
			var rejected linkedInResolution
			require.NoError(t, json.Unmarshal([]byte(unsafe.Value.String()), &rejected))
			require.False(t, rejected.IdentityVerified, "a reading capability cannot be combined with click authority")
		})
	}
}
