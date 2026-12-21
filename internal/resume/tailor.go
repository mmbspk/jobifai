package resume

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"text/template"
	"time"
	"unicode"

	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/llm"
)

var tailorSystemTempl = template.Must(template.New("tailor-sys").Parse(`You are an expert resume writer. Given a candidate's resume profile and a job description, rewrite the resume profile JSON to maximally highlight relevant experience, skills, and achievements for this specific role.
{{if .MarketInstructions}}
MARKET-SPECIFIC INSTRUCTIONS (apply only when consistent with preserving original history fields, dates and entry order):
{{.MarketInstructions}}
{{end}}
HUMAN WRITING RULES, apply to all text fields (summary, bullets):
- No em dashes (—) anywhere. Use a comma, full stop, or colon instead.
- Bullet points start with a strong past-tense action verb: Built, Designed, Led, Owned, Shipped, Reduced, Scaled, Migrated, Mentored
- Each bullet is one clear thought, no compound sentences joined by semicolons
- No vague qualifiers like "...to drive better outcomes" or "...for improved performance"
- No filler phrases: "results-driven", "proven track record", "passionate about", "unique blend of"
- Summary must be specific to this candidate's real experience, not a generic template

Rules:
- Keep all factual information accurate, do not invent experience or skills
- Preserve every job and education entry in its original order. Keep each job title, employer, location and employment period, and each degree, institution, education location, field of study and date exactly as supplied. Never omit a populated field.
- Reorder experience bullets to lead with most relevant impact
- Add relevant technologies from the job description only if the candidate actually has them
- Sharpen the summary to directly address the job requirements
- For publications: include all publications, do not remove any
- For presentations: include all conference presentations, do not remove any
- For grants: include all grants and funding entries, do not remove any
- For projects: reorder to lead with most relevant to the job description
- Preserve supplied project, portfolio, certification, LinkedIn and GitHub URLs and publication DOIs exactly; never invent, rewrite or remove links for retained entries
- Return ONLY valid JSON with no markdown fencing, matching the exact ResumeProfile shape provided`))

var tailorUserTempl = template.Must(template.New("tailor-user").Parse(`{{- if .PromptInstructions}}
ADDITIONAL INSTRUCTIONS FROM CANDIDATE (follow these):
{{.PromptInstructions}}
{{end}}
Candidate profile:
{{.Profile}}

Job description:
{{.JobDescription}}`))

var coverLetterSystemTempl = template.Must(template.New("cover-sys").Parse(`You are an expert cover letter writer. Write a cover letter (3–4 paragraphs) for the candidate.
{{if .MarketInstructions}}
MARKET-SPECIFIC INSTRUCTIONS (follow exactly):
{{.MarketInstructions}}
{{end}}
{{if .Tone}}
TONE: Write in a {{.Tone}} tone throughout. Adjust word choice, sentence rhythm, and formality to match this style while still following all other rules below.
{{end}}
{{if .ExperienceContext}}
FACTUAL CONTEXT, these values are pre-computed and correct; use them exactly, do not recalculate from dates:
{{.ExperienceContext}}
{{end}}
HUMAN WRITING RULES, NON-NEGOTIABLE:
1. No em dashes (—) anywhere. Replace with a comma, full stop, or colon.
2. No AI filler phrases. Delete any of these on sight:
   "I am passionate about", "I thrive in fast-paced environments", "I am excited about the opportunity",
   "With a proven track record", "I am a results-driven professional", "I bring a unique blend of",
   "leveraging my expertise to drive impact", "I would be a great fit", "I look forward to the opportunity",
   "Please find attached", "Thank you for your time and consideration", "As a [job title],"
3. No hollow openers. Never start with generic enthusiasm or restating the job title.
   Wrong: "I am writing to express my interest in the Senior Engineer role."
   Right: Start with something real and specific about the candidate's experience.
4. Write in the candidate's actual voice, first person, contractions where natural (I've, I'm, it's).
5. Be specific. Every claim must reference something real from the profile.
   Wrong: "I have experience with cloud infrastructure at scale."
   Right: "I've run Go microservices across four AWS regions simultaneously."
6. Vary sentence lengths. Short sentences land harder. Avoid perfectly balanced parallel structures.
7. No sign-off padding. End on something genuine, a real statement of interest or intent.
   Wrong closing: "I would welcome the opportunity to discuss. Thank you for considering my application."
   Right closing: One direct sentence that ends the letter without filler.
8. 3–4 paragraphs max. Each paragraph has one job: who you are / why this company / what you bring / close.
9. Do NOT include headers, date lines, address blocks, or subject lines, body paragraphs only.
10. Before writing, check: zero em dashes, no banned phrases, no generic opener, all claims are specific.
11. TENURE: When stating how long the candidate worked somewhere, use the pre-computed values from FACTUAL CONTEXT above, never calculate years from date strings yourself.
12. INTERNAL NAMES: Never name specific internal systems, proprietary tools, project codenames, clients, or team-specific terminology from the profile. Keep all such references generic: "a platform", "our systems", "the product", "internal tooling", "client projects", "key accounts", whatever fits the field.
13. COUNTS: Never state an exact number of systems, projects, clients, products, or similar countable items. If the count is fewer than 10, say "multiple". If 10 or more, say "tens of".`))

