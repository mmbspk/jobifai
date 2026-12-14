package bot

import (
	"context"
	"errors"
	"fmt"
	"sort"
)

// splitDatePart is one filled box of a split date awaiting its siblings.
type splitDatePart struct {
	field SnapField
	res   FieldResolution
}

// splitDateFills tracks the boxes of each split date filled from facts in one
// step. A box is reported filled only when every box of its date is filled and
// still shows its part. When any box fails, the boxes already filled are
// reported as failed too: their values are left as they are (never cleared or
// rolled back by guesswork), and the step stops for a fresh look.
type splitDateFills struct {
	groups   map[string]string // ref -> caption
	expected map[string]int
	parts    map[string][]splitDatePart
	failed   map[string]bool
	complete map[string]bool
}

func newSplitDateFills(snap StepSnapshot, interp StepInterpretation) *splitDateFills {
	d := &splitDateFills{groups: map[string]string{}, expected: map[string]int{}, parts: map[string][]splitDatePart{}, failed: map[string]bool{}, complete: map[string]bool{}}
	for _, r := range interp.Fields {
		f, ok := snap.FieldByRef(r.Ref)
		if !ok {
			continue
		}
		if group := splitDateFactGroup(f, r); group != "" {
			d.groups[r.Ref] = group
			d.expected[group]++
		}
	}
	return d
}

func (d *splitDateFills) groupOf(ref string) string {
	return d.groups[ref]
}

// filled records one filled box and reports whether its date is now complete,
// with every box filled so far.
func (d *splitDateFills) filled(group string, f SnapField, r FieldResolution) ([]splitDatePart, bool) {
	d.parts[group] = append(d.parts[group], splitDatePart{field: f, res: r})
	if len(d.parts[group]) < d.expected[group] {
		return nil, false
	}
	d.complete[group] = true
	return d.parts[group], true
}

// fail marks a date failed and returns the boxes already filled, which no
// longer count as filled.
func (d *splitDateFills) fail(group string) []string {
	d.failed[group] = true
	d.complete[group] = false
	refs := make([]string, 0, len(d.parts[group]))
	for _, part := range d.parts[group] {
		refs = append(refs, part.res.Ref)
	}
	d.parts[group] = nil
	return refs
}

// incomplete lists dates with a box that was neither filled nor failed.
func (d *splitDateFills) incomplete() []string {
	var out []string
	for group := range d.expected {
		if !d.failed[group] && !d.complete[group] {
			out = append(out, group)
		}
	}
	sort.Strings(out)
	return out
}

// filledValueVerifier re-reads a filled control to confirm it still shows the
// value, after later fills had a chance to change it.
type filledValueVerifier interface {
	VerifyFilled(ctx context.Context, f SnapField, value string) error
}

// verifySplitDate checks every box of a completed date once all of them are
// filled: a picker that clears or changes one box when another is set leaves
// a date that is not the one requested. A filler that cannot re-read its
// controls cannot complete a date from facts.
func verifySplitDate(ctx context.Context, filler FieldFiller, parts []splitDatePart) error {
	verifier, ok := filler.(filledValueVerifier)
	if !ok {
		return errors.New("step_exec: this form's controls cannot be checked again, so a split date is not filled from facts")
	}
	for _, part := range parts {
		if err := verifier.VerifyFilled(ctx, part.field, part.res.Value); err != nil {
			return fmt.Errorf("step_exec: split date %q no longer shows the requested date: %w", part.field.Group, err)
		}
	}
	return nil
}
