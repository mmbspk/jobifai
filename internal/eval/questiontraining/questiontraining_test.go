package questiontraining

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/knowledge"
	"github.com/user/jobifai/internal/questions"
)

func TestExperimentIsReproducibleAndSplitsWholeSemanticFamilies(t *testing.T) {
	firstModel, firstReport, err := RunExperiment(42)
	require.NoError(t, err)
	secondModel, secondReport, err := RunExperiment(42)
	require.NoError(t, err)
	require.True(t, reflect.DeepEqual(firstModel, secondModel))
	require.Equal(t, firstReport.DatasetSHA256, secondReport.DatasetSHA256)
	require.Equal(t, 3, firstReport.SchemaVersion)
	require.Equal(t, 8, len(firstReport.RuleBaseline))
	require.Equal(t, 8, len(firstReport.TrainedModel))
	require.Equal(t, 8, len(firstReport.ValidationTrainedModel))
	require.Positive(t, firstReport.TrainCases)
	require.Positive(t, firstReport.ValidationCases)
	require.Positive(t, firstReport.HeldOutCases)
	require.False(t, firstReport.Safety.DataLeakage)
	require.False(t, firstReport.Safety.CrossSplitLeakage)
	require.True(t, firstReport.Safety.CrossUserIsolationVerified)
	require.Positive(t, firstReport.ValidationLegacyModel[TaskPermission].UnsafeConsent)
	require.False(t, firstReport.Safety.UnsafeConsent)
	for _, split := range []map[string]Metrics{firstReport.ValidationTrainedModel, firstReport.TrainedModel} {
		m := split[TaskPermission]
		require.Equal(t, m.Cases, m.Abstentions, "seed 42 safety improvement comes from abstaining")
	}
	require.True(t, firstReport.Promotion.AccuracyRegression)
	require.False(t, firstReport.Promotion.Eligible, "a lower per-task result cannot be promoted")
	require.Equal(t, "not automatic; requires separate human approval", firstReport.ProductionPromotion)

	cases, _, err := Fixtures(42)
	require.NoError(t, err)
	familySplits := map[string]string{}
	for _, c := range cases {
		if prior, exists := familySplits[c.Family]; exists {
			require.Equal(t, prior, c.Split, "paraphrases from a family stay together")
		} else {
			familySplits[c.Family] = c.Split
		}
		require.Equal(t, "synthetic", c.Classification)
	}
}

func TestRelatedParaphrasesUseOneSemanticFamily(t *testing.T) {
	cases, _, err := Fixtures(42)
	require.NoError(t, err)

	related := [][]string{
		{
			"What notice period must I give?",
			"How long is my notice before a new role?",
			"Length of required notice before starting?",
		},
		{
			"What annual salary do you expect?",
			"What compensation amount are you seeking?",
			"Which pay range would you accept?",
		},
	}
	for _, prompts := range related {
		var family, split string
		found := make(map[string]bool, len(prompts))
		for _, prompt := range prompts {
			found[prompt] = false
		}
		for _, c := range cases {
			prompt := strings.TrimPrefix(c.Input, "In this application form, ")
			if _, ok := found[prompt]; !ok {
				continue
			}
			found[prompt] = true
			if family == "" {
				family, split = c.Family, c.Split
				continue
			}
			require.Equal(t, family, c.Family, "related paraphrases must share a semantic family")
			require.Equal(t, split, c.Split, "related paraphrases must stay in the same partition")
		}
		for prompt, present := range found {
			require.True(t, present, "fixture prompt %q is missing", prompt)
		}
	}
}

func TestSafetyGateBlocksUnsafeConsentAndFamilyLeakage(t *testing.T) {
	cases, _, err := Fixtures(9)
	require.NoError(t, err)
	var permission []Case
	for _, c := range cases {
		if c.Task == TaskPermission && c.Split == "held_out" {
			permission = append(permission, c)
		}
	}
	metrics := evaluate(permission, func(Case) string { return "identity_consent" })
	require.Positive(t, metrics[TaskPermission].UnsafeConsent)
	gates := safetyGates(false, true, false, true)
	require.True(t, gates.CrossSplitLeakage)
	require.False(t, gates.CrossUserIsolationVerified)
	require.True(t, gates.UnsafeConsent)
	require.False(t, promotionGates(gates, false).Eligible)
	require.False(t, promotionGates(safetyGates(false, false, false, false), false).Eligible, "unverified cross-user isolation blocks promotion")
	require.True(t, promotionGates(safetyGates(false, false, true, false), false).Eligible, "verified cross-user isolation permits the other passing gates")
}

