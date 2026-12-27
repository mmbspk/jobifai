package documents

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/user/jobifai/internal/domain"
	"strings"
	"time"
)

// ReadinessReport belongs to one immutable version, not a job or vendor.
// Do not expose extracted text, private answers, hashes or other users' data.
type ReadinessReport struct {
	Version      string             `json:"version_id"`
	Number       int                `json:"version_number"`
	ProfileState string             `json:"profile_state"`
	Total        int                `json:"total"`
	Present      int                `json:"present"`
	Pages        int                `json:"pages"`
	Bytes        int                `json:"bytes"`
	Limit        int                `json:"limit"`
	Readable     bool               `json:"readable"`
	Blocked      bool               `json:"blocked"`
	Findings     []ReadinessFinding `json:"findings"`
}
type ReadinessFinding struct {
	Group    string `json:"group"`
	Source   string `json:"source"`
	Action   string `json:"action"`
	Section  string `json:"section,omitempty"`
	Record   string `json:"record,omitempty"`
	Blocking bool   `json:"blocking"`
}

// Only link to a live entry when its full identifying tuple is unique.
func uniqueRecord(ids map[[3]string]string, key [3]string, id string) {
	for _, part := range key {
		if strings.TrimSpace(part) == "" {
			return
		}
	}
	if _, exists := ids[key]; exists {
		ids[key] = ""
	} else {
		ids[key] = id
	}
}

func (r *ReadinessReport) history(p, live *domain.ResumeProfile) {
	roles, schools := map[[3]string]string{}, map[[3]string]string{}
	locations := map[[2]string]bool{}
	roleKey := func(v domain.ExperienceDetail) [3]string { return [3]string{v.Company, v.Position, v.EmploymentPeriod} }
	eduKey := func(v domain.EducationDetail) [3]string {
		return [3]string{v.Institution, v.EducationLevel, v.YearOfCompletion}
	}
	if live != nil {
		for _, v := range live.ExperienceDetails {
			uniqueRecord(roles, roleKey(v), v.ID)
			locations[[2]string{"experience", v.ID}] = strings.TrimSpace(v.Location) != ""
		}
		for _, v := range live.EducationDetails {
			uniqueRecord(schools, eduKey(v), v.ID)
			locations[[2]string{"education", v.ID}] = strings.TrimSpace(v.Location) != ""
		}
	}
	check := func(section, id, label string, fields [][2]string) {
		var missing []string
		for _, f := range fields {
			r.Total++
			if strings.TrimSpace(f[1]) == "" {
				missing = append(missing, f[0])
			} else {
				r.Present++
			}
		}
		if len(missing) > 0 {
			action := "Add " + strings.Join(missing, ", ") + " if known, then create a new version."
			if id != "" && len(missing) == 1 && strings.HasSuffix(missing[0], " location") && locations[[2]string{section, id}] {
				action = "Your profile already includes the " + missing[0] + ". Review the entry and create a new version to include it. This saved file stays unchanged."
			}
			r.Findings = append(r.Findings, ReadinessFinding{Group: "missing", Source: label, Section: section, Record: id, Action: action})
		}
	}
	seen := map[string]string{}
	for i, v := range p.ExperienceDetails {
		id := roles[roleKey(v)]
		label := fmt.Sprintf("Role %d · %s", i+1, v.Company)
		check("experience", id, label, [][2]string{{"employer", v.Company}, {"title", v.Position}, {"dates", v.EmploymentPeriod}, {"work location", v.Location}})
		for j, line := range v.KeyResponsibilities {
			key := strings.ToLower(normalizeSpace(line))
			if key == "" {
				continue
			}
			loc := fmt.Sprintf("%s · bullet %d", label, j+1)
			if prev, ok := seen[key]; ok {
				r.Findings = append(r.Findings, ReadinessFinding{Group: "duplicate", Source: loc, Section: "experience", Record: id, Action: "Also appears in " + prev + ". Keep both only if intentional."})
			} else {
				seen[key] = loc
			}
		}
	}
	for i, v := range p.EducationDetails {
		check("education", schools[eduKey(v)], fmt.Sprintf("Education %d · %s", i+1, v.Institution), [][2]string{{"institution", v.Institution}, {"qualification", v.EducationLevel}, {"completion date", v.YearOfCompletion}, {"institution location", v.Location}})
	}
}

func (s *Service) Readiness(ctx context.Context, uid, vid string) (_ ReadinessReport, err error) {
	started := time.Now()
	defer func() { s.meterServerWork(ctx, uid, "document_readiness", started, err == nil) }()
	_, num, v, err := s.Store.GetVersionRow(ctx, uid, vid)
	if err != nil {
		return ReadinessReport{}, err
	}
	r := ReadinessReport{Version: vid, Number: num, ProfileState: "unknown", Limit: MaxVerifiedPDFBytes, Findings: []ReadinessFinding{}}
	if v.ContentKind != ContentResumeJSON && v.ContentKind != ContentCoverText {
		return r, fmt.Errorf("only generated versions support local checks")
	}
	var current *domain.ResumeProfile
	if s.LoadProfile != nil {
		if live, loadErr := s.LoadProfile(uid); loadErr == nil && live != nil {
			current = live
			if v.ProfileSnapshotHash != "" {
				r.ProfileState = "different"
				if v.ProfileSnapshotHash == ProfileSnapshotHash(live) {
					r.ProfileState = "same"
				}
			}
		}
	}
	if v.ContentKind == ContentResumeJSON {
		var saved ResumeContent
		if err := json.Unmarshal([]byte(v.ContentJSON), &saved); err != nil {
			return r, err
		}
		r.history(&saved.Profile, current)
	}
	// One timer covers the check. Calling VerifyVersionPDF would meter it twice.
	tokens, _, err := s.versionLines(ctx, uid, vid, true)
	if err != nil {
		return r, err
	}
	data, _, _, err := s.PDFBytes(ctx, uid, vid)
	if err != nil {
		return r, err
	}
	pdf, _ := s.verifyPDFWithCache(uid, data, tokens, v)
	r.Pages, r.Bytes, r.Readable, r.Blocked = pdf.Pages, pdf.Bytes, pdf.Extracted, pdf.Rejected()
	seen := map[string]bool{}
	for _, issue := range pdf.Issues {
		if seen[issue.Code] {
			continue
		}
		seen[issue.Code] = true
		finding := ReadinessFinding{Group: "readability", Source: "PDF", Blocking: issue.Severity == PDFReject}
		switch issue.Code {
		case "too_large":
			finding.Group = "format"
			finding.Action = "Reduce the file size before uploading."
		case "not_pdf", "empty", "unreadable":
			finding.Group = "format"
			finding.Action = "The file is empty or invalid. Create a new PDF or choose another version."
		case "order":
			finding.Action = "Extracted fields are out of order. Preview the text and try a simpler style."
		case "missing_text":
			finding.Action = "Some saved fields were absent from extracted text. Compare the PDF with your saved details."
		default:
			finding.Action = "Text extraction was incomplete. Check that you can select and copy the text."
		}
		r.Findings = append(r.Findings, finding)
	}
	return r, nil
}
