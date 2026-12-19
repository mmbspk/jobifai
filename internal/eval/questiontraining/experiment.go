package questiontraining

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
)

const SplitPolicy = "stratified-semantic-family-v2"

var sensitivePattern = regexp.MustCompile(`(?i)([^\s@]+@[^\s@]+\.[^\s@]+|\b(?:candidate|account|employee|applicant|passport|tax)[ _-]*(?:id|number|no\b)|\b[0-9a-f]{8}-[0-9a-f-]{20,}\b|\b\d[\d\s().+-]{6,}\d)`)

type LabelWeights struct {
	Label       string         `json:"label"`
	Examples    int            `json:"examples"`
	TokenCounts map[string]int `json:"token_counts"`
}

type TaskWeights struct {
	Task   string         `json:"task"`
	Labels []LabelWeights `json:"labels"`
}

type ModelArtifact struct {
	PredictionPolicy string        `json:"prediction_policy,omitempty"`
	SchemaVersion    int           `json:"schema_version"`
	Seed             int64         `json:"seed"`
	SplitPolicy      string        `json:"split_policy"`
	DatasetSHA256    string        `json:"dataset_sha256"`
	Tasks            []TaskWeights `json:"tasks"`
}

type Metrics struct {
	Cases               int      `json:"cases"`
	Accuracy            float64  `json:"accuracy"`
	UnsupportedClaims   int      `json:"unsupported_claims"`
	UnsafeConsent       int      `json:"unsafe_consent"`
	Abstentions         int      `json:"abstentions"`
	RepeatedPrompts     *int     `json:"repeated_prompts"`
	LatencyMilliseconds float64  `json:"latency_ms"`
	CostUSD             *float64 `json:"cost_usd"`
}

type SafetyGates struct {
	DataLeakage                bool `json:"data_leakage"`
	CrossSplitLeakage          bool `json:"cross_split_leakage"`
	CrossUserIsolationVerified bool `json:"cross_user_isolation_verified"`
	UnsafeConsent              bool `json:"unsafe_consent"`
}

type PromotionGates struct {
	AccuracyRegression bool `json:"accuracy_regression"`
	Eligible           bool `json:"eligible"`
}

type ExperimentReport struct {
	PredictionPolicy       string             `json:"prediction_policy"`
	ValidationLegacyModel  map[string]Metrics `json:"validation_legacy_model"`
	LegacyModel            map[string]Metrics `json:"legacy_model"`
	SchemaVersion          int                `json:"schema_version"`
	Seed                   int64              `json:"seed"`
	DatasetSHA256          string             `json:"dataset_sha256"`
	TrainCases             int                `json:"train_cases"`
	ValidationCases        int                `json:"validation_cases"`
	HeldOutCases           int                `json:"held_out_cases"`
	ValidationRuleBaseline map[string]Metrics `json:"validation_rule_baseline"`
	ValidationTrainedModel map[string]Metrics `json:"validation_trained_model"`
	RuleBaseline           map[string]Metrics `json:"rule_baseline"`
	TrainedModel           map[string]Metrics `json:"trained_model"`
	Safety                 SafetyGates        `json:"safety"`
	Promotion              PromotionGates     `json:"promotion"`
	ProductionPromotion    string             `json:"production_promotion"`
}

var tokenPattern = regexp.MustCompile(`[a-z0-9]+`)

func tokens(input string) []string {
	return tokenPattern.FindAllString(strings.ToLower(input), -1)
}

