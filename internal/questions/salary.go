package questions

import (
	"regexp"
	"strings"

	"github.com/user/jobifai/internal/answerkit"
)

// Salary bands are read only when every label agrees with the requirement's
// currency and pay period. A label that names another currency or period, a
// bare "$" for a currency that is not a dollar, or an amount whose dot may be
// a thousands separator ("€100.000"), is not understood.

var (
	amountToken   = `(\d{1,3}(?:,\d{3})+|\d+(?:\.\d+)?)\s*(k|m)?`
	salaryRange   = regexp.MustCompile(`^(?:between\s+)?` + amountToken + `\s*(?:-|–|—|to|and)\s*` + amountToken + `$`)
	salaryAtLeast = regexp.MustCompile(`^(?:at least\s+)?` + amountToken + `\s*(?:\+|or more|and above|or above|or over|plus)$`)
	salaryAbove   = regexp.MustCompile(`^(?:more than|over|above|greater than)\s+` + amountToken + `$`)
	salaryBelow   = regexp.MustCompile(`^(?:less than|under|below)\s+` + amountToken + `$`)
	salaryUpTo    = regexp.MustCompile(`^up to\s+` + amountToken + `$`)
	salaryExact   = regexp.MustCompile(`^` + amountToken + `$`)

	currencyCode = regexp.MustCompile(`\b[a-z]{3}\b`)
	// Longest first, so "a$" is read before "$".
	currencySymbols = []struct{ symbol, currency string }{
		{"au$", "AUD"}, {"us$", "USD"}, {"ca$", "CAD"}, {"nz$", "NZD"}, {"hk$", "HKD"},
		{"a$", "AUD"}, {"c$", "CAD"}, {"s$", "SGD"}, {"£", "GBP"}, {"€", "EUR"}, {"₹", "INR"},
	}
	dollarCurrencies = map[string]bool{"AUD": true, "USD": true, "CAD": true, "NZD": true, "SGD": true, "HKD": true}
	yenCurrencies    = map[string]bool{"JPY": true, "CNY": true}

	payPeriodWords = map[string]*regexp.Regexp{
		"hour":  regexp.MustCompile(`per hour|an hour|hourly|/\s*(?:hr|hour)\b|\bp/?h\b`),
		"week":  regexp.MustCompile(`per week|a week|weekly|/\s*(?:wk|week)\b|\bp/?w\b`),
		"month": regexp.MustCompile(`per month|a month|monthly|/\s*(?:mo|month)\b|\bp/?m\b`),
		"year":  regexp.MustCompile(`per year|a year|per annum|annual(?:ly)?|yearly|/\s*(?:yr|year|annum)\b|\bp\.?\s?a\.?(?:\s|$)`),
	}
	// Three-letter words that are part of a band label, not a currency code.
	labelWords   = map[string]bool{"and": true, "per": true}
	spacedSuffix = regexp.MustCompile(`(\d)\s+([km])\b`)
	// A dot followed by exactly three digits ("100.000", "12.500") is either
	// a thousands separator or a decimal fraction depending on the site's
	// locale, which is never inferred.
	dottedThousands = regexp.MustCompile(`\d\.\d{3}(?:\D|$)`)
)

// SalaryWordingFits reports whether the question or its options name the
// requirement's currency and pay period. A bare "$" does not say which dollar,
// so it is not enough on its own.
func SalaryWordingFits(req answerkit.Requirement, shape Shape) bool {
	currency := strings.ToUpper(strings.TrimSpace(req.Qualifiers["currency"]))
	period := strings.TrimSpace(req.Qualifiers["pay_period"])
	if len(currency) != 3 || payPeriodWords[period] == nil {
		return false
	}
	text := strings.ToLower(strings.Join(append([]string{shape.Text, shape.Help}, shape.Options...), " "))
	named := regexp.MustCompile(`\b` + strings.ToLower(currency) + `\b`).MatchString(text)
	for _, s := range currencySymbols {
		if s.currency == currency && strings.Contains(text, s.symbol) {
			named = true
		}
	}
	if !named {
		return false
	}
	for name, re := range payPeriodWords {
		if name != period && re.MatchString(text) {
			return false
		}
	}
	return payPeriodWords[period].MatchString(text)
}

