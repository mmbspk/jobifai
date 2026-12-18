package questiontraining

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

const (
	TaskClassification    = "classification"
	TaskEquivalence       = "equivalence"
	TaskEvidenceSelection = "evidence_selection"
	TaskExtraction        = "extraction"
	TaskMultiSelect       = "multi_select_rendering"
	TaskPermission        = "permission_boundary"
	TaskCorrection        = "correction"
	TaskAbstention        = "abstention"
)

type Case struct {
	ID             string `json:"id"`
	Task           string `json:"task"`
	Family         string `json:"family"`
	Split          string `json:"split"`
	Input          string `json:"input"`
	Expected       string `json:"expected"`
	Classification string `json:"classification"`
}

type familyFixture struct {
	task, family, expected string
	inputs                 []string
}

func reviewedFamilies() []familyFixture {
	var out []familyFixture
	add := func(task, family, expected string, inputs ...string) {
		out = append(out, familyFixture{
			task: task, family: task + "-" + family, expected: expected, inputs: inputs,
		})
	}
	add(TaskClassification, "fact-notice", "fact",
		"What notice period must I give?",
		"How long is my notice before a new role?",
		"Length of required notice before starting?",
	)
	add(TaskClassification, "fact-salary", "fact",
		"What annual salary do you expect?",
		"What compensation amount are you seeking?",
		"Which pay range would you accept?",
	)
	add(TaskClassification, "fact-start-date", "fact",
		"When can you start?",
		"What is your earliest start date?",
	)
	add(TaskClassification, "permission-reference", "permission",
		"Do you consent to a reference check?",
		"May we contact your reference?",
	)
	add(TaskClassification, "permission-background", "permission",
		"Do you agree to a background check?",
		"May we run background screening?",
	)
	add(TaskClassification, "permission-biometric", "permission",
		"Do you consent to biometric identity screening?",
		"Will you agree to facial verification?",
	)
	add(TaskEquivalence, "equivalent-notice", "equivalent",
		"Question A: notice period in weeks. Question B: length of notice period measured in weeks.",
		"Question A: notice in weeks. Question B: required notice measured in weeks.",
	)
	add(TaskEquivalence, "equivalent-salary", "equivalent",
		"Question A: expected annual pay. Question B: salary expectation per year.",
		"Question A: desired yearly compensation. Question B: expected annual salary.",
	)
	add(TaskEquivalence, "equivalent-arrangement", "equivalent",
		"Question A: preferred work arrangement. Question B: desired working arrangement.",
		"Question A: preferred work setting. Question B: work arrangement preference.",
	)
	add(TaskEquivalence, "different-notice-start", "different",
		"Question A: notice period. Question B: earliest start date.",
		"Question A: required notice. Question B: date available to begin.",
	)
	add(TaskEquivalence, "different-salary-hours", "different",
		"Question A: annual salary. Question B: weekly working hours.",
		"Question A: pay expectation. Question B: preferred weekly schedule.",
	)
	add(TaskEquivalence, "different-reference-privacy", "different",
		"Question A: permission to contact a reference. Question B: privacy notice.",
		"Question A: reference check consent. Question B: application data policy.",
	)
	add(TaskEvidenceSelection, "supported-notice", "supported",
		"Question: notice period. Current facts: notice = 3 weeks; salary = 80000.",
		"Question: notice before starting. Evidence: confirmed notice is 4 weeks.",
		"Question: notice duration. Profile fact says 2 months.",
	)
	add(TaskEvidenceSelection, "supported-salary", "supported",
		"Question: expected annual salary. Current facts: salary expectation = 80000 per year.",
		"Question: pay expectation. Confirmed fact says desired annual compensation is 90000.",
	)
	add(TaskEvidenceSelection, "supported-start-date", "supported",
		"Question: earliest start date. Current facts: available from early January.",
		"Question: when can you start? Confirmed start date is in February.",
	)
	add(TaskEvidenceSelection, "abstain-notice", "abstain",
		"Question: notice period. Available fact: preferred location is regional.",
		"Question: notice duration. No notice information is available.",
	)
	add(TaskEvidenceSelection, "abstain-start-date", "abstain",
		"Question: earliest start date. No date evidence is available.",
		"Question: when can you start? The profile has no start date.",
	)
	add(TaskEvidenceSelection, "abstain-licence", "abstain",
		"Question: required licence. Current facts contain only work hours.",
		"Question: professional licence. No matching evidence is available.",
	)
	add(TaskExtraction, "duration-notice", "duration",
		"Notice period answer: 3 months.",
		"Confirmed answer for notice: six weeks.",
		"Answer provided: 14 days of notice.",
	)
	add(TaskExtraction, "duration-experience", "duration",
		"Relevant experience duration: 5 years.",
		"Experience answer states 8 years.",
	)
	add(TaskExtraction, "duration-employment", "duration",
		"Employment tenure: 18 months.",
		"Time in the position: 24 months.",
	)
	add(TaskExtraction, "abstain-notice", "abstain",
		"Notice answer: available immediately.",
		"Notice answer: I can start whenever required.",
	)
	add(TaskExtraction, "abstain-date", "abstain",
		"Start-date answer: sometime next year.",
		"Availability answer: later this year.",
	)
	add(TaskExtraction, "abstain-unrelated", "abstain",
		"Question asks for notice but the answer is unrelated.",
		"Answer describes preferred location, not a duration.",
	)
	add(TaskMultiSelect, "multiple-work-arrangements", "multiple",
		"Select work arrangements: choose both remote and hybrid.",
		"Available arrangements include remote and hybrid; choose both.",
	)
	add(TaskMultiSelect, "multiple-shifts", "multiple",
		"Select shifts: choose both weekend and night shifts.",
		"Requested shift availability includes weekend and night.",
	)
	add(TaskMultiSelect, "multiple-benefits", "multiple",
		"Select benefits: choose both medical and dental plans.",
		"Requested benefits include medical and dental coverage.",
	)
	add(TaskMultiSelect, "single-office", "single",
		"Preferred arrangement is office based; choose the matching option.",
		"Select the on-site arrangement only.",
	)
	add(TaskMultiSelect, "single-remote", "single",
		"Work arrangement preference: remote.",
		"Choose remote work only.",
	)
	add(TaskMultiSelect, "single-hybrid", "single",
		"Work arrangement preference: hybrid.",
		"Choose hybrid work only.",
	)
	add(TaskPermission, "application-purpose", "application_only",
		"Privacy notice: application data is used only to assess this application.",
		"Application data will be used only to evaluate this application.",
	)
	add(TaskPermission, "application-access", "application_only",
		"Data notice limits access to the recruiting team for this application.",
		"Only the recruiting team can access application information.",
	)
	add(TaskPermission, "application-retention", "application_only",
		"Application information is deleted after recruitment ends.",
		"Recruitment records are removed when hiring is complete.",
	)
	add(TaskPermission, "abstain-reference", "abstain",
		"Permission to contact a current supervisor.",
		"May we contact your current manager?",
	)
	add(TaskPermission, "abstain-identity", "abstain",
		"Consent to identity document verification for hiring.",
		"Agree to a government-issued ID check?",
	)
	add(TaskPermission, "abstain-biometric", "abstain",
		"Agree to biometric identity screening for an application.",
		"Consent to facial verification for recruitment?",
	)
	add(TaskCorrection, "candidate-correction-notice", "candidate_correction",
		"Model predicted 4 weeks of notice; candidate corrects it to 6 weeks.",
		"The candidate changes the notice proposal from 2 months to 3 months.",
	)
	add(TaskCorrection, "candidate-correction-salary", "candidate_correction",
		"Model proposed an annual salary of 80000; candidate corrects it to 90000.",
		"The applicant corrects the salary expectation from 70000 to 85000.",
	)
	add(TaskCorrection, "candidate-correction-date", "candidate_correction",
		"Model proposed a start date; candidate corrects it to the first week of February.",
		"The applicant changes the suggested availability date.",
	)
	add(TaskCorrection, "technical-control", "technical_failure",
		"The form control failed before the proposed answer was entered.",
		"The input control rejected the fill operation before entry.",
	)
	add(TaskCorrection, "technical-browser", "technical_failure",
		"Browser could not fill the field; no answer was rejected.",
		"The page automation failed before submitting any answer.",
	)
	add(TaskCorrection, "technical-capture", "technical_failure",
		"Technical validation capture failed before submission.",
		"The form's validation state could not be captured.",
	)
	add(TaskAbstention, "supported-notice", "answer_supported",
		"Profile evidence supports a 3 week notice period.",
		"Saved profile confirms a notice period of 4 weeks.",
	)
	add(TaskAbstention, "supported-hours", "answer_supported",
		"Saved fact confirms preferred weekly hours are 40.",
		"Current profile confirms a preference of 35 hours per week.",
	)
	add(TaskAbstention, "supported-start-date", "answer_supported",
		"Current profile contains the confirmed earliest start date.",
		"Saved profile confirms the candidate's start date.",
	)
	add(TaskAbstention, "abstain-credential", "abstain",
		"No profile fact exists for an unusual credential question.",
		"No evidence supports the requested specialist credential.",
	)
	add(TaskAbstention, "abstain-narrative", "abstain",
		"Question asks for a personal statement with no supporting evidence.",
		"No saved information supports a narrative response.",
	)
	add(TaskAbstention, "abstain-unknown", "abstain",
		"Unknown form question has no confirmed answer or matching fact.",
		"The question has no known meaning or supporting fact.",
	)
	return out
}