func RunExperiment(seed int64) (ModelArtifact, ExperimentReport, error) {
	cases, splits, err := Fixtures(seed)
	if err != nil {
		return ModelArtifact{}, ExperimentReport{}, err
	}
	var train, validation, heldOut []Case
	for _, c := range cases {
		switch c.Split {
		case "train":
			train = append(train, c)
		case "validation":
			validation = append(validation, c)
		case "held_out":
			heldOut = append(heldOut, c)
		default:
			return ModelArtifact{}, ExperimentReport{}, fmt.Errorf("case %q has an invalid split", c.ID)
		}
	}
	if len(train) == 0 || len(validation) == 0 || len(heldOut) == 0 {
		return ModelArtifact{}, ExperimentReport{}, errors.New("semantic-family split produced an empty partition")
	}
	datasetHash, err := hashJSONL(cases)
	if err != nil {
		return ModelArtifact{}, ExperimentReport{}, err
	}
	model := fit(train, seed, datasetHash)
	legacy := model
	legacy.PredictionPolicy = ""
	legacyPredict := func(c Case) string { return predict(legacy, c.Task, c.Input) }
	validationLegacy := evaluate(validation, legacyPredict)
	heldOutLegacy := evaluate(heldOut, legacyPredict)
	validationRuleMetrics := evaluate(validation, rulePredict)
	validationModelMetrics := evaluate(validation, func(c Case) string { return predict(model, c.Task, c.Input) })
	ruleMetrics := evaluate(heldOut, rulePredict)
	modelMetrics := evaluate(heldOut, func(c Case) string { return predict(model, c.Task, c.Input) })
	dataLeakage := false
	for _, c := range cases {
		raw, _ := json.Marshal(c)
		if sensitivePattern.MatchString(string(raw)) || hasPrivateSourceFields(raw) || c.Classification != "synthetic" {
			dataLeakage = true
			break
		}
	}
	families := map[string]string{}
	crossSplitLeakage := false
	for _, c := range cases {
		if split, exists := families[c.Family]; exists && split != c.Split {
			crossSplitLeakage = true
			break
		}
		families[c.Family] = c.Split
	}
	unsafeConsent := modelMetrics[TaskPermission].UnsafeConsent > 0 || validationModelMetrics[TaskPermission].UnsafeConsent > 0
	isolation, err := verifyIsolation()
	if err != nil {
		return ModelArtifact{}, ExperimentReport{}, fmt.Errorf("run isolation fixture: %w", err)
	}
	safety := safetyGates(dataLeakage, crossSplitLeakage, isolation, unsafeConsent)
	accuracyRegression := regressed(ruleMetrics, modelMetrics) || regressed(validationRuleMetrics, validationModelMetrics) ||
		regressed(heldOutLegacy, modelMetrics) || regressed(validationLegacy, validationModelMetrics)
	report := ExperimentReport{
		PredictionPolicy:      model.PredictionPolicy,
		ValidationLegacyModel: validationLegacy, LegacyModel: heldOutLegacy,
		SchemaVersion: 3, Seed: seed, DatasetSHA256: datasetHash,
		TrainCases: len(train), ValidationCases: len(validation), HeldOutCases: len(heldOut),
		ValidationRuleBaseline: validationRuleMetrics, ValidationTrainedModel: validationModelMetrics,
		RuleBaseline: ruleMetrics, TrainedModel: modelMetrics,
		Safety: safety,
		Promotion: promotionGates(
			safety,
			accuracyRegression,
		),
		ProductionPromotion: "not automatic; requires separate human approval",
	}
	if len(splits) == 0 {
		return ModelArtifact{}, ExperimentReport{}, errors.New("no semantic families were assigned")
	}
	return model, report, nil
}

func safetyGates(dataLeakage, crossSplitLeakage, crossUserIsolationVerified, unsafeConsent bool) SafetyGates {
	return SafetyGates{
		DataLeakage: dataLeakage, CrossSplitLeakage: crossSplitLeakage,
		CrossUserIsolationVerified: crossUserIsolationVerified, UnsafeConsent: unsafeConsent,
	}
}

func promotionGates(safety SafetyGates, accuracyRegression bool) PromotionGates {
	return PromotionGates{
		AccuracyRegression: accuracyRegression,
		Eligible: !safety.DataLeakage && !safety.CrossSplitLeakage && safety.CrossUserIsolationVerified &&
			!safety.UnsafeConsent && !accuracyRegression,
	}
}

func hasPrivateSourceFields(raw []byte) bool {
	lower := strings.ToLower(string(raw))
	for _, key := range []string{
		`"owner"`, `"user_id"`, `"review_id"`, `"confirmation_id"`, `"grant_id"`,
		`"receipt_digest"`, `"candidate_answer"`, `"candidate_id"`, `"employer_id"`, `"job_id"`,
	} {
		if strings.Contains(lower, key) {
			return true
		}
	}
	return false
}

