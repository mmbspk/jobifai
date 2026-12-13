package knowledge

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/questions"
)

func shape(text string) questions.Shape {
	return questions.Shape{Text: text, Kind: answerkit.NumberControl}
}

func TestWordingMustAgreeWithTheAnswerUnit(t *testing.T) {
	skill := answerkit.Requirement{Concept: "skill.duration", Kind: "fact", Qualifiers: map[string]string{"skill": "payroll"}}
	assert.True(t, WordingFits(skill, "years", shape("How many years have you processed payroll?")))
	assert.True(t, WordingFits(skill, "years", shape("Payroll experience")), "no unit in the wording leaves the concept default")
	assert.True(t, WordingFits(skill, "years", shape("Payroll experience (years and months)")))
	assert.False(t, WordingFits(skill, "years", shape("How many months of payroll experience do you have?")), "a years value never goes in a months question")
	assert.False(t, WordingFits(skill, "years", shape("Weeks of payroll experience")))
	months := skill
	months.Unit = "months"
	assert.True(t, WordingFits(months, "months", shape("How many months of payroll experience do you have?")))
	assert.False(t, WordingFits(months, "months", shape("How many years of payroll experience?")))
	notice := answerkit.Requirement{Concept: "notice", Kind: "fact"}
	assert.True(t, WordingFits(notice, "", shape("How many weeks notice must you give?")), "concepts without a unit skip the unit check")
}

func TestSamplingSendsAShareOfHitsBackDeterministically(t *testing.T) {
	b := &Base{Now: func() time.Time { return time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC) }}
	assert.False(t, b.sampled("user", "sig"), "a zero rate never samples")
	b.SampleRate = 1
	assert.True(t, b.sampled("user", "sig"))
	b.SampleRate = 0.05
	hits := 0
	for i := range 2000 {
		if b.sampled("user", fmt.Sprintf("sig-%d", i)) {
			hits++
		}
	}
	assert.InDelta(t, 100, hits, 40, "about one hit in twenty")
	first := b.sampled("user", "sig-7")
	assert.Equal(t, first, b.sampled("user", "sig-7"), "the same meaning, user and day give the same choice")
}

func TestTotalExperienceNeedsClearlyTotalWording(t *testing.T) {
	total := answerkit.Requirement{Concept: "experience.duration", Kind: "fact"}
	for _, text := range []string{"Total years of work experience", "How many years of professional experience do you have overall?", "Years of working experience"} {
		assert.True(t, WordingFits(total, "years", shape(text)), text)
	}
	for _, text := range []string{"Years of experience in a similar role", "Years of experience in this field", "How many years of relevant experience?", "Years of experience", "Total years of experience as a nurse", "Years of work experience with clients"} {
		assert.False(t, WordingFits(total, "years", shape(text)), text)
	}
}

func TestControlKindsForDatesAndRichText(t *testing.T) {
	for _, tc := range []struct {
		controlType, inputType string
		want                   answerkit.ControlKind
	}{
		{"text", "date", answerkit.DateControl},
		{"text", "contenteditable", answerkit.TextareaControl},
		{"textarea", "contenteditable", answerkit.TextareaControl},
		{"text", "text", answerkit.TextControl},
	} {
		got, ok := KindFor(tc.controlType, tc.inputType)
		assert.True(t, ok)
		assert.Equal(t, tc.want, got, tc.inputType)
	}
}