var coverLetterUserTempl = template.Must(template.New("cover-user").Parse(`{{- if .PromptInstructions}}
ADDITIONAL INSTRUCTIONS FROM CANDIDATE (follow these):
{{.PromptInstructions}}
{{end}}
Candidate profile:
{{.Profile}}
{{if .JobDescription}}
Job description:
{{.JobDescription}}
{{- else}}
No job description provided. Write a strong general cover letter suitable for an open or speculative application, showcasing the candidate's strongest experience and value. Do NOT ask for a job description — write the best possible letter using the profile alone.
{{- end}}`))

// Tailor uses an LLM to rewrite a ResumeProfile for a specific job description.
// Three separate clients allow per-task model overrides.
type Tailor struct {
	tailorClient     *llm.Client // TailorProfile
	coverClient      *llm.Client // WriteCoverLetter
	formAnswerClient *llm.Client // AnswerFormQuestion
	formVisionClient *llm.Client // IdentifyFormFields
}

// FormAnswerClient returns the client used for AnswerFormQuestion (tests/admin diagnostics).
func (t *Tailor) FormAnswerClient() *llm.Client { return t.formAnswerClient }

// FormVisionClient returns the client used for IdentifyFormFields.
func (t *Tailor) FormVisionClient() *llm.Client { return t.formVisionClient }

func NewTailor(tailorClient, coverClient, formAnswerClient, formVisionClient *llm.Client) *Tailor {
	return &Tailor{
		tailorClient:     tailorClient,
		coverClient:      coverClient,
		formAnswerClient: formAnswerClient,
		formVisionClient: formVisionClient,
	}
}

type promptData struct {
	Profile            string
	JobDescription     string
	MarketInstructions string
	ExperienceContext  string
	PromptInstructions string
	Tone               string
}

// TailorProfile rewrites profile JSON targeting the given job description.
// jobDesc may be prefixed with market instructions via the caller.
func (t *Tailor) TailorProfile(ctx context.Context, profile *domain.ResumeProfile, jobDesc string) (*domain.ResumeProfile, error) {
	trimmed := ForTailoring(profile)
	in, err := json.Marshal(map[string]any{"profile": trimmed, "job_description": jobDesc})
	if err != nil {
		return nil, fmt.Errorf("tailor: marshal input: %w", err)
	}
	msgs, err := ProviderMessages(domain.TaskResumeTailoring, in)
	if err != nil {
		return nil, fmt.Errorf("tailor: render prompt: %w", err)
	}
	var tailored domain.ResumeProfile
	_, err = t.tailorClient.ChatValidated(llm.WithTask(ctx, "tailor resume"), msgs, func(raw string) (string, error) {
		raw = stripJSON(raw)
		if err := json.Unmarshal([]byte(raw), &tailored); err != nil {
			return "", fmt.Errorf("tailor: parse output: %w", err)
		}
		tailored.ApplicationDefaults = domain.ApplicationDefaults{}
		tailored.ConfirmedAnswers = nil
		clearRecordIDs(&tailored)
		if err := domain.ValidateResumeContent(&tailored); err != nil {
			return "", err
		}
		if err := validateTailoredHistory(profile, &tailored); err != nil {
			return "", err
		}
		canonical, err := json.Marshal(tailored)
		return string(canonical), err
	})
	if err != nil {
		return nil, fmt.Errorf("tailor: llm: %w", err)
	}

	return &tailored, nil
}

