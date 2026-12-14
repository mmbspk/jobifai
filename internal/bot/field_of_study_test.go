package bot

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
)

// A long field-of-study list contains words such as "Criminal" and
// "Disability" that also appear in declarations. The list is data, not a
// declaration, and a saved question keeps its full choices.
func fieldOfStudySnapshot() StepSnapshot {
	labels := []string{"Mortuary Science", "Criminal Justice", "Disability Studies", "Computer Science", "Law"}
	for i := 0; len(labels) < 40; i++ {
		labels = append(labels, fmt.Sprintf("Subject %d", i))
	}
	options := make([]formFieldOption, len(labels))
	for i, label := range labels {
		options[i] = formFieldOption{Value: label, Label: label}
	}
	return captureStepSnapshot([]formField{{Type: "select", Question: "Education Field of Study", Required: true, Options: options}}, nil, "linkedin", 4, "Education")
}

func TestLongChoiceListsAreNotDeclarations(t *testing.T) {
	snap := fieldOfStudySnapshot()
	require.True(t, snap.Fields[0].Truncated)
	full := snap.Fields[0]
	full.Options = make([]string, len(full.BrowserField.Options))
	for i, o := range full.BrowserField.Options {
		full.Options[i] = o.Label
	}
	assert.False(t, manualDeclaration(full))
	assert.True(t, manualDeclaration(SnapField{Label: "Please confirm", Options: []string{"I agree", "I do not agree"}}), "a short consent choice is still a declaration")
	assert.True(t, manualDeclaration(SnapField{Label: "Do you have a criminal record?", Options: []string{"Yes", "No"}}))

	model := &stubLLM{}
	result, err := (&StepInterpreter{LLM: model}).InterpretStep(context.Background(), snap, &domain.ResumeProfile{})
	require.NoError(t, err)
	require.Len(t, result.Fields, 1)
	assert.NotEqual(t, PendingNeedsPermission, result.Fields[0].Reason)

	// With the subject saved in the only education record, the profile answer
	// is filled, from the full list, without a model request.
	profile := &domain.ResumeProfile{EducationDetails: []domain.EducationDetail{{Institution: "Example University", FieldOfStudy: "Disability Studies"}}}
	model = &stubLLM{}
	result, err = (&StepInterpreter{LLM: model}).InterpretStep(context.Background(), snap, profile)
	require.NoError(t, err)
	require.Len(t, result.Fields, 1)
	assert.False(t, result.Paused)
	assert.Equal(t, ActionFill, result.Fields[0].Action)
	assert.Equal(t, SourceProfile, result.Fields[0].Source)
	assert.Equal(t, "Disability Studies", result.Fields[0].Value)
	assert.Zero(t, model.calls)

	// Two records do not say which subject is meant: the model must say.
	profile.EducationDetails = append(profile.EducationDetails, domain.EducationDetail{Institution: "Second College", FieldOfStudy: "Law"})
	model = &stubLLM{}
	result, err = (&StepInterpreter{LLM: model}).InterpretStep(context.Background(), snap, profile)
	require.NoError(t, err)
	assert.NotEqual(t, SourceProfile, result.Fields[0].Source)
	assert.Equal(t, 1, model.calls)
}

func TestSavedLongDropdownsKeepTheirFullChoices(t *testing.T) {
	snap := fieldOfStudySnapshot()
	e := reviewEncounterIdentity(nil, snap, snap.Fields[0], &domain.ResumeProfile{}, true)
	require.NotNil(t, e.Field)
	assert.False(t, e.Field.Truncated)
	assert.Len(t, e.Field.Options, 40)
	assert.Contains(t, e.Field.Options, "Computer Science")
	require.NoError(t, e.Field.Validate())
}
