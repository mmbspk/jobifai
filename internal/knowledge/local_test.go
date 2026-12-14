package knowledge

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/questions"
)

func TestLocalMeaningsCoverOnlyFixedWordings(t *testing.T) {
	m, ok := LocalMeaning(questions.Shape{Text: "How many years of hands-on experience do you have with Forklift Operation?", Kind: answerkit.NumberControl})
	require.True(t, ok)
	assert.Equal(t, "skill.duration", m.Requirement.Concept)
	assert.Equal(t, "forklift operation", m.Requirement.Qualifiers["skill"])
	assert.Equal(t, LocalPrefix+"skill.duration", m.Signature)

	m, ok = LocalMeaning(questions.Shape{Text: "How many years of professional experience do you have overall?", Kind: answerkit.TextControl})
	require.True(t, ok)
	assert.Equal(t, "experience.duration", m.Requirement.Concept)

	m, ok = LocalMeaning(questions.Shape{Text: "How many years of experience do you have with bookkeeping?", Kind: answerkit.ChooseOne, Options: []string{"0-2 years", "3-5 years", "6+ years"}})
	require.True(t, ok)
	assert.Len(t, m.Options, 3)

	_, ok = LocalMeaning(questions.Shape{Text: "How many years of experience do you have with bookkeeping?", Kind: answerkit.ChooseOne, Options: []string{"Some", "A lot"}})
	assert.False(t, ok, "choices that are not durations are not read")
	_, ok = LocalMeaning(questions.Shape{Text: "How many years of experience do you have with bookkeeping?", Help: "Include volunteer work", Kind: answerkit.NumberControl})
	assert.False(t, ok, "help text can change the question")
	_, ok = LocalMeaning(questions.Shape{Text: "Earliest start date", Kind: answerkit.DateControl})
	assert.True(t, ok)
	_, ok = LocalMeaning(questions.Shape{Text: "Do you need sponsorship?", Kind: answerkit.ChooseOne, Options: []string{"Yes", "No"}})
	assert.False(t, ok, "work rights and sponsorship need a country and are never read locally")
}