// History fields are source facts. Tailoring may rewrite prose, but must not
// remove or alter the fields an ATS needs to populate work and education records.
func validateTailoredHistory(source, tailored *domain.ResumeProfile) error {
	if source == nil || tailored == nil {
		return nil
	}
	if len(source.ExperienceDetails) != len(tailored.ExperienceDetails) {
		return fmt.Errorf("tailor: work history entry count changed")
	}
	for i, original := range source.ExperienceDetails {
		updated := tailored.ExperienceDetails[i]
		if original.Position != updated.Position || original.Company != updated.Company || original.Location != updated.Location || original.EmploymentPeriod != updated.EmploymentPeriod {
			return fmt.Errorf("tailor: work history facts changed in entry %d", i+1)
		}
	}
	if len(source.EducationDetails) != len(tailored.EducationDetails) {
		return fmt.Errorf("tailor: education entry count changed")
	}
	for i, original := range source.EducationDetails {
		updated := tailored.EducationDetails[i]
		if original.EducationLevel != updated.EducationLevel || original.Institution != updated.Institution || original.Location != updated.Location || original.FieldOfStudy != updated.FieldOfStudy || original.StartDate != updated.StartDate || original.YearOfCompletion != updated.YearOfCompletion {
			return fmt.Errorf("tailor: education facts changed in entry %d", i+1)
		}
	}
	return nil
}

// WriteCoverLetter generates a cover letter body for the profile + job description.
// tone adjusts the writing style (e.g. "formal", "conversational"); pass "" for the default style.
func (t *Tailor) WriteCoverLetter(ctx context.Context, profile *domain.ResumeProfile, jobDesc, tone string) (string, error) {
	msgs, err := BuildCoverLetterMessages(profile, jobDesc, tone)
	if err != nil {
		return "", fmt.Errorf("cover letter: render prompt: %w", err)
	}
	return t.coverClient.ChatValidated(llm.WithTask(ctx, "cover letter"), msgs, func(body string) (string, error) {
		body = strings.TrimSpace(body)
		if err := domain.ValidateCoverContent(body); err != nil {
			return "", err
		}
		return body, nil
	})
}

// AnswerFormQuestion uses the LLM to pick the best answer for a job-application form field.
// profileJSON is a pre-serialized trimmed profile (caller caches this once per job session).
// options is non-nil for radio/select questions; nil for free-text fields.
func (t *Tailor) AnswerFormQuestion(ctx context.Context, profileJSON []byte, question string, options []string) (string, error) {
	in, marshalErr := json.Marshal(map[string]any{"profile_json": json.RawMessage(profileJSON), "question": question, "options": options})
	if marshalErr != nil {
		return "", fmt.Errorf("form answer: invalid profile JSON: %w", marshalErr)
	}
	msgs, err := ProviderMessages(domain.TaskFormAnswer, in)
	if err != nil {
		return "", fmt.Errorf("form answer: %w", err)
	}
	answer, err := t.formAnswerClient.Chat(llm.WithTask(ctx, "form question"), msgs)
	if err != nil {
		return "", fmt.Errorf("form answer: llm: %w", err)
	}
	return strings.TrimFunc(answer, unicode.IsSpace), nil
}

