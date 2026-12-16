package handler

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/user/jobifai/internal/auth"
	"golang.org/x/net/html"
)

var linkedInMember = regexp.MustCompile(`^/in/([\pL\pN_-]{1,150})/?$`)

func memberURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return ""
	}
	switch strings.ToLower(u.Host) {
	case "www.linkedin.com", "linkedin.com":
	default:
		return ""
	}
	parts := linkedInMember.FindStringSubmatch(u.Path)
	if parts == nil {
		return ""
	}
	return "https://www.linkedin.com/in/" + url.PathEscape(parts[1]) + "/"
}

func (h *SettingsHandlers) LinkedInImport(w http.ResponseWriter, r *http.Request) {
	var input struct {
		URL  string
		Text string
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&input) != nil {
		unprocessable(w, "Enter a profile link and at most 50,000 characters of profile text.")
		return
	}
	link := memberURL(input.URL)
	if link == "" {
		unprocessable(w, "Enter a LinkedIn profile URL like https://www.linkedin.com/in/your-name/")
		return
	}
	userID := auth.UserIDFromCtx(r.Context())
	extractor, _ := h.svc.LLMFactory(userID)
	if extractor == nil {
		unprocessable(w, "LLM not configured. Ask an admin to set the default API key under Admin → Defaults")
		return
	}
	member := memberImport{Link: link}
	text := strings.TrimSpace(input.Text)
	if text == "" {
		loaded, err := h.connectedMember(r.Context(), userID, link)
		if err != nil {
			unprocessable(w, err.Error())
			return
		}
		if loaded.Text != "" {
			member = loaded
			text = loaded.Text
		}
		if text == "" {
			text = publicMemberText(r.Context(), link)
		}
	}
	if len([]rune(text)) < 40 || len([]rune(text)) > 50000 {
		unprocessable(w, "Couldn’t read enough public profile information. Paste 40–50,000 characters from your LinkedIn profile below the link or upload a résumé.")
		return
	}
	h.extractProfile(w, r, userID, extractor, text, member)
}

func publicMemberText(ctx context.Context, link string) string {
	client := http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return ""
	}
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	return memberHTML(io.LimitReader(resp.Body, 4<<20))
}

// Keep public profile sections, excluding sign-in prompts and suggested members.
func memberHTML(reader io.Reader) string {
	doc, err := html.Parse(reader)
	if err != nil {
		return ""
	}
	var lines []string
	var name, details bool
	var walk func(*html.Node, bool)
	walk = func(n *html.Node, main bool) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "main":
				main = true
			case "script", "style", "aside", "nav", "footer", "button", "form", "noscript", "svg":
				return
			case "h1":
				name = main
			}
			for _, a := range n.Attr {
				if a.Key != "class" {
					continue
				}
				for _, class := range strings.Fields(a.Val) {
					switch class {
					case "experience", "education", "summary", "core-section-container", "profile-section":
						details = details || main
					case "people-also-viewed", "recommendations", "authwall", "activities", "similar-profiles":
						return
					}
				}
			}
		}
		if main && n.Type == html.TextNode {
			if s := strings.Join(strings.Fields(n.Data), " "); s != "" {
				lines = append(lines, s)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, main)
		}
	}
	walk(doc, false)
	if !name || !details {
		return ""
	}
	return strings.Join(lines, "\n")
}
