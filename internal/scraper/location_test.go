package scraper_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/user/jobifai/internal/scraper"
)

func TestExtractLocation(t *testing.T) {
	cases := map[string]struct{ html, want string }{
		"linkedin title": {`<meta property="og:title" content="Lead Engineer at Acme &amp; Co — Greater Adelaide Area | LinkedIn Jobs">`, "Greater Adelaide Area"},
		"json-ld":        {`<script type="application/ld+json">{"@type":"JobPosting","jobLocation":{"address":{"addressLocality":"Adelaide","addressRegion":"SA","addressCountry":"AU"}}}</script>`, "Adelaide, SA, AU"},
		"seek":           {`<span data-automation="job-detail-location"><a>Adelaide SA</a></span>`, "Adelaide SA"},
		"none":           {`<html><body>No location here</body></html>`, ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) { assert.Equal(t, c.want, scraper.ExtractLocation(c.html)) })
	}
}
