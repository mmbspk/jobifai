package resume

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/facts"
)

// Severity separates claims the candidate's evidence does not support
// (blocking: the result must not be saved or reused) from editorial advice.
const (
	SeverityBlocking  = "blocking"
	SeverityEditorial = "editorial"
)

// Finding locates one validation result. Location is a profile path such as
// /experience_details/2/key_responsibilities/1, or /cover_letter.
type Finding struct {
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Location string `json:"location"`
	Message  string `json:"message"`
}

var (
	// A metric is a figure a reader would take as a result: a percentage,
	// money, a magnitude, a multiplier or a count of people. Plain years and
	// other bare numbers are not treated as metrics.
	reMetric = regexp.MustCompile(`(?i)(?:[$£€]\s?\d[\d,]*(?:\.\d+)?\s?(?:k|m|bn|million|billion|thousand)?|\d[\d,]*(?:\.\d+)?\s?(?:%|percent|k\b|m\b|bn\b|million|billion|thousand|x\b)|\d[\d,]*\s+(?:clients|customers|users|staff|people|employees|patients|students|team members|direct reports|reports|members|stores|sites|projects))`)
	reLeader = regexp.MustCompile(`(?i)\b(led|leading|lead|managed|managing|owned|headed|directed|founded|supervised|oversaw|spearheaded)\b`)
	reYear   = regexp.MustCompile(`\b(?:18|19|20|21)\d{2}\b`)
)

func normalizeMetric(m string) string {
	m = strings.ToLower(m)
	m = strings.NewReplacer(",", "", " ", "", "percent", "%", "million", "m", "billion", "bn", "thousand", "k").Replace(m)
	return m
}

func metricsIn(text string) map[string]bool {
	out := map[string]bool{}
	for _, m := range reMetric.FindAllString(text, -1) {
		out[normalizeMetric(m)] = true
	}
	return out
}

var monthToken = regexp.MustCompile(`(?i)\b(?:(?:jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]{0,6}\.?[ \t]+(?:18|19|20|21)\d{2}|\d{1,2}/(?:18|19|20|21)\d{2}|(?:18|19|20|21)\d{2}-\d{1,2})\b`)

func datesIn(text string) map[string]bool {
	out := map[string]bool{}
	metrics := reMetric.FindAllStringIndex(text, -1)
	for _, match := range reYear.FindAllStringIndex(text, -1) {
		isMetric := false
		for _, metric := range metrics {
			if match[0] >= metric[0] && match[1] <= metric[1] {
				isMetric = true
				break
			}
		}
		if !isMetric {
			out[text[match[0]:match[1]]] = true
		}
	}
	for _, token := range monthToken.FindAllString(text, -1) {
		if month, ok := facts.ExactMonth(token); ok && out[month[:4]] {
			out[month] = true
		}
	}
	return out
}

func sourceYears(p *domain.ResumeProfile) map[string]bool {
	var text strings.Builder
	text.WriteString(profileText(p))
	for _, role := range p.ExperienceDetails {
		text.WriteString(role.EmploymentPeriod)
		text.WriteString(" ")
	}
	for _, education := range p.EducationDetails {
		text.WriteString(education.StartDate)
		text.WriteString(" ")
		text.WriteString(education.YearOfCompletion)
		text.WriteString(" ")
	}
	for _, credential := range p.Certifications {
		text.WriteString(credential.Date)
		text.WriteString(" ")
	}
	for _, publication := range p.Publications {
		text.WriteString(publication.Year)
		text.WriteString(" ")
	}
	for _, presentation := range p.Presentations {
		text.WriteString(presentation.Year)
		text.WriteString(" ")
	}
	for _, grant := range p.Grants {
		text.WriteString(grant.Year)
		text.WriteString(" ")
	}
	return datesIn(text.String())
}

func unsupportedYearFindings(text string, allowed map[string]bool, path string) []Finding {
	var out []Finding
	for year := range datesIn(text) {
		if !allowed[year] {
			out = append(out, Finding{SeverityBlocking, "unsupported_date", path, fmt.Sprintf("the date %q is not supported by the source profile", year)})
		}
	}
	return out
}

type employerClause struct {
	text  string
	roles []domain.ExperienceDetail
}

var employerJoin = regexp.MustCompile(`(?i)\b(?:and|while|whereas|but|then|before|after|versus)\b|,\s+`)