func amount(digits, suffix string) *float64 {
	v := num(strings.ReplaceAll(digits, ",", ""))
	if v == nil {
		return nil
	}
	switch suffix {
	case "k":
		*v *= 1_000
	case "m":
		*v *= 1_000_000
	}
	return v
}

// stripSalaryMarkers removes currency and pay-period markers that agree with
// the requirement, and fails on any that do not.
func stripSalaryMarkers(label, currency, period string) (string, bool) {
	l := normalize(label)
	for name, re := range payPeriodWords {
		if re.MatchString(l) {
			if name != period {
				return "", false
			}
			l = re.ReplaceAllString(l, " ")
		}
	}
	for _, s := range currencySymbols {
		if strings.Contains(l, s.symbol) {
			if s.currency != currency {
				return "", false
			}
			l = strings.ReplaceAll(l, s.symbol, " ")
		}
	}
	if strings.Contains(l, "$") {
		if !dollarCurrencies[currency] {
			return "", false
		}
		l = strings.ReplaceAll(l, "$", " ")
	}
	if strings.Contains(l, "¥") {
		if !yenCurrencies[currency] {
			return "", false
		}
		l = strings.ReplaceAll(l, "¥", " ")
	}
	for _, code := range currencyCode.FindAllString(l, -1) {
		if labelWords[code] {
			continue
		}
		if strings.ToUpper(code) != currency {
			return "", false
		}
		l = regexp.MustCompile(`\b`+code+`\b`).ReplaceAllString(l, " ")
	}
	l = strings.Join(strings.Fields(l), " ")
	l = spacedSuffix.ReplaceAllString(l, "$1$2")
	return l, l != ""
}

// salaryMeaning reads one salary band label as an amount in the requirement's
// currency. "X - Y" and "up to Y" include both ends; "X+" and "X or more"
// include X; "more than X" and "under Y" exclude it. In "60-80k" the suffix
// applies to both amounts.
func salaryMeaning(label, currency, period string) (answerkit.Value, bool) {
	l, ok := stripSalaryMarkers(label, currency, period)
	if !ok || dottedThousands.MatchString(l) {
		return answerkit.Value{}, false
	}
	band := func(i answerkit.Interval) (answerkit.Value, bool) {
		v := answerkit.Value{Kind: answerkit.Range, Unit: currency, Bounds: &i}
		return v, v.Validate() == nil
	}
	zero := 0.0
	if m := salaryRange.FindStringSubmatch(l); m != nil {
		lowSuffix := m[2]
		if lowSuffix == "" {
			lowSuffix = m[4]
		}
		low, high := amount(m[1], lowSuffix), amount(m[3], m[4])
		if low == nil || high == nil {
			return answerkit.Value{}, false
		}
		return band(answerkit.Interval{Minimum: low, Maximum: high})
	}
	if m := salaryAtLeast.FindStringSubmatch(l); m != nil {
		return band(answerkit.Interval{Minimum: amount(m[1], m[2])})
	}
	if m := salaryAbove.FindStringSubmatch(l); m != nil {
		return band(answerkit.Interval{Minimum: amount(m[1], m[2]), MinExclusive: true})
	}
	if m := salaryBelow.FindStringSubmatch(l); m != nil {
		return band(answerkit.Interval{Minimum: &zero, Maximum: amount(m[1], m[2]), MaxExclusive: true})
	}
	if m := salaryUpTo.FindStringSubmatch(l); m != nil {
		return band(answerkit.Interval{Minimum: &zero, Maximum: amount(m[1], m[2])})
	}
	if m := salaryExact.FindStringSubmatch(l); m != nil {
		v := amount(m[1], m[2])
		return answerkit.Value{Kind: answerkit.Number, Numeric: v, Unit: currency}, v != nil
	}
	return answerkit.Value{}, false
}

func salaryOptions(req answerkit.Requirement, labels []string) ([]OptionMeaning, bool) {
	currency := strings.ToUpper(strings.TrimSpace(req.Qualifiers["currency"]))
	period := strings.TrimSpace(req.Qualifiers["pay_period"])
	if len(currency) != 3 || payPeriodWords[period] == nil || req.Threshold != nil {
		return nil, false
	}
	out := make([]OptionMeaning, 0, len(labels))
	for _, label := range labels {
		meaning, ok := salaryMeaning(label, currency, period)
		if !ok {
			return nil, false
		}
		out = append(out, OptionMeaning{Label: label, Meaning: meaning})
	}
	return out, true
}
