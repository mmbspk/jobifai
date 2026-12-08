package jobpage

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/recovery"
)

func twoRegionCorrectionSnapshot() Snapshot {
	s := readSnapshot("123", "Supported requirements include designing secure production services and reliable platform delivery.")
	other := s.Nodes[1]
	other.Ref = "n2"
	other.Text = strings.Repeat("Employer promotion and a teaser for unrelated opportunities. ", 4)
	other.TextLength = utf8.RuneCountInString(other.Text)
	s.Nodes = append(s.Nodes, other)
	s.Candidates = append(s.Candidates, "n2")
	s.LayoutSignature = StructuralSignature(s)
	return s
}
func TestReaderCorrectsRejectedRegionInSameSession(t *testing.T) {
	s := twoRegionCorrectionSnapshot()
	model := &orchestrationModel{}
	model.onPropose = func(_ context.Context, s Snapshot) (Plan, error) {
		ref := "n2"
		if model.proposes == 2 {
			require.NotNil(t, s.Feedback)
			require.Equal(t, FailureVerification, s.Feedback.Code)
			require.Equal(t, []string{"n2"}, s.Feedback.Previous.DescriptionRefs)
			require.False(t, s.Feedback.Verification.Verdicts[0].IsDescription)
			ref = "n1"
		}
		return Plan{Version: 1, SnapshotID: s.ID, DescriptionRefs: []string{ref}}, nil
	}
	model.onVerify = func(_ context.Context, s Snapshot, p Plan) (Verification, error) {
		return Verification{SnapshotID: s.ID, Verdicts: []Verdict{{Ref: p.DescriptionRefs[0], IsDescription: p.DescriptionRefs[0] == "n1", Supported: true, Complete: true}}}, nil
	}
	sessions := 0
	reader := NewReader(nil, enabledReaderConfig, func(context.Context, Limits) (Model, error) { sessions++; return model, nil })
	page := &orchestrationPage{snapshot: s}
	result, err := reader.Read(context.Background(), page, s.Target)
	require.NoError(t, err)
	require.Equal(t, s.Nodes[1].Text, result.Description)
	require.Equal(t, 1, sessions)
	require.Equal(t, 2, model.proposes)
	require.Equal(t, 2, model.verifies)
	require.Equal(t, int32(1), page.reads.Load())
}
func TestReaderDoesNotReverifySameRejectedMeaningAfterRecapture(t *testing.T) {
	s := twoRegionCorrectionSnapshot()
	model := &orchestrationModel{onVerify: func(_ context.Context, s Snapshot, p Plan) (Verification, error) {
		return Verification{SnapshotID: s.ID, Verdicts: []Verdict{{Ref: p.DescriptionRefs[0], IsDescription: false, Supported: true, Complete: true}}}, nil
	}}
	reader := NewReader(nil, enabledReaderConfig, func(context.Context, Limits) (Model, error) { return model, nil })
	page := &orchestrationPage{snapshot: s}
	_, err := reader.Read(context.Background(), page, s.Target)
	require.Equal(t, FailureVerification, ErrorCode(err))
	require.Equal(t, 2, model.proposes)
	require.Equal(t, 1, model.verifies)
	require.Zero(t, page.reads.Load())
}
func TestReaderCorrectsInvalidObservedRefBeforeVerification(t *testing.T) {
	s := twoRegionCorrectionSnapshot()
	model := &orchestrationModel{}
	model.onPropose = func(_ context.Context, s Snapshot) (Plan, error) {
		ref := "unobserved"
		if model.proposes == 2 {
			require.Equal(t, FailurePlan, s.Feedback.Code)
			ref = "n1"
		}
		return Plan{Version: 1, SnapshotID: s.ID, DescriptionRefs: []string{ref}}, nil
	}
	reader := NewReader(nil, enabledReaderConfig, func(context.Context, Limits) (Model, error) { return model, nil })
	result, err := reader.Read(context.Background(), &orchestrationPage{snapshot: s}, s.Target)
	require.NoError(t, err)
	require.Equal(t, s.Nodes[1].Text, result.Description)
	require.Equal(t, 2, model.proposes)
	require.Equal(t, 1, model.verifies)
}

