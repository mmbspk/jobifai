package questions

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/answerkit"
)

func reviewFixture(t *testing.T) (*Store, Shape) {
	t.Helper()
	s, db := catalogFixture(t)
	for _, user := range []string{"third", "admin"} {
		_, err := db.Exec(`INSERT INTO users(id,email,password_hash) VALUES(?,?,?)`, user, user+"@fixture.test", "fixture")
		require.NoError(t, err)
	}
	shape := Shape{Text: "Do you require visa sponsorship to work here?", Kind: answerkit.ChooseOne, Options: []string{"Yes", "No"}}
	for _, user := range []string{"first", "second"} {
		require.NoError(t, s.RecordVerified(context.Background(), user, shape, sponsorship(), yesNoFixture(), nil))
	}
	_, ok, err := s.Lookup(context.Background(), shape)
	require.NoError(t, err)
	require.True(t, ok)
	return s, shape
}

func TestRetiredMeaningsStopAnsweringAndLearningCannotReviveThem(t *testing.T) {
	s, shape := reviewFixture(t)
	ctx := context.Background()
	sig := Signature(shape)
	require.Error(t, s.Retire(ctx, sig, "admin", " "), "retiring needs a reason")
	require.ErrorIs(t, s.Retire(ctx, "unknown", "admin", "wrong"), ErrUnknownMeaning)
	require.NoError(t, s.Retire(ctx, sig, "admin", "Misreads future sponsorship"))
	_, ok, err := s.Lookup(ctx, shape)
	require.NoError(t, err)
	assert.False(t, ok, "a retired meaning answers nobody, immediately")
	require.NoError(t, s.RecordVerified(ctx, "third", shape, sponsorship(), yesNoFixture(), nil))
	_, ok, err = s.Lookup(ctx, shape)
	require.NoError(t, err)
	assert.False(t, ok, "new agreeing readings cannot bring a retired meaning back")

	require.NoError(t, s.Reset(ctx, sig, "admin"))
	entries, err := s.List(ctx, StateCandidate, 10)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Zero(t, entries[0].Confirmations, "a reset clears earlier confirmations")
	assert.Equal(t, 2, entries[0].Version)
	require.NoError(t, s.RecordVerified(ctx, "first", shape, sponsorship(), yesNoFixture(), nil))
	_, ok, _ = s.Lookup(ctx, shape)
	assert.False(t, ok, "one fresh confirmation is not enough")
	require.NoError(t, s.RecordVerified(ctx, "third", shape, sponsorship(), yesNoFixture(), nil))
	_, ok, _ = s.Lookup(ctx, shape)
	assert.True(t, ok, "two fresh confirmations make it usable again")

	events, err := s.Events(ctx, 20)
	require.NoError(t, err)
	kinds := map[string]bool{}
	for _, e := range events {
		kinds[e.Kind] = true
	}
	for _, kind := range []string{StateVerified, StateRetired, StateCandidate} {
		assert.True(t, kinds[kind], kind)
	}
	assert.Equal(t, "admin", func() string {
		for _, e := range events {
			if e.Kind == StateRetired {
				return e.Actor
			}
		}
		return ""
	}())
}

func TestResetReplacesAWrongReadingWithTheNextVerifiedOne(t *testing.T) {
	s, shape := reviewFixture(t)
	ctx := context.Background()
	sig := Signature(shape)
	require.NoError(t, s.Retire(ctx, sig, "admin", "Reads current sponsorship; the question asks about the future"))
	require.NoError(t, s.Reset(ctx, sig, "admin"))
	entries, err := s.List(ctx, StateCandidate, 10)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Empty(t, entries[0].Requirement.Concept, "a reset clears the stored reading")
	future := sponsorship()
	future.Concept = "sponsorship.future"
	require.NoError(t, s.RecordVerified(ctx, "third", shape, future, yesNoFixture(), nil))
	entries, err = s.List(ctx, StateCandidate, 10)
	require.NoError(t, err)
	require.Len(t, entries, 1, "the corrected reading is a candidate, not a dispute")
	assert.Equal(t, "sponsorship.future", entries[0].Requirement.Concept)
	require.NoError(t, s.RecordVerified(ctx, "first", shape, sponsorship(), yesNoFixture(), nil))
	_, ok, _ := s.Lookup(ctx, shape)
	assert.False(t, ok, "repeating the old wrong reading now disputes instead of re-verifying it")
	require.NoError(t, s.Reset(ctx, sig, "admin"))
	for _, user := range []string{"third", "second"} {
		require.NoError(t, s.RecordVerified(ctx, user, shape, future, yesNoFixture(), nil))
	}
	m, ok, err := s.Lookup(ctx, shape)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "sponsorship.future", m.Requirement.Concept, "two users agreeing on the corrected reading put it in use")
}

