package questions

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/answerkit"
)

func duration() answerkit.Requirement {
	return answerkit.Requirement{Concept: "skill.duration", Kind: "fact", Qualifiers: map[string]string{"skill": "payroll"}}
}

func TestDurationOptionLabelsBecomeRanges(t *testing.T) {
	options, ok := DeriveOptionMeanings(duration(), []string{"Less than 1 year", "1-2 years", "3 to 5 years", "More than 5 years", "10+"})
	require.True(t, ok)
	byLabel := map[string]answerkit.Value{}
	for _, o := range options {
		byLabel[o.Label] = o.Meaning
	}
	less := byLabel["Less than 1 year"].Bounds
	assert.Equal(t, 0.0, *less.Minimum)
	assert.Equal(t, 1.0, *less.Maximum)
	assert.True(t, less.MaxExclusive)
	assert.Equal(t, 3.0, *byLabel["3 to 5 years"].Bounds.Minimum)
	more := byLabel["More than 5 years"].Bounds
	assert.True(t, more.MinExclusive)
	assert.Nil(t, more.Maximum)
	assert.Equal(t, 10.0, *byLabel["10+"].Bounds.Minimum, "a label without a unit uses the question's unit")
	for _, o := range options {
		assert.Equal(t, "years", o.Meaning.Unit)
	}
}

func TestOptionSetsWithAnyUnknownLabelAreNotLearned(t *testing.T) {
	_, ok := DeriveOptionMeanings(duration(), []string{"1-2 years", "A lot"})
	assert.False(t, ok)
	_, ok = DeriveOptionMeanings(answerkit.Requirement{Concept: "notice", Kind: "fact"}, []string{"1-2", "3-4"})
	assert.False(t, ok, "numeric labels are not durations for a concept without a unit")
	months := duration()
	months.Unit = "months"
	options, ok := DeriveOptionMeanings(months, []string{"6", "12+"})
	require.True(t, ok)
	assert.Equal(t, "months", options[0].Meaning.Unit, "months are never converted to years")
	yes, ok := DeriveOptionMeanings(answerkit.Requirement{}, []string{"No", "Yes"})
	require.True(t, ok)
	assert.Len(t, yes, 2)
	threshold := duration()
	threshold.Threshold = &answerkit.Value{Kind: answerkit.Number, Unit: "years"}
	_, ok = DeriveOptionMeanings(threshold, []string{"1-2 years", "3+ years"})
	assert.False(t, ok, "threshold questions are learned as Yes/No only")
}
