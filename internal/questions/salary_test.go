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
	_, ok := DeriveOptionMeanings(salary("EUR", "year"), []string{"$50k-60k", "$60k+"})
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

// A dot followed by three digits is a thousands separator in some locales and
// a decimal fraction in others. The locale is never guessed, so such a set is
// not learned, whatever the pay period: "€12.500 per hour" could be 12.5 or
// 12,500, and both are plausible amounts for some currency and period.
func TestDottedThousandsAreRefusedNotReadAsDecimals(t *testing.T) {
	for name, tc := range map[string]struct {
		period string
		labels []string
	}{
		"annual bands":             {"year", []string{"€100.000 - €120.000", "€120.000+"}},
		"one dotted band":          {"year", []string{"€80k - €99k", "€100.000+"}},
		"hourly amount":            {"hour", []string{"€12.500 per hour", "€20 - €30 per hour"}},
		"several groups":           {"year", []string{"Under €1.000.000", "€1.000.000+"}},
		"with a suffix":            {"year", []string{"€100.000k+", "Under €100k"}},
		"with decimal comma":       {"year", []string{"€100.000,00 - €120.000,00", "€120.000,00+"}},
		"a bound below a range":    {"year", []string{"Less than €50.000", "€50k - €60k"}},
		"upper end of a range":     {"year", []string{"€50 - €60.000", "€60k+"}},
		"exact amount":             {"month", []string{"€4.500", "€5k+ per month"}},
		"amount before the symbol": {"year", []string{"100.000 €", "120k €+"}},
	} {
		_, ok := DeriveOptionMeanings(salary("EUR", tc.period), tc.labels)
		assert.False(t, ok, name)
	}
	hourly := bandsByLabel(t, salary("EUR", "hour"), "€12.50 - €19.99 per hour", "€20.5+ per hour")
	assert.Equal(t, 12.5, *hourly["€12.50 - €19.99 per hour"].Bounds.Minimum, "one or two decimals are not a thousands separator")
	assert.Equal(t, 20.5, *hourly["€20.5+ per hour"].Bounds.Minimum)
	annual := bandsByLabel(t, salary("EUR", "year"), "€100,000 - €119,999", "€1.2m+")
	assert.Equal(t, 100000.0, *annual["€100,000 - €119,999"].Bounds.Minimum)
	assert.Equal(t, 1200000.0, *annual["€1.2m+"].Bounds.Minimum)
}