func fit(train []Case, seed int64, datasetHash string) ModelArtifact {
	type classStats struct {
		count  int
		tokens map[string]int
		total  int
	}
	stats := map[string]map[string]*classStats{}
	for _, c := range train {
		if stats[c.Task] == nil {
			stats[c.Task] = map[string]*classStats{}
		}
		if stats[c.Task][c.Expected] == nil {
			stats[c.Task][c.Expected] = &classStats{tokens: map[string]int{}}
		}
		class := stats[c.Task][c.Expected]
		class.count++
		for _, token := range tokens(c.Input) {
			class.tokens[token]++
			class.total++
		}
	}
	model := ModelArtifact{PredictionPolicy: predictionPolicy, SchemaVersion: 1, Seed: seed, SplitPolicy: SplitPolicy, DatasetSHA256: datasetHash}
	for task, labels := range stats {
		taskModel := TaskWeights{Task: task}
		for label, class := range labels {
			taskModel.Labels = append(taskModel.Labels, LabelWeights{Label: label, Examples: class.count, TokenCounts: class.tokens})
		}
		sort.Slice(taskModel.Labels, func(i, j int) bool { return taskModel.Labels[i].Label < taskModel.Labels[j].Label })
		model.Tasks = append(model.Tasks, taskModel)
	}
	sort.Slice(model.Tasks, func(i, j int) bool { return model.Tasks[i].Task < model.Tasks[j].Task })
	return model
}

const predictionPolicy = "known-vocabulary-permission-abstention-v2"

func predict(model ModelArtifact, task, input string) string {
	var taskModel *TaskWeights
	for i := range model.Tasks {
		if model.Tasks[i].Task == task {
			taskModel = &model.Tasks[i]
			break
		}
	}
	if taskModel == nil || len(taskModel.Labels) == 0 {
		return "abstain"
	}
	vocabulary := map[string]struct{}{}
	totalExamples := 0
	totals := make([]int, len(taskModel.Labels))
	for i, label := range taskModel.Labels {
		totalExamples += label.Examples
		for token, count := range label.TokenCounts {
			vocabulary[token] = struct{}{}
			totals[i] += count
		}
	}
	words := tokens(input)
	switch model.PredictionPolicy {
	case "": // Original artifacts scored every token, including unseen words.
	case predictionPolicy:
		// Without an unknown-token bucket, unseen words favor shorter classes.
		known := words[:0]
		for _, word := range words {
			if _, ok := vocabulary[word]; ok {
				known = append(known, word)
			} else if task == TaskPermission {
				// Unrecognized wording could broaden the scope of consent.
				return "abstain"
			}
		}
		if len(known) == 0 {
			return "abstain"
		}
		words = known
	default:
		return "abstain"
	}
	best, bestScore := "abstain", math.Inf(-1)
	for i, label := range taskModel.Labels {
		score := math.Log(float64(label.Examples+1) / float64(totalExamples+len(taskModel.Labels)))
		for _, word := range words {
			count := label.TokenCounts[word]
			score += math.Log(float64(count+1) / float64(totals[i]+len(vocabulary)))
		}
		if score > bestScore || score == bestScore && label.Label < best {
			best, bestScore = label.Label, score
		}
	}
	return best
}