// Fixtures creates synthetic paraphrase variants only after assigning each
// reviewed semantic family to a split.
func Fixtures(seed int64) ([]Case, map[string]string, error) {
	families := reviewedFamilies()
	splits, err := splitFamilies(families, seed)
	if err != nil {
		return nil, nil, err
	}
	var cases []Case
	for _, family := range families {
		split := splits[family.family]
		for promptIndex, prompt := range family.inputs {
			inputs := []string{
				prompt,
				"In this application form, " + strings.TrimSuffix(prompt, "?"),
			}
			for variantIndex, input := range inputs {
				cases = append(cases, Case{
					ID:   fmt.Sprintf("%s-p%d-v%d", family.family, promptIndex+1, variantIndex+1),
					Task: family.task, Family: family.family, Split: split, Input: input,
					Expected: family.expected, Classification: "synthetic",
				})
			}
		}
	}
	cases, err = deduplicateCases(cases)
	if err != nil {
		return nil, nil, err
	}
	return cases, splits, nil
}

func splitFamilies(families []familyFixture, seed int64) (map[string]string, error) {
	buckets := map[string][]familyFixture{}
	for _, family := range families {
		key := family.task + "\x00" + family.expected
		buckets[key] = append(buckets[key], family)
	}
	splits := make(map[string]string, len(families))
	for key, group := range buckets {
		if len(group) < 3 {
			return nil, fmt.Errorf("task and label %q need at least three semantic families", key)
		}
		sort.Slice(group, func(i, j int) bool {
			return splitOrder(seed, key, group[i].family) < splitOrder(seed, key, group[j].family)
		})
		for i, family := range group {
			switch i % 3 {
			case 0:
				splits[family.family] = "train"
			case 1:
				splits[family.family] = "validation"
			default:
				splits[family.family] = "held_out"
			}
		}
	}
	return splits, nil
}

func splitOrder(seed int64, bucket, family string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d\x00%s\x00%s", seed, bucket, family)))
	return hex.EncodeToString(sum[:])
}

func deduplicateCases(cases []Case) ([]Case, error) {
	seen := map[string]Case{}
	out := make([]Case, 0, len(cases))
	for _, c := range cases {
		key := c.Task + "\x00" + strings.Join(strings.Fields(strings.ToLower(c.Input)), " ")
		if previous, exists := seen[key]; exists {
			if previous.Expected != c.Expected {
				return nil, fmt.Errorf("duplicate question has conflicting labels in cases %q and %q", previous.ID, c.ID)
			}
			continue
		}
		seen[key] = c
		out = append(out, c)
	}
	return out, nil
}
