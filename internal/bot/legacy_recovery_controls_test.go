package bot

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
)

func TestLegacyPlansReplaceStaleSitePrefillsWithCurrentFacts(t *testing.T) {
	profile := basicProfile()
	page := rodTestPage(t, `<form data-testid="quick-apply-form"><label for="name">First name</label><input id="name" value="Old saved name" required></form>`)
	b := New(Config{Profile: profile, Platform: domain.PlatformLinkedIn, ApplicationAnswers: &answerRecorderStub{}})
	lazy := &lazyDocGen{b: b, ctx: context.Background(), job: linkedInJob{ID: "12345678", Title: "Engineer", Company: "Fixture"}}
	ready, has, err := b.fillFormStep(t.Context(), page, lazy, FillFormStepOpts{IncludeAnsweredFields: true})
	require.NoError(t, err)
	require.True(t, ready)
	require.True(t, has)
	value, err := page.Eval(`()=>document.getElementById('name').value`)
	require.NoError(t, err)
	require.Equal(t, profile.PersonalInformation.Name, value.Value.String())
}
func TestLegacyOptionalOmissionAdvancesWithoutClaimingUse(t *testing.T) {
	recorder := &answerRecorderStub{}
	server := newCountingServer(t, func([]byte) string { return `[{"ref":"f0","action":"skip","intent_type":"llm","value":""}]` })
	page := rodTestPage(t, `<form data-testid="quick-apply-form"><label for="extra">Optional additional detail not provided in my profile</label><input id="extra"></form>`)
	b := New(Config{Profile: basicProfile(), Platform: domain.PlatformLinkedIn, ApplicationAnswers: recorder, AdaptiveLLM: NewLLMFormInterpreter(server.newClient(t))})
	lazy := &lazyDocGen{b: b, ctx: context.Background(), job: linkedInJob{ID: "12345678", Title: "Engineer", Company: "Fixture"}}
	ready, has, err := b.fillFormStep(t.Context(), page, lazy)
	require.NoError(t, err)
	require.True(t, has)
	require.True(t, ready, "a safely omitted optional field must not stop the step")
	require.Empty(t, recorder.filled, "an omission is not recorded as an accepted answer")
	value, err := page.Eval(`()=>document.getElementById('extra').value`)
	require.NoError(t, err)
	require.Empty(t, value.Value.String())
}
func TestLegacyRebindsReusedControlIDBeforeWritingAnotherQuestion(t *testing.T) {
	profile := basicProfile()
	page := rodTestPage(t, `<form data-testid="quick-apply-form"><label for="name">First name</label><input id="name" required><label id="caption" for="second">Last name</label><input id="second" required></form><script>
 document.getElementById('name').addEventListener('input',()=>{document.getElementById('caption').textContent='Email address';document.getElementById('second').type='email';});
 window.secondWrites=[];document.getElementById('second').addEventListener('input',()=>window.secondWrites.push(document.getElementById('second').value));
 </script>`)
	b := New(Config{Profile: profile, Platform: domain.PlatformLinkedIn, ApplicationAnswers: &answerRecorderStub{}})
	lazy := &lazyDocGen{b: b, ctx: context.Background(), job: linkedInJob{ID: "12345678", Title: "Engineer", Company: "Fixture"}}
	ready, _, err := b.fillFormStep(t.Context(), page, lazy)
	require.NoError(t, err)
	require.True(t, ready)
	value, err := page.Eval(`()=>({email:document.getElementById('second').value,writes:window.secondWrites})`)
	require.NoError(t, err)
	var observed struct {
		Email  string
		Writes []string
	}
	require.NoError(t, value.Value.Unmarshal(&observed))
	require.Equal(t, profile.PersonalInformation.Email, observed.Email)
	require.NotContains(t, observed.Writes, profile.PersonalInformation.Surname, "a reused ID must not redirect an old answer")
}
