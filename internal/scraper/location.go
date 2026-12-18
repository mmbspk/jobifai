package scraper

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"strings"
)

var (
	ogTitlePattern     = regexp.MustCompile(`(?i)<meta[^>]+property=["']og:title["'][^>]+content=["']([^"']*)["']`)
	jobLocationPattern = regexp.MustCompile(`(?is)data-automation=["']job-detail-location["'][^>]*>(.*?)</`)
	tagPattern         = regexp.MustCompile(`<[^>]+>`)
)

// FetchJobLocation makes a best-effort fetch of the public job page and
// returns the posted location, or "" when the page does not expose one.
func FetchJobLocation(ctx context.Context, jobURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jobURL, nil)
	if err != nil {
		return "", fmt.Errorf("scraper: build request: %w", err)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("scraper: fetch location: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("scraper: HTTP %d for %s", resp.StatusCode, jobURL)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", fmt.Errorf("scraper: read body: %w", err)
	}
	return ExtractLocation(string(body)), nil
}

// ExtractLocation finds the job location in raw HTML using, in order,
// schema.org JobPosting data, a Seek location element, and the LinkedIn
// "Title at Company — Location | LinkedIn" page title.
func ExtractLocation(rawHTML string) string {
	if loc := jsonLDLocation(rawHTML); loc != "" {
		return loc
	}
	if m := jobLocationPattern.FindStringSubmatch(rawHTML); m != nil {
		if loc := cleanText(m[1]); loc != "" {
			return loc
		}
	}
	if m := ogTitlePattern.FindStringSubmatch(rawHTML); m != nil {
		title := html.UnescapeString(m[1])
		if i := strings.LastIndex(title, " — "); i >= 0 {
			loc := title[i+len(" — "):]
			if j := strings.Index(loc, " | "); j >= 0 {
				return strings.TrimSpace(loc[:j])
			}
		}
	}
	return ""
}

func cleanText(s string) string {
	return strings.Join(strings.Fields(html.UnescapeString(tagPattern.ReplaceAllString(s, " "))), " ")
}

func jsonLDLocation(rawHTML string) string {
	for _, m := range jsonLDPattern.FindAllStringSubmatch(rawHTML, -1) {
		var obj map[string]any
		if json.Unmarshal([]byte(m[1]), &obj) != nil {
			continue
		}
		var parts []string
		switch loc := obj["jobLocation"].(type) {
		case map[string]any:
			parts = addressParts(loc)
		case []any:
			if len(loc) > 0 {
				if first, ok := loc[0].(map[string]any); ok {
					parts = addressParts(first)
				}
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, ", ")
		}
	}
	return ""
}

func addressParts(loc map[string]any) []string {
	addr, ok := loc["address"].(map[string]any)
	if !ok {
		return nil
	}
	var parts []string
	for _, key := range []string{"addressLocality", "addressRegion", "addressCountry"} {
		switch v := addr[key].(type) {
		case string:
			if s := strings.TrimSpace(v); s != "" {
				parts = append(parts, s)
			}
		case map[string]any:
			if s, _ := v["name"].(string); strings.TrimSpace(s) != "" {
				parts = append(parts, strings.TrimSpace(s))
			}
		}
	}
	return parts
}