func TestReaderCorrectsInvalidOptionalHeaderWithoutChangingDescription(t *testing.T) {
	for _, optional := range []string{"title", "company"} {
		for _, invalidRef := range []string{"unobserved", "n1"} {
			for _, correctedRef := range []string{"", "n0"} {
				t.Run(optional+"/"+invalidRef+"/"+correctedRef, func(t *testing.T) {
					s := twoRegionCorrectionSnapshot()
					model := &orchestrationModel{}
					model.onPropose = func(_ context.Context, s Snapshot) (Plan, error) {
						p := Plan{Version: 1, SnapshotID: s.ID, DescriptionRefs: []string{"n1"}}
						ref := invalidRef
						if model.proposes == 2 {
							require.Equal(t, FailurePlan, s.Feedback.Code)
							ref = correctedRef
						}
						if optional == "title" {
							p.TitleRef = ref
						} else {
							p.CompanyRef = ref
						}
						return p, nil
					}
					reader := NewReader(nil, enabledReaderConfig, func(context.Context, Limits) (Model, error) { return model, nil })
					page := &orchestrationPage{snapshot: s}
					result, err := reader.Read(context.Background(), page, s.Target)
					require.NoError(t, err)
					require.Equal(t, s.Nodes[1].Text, result.Description)
					require.Equal(t, 2, model.proposes)
					require.Equal(t, 1, model.verifies)
					require.EqualValues(t, 1, page.reads.Load())
				})
			}
		}
	}
}

func TestReaderValidHeaderChangeCannotReopenRejectedDescription(t *testing.T) {
	s := twoRegionCorrectionSnapshot()
	model := &orchestrationModel{}
	model.onPropose = func(_ context.Context, s Snapshot) (Plan, error) {
		p := Plan{Version: 1, SnapshotID: s.ID, DescriptionRefs: []string{"n1"}, TitleRef: "n0"}
		if model.proposes == 2 {
			p.TitleRef, p.CompanyRef = "", "n0"
		}
		return p, nil
	}
	model.onVerify = func(_ context.Context, s Snapshot, p Plan) (Verification, error) {
		return Verification{SnapshotID: s.ID, Verdicts: []Verdict{{Ref: "n1", IsDescription: false, Supported: true, Complete: true}}}, nil
	}
	reader := NewReader(nil, enabledReaderConfig, func(context.Context, Limits) (Model, error) { return model, nil })
	page := &orchestrationPage{snapshot: s}
	_, err := reader.Read(context.Background(), page, s.Target)
	require.Equal(t, FailureVerification, ErrorCode(err))
	require.Equal(t, 2, model.proposes)
	require.Equal(t, 1, model.verifies)
	require.Zero(t, page.reads.Load())
}

type cosmeticCorrectionPage struct {
	*orchestrationPage
	change func(Snapshot) Snapshot
}

func (p *cosmeticCorrectionPage) Capture(ctx context.Context, target Target, limits Limits) (Snapshot, error) {
	s, err := p.orchestrationPage.Capture(ctx, target, limits)
	if err == nil && p.captures.Load() > 1 {
		s = p.change(s)
	}
	return s, err
}

func changeCorrectionSelectorAttributes(s Snapshot) Snapshot {
	s.Nodes = append([]Node(nil), s.Nodes...)
	for i := range s.Nodes {
		attrs := make(map[string]string, len(s.Nodes[i].Attributes)+1)
		for k, v := range s.Nodes[i].Attributes {
			attrs[k] = v
		}
		attrs["data-test"] = "new-layout-variant"
		s.Nodes[i].Attributes = attrs
	}
	s.LayoutSignature = StructuralSignature(s)
	return s
}

func changeCorrectionRefsAndEnumeration(s Snapshot) Snapshot {
	freshRef := func(ref string) string {
		if ref == "" {
			return ""
		}
		return "n1" + strings.TrimPrefix(ref, "n")
	}
	s.ID += "-fresh"
	s.Nodes = append([]Node(nil), s.Nodes...)
	for i := range s.Nodes {
		s.Nodes[i].Ref = freshRef(s.Nodes[i].Ref)
		s.Nodes[i].ParentRef = freshRef(s.Nodes[i].ParentRef)
	}
	for i, j := 0, len(s.Nodes)-1; i < j; i, j = i+1, j-1 {
		s.Nodes[i], s.Nodes[j] = s.Nodes[j], s.Nodes[i]
	}
	s.Identity.HeaderRefs = append([]string(nil), s.Identity.HeaderRefs...)
	for i := range s.Identity.HeaderRefs {
		s.Identity.HeaderRefs[i] = freshRef(s.Identity.HeaderRefs[i])
	}
	s.Candidates = append([]string(nil), s.Candidates...)
	for i := range s.Candidates {
		s.Candidates[i] = freshRef(s.Candidates[i])
	}
	s.LayoutSignature = StructuralSignature(s)
	return s
}

