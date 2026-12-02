package jobpage

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
)

// These keys exclude capture epochs and ephemeral refs. Recapturing identical
// content cannot turn an independent rejection into another approval attempt.
func readingEvidenceKey(s Snapshot) string {
	type observed struct {
		Path                          string
		Context                       NodeContext
		Text                          string
		Visible, Collapsed, Truncated bool
		Length                        int
	}
	nodes := make([]string, 0, len(s.Nodes))
	for _, n := range s.Nodes {
		row, _ := json.Marshal(observed{readingNodeKey(s, n.Ref), n.Context, n.Text, n.Visible, n.Collapsed, n.Truncated, n.TextLength})
		nodes = append(nodes, string(row))
	}
	// Enumeration and selector attributes are absent from semantic evidence.
	// Reordering the same observed nodes cannot reopen a rejected selection.
	sort.Strings(nodes)
	raw, _ := json.Marshal([]any{s.Identity.JobID, s.Identity.Title, s.Identity.Company, s.Identity.Verified, s.Loading, s.ActiveLoading, nodes})
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}
func readingNodeKey(s Snapshot, ref string) string {
	var path []any
	for depth := 0; ref != "" && depth <= len(s.Nodes); depth++ {
		n, ok := s.Node(ref)
		if !ok {
			return "unobserved:" + ref
		}
		path = append(path, []any{n.Tag, n.Role, n.Context, normalizeText(n.Text)})
		ref = n.ParentRef
	}
	raw, _ := json.Marshal(path)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}
func readingPlanKey(s Snapshot, p Plan) string {
	var refs []string
	seen := map[string]bool{}
	for _, ref := range p.DescriptionRefs {
		key := readingNodeKey(s, ref)
		if !seen[key] {
			seen[key] = true
			refs = append(refs, key)
		}
	}
	sort.Strings(refs)
	var actions []any
	for _, a := range p.Actions {
		actions = append(actions, []any{a.Kind, readingNodeKey(s, a.Ref), a.Amount})
	}
	// A malformed optional header must be repairable without changing the
	// description. Valid header choices remain cosmetic after a semantic
	// rejection, so they cannot earn another verdict for the same selection.
	headersValid := true
	for _, ref := range []string{p.TitleRef, p.CompanyRef} {
		if ref == "" {
			continue
		}
		n, ok := s.Node(ref)
		headersValid = headersValid && ok && n.Context == ContextHeader
	}
	raw, _ := json.Marshal([]any{refs, actions, headersValid})
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}
func readingCorrectionAllowed(err error) bool {
	switch ErrorCode(err) {
	case FailurePlan, FailureVerification, FailureMissing, FailureThin, FailureAmbiguous, FailureStale:
		return true
	}
	return false
}
func newReadFeedback(err error, p Plan, v Verification, limits Limits) *ReadFeedback {
	f := &ReadFeedback{Code: ErrorCode(err)}
	// A malformed response never gets preserved as raw provider text. Parsed
	// diagnostics are bounded and carry only the existing constrained schema.
	raw, _ := json.Marshal(p)
	if p.Version != 0 && len(p.DescriptionRefs) <= limits.MaxNodes && len(p.Actions) <= limits.MaxRecoveryActions && len(raw) <= 4096 {
		cp := p
		cp.DescriptionRefs = append([]string(nil), p.DescriptionRefs...)
		cp.Actions = append([]Action(nil), p.Actions...)
		f.Previous = &cp
	}
	raw, _ = json.Marshal(v)
	if v.SnapshotID != "" && len(v.Verdicts) <= limits.MaxNodes && len(raw) <= 4096 {
		cv := v
		cv.Verdicts = append([]Verdict(nil), v.Verdicts...)
		f.Verification = &cv
	}
	return f
}