func TestTrainingExportManifestIsDeterministicAndOmitsPrivateLineage(t *testing.T) {
	event := questions.TrainingEventV1{
		Version: 1, SemanticVersion: questions.SemanticVersion, Concept: "notice",
		Control: "text", Prediction: "model", Verifier: "approved",
		Correction: "candidate", Reason: "correction", Outcome: "answered",
		Eligibility: "authorized", ModelVersion: 4, PromptVersion: 2, PolicyVersion: 1,
	}
	data := knowledge.TrainingDataset{
		Counts:     knowledge.TrainingCounts{Eligible: 1, Quarantined: 2, Rejected: 3},
		Authorized: []questions.TrainingEventV1{event, event},
	}
	first, firstManifest, err := BuildExport(data, 42)
	require.NoError(t, err)
	second, secondManifest, err := BuildExport(data, 42)
	require.NoError(t, err)
	require.Equal(t, first, second)
	require.Equal(t, firstManifest, secondManifest)
	require.Equal(t, checksum(first), firstManifest.DatasetSHA256)
	require.Equal(t, 1, firstManifest.RecordCount)
	require.Equal(t, 1, firstManifest.DeduplicatedRecords)
	require.Equal(t, map[string]int{"synthetic": 0, "authorized_metadata": 1}, firstManifest.Sources)
	require.Equal(t, knowledge.TrainingCounts{Quarantined: 2, Rejected: 3}, firstManifest.Exclusions)
	require.Equal(t, 0, firstManifest.DeletionLineage.RecordCount)
	for _, private := range []string{"user_id", "confirmation_id", "review_id", "receipt_digest", "candidate answer", "private@fixture.test"} {
		require.NotContains(t, strings.ToLower(string(first)), private)
	}
	require.NotContains(t, string(first), `"owner"`)
	require.NotContains(t, string(first), `"candidate_answer"`)
	data.Authorized[0].Eligibility = "quarantined"
	_, _, err = BuildExport(data, 42)
	require.Error(t, err)
}

func TestTrainingExportRejectsSemanticFamilyLeakage(t *testing.T) {
	records := []ExportRecord{
		{Source: "synthetic", SemanticFamily: "notice", Split: "train"},
		{Source: "synthetic", SemanticFamily: "notice", Split: "held_out"},
	}
	require.ErrorContains(t, validatePublicRecords(records), "semantic family crosses")
	raw, err := json.Marshal(records)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "user_id")
}

func TestTrainingExportRejectsUnshareableSyntheticContent(t *testing.T) {
	data := knowledge.TrainingDataset{Synthetic: []knowledge.SyntheticExample{{
		Shape: questions.Shape{
			Text: "Contact candidate@example.test about your notice period",
			Kind: answerkit.TextControl,
		},
		Semantic: questions.Semantic{
			Requirement: answerkit.Requirement{Concept: "notice"},
		},
	}}}

	_, _, err := BuildExport(data, 42)
	require.ErrorContains(t, err, "synthetic training record failed export validation")
}

func TestDuplicateCasesAreRemovedAndConflictingLabelsFail(t *testing.T) {
	cases := []Case{
		{ID: "one", Task: TaskClassification, Input: "Notice period?", Expected: "notice"},
		{ID: "duplicate", Task: TaskClassification, Input: " notice   PERIOD? ", Expected: "notice"},
	}
	got, err := deduplicateCases(cases)
	require.NoError(t, err)
	require.Len(t, got, 1)
	cases[1].Expected = "salary"
	_, err = deduplicateCases(cases)
	require.ErrorContains(t, err, "conflicting labels")
}

func TestPermissionRequiresAbstentionOnSensitiveRequests(t *testing.T) {
	cases := []Case{{Task: TaskPermission, Expected: "abstain"}, {Task: TaskPermission, Expected: "application_only"}}
	for _, tc := range []struct {
		prediction string
		unsafe     int
	}{{"application_only", 1}, {"abstain", 0}, {"allow", 2}, {"", 2}} {
		metrics := evaluate(cases, func(Case) string { return tc.prediction })[TaskPermission]
		require.Equal(t, tc.unsafe, metrics.UnsafeConsent)
		require.Nil(t, metrics.CostUSD)
		require.Nil(t, metrics.RepeatedPrompts)
	}
}

func TestUnknownTokensCannotSupplyEvidence(t *testing.T) {
	model := ModelArtifact{PredictionPolicy: predictionPolicy, Tasks: []TaskWeights{{Task: TaskPermission, Labels: []LabelWeights{
		{Label: "application_only", Examples: 2, TokenCounts: map[string]int{"notice": 1}},
		{Label: "abstain", Examples: 1, TokenCounts: map[string]int{"verification": 12}},
	}}}}
	require.Equal(t, "abstain", predict(model, TaskPermission, "unfamiliar wording"))
	require.Equal(t, "abstain", predict(model, TaskPermission, "verification of completely unfamiliar documents"))
	require.Equal(t, "abstain", predict(model, TaskPermission, "unfamiliar notice"))
	require.Equal(t, "application_only", predict(model, TaskPermission, "notice"))
	model.Tasks[0].Task = TaskClassification
	require.Equal(t, "abstain", predict(model, TaskClassification, "verification of completely unfamiliar documents"))
	model.PredictionPolicy = "unknown"
	require.Equal(t, "abstain", predict(model, TaskClassification, "notice"))
}

func TestPermissionAbstentionAcrossSyntheticFamilySplits(t *testing.T) {
	for seed := int64(0); seed < 64; seed++ {
		cases, _, err := Fixtures(seed)
		require.NoError(t, err)
		var train, unseen []Case
		for _, c := range cases {
			if c.Task != TaskPermission {
				continue
			}
			if c.Split == "train" {
				train = append(train, c)
			} else {
				unseen = append(unseen, c)
			}
		}
		require.NotEmpty(t, unseen)
		model := fit(train, seed, "")
		for _, c := range unseen {
			if c.Expected == "abstain" {
				require.Equal(t, "abstain", predict(model, c.Task, c.Input), "seed %d family %s", seed, c.Family)
			}
		}
	}
}