func TestReaderCosmeticRecaptureCannotReopenRejectedDescription(t *testing.T) {
	for name, change := range map[string]func(Snapshot) Snapshot{
		"selector attributes": changeCorrectionSelectorAttributes,
		"refs and node order": changeCorrectionRefsAndEnumeration,
	} {
		t.Run(name, func(t *testing.T) {
			s := twoRegionCorrectionSnapshot()
			changed := change(s)
			require.Equal(t, readingEvidenceKey(s), readingEvidenceKey(changed))
			model := &orchestrationModel{}
			model.onVerify = func(_ context.Context, s Snapshot, p Plan) (Verification, error) {
				// A second independent call would approve exactly the claim already
				// rejected. The caller must prevent that second call altogether.
				return Verification{SnapshotID: s.ID, Verdicts: []Verdict{{Ref: p.DescriptionRefs[0], IsDescription: model.verifies > 1, Supported: true, Complete: true}}}, nil
			}
			page := &cosmeticCorrectionPage{orchestrationPage: &orchestrationPage{snapshot: s}, change: change}
			reader := NewReader(nil, enabledReaderConfig, func(context.Context, Limits) (Model, error) { return model, nil })
			_, err := reader.Read(context.Background(), page, s.Target)
			require.Equal(t, FailureVerification, ErrorCode(err))
			require.Equal(t, 2, model.proposes)
			require.Equal(t, 1, model.verifies)
			require.Zero(t, page.reads.Load())
		})
	}
}
func TestReadingKeysExcludeEpochRefsAndRejectCosmeticPlanChanges(t *testing.T) {
	s := twoRegionCorrectionSnapshot()
	p := Plan{Version: 1, SnapshotID: s.ID, DescriptionRefs: []string{"n1", "n2"}}
	changed := s
	changed.ID = "replacement-epoch"
	changed.Nodes = append([]Node(nil), s.Nodes...)
	for i := range changed.Nodes {
		if changed.Nodes[i].Ref == "n1" {
			changed.Nodes[i].Ref = "fresh1"
		}
	}
	changed.Candidates = []string{"fresh1", "n2"}
	equivalent := Plan{Version: 1, SnapshotID: changed.ID, DescriptionRefs: []string{"n2", "fresh1", "fresh1"}, TitleRef: "n0"}
	require.Equal(t, readingEvidenceKey(s), readingEvidenceKey(changed))
	require.Equal(t, readingPlanKey(s, p), readingPlanKey(changed, equivalent))
	changed.Nodes[1].Text += " Materially new role requirements."
	require.NotEqual(t, readingEvidenceKey(s), readingEvidenceKey(changed))
}
func TestReaderCorrectionRetainsSharedRunBudget(t *testing.T) {
	s := twoRegionCorrectionSnapshot()
	model := &orchestrationModel{onVerify: func(_ context.Context, s Snapshot, p Plan) (Verification, error) {
		return Verification{}, &ReadError{Code: FailureVerification}
	}}
	reader := NewReader(nil, enabledReaderConfig, func(context.Context, Limits) (Model, error) { return model, nil })
	ctx := recovery.WithBudget(context.Background(), 2, 0)
	_, err := reader.Read(ctx, &orchestrationPage{snapshot: s}, s.Target)
	require.Equal(t, FailureBudget, ErrorCode(err))
	require.Equal(t, 1, model.proposes)
	require.Equal(t, 1, model.verifies)
	// Moving to a later listing does not reset the run's allowance.
	_, err = reader.Read(recovery.WithBudget(ctx, 99, 99), &orchestrationPage{snapshot: s}, s.Target)
	require.Equal(t, FailureBudget, ErrorCode(err))
	require.Equal(t, 1, model.proposes)
}
