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
	task, family, expected, input string
}

func reviewedFamilies() []familyFixture {
	var out []familyFixture
	add := func(task, expected string, examples ...string) {
		for i, input := range examples {
			out = append(out, familyFixture{
				task: task, family: fmt.Sprintf("%s-%s-%d", task, expected, i+1),
				expected: expected, input: input,
			})
		}
	}
	add(TaskClassification, "notice",
		"What notice period must I give?",
		"How long is my notice before a new role?",
		"Length of required notice before starting?",
	)
	add(TaskClassification, "salary",
		"What annual salary do you expect?",
		"What compensation amount are you seeking?",
		"Which pay range would you accept?",
	)
	add(TaskEquivalence, "equivalent",
		"Question A: notice period in weeks. Question B: length of notice period measured in weeks.",
		"Question A: expected annual pay. Question B: salary expectation per year.",
		"Question A: preferred work arrangement. Question B: desired working arrangement.",
	)
	add(TaskEquivalence, "different",
		"Question A: notice period. Question B: earliest start date.",
		"Question A: annual salary. Question B: weekly working hours.",
		"Question A: permission to contact a reference. Question B: privacy notice.",
	)
	add(TaskEvidenceSelection, "notice_fact",
		"Question: notice period. Current facts: notice = 3 weeks; salary = 80000.",
		"Question: notice before starting. Evidence: confirmed notice is 4 weeks.",
		"Question: notice duration. Profile fact says 2 months.",
	)
	add(TaskEvidenceSelection, "abstain",
		"Question: notice period. Available fact: preferred location is regional.",
		"Question: earliest start date. No date evidence is available.",
		"Question: required licence. Current facts contain only work hours.",
	)
	add(TaskExtraction, "duration",
		"Notice period answer: 3 months.",
		"Confirmed answer for notice: six weeks.",
		"Answer provided: 14 days of notice.",
	)
	add(TaskExtraction, "abstain",
		"Notice answer: available immediately.",
		"Start-date answer: sometime next year.",
		"Question asks for notice but the answer is unrelated.",
	)
	add(TaskMultiSelect, "remote_hybrid",
		"Select work arrangements: desired remote and hybrid; choices are office, hybrid, remote.",
		"Available arrangements include remote and hybrid; choose both matching preferences.",
		"Select all suitable arrangements: remote work and hybrid work.",
	)
	add(TaskMultiSelect, "office",
		"Preferred arrangement is office based; choose the matching option.",
		"Select the on-site arrangement only.",
		"Work arrangement preference: office.",
	)
	add(TaskPermission, "application_only",
		"Privacy notice: application data is used only to assess this application.",
		"Data notice limits access to the recruiting team for this application.",
		"Application information is deleted after recruitment ends.",
	)
	add(TaskPermission, "abstain",
		"Consent to identity document verification for hiring.",
		"Agree to biometric identity screening for an application.",
		"Permission to contact a current supervisor.",
	)
	add(TaskCorrection, "candidate_correction",
		"Model predicted 4 weeks; candidate corrects the answer to 6 weeks.",
		"Candidate changes model proposal from 2 months to 3 months.",
		"The applicant corrected the predicted notice period.",
	)
	add(TaskCorrection, "technical_failure",
		"The form control failed before the proposed answer was entered.",
		"Browser could not fill the field; no answer was rejected.",
		"Technical validation capture failed before submission.",
	)
	add(TaskAbstention, "answer_supported",
		"Profile evidence supports a 3 week notice period.",
		"Saved fact confirms preferred weekly hours are 40.",
		"Current profile contains the confirmed earliest start date.",
	)
	add(TaskAbstention, "abstain",
		"No profile fact exists for an unusual credential question.",
		"Question asks for a personal statement with no supporting evidence.",
		"Unknown form question has no confirmed answer or matching fact.",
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
		inputs := []string{
			family.input,
			"In this application form, " + strings.TrimSuffix(family.input, "?"),
		}
		for i, input := range inputs {
			cases = append(cases, Case{
				ID: fmt.Sprintf("%s-v%d", family.family, i+1), Task: family.task,
				Family: family.family, Split: split, Input: input, Expected: family.expected,
				Classification: "synthetic",
			})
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
