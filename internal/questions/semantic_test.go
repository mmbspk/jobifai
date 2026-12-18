package questions

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/answerkit"
)

func TestSemanticIdentityIsIndependentOfControl(t *testing.T) {
	a := Shape{Text: "What is your notice period in months?", Kind: answerkit.TextControl}
	b := Shape{Text: "Notice period (months)", Kind: answerkit.ChooseOne, Options: []string{"1", "2", "3"}}
	require.NotEqual(t, Signature(a), Signature(b))
	first := Describe(a.Text, a.Help)
	require.NotEmpty(t, first.Key())
	require.Equal(t, first.Key(), Describe(b.Text, b.Help).Key())
	require.NotEqual(t, first.Key(), Describe("Earliest start date", "").Key())
	require.Empty(t, Describe(a.Text, "Include garden leave").Key())
	require.NotEqual(t, Describe("Are you willing to travel up to 25%?", "").Key(), Describe("Are you willing to travel up to 50%?", "").Key())
	for q, category := range map[string]Category{
		"Notice period": Fact, "Are you willing to relocate?": Preference, "Are you authorized to work in Germany?": Eligibility,
		"Do you consent to a reference check?": Permission, "Do you consent to our privacy policy?": Agreement, "I certify the above": Declaration, "Veteran status": Disclosure, "Describe your previous role": Narrative, "Other details": Unknown,
	} {
		sem := Describe(q, "")
		require.Equal(t, category, sem.Category, q)
		if category != Fact && category != Preference {
			require.Empty(t, sem.Key())
		}
	}
}

func TestTrainingMetadataRejectsCandidateContent(t *testing.T) {
	event := TrainingEventV1{Version: 1, SemanticVersion: 1, Concept: "notice", Control: answerkit.ChooseOne, Prediction: "candidate", Verifier: "unchecked", Correction: "none", Outcome: "submitted", Eligibility: "excluded", PolicyVersion: 1}
	raw, err := json.Marshal(event)
	require.NoError(t, err)
	var got TrainingEventV1
	require.NoError(t, json.Unmarshal(raw, &got))
	require.Equal(t, event, got)
	for _, key := range []string{"answer", "user_id", "options", "question", "selection", "grant_id", "evidence", "qualifiers"} {
		injected := strings.TrimSuffix(string(raw), "}") + `,"` + key + `":"private"}`
		require.Error(t, json.Unmarshal([]byte(injected), &got))
	}
	for _, field := range []string{"notice", "choose_one", "candidate", "unchecked", "none", "submitted", "excluded"} {
		require.Error(t, json.Unmarshal([]byte(strings.Replace(string(raw), field, "private@example.com", 1)), &got))
	}
	event.Eligibility = "authorized"
	_, err = json.Marshal(event)
	require.Error(t, err, "employer acceptance does not verify a label")
	_, err = json.Marshal(TrainingSource{Owner: "private"})
	require.Error(t, err)
}
