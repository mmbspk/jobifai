package bot

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNoticePeriodUsesExplicitCurrentFactForSeekChoice(t *testing.T) {
	profile := basicProfile()
	profile.ApplicationDefaults.NoticePeriod = "Immediately Available"
	field := SnapField{Ref: "f0", Label: "How much notice are you required to give your current employer?", Type: SnapTypeSelect, Required: true, Options: []string{"None", "1 week", "2 weeks", "4 weeks"}}
	snapshot := makeSnap(field)
	interpreter := &StepInterpreter{}
	first, err := interpreter.InterpretStep(context.Background(), snapshot, profile)
	require.NoError(t, err)
	require.False(t, first.Paused)
	require.Equal(t, "None", first.Fields[0].Value)
	require.Equal(t, "application_defaults.notice_period", first.Fields[0].BindingKey)
	profile.ApplicationDefaults.NoticePeriod = "2 weeks"
	second, err := interpreter.InterpretStep(context.Background(), snapshot, profile)
	require.NoError(t, err)
	require.False(t, second.Paused)
	require.Equal(t, "2 weeks", second.Fields[0].Value)
	current, ok := resolveProfileBindingForField("application_defaults.notice_period", profile, field)
	require.True(t, ok)
	require.Equal(t, "2 weeks", current)
}

func TestNoticePeriodDoesNotInventAContractualFactOrChooseAmbiguousOptions(t *testing.T) {
	for _, tc := range []struct {
		name, notice, availability, label string
		options                           []string
	}{
		{name: "availability is separate", availability: "Immediately Available"},
		{name: "negated fact", notice: "Not immediately available"},
		{name: "duplicate zero choices", notice: "Immediately Available", options: []string{"None", "No notice required", "2 weeks"}},
		{name: "different declaration", notice: "Immediately Available", label: "Can you reduce your current notice period?"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := basicProfile()
			p.ApplicationDefaults.NoticePeriod = tc.notice
			p.ApplicationDefaults.Availability = tc.availability
			label := tc.label
			if label == "" {
				label = "How much notice are you required to give your current employer?"
			}
			options := tc.options
			if options == nil {
				options = []string{"None", "2 weeks"}
			}
			result, err := (&StepInterpreter{}).InterpretStep(context.Background(), makeSnap(SnapField{Ref: "f0", Label: label, Type: SnapTypeSelect, Required: true, Options: options}), p)
			require.NoError(t, err)
			require.True(t, result.Paused)
			require.NotEqual(t, ActionFill, result.Fields[0].Action)
		})
	}
}
