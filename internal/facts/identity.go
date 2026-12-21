package facts

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/user/jobifai/internal/domain"
)

var recordNamespace = uuid.MustParse("6d931a6e-7dc7-4e8d-bce3-183f7f0e2e27")

type recordIdentity struct {
	ID       string
	Revision string
	Prefix   string
}

// EnsureRecordIDs fills missing or malformed source-record IDs deterministically.
// The owner salt prevents identical records belonging to different candidates
// from sharing identifiers. Existing valid, unique IDs are preserved.
func EnsureRecordIDs(owner string, p *domain.ResumeProfile) {
	if p == nil || strings.TrimSpace(owner) == "" {
		return
	}
	ensureIDs(owner, "education", p.EducationDetails,
		func(v domain.EducationDetail) string { return v.ID },
		func(v *domain.EducationDetail, id string) { v.ID = id },
		func(v domain.EducationDetail) any { v.ID = ""; return v })
	ensureIDs(owner, "experience", p.ExperienceDetails,
		func(v domain.ExperienceDetail) string { return v.ID },
		func(v *domain.ExperienceDetail, id string) { v.ID = id },
		func(v domain.ExperienceDetail) any { v.ID = ""; return v })
	ensureIDs(owner, "project", p.Projects,
		func(v domain.Project) string { return v.ID },
		func(v *domain.Project, id string) { v.ID = id },
		func(v domain.Project) any { v.ID = ""; return v })
	ensureIDs(owner, "certification", p.Certifications,
		func(v domain.Certification) string { return v.ID },
		func(v *domain.Certification, id string) { v.ID = id },
		func(v domain.Certification) any { v.ID = ""; return v })
	ensureIDs(owner, "publication", p.Publications,
		func(v domain.Publication) string { return v.ID },
		func(v *domain.Publication, id string) { v.ID = id },
		func(v domain.Publication) any { v.ID = ""; return v })
	ensureIDs(owner, "presentation", p.Presentations,
		func(v domain.Presentation) string { return v.ID },
		func(v *domain.Presentation, id string) { v.ID = id },
		func(v domain.Presentation) any { v.ID = ""; return v })
	ensureIDs(owner, "grant", p.Grants,
		func(v domain.Grant) string { return v.ID },
		func(v *domain.Grant, id string) { v.ID = id },
		func(v domain.Grant) any { v.ID = ""; return v })
	ensureIDs(owner, "language", p.Languages,
		func(v domain.Language) string { return v.ID },
		func(v *domain.Language, id string) { v.ID = id },
		func(v domain.Language) any { v.ID = ""; return v })
	ensureIDs(owner, "work_right", p.ApplicationDefaults.WorkRights,
		func(v domain.ApplicationWorkRight) string { return v.ID },
		func(v *domain.ApplicationWorkRight, id string) { v.ID = id },
		func(v domain.ApplicationWorkRight) any { v.ID = ""; return v })
	ensureIDs(owner, "custom_answer", p.ApplicationDefaults.CustomAnswers,
		func(v domain.ApplicationAnswer) string { return v.ID },
		func(v *domain.ApplicationAnswer, id string) { v.ID = id },
		func(v domain.ApplicationAnswer) any { v.ID = ""; return v })
	if salary := p.ApplicationDefaults.SalaryRange; salary != nil {
		records := []domain.ApplicationSalaryRange{*salary}
		ensureIDs(owner, "salary_range", records,
			func(v domain.ApplicationSalaryRange) string { return v.ID },
			func(v *domain.ApplicationSalaryRange, id string) { v.ID = id },
			func(v domain.ApplicationSalaryRange) any { v.ID = ""; return v })
		p.ApplicationDefaults.SalaryRange.ID = records[0].ID
	}
}

func ensureIDs[T any](owner, kind string, records []T, getID func(T) string, setID func(*T, string), content func(T) any) {
	used := make(map[string]bool, len(records))
	reserved := make(map[string]bool, len(records))
	countsByID := make(map[string]int, len(records))
	for _, record := range records {
		id := strings.TrimSpace(getID(record))
		if _, err := uuid.Parse(id); err == nil {
			reserved[id] = true
			countsByID[id]++
		}
	}
	occurrences := make(map[string]int, len(records))
	for i := range records {
		revision := digest(content(records[i]))
		ordinal := occurrences[revision]
		occurrences[revision]++
		id := strings.TrimSpace(getID(records[i]))
		_, parseErr := uuid.Parse(id)
		if parseErr != nil || countsByID[id] != 1 || used[id] {
			seed := fmt.Sprintf("%s\x00%s\x00%s\x00%d", owner, kind, revision, ordinal)
			id = uuid.NewSHA1(recordNamespace, []byte(seed)).String()
			for collision := 1; used[id] || reserved[id]; collision++ {
				id = uuid.NewSHA1(recordNamespace, []byte(seed+"\x00"+strconv.Itoa(collision))).String()
			}
		}
		setID(&records[i], id)
		used[id] = true
	}
}

