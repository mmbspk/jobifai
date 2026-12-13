package answerkit

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func dateFact() Fact {
	f := baseFact()
	f.Value = Value{Kind: Date, String: "2027-03-05"}
	return f
}

func TestDatesRenderInTheControlsExactFormat(t *testing.T) {
	for format, want := range map[string]string{
		"":            "2027-03-05",
		"YYYY-MM-DD":  "2027-03-05",
		"DD/MM/YYYY":  "05/03/2027",
		"MM/DD/YYYY":  "03/05/2027",
		"D.M.YYYY":    "5.3.2027",
		"DD MMM YYYY": "05 Mar 2027",
		"DD":          "05",
		"D":           "5",
		"MMMM":        "March",
		"M":           "3",
		"YYYY":        "2027",
	} {
		got := Render("candidate", dateFact(), baseReq(), ControlSpec{Kind: DateControl, DateFormat: format}, today())
		assert.Equal(t, Supported, got.Outcome, format)
		assert.Equal(t, want, got.Text, format)
	}
}

func TestUnknownDateFormatsAndConstraintsFailClosed(t *testing.T) {
	for _, format := range []string{"DD/MM/YY", "MM/YYYY", "DD/DD/YYYY", "JJ/MM/AAAA", "DD//MM/YYYY", "/DD/MM/YYYY", "DD/MM/YYYY/", "dd/mm/yyyy", "DD MM"} {
		got := Render("candidate", dateFact(), baseReq(), ControlSpec{Kind: DateControl, DateFormat: format}, today())
		assert.Equal(t, CaptureRequired, got.Outcome, format)
		assert.False(t, ValidDateFormat(format), format)
	}
	for _, control := range []ControlSpec{
		{Kind: DateControl, EarliestDate: "2027-04-01"},
		{Kind: DateControl, LatestDate: "2027-03-04"},
		{Kind: DateControl, EarliestDate: "01/04/2027"},
		{Kind: DateControl, Step: num(7)},
	} {
		assert.Equal(t, Incompatible, Render("candidate", dateFact(), baseReq(), control, today()).Outcome, control)
	}
	inside := ControlSpec{Kind: DateControl, EarliestDate: "2027-03-05", LatestDate: "2027-03-05", Step: num(1)}
	assert.Equal(t, Supported, Render("candidate", dateFact(), baseReq(), inside, today()).Outcome, "bounds are inclusive")
	text := dateFact()
	text.Value = Value{Kind: Text, String: "March 2027"}
	assert.Equal(t, Incompatible, Render("candidate", text, baseReq(), ControlSpec{Kind: DateControl, DateFormat: "DD/MM/YYYY"}, today()).Outcome, "a date control takes only an exact date")
}