func TestEmployerRejectionsFromDistinctUsersDisputeAMeaning(t *testing.T) {
	s, shape := reviewFixture(t)
	ctx := context.Background()
	sig := Signature(shape)
	require.NoError(t, s.ReportRejected(ctx, "first", sig))
	require.NoError(t, s.ReportRejected(ctx, "first", sig))
	_, ok, _ := s.Lookup(ctx, shape)
	assert.True(t, ok, "one user's rejections count once")
	require.NoError(t, s.ReportRejected(ctx, "second", sig))
	_, ok, _ = s.Lookup(ctx, shape)
	assert.False(t, ok, "rejections from two users dispute the meaning")
	entries, err := s.List(ctx, StateDisputed, 10)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, 2, entries[0].Rejections)
	assert.Contains(t, entries[0].StateReason, "rejected")
	require.NoError(t, s.Reset(ctx, sig, "admin"))
	entries, err = s.List(ctx, StateCandidate, 10)
	require.NoError(t, err)
	assert.Zero(t, entries[0].Rejections, "a reset clears rejections too")
}

func TestDifferingReadingDisputesAVerifiedMeaningWithAnEvent(t *testing.T) {
	s, shape := reviewFixture(t)
	ctx := context.Background()
	future := sponsorship()
	future.Concept = "sponsorship.future"
	require.NoError(t, s.RecordVerified(ctx, "third", shape, future, yesNoFixture(), nil))
	_, ok, _ := s.Lookup(ctx, shape)
	assert.False(t, ok)
	events, err := s.Events(ctx, 5)
	require.NoError(t, err)
	assert.Equal(t, StateDisputed, events[0].Kind)
	assert.Equal(t, "third", events[0].Actor)
	require.NoError(t, s.RecordVerified(ctx, "first", shape, sponsorship(), yesNoFixture(), nil))
	_, ok, _ = s.Lookup(ctx, shape)
	assert.False(t, ok, "a disputed meaning changes only through a reset")
}

func TestAnAdminIsAnAuthorityForSharedMeanings(t *testing.T) {
	s, db := catalogFixture(t)
	ctx := context.Background()
	_, err := db.Exec(`INSERT INTO users(id,email,password_hash,is_admin) VALUES('admin','admin@fixture.test','fixture',1)`)
	require.NoError(t, err)
	shape := Shape{Text: "Do you require sponsorship", Kind: answerkit.ChooseOne, Options: []string{"Yes", "No"}}
	other := Shape{Text: "Will you require sponsorship in future", Kind: answerkit.ChooseOne, Options: []string{"Yes", "No"}}

	// Another account's single reading stays a candidate.
	require.NoError(t, s.RecordVerified(ctx, "first", shape, sponsorship(), yesNoFixture(), nil))
	_, ok, err := s.Lookup(ctx, shape)
	require.NoError(t, err)
	assert.False(t, ok)

	// An admin's own verified reading is enough.
	require.NoError(t, s.RecordVerified(ctx, "admin", other, sponsorship(), yesNoFixture(), nil))
	_, ok, err = s.Lookup(ctx, other)
	require.NoError(t, err)
	assert.True(t, ok)

	// An admin's approval verifies a reviewed candidate.
	require.NoError(t, s.Approve(ctx, Signature(shape), "admin"))
	_, ok, err = s.Lookup(ctx, shape)
	require.NoError(t, err)
	assert.True(t, ok)
	events, err := s.Events(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, "verified", events[0].Kind)
	assert.Equal(t, "admin@fixture.test", events[0].ActorEmail)

	// A differing reading, even from an admin, still disputes.
	require.NoError(t, s.RecordVerified(ctx, "admin", shape, answerkit.Requirement{Concept: "sponsorship.future", Kind: "fact", Qualifiers: map[string]string{"country": "@job.country"}}, yesNoFixture(), nil))
	_, ok, err = s.Lookup(ctx, shape)
	require.NoError(t, err)
	assert.False(t, ok)

	// A reset candidate has no reading to approve.
	require.NoError(t, s.Reset(ctx, Signature(shape), "admin"))
	require.NoError(t, s.Approve(ctx, Signature(shape), "admin"))
	_, ok, err = s.Lookup(ctx, shape)
	require.NoError(t, err)
	assert.False(t, ok)
	assert.ErrorIs(t, s.Approve(ctx, "unknown", "admin"), ErrUnknownMeaning)
	assert.Error(t, s.Approve(ctx, Signature(other), ""))
}