func salaryRecordID(salary *domain.ApplicationSalaryRange) string {
	if salary == nil {
		return ""
	}
	return salary.ID
}

func recordBase(kind, id string) string {
	return "/records/" + escape(kind) + "/" + escape(id)
}

func profileRecordIdentities(owner string, p domain.ResumeProfile) map[string]recordIdentity {
	out := map[string]recordIdentity{}
	add := func(path, kind, id string, content any) {
		out[path] = recordIdentity{ID: id, Revision: digest(content), Prefix: recordBase(kind, id)}
	}
	for i, v := range p.EducationDetails {
		v.ID = ""
		add(fmt.Sprintf("/education_details/%d", i), "education", p.EducationDetails[i].ID, v)
	}
	for i, v := range p.ExperienceDetails {
		v.ID = ""
		add(fmt.Sprintf("/experience_details/%d", i), "experience", p.ExperienceDetails[i].ID, v)
		addStringRecords(out, owner, "experience_responsibility", p.ExperienceDetails[i].ID, fmt.Sprintf("/experience_details/%d/key_responsibilities", i), p.ExperienceDetails[i].KeyResponsibilities)
		addStringRecords(out, owner, "experience_skill", p.ExperienceDetails[i].ID, fmt.Sprintf("/experience_details/%d/skills_acquired", i), p.ExperienceDetails[i].SkillsAcquired)
	}
	for i, v := range p.Projects {
		v.ID = ""
		add(fmt.Sprintf("/projects/%d", i), "project", p.Projects[i].ID, v)
		addStringRecords(out, owner, "project_technology", p.Projects[i].ID, fmt.Sprintf("/projects/%d/technologies", i), p.Projects[i].Technologies)
	}
	for i, v := range p.Certifications {
		v.ID = ""
		add(fmt.Sprintf("/certifications/%d", i), "certification", p.Certifications[i].ID, v)
	}
	for i, v := range p.Publications {
		v.ID = ""
		add(fmt.Sprintf("/publications/%d", i), "publication", p.Publications[i].ID, v)
	}
	for i, v := range p.Presentations {
		v.ID = ""
		add(fmt.Sprintf("/presentations/%d", i), "presentation", p.Presentations[i].ID, v)
	}
	for i, v := range p.Grants {
		v.ID = ""
		add(fmt.Sprintf("/grants/%d", i), "grant", p.Grants[i].ID, v)
	}
	for i, v := range p.Languages {
		v.ID = ""
		add(fmt.Sprintf("/languages/%d", i), "language", p.Languages[i].ID, v)
	}
	for i, v := range p.ApplicationDefaults.WorkRights {
		v.ID = ""
		add(fmt.Sprintf("/application_defaults/work_rights/%d", i), "work_right", p.ApplicationDefaults.WorkRights[i].ID, v)
	}
	for i, v := range p.ApplicationDefaults.CustomAnswers {
		v.ID = ""
		add(fmt.Sprintf("/application_defaults/custom_answers/%d", i), "custom_answer", p.ApplicationDefaults.CustomAnswers[i].ID, v)
	}
	if salary := p.ApplicationDefaults.SalaryRange; salary != nil {
		v := *salary
		v.ID = ""
		add("/application_defaults/salary_range", "salary_range", salaryRecordID(salary), v)
	}
	addStringRecords(out, owner, "skill", "", "/skills", p.Skills)
	if relocation := p.ApplicationDefaults.Relocation; relocation != nil {
		addStringRecords(out, owner, "relocation_location", "", "/application_defaults/relocation/locations", relocation.Locations)
	}
	return out
}

func addStringRecords(out map[string]recordIdentity, owner, kind, parentID, path string, values []string) {
	occurrences := map[string]int{}
	for i, value := range values {
		revision := digest(value)
		ordinal := occurrences[revision]
		occurrences[revision]++
		id := uuid.NewSHA1(recordNamespace, []byte(fmt.Sprintf("%s\x00%s\x00%s\x00%s\x00%d", owner, kind, parentID, revision, ordinal))).String()
		indexedPath := fmt.Sprintf("%s/%d", path, i)
		out[indexedPath] = recordIdentity{ID: id, Revision: revision, Prefix: recordBase(kind, id)}
	}
}

func identityForPath(owner, source, path string, v any, records map[string]recordIdentity) (string, string, string) {
	longest := ""
	var match recordIdentity
	for prefix, candidate := range records {
		if (path == prefix || strings.HasPrefix(path, prefix+"/")) && len(prefix) > len(longest) {
			longest, match = prefix, candidate
		}
	}
	if longest != "" {
		return match.ID, match.Revision, match.Prefix + strings.TrimPrefix(path, longest)
	}
	id := uuid.NewSHA1(recordNamespace, []byte(owner+"\x00"+source+"\x00"+path)).String()
	return id, digest(v), recordBase(source, id) + "/value"
}