// An explicit "at North Clinic" must not inherit claims from "North".
// Match each mention independently and retain all promotions at the same employer.
func employerClauses(source *domain.ResumeProfile, sentence string) []employerClause {
	if !reYear.MatchString(sentence) && !reMetric.MatchString(sentence) {
		return nil
	}
	type mention struct {
		end   int
		roles []int
	}
	mentions := map[int]mention{}
	for i, role := range source.ExperienceDetails {
		name := strings.TrimSpace(role.Company)
		if name == "" {
			continue
		}
		re := regexp.MustCompile(`(?i)\b(?:at|with|for)\s+(` + regexp.QuoteMeta(name) + `)(?:[^\pL\pN]|$)`)
		for _, loc := range re.FindAllStringSubmatchIndex(sentence, -1) {
			m := mentions[loc[0]]
			if loc[3] > m.end {
				m = mention{end: loc[3]}
			}
			if loc[3] == m.end {
				m.roles = append(m.roles, i)
			}
			mentions[loc[0]] = m
		}
	}
	starts := make([]int, 0, len(mentions))
	for start := range mentions {
		starts = append(starts, start)
	}
	sort.Ints(starts)
	var clauses []employerClause
	left := 0
	for idx, start := range starts {
		m := mentions[start]
		right := len(sentence)
		if idx+1 < len(starts) {
			right = starts[idx+1]
			if m.end > right {
				continue
			}
			// Split only between matched names. This keeps "Smith and Co" intact.
			// A trailing employer ("45% at A and 19% at B") needs the
			// intervening claim on the right of the conjunction.
			gap := sentence[m.end:right]
			joins := employerJoin.FindAllStringIndex(gap, -1)
			if len(joins) > 0 {
				split := joins[len(joins)-1]
				if strings.TrimSpace(gap[split[1]:]) != "" && strings.TrimSpace(gap[:joins[0][0]]) == "" && gap[joins[0][0]] != ',' {
					split = joins[0]
				}
				right = m.end + split[1]
			}
		}
		clause := employerClause{text: sentence[left:right]}
		for _, i := range m.roles {
			clause.roles = append(clause.roles, source.ExperienceDetails[i])
		}
		clauses = append(clauses, clause)
		left = right
	}
	return clauses
}

func attributedYearFindings(clauses []employerClause, path string, allowed map[string]bool) []Finding {
	var out []Finding
	for _, clause := range clauses {
		sentenceYears := datesIn(clause.text)
		if len(sentenceYears) == 0 {
			continue
		}
		employerYears := map[string]bool{}
		for _, role := range clause.roles {
			for year := range datesIn(role.EmploymentPeriod + " " + strings.Join(role.KeyResponsibilities, " ")) {
				employerYears[year] = true
			}
		}
		for year := range sentenceYears {
			if allowed[year] && !employerYears[year] {
				out = append(out, Finding{SeverityBlocking, "misattributed_date", path, fmt.Sprintf("the named employer does not support the date %q", year)})
			}
		}
	}
	return out
}

func attributionClauses(source *domain.ResumeProfile, text string) []employerClause {
	protectedPeriods := map[int]bool{}
	for _, role := range source.ExperienceDetails {
		company := strings.TrimSpace(role.Company)
		if company == "" {
			continue
		}
		companyPattern := regexp.MustCompile(`(?i)` + regexp.QuoteMeta(company))
		for _, match := range companyPattern.FindAllStringIndex(text, -1) {
			for i := match[0]; i < match[1]; i++ {
				if text[i] == '.' {
					protectedPeriods[i] = true
				}
			}
		}
	}
	var clauses []employerClause
	start := 0
	for _, boundary := range attributionBreak.FindAllStringIndex(text, -1) {
		if text[boundary[0]] == '.' && protectedPeriods[boundary[0]] {
			continue
		}
		clauses = append(clauses, employerClauses(source, text[start:boundary[0]])...)
		start = boundary[1]
	}
	return append(clauses, employerClauses(source, text[start:])...)
}

func profileText(p *domain.ResumeProfile) string {
	var b strings.Builder
	b.WriteString(p.Summary + "\n" + strings.Join(p.Skills, " ") + "\n")
	for _, r := range p.ExperienceDetails {
		b.WriteString(r.Position + " " + r.Company + " " + strings.Join(r.KeyResponsibilities, "\n") + " " + strings.Join(r.SkillsAcquired, " ") + "\n")
	}
	for _, pr := range p.Projects {
		b.WriteString(pr.Name + " " + pr.Description + "\n")
	}
	for _, c := range p.Certifications {
		b.WriteString(c.Name + " " + c.Issuer + "\n")
	}
	return b.String()
}

