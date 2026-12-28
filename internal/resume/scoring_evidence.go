package resume

import (
	"os"
	"sort"
	"strings"
	"unicode"

	"github.com/user/jobifai/internal/domain"
)

// Limits keep scoring input bounded however long the profile is. Selection is
// deterministic keyword overlap: it adds no provider call and no retrieval
// outside the supplied profile.
const (
	scoringRecentRoles      = 3
	scoringBulletsPerRole   = 3
	scoringMaxRoles         = 12
	scoringBulletCharBudget = 4000
	scoringMaxCredentials   = 10
	scoringMaxLanguages     = 8
	scoringMaxProjects      = 5
	scoringMaxPublications  = 3
)

// legacyScoringEnv set to "legacy" restores the fixed recent-role cutoff.
const legacyScoringEnv = "JOBIFAI_SCORING_EVIDENCE"

var stopwords = map[string]bool{
	"with": true, "that": true, "this": true, "from": true, "have": true, "will": true, "your": true,
	"their": true, "about": true, "which": true, "work": true, "role": true, "team": true, "must": true,
	"able": true, "strong": true, "experience": true, "skills": true, "ability": true, "years": true,
}

func terms(text string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		lw := strings.ToLower(w)
		if (len(lw) >= 4 || isShortAcronym(w)) && !stopwords[lw] {
			out[lw] = true
		}
	}
	return out
}

// isShortAcronym keeps 2-3 character professional terms such as AWS, CPA, SQL
// or RN. Only upper-case spellings count, so ordinary short words are ignored.
func isShortAcronym(w string) bool {
	if len(w) < 2 || len(w) > 3 {
		return false
	}
	for _, r := range w {
		if !unicode.IsUpper(r) && !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

func overlap(job map[string]bool, text string) int {
	n := 0
	for t := range terms(text) {
		if job[t] {
			n++
		}
	}
	return n
}

// ForScoringJob selects bounded evidence from the whole profile for one job.
// Recent roles keep their usual bullets; older roles and other records are
// included when they relate to the job, so a relevant older role, credential,
// language or project is not lost to a fixed recent-role cutoff. Roles with no
// relation to the job stay as one-line headers so tenure remains visible.
func ForScoringJob(p *domain.ResumeProfile, jobDesc string) domain.ResumeProfile {
	if p == nil {
		return domain.ResumeProfile{}
	}
	if os.Getenv(legacyScoringEnv) == "legacy" {
		return forScoringLegacy(p)
	}
	job := terms(jobDesc)
	for _, m := range matchRequirements(domain.ResumeProfile{}, jobDesc) {
		if name := m.Requirement.Qualifiers["skill"]; name != "" {
			job["skill:"+name] = true
		}
	}

	edu := make([]domain.EducationDetail, len(p.EducationDetails))
	for i, e := range p.EducationDetails {
		edu[i] = domain.EducationDetail{EducationLevel: e.EducationLevel, FieldOfStudy: e.FieldOfStudy, YearOfCompletion: e.YearOfCompletion}
	}
	out := domain.ResumeProfile{
		Summary:            p.Summary,
		Skills:             p.Skills,
		ExperienceDetails:  selectRoles(p.ExperienceDetails, job),
		EducationDetails:   edu,
		PromptInstructions: p.PromptInstructions,
	}
	credentials := p.Certifications
	if len(credentials) > scoringMaxCredentials {
		// Retain the legacy stable score order and fill spare slots even
		// when nothing matches. Score each record once with bounded storage.
		indices := strongestRecords(len(credentials), scoringMaxCredentials, func(i int) int {
			return 1 + overlap(job, credentials[i].Name)
		})
		credentials = make([]domain.Certification, len(indices))
		for i, index := range indices {
			credentials[i] = p.Certifications[index]
		}
	}
	for i, c := range credentials {
		if i >= scoringMaxCredentials {
			break
		}
		out.Certifications = append(out.Certifications, domain.Certification{Name: c.Name, Issuer: c.Issuer, Date: c.Date})
	}
	out.Languages = selectLanguages(p.Languages, job)
	out.Projects = selectProjects(p.Projects, job)
	for _, i := range rankedRecords(len(p.Publications), scoringMaxPublications, func(i int) int {
		pub := p.Publications[i]
		return overlap(job, pub.Title+" "+pub.Journal)
	}) {
		pub := p.Publications[i]
		out.Publications = append(out.Publications, domain.Publication{Title: pub.Title, Journal: pub.Journal, Year: pub.Year})
	}
	clearRecordIDs(&out)
	return out
}

func roleScore(r domain.ExperienceDetail, job map[string]bool) int {
	score := overlap(job, r.Position+" "+r.Industry+" "+strings.Join(r.KeyResponsibilities, " ")+" "+strings.Join(r.SkillsAcquired, " "))
	for _, s := range r.SkillsAcquired {
		if job["skill:"+strings.ToLower(strings.TrimSpace(s))] {
			score++
		}
	}
	return score
}

func selectRoles(roles []domain.ExperienceDetail, job map[string]bool) []domain.ExperienceDetail {
	if len(roles) > scoringMaxRoles {
		// Preserve recent entries, then select older evidence before truncating.
		indexes := make([]int, len(roles)-scoringRecentRoles)
		scores := make([]int, len(roles))
		for i := range indexes {
			j := i + scoringRecentRoles
			indexes[i] = j
			r := roles[j]
			scores[j] = roleScore(r, job)
		}
		sort.SliceStable(indexes, func(i, j int) bool { return scores[indexes[i]] > scores[indexes[j]] })
		indexes = indexes[:scoringMaxRoles-scoringRecentRoles]
		sort.Ints(indexes)
		selected := append([]domain.ExperienceDetail(nil), roles[:scoringRecentRoles]...)
		for _, i := range indexes {
			selected = append(selected, roles[i])
		}
		roles = selected
	}
	type pick struct{ idx, score int }
	order := make([]pick, len(roles))
	for i, r := range roles {
		order[i] = pick{i, roleScore(r, job)}
	}
	// Recent roles claim the bullet budget first, then others by relevance.
	sort.SliceStable(order, func(a, b int) bool {
		ra, rb := order[a].idx < scoringRecentRoles, order[b].idx < scoringRecentRoles
		if ra != rb {
			return ra
		}
		return order[a].score > order[b].score
	})
	out := make([]domain.ExperienceDetail, len(roles))
	for i, r := range roles {
		out[i] = domain.ExperienceDetail{Position: r.Position, Company: r.Company, EmploymentPeriod: r.EmploymentPeriod, Industry: r.Industry}
		if i < scoringRecentRoles {
			out[i] = r
			out[i].KeyResponsibilities = nil
		}
	}
	budget := scoringBulletCharBudget
	for _, pk := range order {
		older := pk.idx >= scoringRecentRoles
		if older && pk.score == 0 {
			continue
		}
		for _, b := range topBullets(roles[pk.idx].KeyResponsibilities, job, scoringBulletsPerRole) {
			if budget < len(b) {
				break
			}
			budget -= len(b)
			out[pk.idx].KeyResponsibilities = append(out[pk.idx].KeyResponsibilities, b)
		}
		if older {
			out[pk.idx].SkillsAcquired = relevantSkills(roles[pk.idx].SkillsAcquired, job)
		}
	}
	return out
}

// topBullets returns up to n bullets, preferring job-related ones but keeping
// profile order within the chosen set.
func topBullets(bullets []string, job map[string]bool, n int) []string {
	if len(bullets) <= n {
		return bullets
	}
	idx := make([]int, len(bullets))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return overlap(job, bullets[idx[a]]) > overlap(job, bullets[idx[b]]) })
	chosen := idx[:n]
	sort.Ints(chosen)
	out := make([]string, 0, n)
	for _, i := range chosen {
		out = append(out, bullets[i])
	}
	return out
}