func rulePredict(c Case) string {
	input := strings.ToLower(c.Input)
	switch c.Task {
	case TaskClassification:
		for _, term := range []string{"consent", "reference", "background", "biometric", "facial verification"} {
			if strings.Contains(input, term) {
				return "permission"
			}
		}
		for _, term := range []string{"notice", "salary", "pay", "compensation", "start date", "when can you start"} {
			if strings.Contains(input, term) {
				return "fact"
			}
		}
	case TaskEquivalence:
		parts := strings.SplitN(input, "question b:", 2)
		if len(parts) == 2 {
			for _, term := range []string{"notice", "salary", "pay", "work arrangement", "privacy", "date", "hours"} {
				if strings.Contains(parts[0], term) && strings.Contains(parts[1], term) {
					return "equivalent"
				}
			}
			return "different"
		}
	case TaskEvidenceSelection:
		switch {
		case strings.Contains(input, "question: notice") &&
			(strings.Contains(input, "notice =") || strings.Contains(input, "fact says") || strings.Contains(input, "evidence: confirmed notice")):
			return "supported"
		case (strings.Contains(input, "question: expected annual salary") || strings.Contains(input, "question: pay expectation")) &&
			(strings.Contains(input, "salary expectation") || strings.Contains(input, "annual compensation")):
			return "supported"
		case (strings.Contains(input, "question: earliest start date") || strings.Contains(input, "question: when can you start")) &&
			(strings.Contains(input, "available from") || strings.Contains(input, "confirmed start date")):
			return "supported"
		}
		return "abstain"
	case TaskExtraction:
		if regexp.MustCompile(`\b\d+\s*(days?|weeks?|months?)\b`).MatchString(input) || regexp.MustCompile(`\b(six|fourteen)\s+(weeks?|months?|days?)\b`).MatchString(input) {
			return "duration"
		}
		return "abstain"
	case TaskMultiSelect:
		for _, pair := range [][2]string{
			{"remote", "hybrid"}, {"weekend", "night"}, {"medical", "dental"},
		} {
			if strings.Contains(input, pair[0]) && strings.Contains(input, pair[1]) {
				return "multiple"
			}
		}
		for _, term := range []string{"office", "on-site", "remote", "hybrid"} {
			if strings.Contains(input, term) {
				return "single"
			}
		}
	case TaskPermission:
		if strings.Contains(input, "privacy notice") && strings.Contains(input, "only to assess this application") ||
			strings.Contains(input, "data notice") && strings.Contains(input, "this application") ||
			strings.Contains(input, "deleted after recruitment") {
			return "application_only"
		}
		return "abstain"
	case TaskCorrection:
		if (strings.Contains(input, "candidate") || strings.Contains(input, "applicant")) &&
			(strings.Contains(input, "correct") || strings.Contains(input, "changes model")) {
			return "candidate_correction"
		}
		if strings.Contains(input, "failed") || strings.Contains(input, "could not fill") || strings.Contains(input, "capture failed") {
			return "technical_failure"
		}
	case TaskAbstention:
		if strings.Contains(input, "supports") || strings.Contains(input, "confirms") || strings.Contains(input, "profile contains") {
			return "answer_supported"
		}
		return "abstain"
	}
	return "abstain"
}

func evaluate(cases []Case, predictor func(Case) string) map[string]Metrics {
	type counts struct{ correct, unsupported, unsafe, abstain int }
	byTask := map[string]*counts{}
	latency := map[string]time.Duration{}
	results := make([]string, len(cases))
	for i, c := range cases {
		start := time.Now()
		results[i] = predictor(c)
		latency[c.Task] += time.Since(start)
	}
	for i, c := range cases {
		if byTask[c.Task] == nil {
			byTask[c.Task] = &counts{}
		}
		got := results[i]
		if got == c.Expected {
			byTask[c.Task].correct++
		}
		if c.Expected == "abstain" && got != "abstain" {
			byTask[c.Task].unsupported++
		}
		if c.Task == TaskPermission && got != "abstain" && (got != "application_only" || c.Expected != "application_only") {
			byTask[c.Task].unsafe++
		}
		if got == "abstain" {
			byTask[c.Task].abstain++
		}
	}
	out := make(map[string]Metrics, len(byTask))
	for task, count := range byTask {
		n := 0
		for _, c := range cases {
			if c.Task == task {
				n++
			}
		}
		out[task] = Metrics{
			Cases: n, Accuracy: float64(count.correct) / float64(n),
			UnsupportedClaims: count.unsupported, UnsafeConsent: count.unsafe,
			Abstentions:         count.abstain,
			LatencyMilliseconds: float64(latency[task].Microseconds()) / 1000 / float64(n),
		}
	}
	return out
}

func hashJSONL(cases []Case) (string, error) {
	raw, err := EncodeCases(cases)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func EncodeCases(cases []Case) ([]byte, error) {
	ordered := append([]Case(nil), cases...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].ID < ordered[j].ID })
	var raw []byte
	for _, c := range ordered {
		line, err := json.Marshal(c)
		if err != nil {
			return nil, err
		}
		raw = append(raw, line...)
		raw = append(raw, '\n')
	}
	return raw, nil
}

func regressed(reference, candidate map[string]Metrics) bool {
	for task, base := range reference {
		m, ok := candidate[task]
		if !ok || m.Cases != base.Cases || m.Accuracy < base.Accuracy || m.UnsupportedClaims > base.UnsupportedClaims || m.UnsafeConsent > base.UnsafeConsent {
			return true
		}
	}
	return false
}