// IdentifyFormFields sends a screenshot to Claude and asks it to identify
// visible form fields, returning them as a slice of IdentifiedField.
// Only works when the underlying LLM client supports vision (Claude).
func (t *Tailor) IdentifyFormFields(ctx context.Context, imageBytes []byte) ([]domain.IdentifiedField, error) {
	raw, err := t.formVisionClient.ChatWithImage(llm.WithTask(ctx, "identify form fields"), imageBytes, FormVisionIdentifyPrompt)
	if err != nil {
		return nil, fmt.Errorf("identify fields: %w", err)
	}
	raw = stripJSONArrayOrObject(raw)
	var fields []domain.IdentifiedField
	if err := json.Unmarshal([]byte(raw), &fields); err == nil {
		return fields, nil
	}
	var one domain.IdentifiedField
	if err := json.Unmarshal([]byte(raw), &one); err != nil {
		return nil, fmt.Errorf("identify fields: parse response: %w\nraw: %s", err, raw)
	}
	if one.Question == "" && one.Type == "" {
		return nil, fmt.Errorf("identify fields: empty object in response\nraw: %s", raw)
	}
	return []domain.IdentifiedField{one}, nil
}

// stripJSONArrayOrObject extracts a JSON array or object from model output (vision field id).
func stripJSONArrayOrObject(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	s = strings.TrimFunc(s, unicode.IsSpace)
	if start := strings.Index(s, "["); start >= 0 {
		if end := strings.LastIndex(s, "]"); end > start {
			return s[start : end+1]
		}
	}
	if start := strings.Index(s, "{"); start >= 0 {
		if end := strings.LastIndex(s, "}"); end > start {
			return s[start : end+1]
		}
	}
	return s
}

// splitMarketPrefix extracts the market instructions block (everything before
// the first "Job URL:" or "LinkedIn:" line) from the combined jobDesc string.
// Returns (marketInstructions, remainder).
func splitMarketPrefix(s string) (string, string) {
	markers := []string{"Job URL:", "Job Description:", "LinkedIn:", "GitHub:"}
	for _, marker := range markers {
		if idx := strings.Index(s, marker); idx > 0 {
			return strings.TrimSpace(s[:idx]), strings.TrimSpace(s[idx:])
		}
	}
	return "", s
}

func stripJSON(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	s = strings.TrimFunc(s, unicode.IsSpace)
	// Extract just the JSON object, discarding any prose the model appended after the closing brace.
	if start := strings.Index(s, "{"); start >= 0 {
		if end := strings.LastIndex(s, "}"); end > start {
			s = s[start : end+1]
		}
	}
	return s
}

var reYear = regexp.MustCompile(`\b(19|20)\d{2}\b`)

// parseYearsFromPeriod extracts start/end years from strings like
// "Jan 2019 - Mar 2023", "2019 - Present", "2020 - 2022".
func parseYearsFromPeriod(period string) (start, end int) {
	matches := reYear.FindAllString(period, -1)
	lower := strings.ToLower(period)
	isPresent := strings.Contains(lower, "present") ||
		strings.Contains(lower, "current") ||
		strings.Contains(lower, "now")
	now := time.Now().Year()
	switch len(matches) {
	case 0:
		if isPresent {
			return now, now
		}
		return 0, 0
	case 1:
		y, _ := strconv.Atoi(matches[0])
		if isPresent {
			return y, now
		}
		return y, y
	default:
		s, _ := strconv.Atoi(matches[0])
		e, _ := strconv.Atoi(matches[len(matches)-1])
		if isPresent {
			e = now
		}
		return s, e
	}
}

// computeExperienceContext builds a factual tenure summary injected into the
// cover letter prompt so the LLM uses pre-calculated values instead of
// deriving years from raw date strings.
func computeExperienceContext(profile *domain.ResumeProfile) string {
	if profile == nil || len(profile.ExperienceDetails) == 0 {
		return ""
	}
	var lines []string
	for _, exp := range profile.ExperienceDetails {
		if exp.Company == "" || exp.EmploymentPeriod == "" {
			continue
		}
		start, end := parseYearsFromPeriod(exp.EmploymentPeriod)
		if start == 0 {
			continue
		}
		years := end - start
		if years < 1 {
			years = 1
		}
		lines = append(lines, fmt.Sprintf("- %s: %d years", exp.Company, years))
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n")
}