// Check explicit employer attributions separately from unscoped career totals.
func attributedMetrics(source *domain.ResumeProfile, clauses []employerClause, path string) []Finding {
	var findings []Finding
	all := metricsIn(profileText(source))
	for _, clause := range clauses {
		sentence := clause.text
		if len(metricsIn(sentence)) == 0 {
			continue
		}
		var evidence []string
		for _, role := range clause.roles {
			evidence = append(evidence, role.KeyResponsibilities...)
			evidence = append(evidence, role.Position)
		}
		if len(evidence) == 0 {
			continue
		}
		supported := metricsIn(strings.Join(evidence, "\n"))
		for m := range metricsIn(sentence) {
			if all[m] && !supported[m] {
				findings = append(findings, Finding{SeverityBlocking, "misattributed_metric", path, fmt.Sprintf("the named employer does not support %q", m)})
			}
		}
	}
	return findings
}

var attributionBreak = regexp.MustCompile(`[.!?;]\s+|[\r\n]+`)

func normalizeName(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
}

// ClaimFindings compares a generated profile with the authorised source
// profile. Blocking findings are claims the source does not support: invented
// metrics, credentials that were never held, and leadership the role's source
// text does not show. Editorial findings (repeated bullets, keyword stuffing,
// supported job requirements that were left out) are advice, not failures.
// History facts (entries, dates, order) are checked by validateTailoredHistory.
func ClaimFindings(source, generated *domain.ResumeProfile, jobDesc string) []Finding {
	if source == nil || generated == nil {
		return nil
	}
	var out []Finding
	allowed := metricsIn(profileText(source))
	allowedYears := sourceYears(source)

	check := func(loc, text string, evidence map[string]bool) {
		for m := range metricsIn(text) {
			if !evidence[m] {
				out = append(out, Finding{SeverityBlocking, "invented_metric", loc, fmt.Sprintf("the figure %q is unsupported by this source record", m)})
			}
		}
	}
	check("/summary", generated.Summary, allowed)
	out = append(out, unsupportedYearFindings(generated.Summary, allowedYears, "/summary")...)
	clauses := attributionClauses(source, generated.Summary)
	out = append(out, attributedYearFindings(clauses, "/summary", allowedYears)...)
	out = append(out, attributedMetrics(source, clauses, "/summary")...)
	out = append(out, narrativeFindings(source, generated.Summary, "/summary")...)
	for i, r := range generated.ExperienceDetails {
		var src domain.ExperienceDetail
		hasSrc := i < len(source.ExperienceDetails)
		if hasSrc {
			src = source.ExperienceDetails[i]
		}
		srcLeads := hasSrc && claimsLeadership(strings.Join(src.KeyResponsibilities, " ")+" "+src.Position)
		roleMetrics := metricsIn(strings.Join(src.KeyResponsibilities, "\n"))
		roleYears := map[string]bool{}
		if hasSrc {
			roleYears = datesIn(src.Position + " " + src.Company + " " + src.EmploymentPeriod + " " + strings.Join(src.KeyResponsibilities, " ") + " " + strings.Join(src.SkillsAcquired, " "))
		}
		for j, b := range r.KeyResponsibilities {
			loc := fmt.Sprintf("/experience_details/%d/key_responsibilities/%d", i, j)
			check(loc, b, roleMetrics)
			out = append(out, unsupportedYearFindings(b, roleYears, loc)...)
			if !srcLeads && claimsLeadership(b) {
				out = append(out, Finding{SeverityBlocking, "ownership_inflation", loc, "claims leadership or ownership that this role's profile text does not show"})
			}
		}
	}
	for i, project := range generated.Projects {
		var evidence map[string]bool
		var evidenceText string
		for _, original := range source.Projects {
			if normalizeName(original.Name) != normalizeName(project.Name) || original.Link != project.Link {
				continue
			}
			if evidence != nil {
				// Duplicate identities cannot establish which project supplied the figure.
				evidence = nil
				evidenceText = ""
				break
			}
			evidence = metricsIn(original.Description)
			evidenceText = original.Description
		}
		check(fmt.Sprintf("/projects/%d/description", i), project.Description, evidence)
		out = append(out, unsupportedYearFindings(project.Description, datesIn(evidenceText), fmt.Sprintf("/projects/%d/description", i))...)
	}
	// Validate a whole source record so duplicate names cannot be combined
	// to manufacture a new issuer, date or current status.
	type credential struct{ name, issuer, date, link string }
	identity := func(c domain.Certification) credential {
		return credential{normalizeName(c.Name), normalizeName(c.Issuer), normalizeName(c.Date), strings.TrimSpace(c.Link)}
	}
	held := map[credential]int{}
	for _, c := range source.Certifications {
		held[identity(c)]++
	}
	for i, c := range generated.Certifications {
		k := identity(c)
		held[k]--
		if held[k] < 0 {
			out = append(out, Finding{SeverityBlocking, "unsupported_credential", fmt.Sprintf("/certifications/%d", i), fmt.Sprintf("credential %q does not match a source record including issuer, date and link", c.Name)})
		}
	}
	out = append(out, editorialFindings(source, generated, jobDesc)...)
	sortFindings(out)
	return out
}

