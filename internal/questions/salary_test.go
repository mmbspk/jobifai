package questions

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/answerkit"
)

func salary(currency, period string) answerkit.Requirement {
	return answerkit.Requirement{Concept: "salary", Kind: "fact", Qualifiers: map[string]string{"currency": currency, "pay_period": period, "basis": "base"}}
}

func bandsByLabel(t *testing.T, req answerkit.Requirement, labels ...string) map[string]answerkit.Value {
	t.Helper()
	options, ok := DeriveOptionMeanings(req, labels)
	require.True(t, ok)
	out := map[string]answerkit.Value{}
	for _, o := range options {
		assert.Equal(t, req.Qualifiers["currency"], o.Meaning.Unit)
		out[o.Label] = o.Meaning
	}
	return out
}

func TestSalaryBandLabelsBecomeRangesInTheRequirementCurrency(t *testing.T) {
	got := bandsByLabel(t, salary("AUD", "year"), "Under $50,000", "$50,000 - $69,999", "60-80k", "AUD 80k to 100k per year", "Between 100,000 and 120,000", "Up to 130k", "$150,000+", "More than 200k p.a.", "$1.2m or more", "90000")
	under := got["Under $50,000"].Bounds
	assert.Equal(t, 0.0, *under.Minimum)
	assert.Equal(t, 50000.0, *under.Maximum)
	assert.True(t, under.MaxExclusive)
	assert.Equal(t, 69999.0, *got["$50,000 - $69,999"].Bounds.Maximum)
	assert.Equal(t, 60000.0, *got["60-80k"].Bounds.Minimum, "the suffix applies to both amounts")
	assert.Equal(t, 80000.0, *got["60-80k"].Bounds.Maximum)
	assert.Equal(t, 100000.0, *got["AUD 80k to 100k per year"].Bounds.Maximum)
	assert.Equal(t, 120000.0, *got["Between 100,000 and 120,000"].Bounds.Maximum)
	upTo := got["Up to 130k"].Bounds
	assert.False(t, upTo.MaxExclusive)
	assert.Equal(t, 130000.0, *upTo.Maximum)
	assert.Nil(t, got["$150,000+"].Bounds.Maximum)
	assert.True(t, got["More than 200k p.a."].Bounds.MinExclusive)
	assert.Equal(t, 1200000.0, *got["$1.2m or more"].Bounds.Minimum)
	assert.Equal(t, answerkit.Number, got["90000"].Kind)

	euro := bandsByLabel(t, salary("EUR", "hour"), "€20 - €30 per hour", "€30+/hr")
	assert.Equal(t, 30.0, *euro["€30+/hr"].Bounds.Minimum)
}

func TestSalaryBandsThatDisagreeAreNotLearned(t *testing.T) {
	for name, labels := range map[string][]string{
		"another currency code":   {"USD 50k-60k", "USD 60k+"},
		"another currency symbol": {"£50k-60k", "£60k+"},
		"another pay period":      {"$30-40 per hour", "$40+ per hour"},
		"an unknown label":        {"$50k-60k", "Negotiable"},
		"two decline labels":      {"$50k-60k", "Prefer not to say", "Decline to answer"},
		"a reversed band":         {"$80k-60k", "$80k+"},
	} {
		_, ok := DeriveOptionMeanings(salary("AUD", "year"), labels)
		assert.False(t, ok, name)
	}
	euro, ok := DeriveOptionMeanings(salary("EUR", "year"), []string{"€50.000 - €60.000", "€60.000+"})
	require.True(t, ok)
	assert.Equal(t, 50.0, *euro[0].Meaning.Bounds.Minimum, "a dot is a decimal point, so 50.000 is 50: far below any saved range, it never matches")
	_, ok = DeriveOptionMeanings(salary("EUR", "year"), []string{"$50k-60k", "$60k+"})
	assert.False(t, ok, "a dollar sign is never euros")
	_, ok = DeriveOptionMeanings(answerkit.Requirement{Concept: "salary", Kind: "fact", Qualifiers: map[string]string{"pay_period": "year"}}, []string{"50k-60k"})
	assert.False(t, ok, "a pay requirement without a currency reads nothing")
	_, ok = DeriveOptionMeanings(salary("AUD", "fortnight"), []string{"50k-60k"})
	assert.False(t, ok)
}

func TestSalaryWordingMustNameCurrencyAndPeriod(t *testing.T) {
	req := salary("AUD", "year")
	assert.True(t, SalaryWordingFits(req, Shape{Text: "Expected annual salary (AUD)", Options: []string{"$60k-80k", "$80k+"}}))
	assert.True(t, SalaryWordingFits(req, Shape{Text: "Salary expectation", Options: []string{"A$60k-80k per year", "A$80k+ per year"}}))
	assert.False(t, SalaryWordingFits(req, Shape{Text: "Expected annual salary", Options: []string{"$60k-80k", "$80k+"}}), "a bare dollar sign does not say which dollar")
	assert.False(t, SalaryWordingFits(req, Shape{Text: "Expected salary (AUD)", Options: []string{"$60k-80k", "$80k+"}}), "no pay period is named")
	assert.False(t, SalaryWordingFits(req, Shape{Text: "Expected salary in AUD, annual or hourly"}), "two pay periods are named")
	assert.False(t, SalaryWordingFits(salary("AUD", "hour"), Shape{Text: "Expected annual salary (AUD)"}))
}

func TestDeclineLabelsAreKeptAsNonAnswers(t *testing.T) {
	options, ok := DeriveOptionMeanings(salary("AUD", "year"), []string{"$50k-60k", "$60k+", "I'd prefer not to say"})
	require.True(t, ok)
	require.Len(t, options, 3)
	assert.True(t, options[2].Decline)
	assert.Equal(t, answerkit.Unknown, options[2].Meaning.Kind)
	assert.False(t, options[0].Decline)

	options, ok = DeriveOptionMeanings(answerkit.Requirement{}, []string{"Yes", "No", "Prefer not to answer."})
	require.True(t, ok)
	assert.True(t, options[2].Decline)
	_, ok = DeriveOptionMeanings(answerkit.Requirement{}, []string{"Prefer not to say"})
	assert.False(t, ok, "a set of only decline labels offers no answer")
	assert.True(t, IsDeclineLabel("I’d rather not say"))
	assert.False(t, IsDeclineLabel("Not sure"), "other wording is not guessed")
}