func relevantSkills(skills []string, job map[string]bool) []string {
	var out []string
	for _, s := range skills {
		if job["skill:"+strings.ToLower(strings.TrimSpace(s))] || overlap(job, s) > 0 {
			out = append(out, s)
		}
	}
	return out
}

// Keep the strongest matches regardless of where they appear. Ties prefer
// the earlier record. Restore source order after selection and bound storage.
func rankedRecords(n, limit int, score func(int) int) []int {
	indexes := strongestRecords(n, limit, score)
	sort.Ints(indexes)
	return indexes
}

func strongestRecords(n, limit int, score func(int) int) []int {
	var indexes []int
	var scores []int
	for i := 0; i < n; i++ {
		v := score(i)
		if v <= 0 {
			continue
		}
		pos := sort.Search(len(scores), func(j int) bool { return scores[j] < v })
		if pos >= limit {
			continue
		}
		if len(scores) < limit {
			scores = append(scores, 0)
			indexes = append(indexes, 0)
		}
		copy(scores[pos+1:], scores[pos:])
		copy(indexes[pos+1:], indexes[pos:])
		scores[pos], indexes[pos] = v, i
	}
	return indexes
}

func selectProjects(projects []domain.Project, job map[string]bool) []domain.Project {
	var out []domain.Project
	limit := scoringMaxProjects
	if len(job) == 0 {
		limit = 3
	}
	for _, i := range rankedRecords(len(projects), limit, func(i int) int {
		if len(job) == 0 {
			return 1
		}
		p := projects[i]
		return overlap(job, p.Name+" "+p.Description+" "+strings.Join(p.Technologies, " "))
	}) {
		p := projects[i]
		out = append(out, domain.Project{Name: p.Name, Technologies: p.Technologies})
	}
	return out
}

func selectLanguages(languages []domain.Language, job map[string]bool) []domain.Language {
	indexes := make([]int, len(languages))
	for i := range languages {
		indexes[i] = i
	}
	if len(indexes) > scoringMaxLanguages {
		sort.SliceStable(indexes, func(i, j int) bool {
			a, b := languages[indexes[i]], languages[indexes[j]]
			return overlap(job, a.Language+" "+a.Proficiency) > overlap(job, b.Language+" "+b.Proficiency)
		})
		indexes = indexes[:scoringMaxLanguages]
		sort.Ints(indexes)
	}
	out := make([]domain.Language, 0, len(indexes))
	for _, i := range indexes {
		l := languages[i]
		out = append(out, domain.Language{Language: l.Language, Proficiency: l.Proficiency})
	}
	return out
}

func forScoringLegacy(p *domain.ResumeProfile) domain.ResumeProfile {
	edu := make([]domain.EducationDetail, len(p.EducationDetails))
	for i, e := range p.EducationDetails {
		edu[i] = domain.EducationDetail{EducationLevel: e.EducationLevel, FieldOfStudy: e.FieldOfStudy}
	}
	out := domain.ResumeProfile{
		Summary:            p.Summary,
		Skills:             p.Skills,
		ExperienceDetails:  capExperience(p.ExperienceDetails, 3, 3),
		EducationDetails:   edu,
		PromptInstructions: p.PromptInstructions,
	}
	clearRecordIDs(&out)
	return out
}