func tokenSet(s string) map[string]bool { return terms(s) }

func jaccard(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	for k := range a {
		if b[k] {
			inter++
		}
	}
	return float64(inter) / float64(len(a)+len(b)-inter)
}

func editorialFindings(source, generated *domain.ResumeProfile, jobDesc string) []Finding {
	var out []Finding
	type bullet struct {
		loc  string
		toks map[string]bool
	}
	var seen []bullet
	counts := map[string]int{}
	for i, r := range generated.ExperienceDetails {
		for j, b := range r.KeyResponsibilities {
			loc := fmt.Sprintf("/experience_details/%d/key_responsibilities/%d", i, j)
			toks := tokenSet(b)
			for _, prev := range seen {
				if jaccard(toks, prev.toks) >= 0.8 {
					out = append(out, Finding{SeverityEditorial, "repetitive_bullet", loc, "repeats " + prev.loc})
					break
				}
			}
			seen = append(seen, bullet{loc, toks})
			for t := range toks {
				counts[t]++
			}
		}
	}
	// Terms the job itself asks for may legitimately repeat; others repeated
	// across many bullets read as keyword stuffing.
	job := tokenSet(jobDesc)
	for t, n := range counts {
		if n >= 5 && !job[t] {
			out = append(out, Finding{SeverityEditorial, "keyword_stuffing", "/experience_details", fmt.Sprintf("%q appears in %d bullets", t, n)})
		}
	}
	srcTerms := tokenSet(profileText(source))
	genTerms := tokenSet(profileText(generated))
	for t := range job {
		if srcTerms[t] && !genTerms[t] {
			out = append(out, Finding{SeverityEditorial, "omitted_supported_requirement", "/summary", fmt.Sprintf("the job mentions %q, which your profile supports but this version omits", t)})
		}
	}
	sortFindings(out)
	return out
}

func sortFindings(f []Finding) {
	for i := 1; i < len(f); i++ {
		for j := i; j > 0 && (f[j].Code+f[j].Location+f[j].Message) < (f[j-1].Code+f[j-1].Location+f[j-1].Message); j-- {
			f[j], f[j-1] = f[j-1], f[j]
		}
	}
}

// LetterFindings applies the same unsupported-claim rules to a cover letter.
// Vacancy figures are requirements, never evidence for a candidate claim.
func LetterFindings(source *domain.ResumeProfile, letter, _ string) []Finding {
	if source == nil {
		return nil
	}
	allowed := metricsIn(profileText(source) + "\n" + computeExperienceContext(source))
	out := narrativeFindings(source, letter, "/cover_letter")
	allowedYears := sourceYears(source)
	out = append(out, unsupportedYearFindings(letter, allowedYears, "/cover_letter")...)
	clauses := attributionClauses(source, letter)
	out = append(out, attributedYearFindings(clauses, "/cover_letter", allowedYears)...)
	out = append(out, attributedMetrics(source, clauses, "/cover_letter")...)
	for m := range metricsIn(letter) {
		if !allowed[m] {
			out = append(out, Finding{SeverityBlocking, "invented_metric", "/cover_letter", fmt.Sprintf("the figure %q is not in your profile", m)})
		}
	}
	sortFindings(out)
	return out
}

// BlockingError returns an error naming the first blocking finding, or nil.
func BlockingError(findings []Finding) error {
	for _, f := range findings {
		if f.Severity == SeverityBlocking {
			return fmt.Errorf("unsupported claim at %s: %s", f.Location, f.Message)
		}
	}
	return nil
}
