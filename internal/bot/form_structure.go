package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strings"
	"sync"

	"github.com/go-rod/rod"
	"github.com/user/jobifai/internal/recovery"
)

// formStructureNode contains static owned UI evidence. Editable contents,
// applicant values, filenames and authentication material are excluded.
type formStructureNode struct {
	Ref            string            `json:"ref"`
	Path           string            `json:"path"`
	Parent         string            `json:"parent,omitempty"`
	Tag            string            `json:"tag"`
	Role           string            `json:"role,omitempty"`
	Type           string            `json:"type,omitempty"`
	Text           string            `json:"text,omitempty"`
	ContextClipped bool              `json:"context_clipped,omitempty"`
	Label          string            `json:"label,omitempty"`
	Group          string            `json:"group,omitempty"`
	Help           string            `json:"help,omitempty"`
	LabelRef       string            `json:"label_ref,omitempty"`
	GroupRef       string            `json:"group_ref,omitempty"`
	HelpRefs       []string          `json:"help_refs,omitempty"`
	Options        []string          `json:"options,omitempty"`
	Proxy          string            `json:"proxy,omitempty"`
	Editable       bool              `json:"editable,omitempty"`
	Known          bool              `json:"known,omitempty"`
	Document       bool              `json:"document,omitempty"`
	Required       bool              `json:"required,omitempty"`
	Disabled       bool              `json:"disabled,omitempty"`
	ReadOnly       bool              `json:"read_only,omitempty"`
	Visible        bool              `json:"visible,omitempty"`
	MaxChars       int               `json:"max_chars,omitempty"`
	Min            string            `json:"min,omitempty"`
	Max            string            `json:"max,omitempty"`
	Step           string            `json:"step,omitempty"`
	Pattern        string            `json:"pattern,omitempty"`
	Attributes     map[string]string `json:"attributes,omitempty"`
}
type formStructureObservation struct {
	Epoch            string              `json:"epoch"`
	Nodes            []formStructureNode `json:"nodes"`
	Truncated        bool                `json:"truncated,omitempty"`
	Auth             bool                `json:"auth,omitempty"`
	ScopeFound       bool                `json:"scope_found"`
	CaptureNodes     int                 `json:"capture_nodes,omitempty"`
	CaptureDepth     int                 `json:"capture_depth,omitempty"`
	TruncationReason string              `json:"truncation_reason,omitempty"`
}

// Plans select observed controls and closed kinds. Semantic text and constraints
// always come from captured evidence, never from a model-supplied selector.
type formStructureSelection struct {
	Ref     string   `json:"ref"`
	Kind    string   `json:"kind"`
	Options []string `json:"option_refs,omitempty"`
}
type formStructurePlan struct {
	Fields []formStructureSelection `json:"fields"`
}
type formStructureDefinition struct {
	Fields []formStructureMethodField `json:"fields"`
}
type formStructureMethodField struct {
	Path        string            `json:"path"`
	Tag         string            `json:"tag"`
	Role        string            `json:"role,omitempty"`
	Type        string            `json:"type,omitempty"`
	Kind        string            `json:"kind"`
	LabelPath   string            `json:"label_path,omitempty"`
	GroupPath   string            `json:"group_path,omitempty"`
	OptionPaths []string          `json:"option_paths,omitempty"`
	Attributes  map[string]string `json:"attributes,omitempty"`
}
type formStructureAdapter struct {
	preserveNativePrefill bool
	page                  *rod.Page
	known                 []formField
	observation           formStructureObservation
	fields                []formField
}
type recoveredFormRun struct {
	mu       sync.Mutex
	result   recovery.Result
	store    recovery.Store
	bindings []*recoveredFormBinding
}
type recoveredFormBinding struct {
	adapter   *formStructureAdapter
	selection formStructureSelection
	field     formStructureNode
	nodes     map[string]formStructureNode
	run       *recoveredFormRun
	accepted  bool
	value     string // local execution only, never serialized or learned
}

func (b *Bot) recoverFormStructure(ctx context.Context, page *rod.Page, known []formField, job linkedInJob, preserveNativePrefill ...bool) ([]formField, error) {
	if page == nil {
		return known, recovery.Fail(recovery.InvalidScope, nil)
	}
	a := &formStructureAdapter{page: page, known: known}
	a.preserveNativePrefill = len(preserveNativePrefill) > 0 && preserveNativePrefill[0]
	origin, err := page.Context(ctx).Eval(`()=>location.origin`)
	if err != nil {
		return known, err
	}
	platform := string(b.cfg.Platform)
	if platform == "" {
		if strings.Contains(job.URL, "seek.") {
			platform = "seek"
		} else {
			platform = "linkedin"
		}
	}
	parsed, _ := url.Parse(origin.Value.String())
	if parsed == nil {
		return known, recovery.Fail(recovery.InvalidScope, nil)
	}
	request := recovery.Request{Scope: recovery.Scope{Stage: recovery.Form, Platform: platform, Origin: parsed.Scheme + "://" + parsed.Host, UserID: b.cfg.UserID, RunID: b.cfg.AutomationRunID}, Failure: recovery.Failure{Code: recovery.Unrecognized}}
	if _, err = a.Capture(ctx, request); err != nil {
		var failure *recovery.Error
		if errors.As(err, &failure) && recovery.ErrorCode(err) == recovery.BudgetExceeded {
			var diagnostic struct {
				Kind           string `json:"kind"`
				Reason         string `json:"reason"`
				ProjectedNodes int    `json:"projected_nodes"`
				TraversalNodes int    `json:"traversal_nodes"`
				TraversalDepth int    `json:"traversal_depth"`
				Bytes          int    `json:"bytes"`
			}
			if json.Unmarshal(failure.Diagnostic, &diagnostic) == nil && diagnostic.Kind == "form_capture_bound" {
				b.log.Warn().Str("bound", diagnostic.Reason).Int("projected_nodes", diagnostic.ProjectedNodes).Int("traversal_nodes", diagnostic.TraversalNodes).Int("traversal_depth", diagnostic.TraversalDepth).Int("bytes", diagnostic.Bytes).Msg("form: owned capture exceeded semantic bound")
				if directory := saveAdaptiveDiagnostic(page, platform+"-form-bound"); directory != "" {
					b.log.Info().Str("path", directory).Msg("form: private capture-bound diagnostic saved")
				}
			}
		}
		if len(known) == 0 && recovery.ErrorCode(err) == recovery.InvalidScope {
			return known, nil
		}
		return known, err
	}
	if !a.hasUnknown() {
		return known, nil
	}
	engine := recovery.Engine{Model: b.cfg.RecoveryModel, Store: b.cfg.RecoveryStore}
	result, err := engine.Recover(ctx, request, a)
	if err != nil {
		return known, err
	}
	run := &recoveredFormRun{result: result, store: engine.Store}
	for i := range a.fields {
		if binding := a.fields[i].Recovered; binding != nil {
			binding.run = run
			run.bindings = append(run.bindings, binding)
		}
	}
	retained, err := a.retainUnrecoveredKnown(ctx, known)
	if err != nil {
		return known, err
	}
	return append(retained, a.fields...), nil
}
func (a *formStructureAdapter) Capture(ctx context.Context, r recovery.Request) (recovery.Snapshot, error) {
	if err := checkRecoveryBrowserGuard(ctx); err != nil {
		return recovery.Snapshot{}, err
	}
	raw, err := a.page.Context(ctx).Eval(jsCaptureOwnedFormStructure, a.known, a.preserveNativePrefill)
	if err != nil {
		return recovery.Snapshot{}, err
	}
	var o formStructureObservation
	if err = json.Unmarshal([]byte(raw.Value.String()), &o); err != nil {
		return recovery.Snapshot{}, err
	}
	if o.Auth {
		return recovery.Snapshot{}, recovery.Fail(recovery.AuthRequired, nil)
	}
	if !o.ScopeFound {
		return recovery.Snapshot{}, recovery.Fail(recovery.InvalidScope, nil)
	}
	if o.Truncated {
		reason := o.TruncationReason
		switch reason {
		case "semantic_nodes", "traversal_nodes", "traversal_depth", "text", "bytes":
		default:
			reason = "unknown_bound"
		}
		diagnostic, _ := json.Marshal(struct {
			Kind           string `json:"kind"`
			Reason         string `json:"reason"`
			ProjectedNodes int    `json:"projected_nodes"`
			TraversalNodes int    `json:"traversal_nodes"`
			TraversalDepth int    `json:"traversal_depth"`
			Bytes          int    `json:"bytes"`
		}{"form_capture_bound", reason, len(o.Nodes), o.CaptureNodes, o.CaptureDepth, len(raw.Value.String())})
		return recovery.Snapshot{}, recovery.FailWithDiagnostic(recovery.BudgetExceeded, diagnostic)
	}
	a.observation = o
	data, err := json.Marshal(o)
	if err != nil {
		return recovery.Snapshot{}, err
	}
	shape := make([]any, 0, len(o.Nodes))
	content := make([]any, 0, len(o.Nodes))
	for _, n := range o.Nodes {
		shape = append(shape, []any{n.Path, n.Tag, n.Role, n.Type, n.Editable, n.Known, n.Document, n.Required, n.Disabled, n.ReadOnly, pathFor(o, n.LabelRef), pathFor(o, n.GroupRef), pathsFor(o, n.Options), pathFor(o, n.Proxy), n.MaxChars, n.Min, n.Max, n.Step, n.Pattern, n.Attributes})
		content = append(content, []any{n.Path, n.Text, n.Label, n.Group, n.Help, n.Visible})
	}
	return recovery.Snapshot{ID: o.Epoch, Scope: r.Scope, Signature: recovery.Signature(shape), EvidenceKey: recovery.Signature(content), Data: data}, nil
}
func pathFor(o formStructureObservation, ref string) string {
	for _, n := range o.Nodes {
		if n.Ref == ref {
			return n.Path
		}
	}
	return ""
}
func pathsFor(o formStructureObservation, refs []string) []string {
	var out []string
	for _, r := range refs {
		out = append(out, pathFor(o, r))
	}
	return out
}
func (a *formStructureAdapter) hasUnknown() bool {
	for _, n := range a.observation.Nodes {
		if n.Editable && !n.Known && !n.Document && !n.Disabled && !n.ReadOnly && n.Visible {
			return true
		}
	}
	return false
}
func decodeFormStructurePlan(p recovery.Plan) (formStructurePlan, error) {
	var out formStructurePlan
	d := json.NewDecoder(bytes.NewReader(p.Data))
	d.DisallowUnknownFields()
	if err := d.Decode(&out); err != nil {
		return out, recovery.Fail(recovery.InvalidPlan, err)
	}
	return out, nil
}
func (a *formStructureAdapter) current(ctx context.Context, s recovery.Snapshot) error {
	if err := checkRecoveryBrowserGuard(ctx); err != nil {
		return err
	}
	raw, err := a.page.Context(ctx).Eval(jsFormStructureCurrent, s.ID)
	if err != nil {
		return err
	}
	if !raw.Value.Bool() {
		return recovery.Fail(recovery.Stale, nil)
	}
	return nil
}
func (a *formStructureAdapter) Validate(ctx context.Context, s recovery.Snapshot, p recovery.Plan) error {
	if p.SnapshotID != s.ID || a.observation.Epoch != s.ID {
		return recovery.Fail(recovery.Stale, nil)
	}
	if err := a.current(ctx, s); err != nil {
		return err
	}
	plan, err := decodeFormStructurePlan(p)
	if err != nil {
		return err
	}
	nodes := map[string]formStructureNode{}
	for _, n := range a.observation.Nodes {
		nodes[n.Ref] = n
	}
	covered := map[string]bool{}
	for _, f := range plan.Fields {
		n, ok := nodes[f.Ref]
		if !ok || covered[f.Ref] || !n.Editable || n.Known || n.Document || n.Disabled || n.ReadOnly || !n.Visible || !formStructureSafeTarget(n) || strings.TrimSpace(n.Label) == "" || !formStructureKindAllowed(n, f.Kind) {
			return recovery.Fail(recovery.InvalidPlan, nil)
		}
		if len(n.Options) != len(f.Options) {
			return recovery.Fail(recovery.InvalidPlan, nil)
		}
		labels := map[string]bool{}
		for i, r := range f.Options {
			option, ok := nodes[r]
			label := normalizeLabel(strings.ToLower(option.Label))
			if !ok || r != n.Options[i] || option.Disabled || !formStructureSafeTarget(option) || label == "" || labels[label] {
				return recovery.Fail(recovery.InvalidPlan, nil)
			}
			labels[label] = true
			covered[r] = true
		}
		covered[f.Ref] = true
	}
	for _, n := range a.observation.Nodes {
		if n.Editable && !n.Known && !n.Document && !n.Disabled && !n.ReadOnly && n.Visible && !covered[n.Ref] {
			return recovery.Fail(recovery.InvalidPlan, nil)
		}
	}
	if len(plan.Fields) == 0 {
		return recovery.Fail(recovery.InvalidPlan, nil)
	}
	return nil
}
func formStructureKindAllowed(n formStructureNode, k string) bool {
	switch k {
	case "radio":
		return n.Role == "radiogroup" && len(n.Options) > 0
	case "checkbox":
		return n.Role == "group" && len(n.Options) > 0 || (n.Role == "checkbox" || n.Role == "switch")
	case "typeahead", "select":
		return (n.Role == "combobox" || n.Tag == "select") && len(n.Options) > 0
	case "text", "textarea":
		return n.Role == "textbox" || n.Type == "contenteditable" || n.Tag == "textarea" || n.Tag == "input" && n.Type != "file" && n.Type != "radio" && n.Type != "checkbox"
	}
	return false
}
func (a *formStructureAdapter) PlanKey(_ context.Context, _ recovery.Snapshot, p recovery.Plan) (string, error) {
	plan, err := decodeFormStructurePlan(p)
	if err != nil {
		return "", err
	}
	nodes := map[string]formStructureNode{}
	for _, n := range a.observation.Nodes {
		nodes[n.Ref] = n
	}
	meaning := make([]any, 0, len(plan.Fields))
	for _, f := range plan.Fields {
		n, ok := nodes[f.Ref]
		if !ok {
			return "", recovery.Fail(recovery.InvalidPlan, nil)
		}
		options := make([]any, 0, len(f.Options))
		for _, ref := range f.Options {
			o, ok := nodes[ref]
			if !ok {
				return "", recovery.Fail(recovery.InvalidPlan, nil)
			}
			options = append(options, []string{o.Path, o.Label})
		}
		meaning = append(meaning, []any{n.Path, f.Kind, n.Label, n.Group, n.Help, options})
	}
	sort.Slice(meaning, func(i, j int) bool { return meaning[i].([]any)[0].(string) < meaning[j].([]any)[0].(string) })
	return recovery.Signature(meaning), nil
}
func (a *formStructureAdapter) ActionCount(context.Context, recovery.Snapshot, recovery.Plan) (int, error) {
	return 0, nil
}
func (a *formStructureAdapter) Execute(ctx context.Context, s recovery.Snapshot, p recovery.Plan) (recovery.Evidence, error) {
	if err := a.Validate(ctx, s, p); err != nil {
		return recovery.Evidence{}, err
	}
	plan, _ := decodeFormStructurePlan(p)
	nodes := map[string]formStructureNode{}
	for _, n := range a.observation.Nodes {
		nodes[n.Ref] = n
	}
	identitiesRaw, err := a.page.Context(ctx).Eval(jsRecoveredFormIdentities)
	if err != nil {
		return recovery.Evidence{}, err
	}
	var identities map[string]string
	if err = json.Unmarshal([]byte(identitiesRaw.Value.String()), &identities); err != nil {
		return recovery.Evidence{}, err
	}
	a.fields = nil
	for _, selection := range plan.Fields {
		n := nodes[selection.Ref]
		binding := &recoveredFormBinding{adapter: a, selection: selection, field: n, nodes: nodes}
		f := formField{Type: selection.Kind, ID: "recovered:" + n.Ref, Question: n.Label, Group: n.Group, HelpText: n.Help, Required: n.Required, InputType: n.Type, MaxChars: n.MaxChars, MinValue: n.Min, MaxValue: n.Max, StepValue: n.Step, Pattern: n.Pattern, A11yRole: n.Role, Recovered: binding}
		if id := identities[n.Ref]; id != "" {
			f.ID = id
		}
		if n.Proxy != "" {
			proxy := nodes[n.Proxy]
			if id := identities[n.Proxy]; id != "" {
				f.ID = id
			}
			if proxy.Tag == "input" || proxy.Tag == "textarea" {
				f.InputType = proxy.Type
			}
		}
		switch selection.Kind {
		case "text", "textarea":
			f.Type = "text"
			if selection.Kind == "textarea" {
				f.InputType = "textarea"
			}
		case "typeahead":
			f.Type = "text"
			f.Typeahead = true
		}
		for _, ref := range selection.Options {
			option := nodes[ref]
			f.Options = append(f.Options, formFieldOption{ID: recoveredBrowserID(identities, option), Value: option.Label, Label: option.Label})
		}
		if selection.Kind == "checkbox" && len(f.Options) == 0 {
			f.Options = []formFieldOption{{ID: n.Ref, Value: "yes", Label: n.Label}}
		}
		a.fields = append(a.fields, f)
	}
	output, _ := json.Marshal(map[string]int{"recovered_fields": len(a.fields)})
	return recovery.Evidence{Progress: len(a.fields) > 0, Learnable: false, Output: output}, nil
}
func (a *formStructureAdapter) Verify(ctx context.Context, s recovery.Snapshot, p recovery.Plan, e recovery.Evidence) error {
	if !e.Progress || len(a.fields) == 0 {
		return recovery.Fail(recovery.NoProgress, nil)
	}
	return a.Validate(ctx, s, p)
}
func (a *formStructureAdapter) Definition(_ context.Context, _ recovery.Snapshot, p recovery.Plan) (json.RawMessage, error) {
	plan, err := decodeFormStructurePlan(p)
	if err != nil {
		return nil, err
	}
	d := formStructureDefinition{}
	for _, f := range plan.Fields {
		var n formStructureNode
		for _, node := range a.observation.Nodes {
			if node.Ref == f.Ref {
				n = node
			}
		}
		d.Fields = append(d.Fields, formStructureMethodField{Path: n.Path, Tag: n.Tag, Role: n.Role, Type: n.Type, Kind: f.Kind, LabelPath: pathFor(a.observation, n.LabelRef), GroupPath: pathFor(a.observation, n.GroupRef), OptionPaths: pathsFor(a.observation, f.Options), Attributes: n.Attributes})
	}
	return json.Marshal(d)
}
func (a *formStructureAdapter) Bind(_ context.Context, s recovery.Snapshot, m recovery.Method) (recovery.Plan, error) {
	var d formStructureDefinition
	decoder := json.NewDecoder(bytes.NewReader(m.Definition))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&d); err != nil {
		return recovery.Plan{}, recovery.Fail(recovery.InvalidPlan, err)
	}
	nodes := map[string]formStructureNode{}
	for _, n := range a.observation.Nodes {
		if _, exists := nodes[n.Path]; exists {
			return recovery.Plan{}, recovery.Fail(recovery.InvalidPlan, nil)
		}
		nodes[n.Path] = n
	}
	plan := formStructurePlan{}
	for _, f := range d.Fields {
		n, ok := nodes[f.Path]
		if !ok || n.Tag != f.Tag || n.Role != f.Role || n.Type != f.Type || formStructureAttributeKey(n.Attributes) != formStructureAttributeKey(f.Attributes) || pathFor(a.observation, n.LabelRef) != f.LabelPath || pathFor(a.observation, n.GroupRef) != f.GroupPath {
			return recovery.Plan{}, recovery.Fail(recovery.InvalidPlan, nil)
		}
		selection := formStructureSelection{Ref: n.Ref, Kind: f.Kind}
		for _, path := range f.OptionPaths {
			option, ok := nodes[path]
			if !ok {
				return recovery.Plan{}, recovery.Fail(recovery.InvalidPlan, nil)
			}
			selection.Options = append(selection.Options, option.Ref)
		}
		plan.Fields = append(plan.Fields, selection)
	}
	data, _ := json.Marshal(plan)
	return recovery.Plan{SnapshotID: s.ID, Data: data}, nil
}

// Discovery cannot promote a method. Every recovered control must first have
// an observed accepted fill through the ordinary answer executor.
func promoteRecoveredFormFields(ctx context.Context, page *rod.Page, fields []formField) error {
	runs := map[*recoveredFormRun]bool{}
	for _, f := range fields {
		if f.Recovered != nil && f.Recovered.run != nil {
			runs[f.Recovered.run] = true
		}
	}
	for run := range runs {
		run.mu.Lock()
		if run.result.MethodID != "" {
			run.mu.Unlock()
			continue
		}
		ready := true
		for _, binding := range run.bindings {
			if !binding.accepted {
				ready = false
			}
		}
		if !ready || run.store == nil {
			run.mu.Unlock()
			continue
		}
		err := run.result.Promote(ctx, run.store, func(ctx context.Context) error {
			for _, binding := range run.bindings {
				if err := verifyRecoveredFormAccepted(ctx, page, binding, binding.value); err != nil {
					return err
				}
			}
			return nil
		})
		run.mu.Unlock()
		if err != nil && err != recovery.ErrNotReusable {
			return err
		}
	}
	return nil
}
func invalidateRecoveredFormFields(ctx context.Context, fields []formField) error {
	runs := map[*recoveredFormRun]bool{}
	for _, f := range fields {
		if f.Recovered != nil && f.Recovered.run != nil {
			runs[f.Recovered.run] = true
		}
	}
	for run := range runs {
		run.mu.Lock()
		id, store := run.result.MethodID, run.store
		run.mu.Unlock()
		if id != "" && store != nil {
			if err := store.Invalidate(ctx, run.result.Snapshot.Scope, id, recovery.Rejected); err != nil {
				return err
			}
		}
	}
	return nil
}

var _ recovery.Adapter = (*formStructureAdapter)(nil)

const formRecoveryProposalSchema = `Return {"snapshot_id":"observed snapshot_id","data":{"fields":[{"ref":"an observed editable ref","kind":"text|textarea|radio|checkbox|select|typeahead","option_refs":["observed associated options in their exact captured order"]}]}}. Cover every visible enabled unknown editable owner, excluding known and document controls. Select refs only; do not invent labels, options, selectors, JavaScript, applicant answers or submit actions. Text requires an input, textarea or contenteditable/textbox. Radio requires a radiogroup; checkbox requires a checkbox or its group; select/typeahead requires a native select or the combobox and its explicitly owned option refs.`
const formRecoveryVerificationSchema = `Independently check that every visible enabled unknown editable owner is covered exactly once, each requested kind matches its observed capability, all option refs belong to that control in captured order, the question label/group/help relationships establish its ownership, and no document, credential, unrelated UI or submission controls are targeted. Structural recognition cannot supply or approve candidate facts.`

func formStructureAttributeKey(attrs map[string]string) string {
	if len(attrs) == 0 {
		attrs = map[string]string{}
	}
	return recovery.Signature(attrs)
}

// A grouped custom control may overlap the scanner's provisional single-option
// widgets. Replace only controls exactly owned by the recovered group; document
// slots and unrelated native controls retain their existing identity.
func (a *formStructureAdapter) retainUnrecoveredKnown(ctx context.Context, known []formField) ([]formField, error) {
	refs := []string{}
	for _, f := range a.fields {
		refs = append(refs, f.Recovered.selection.Ref)
		refs = append(refs, f.Recovered.selection.Options...)
	}
	raw, err := a.page.Context(ctx).Eval(jsRetainKnownFormFields, known, refs)
	if err != nil {
		return nil, err
	}
	var indices []int
	if err = json.Unmarshal([]byte(raw.Value.String()), &indices); err != nil {
		return nil, err
	}
	out := make([]formField, 0, len(indices))
	for _, index := range indices {
		if index < 0 || index >= len(known) {
			return nil, recovery.Fail(recovery.InvalidPlan, nil)
		}
		out = append(out, known[index])
	}
	return out, nil
}

func formStructureSafeTarget(n formStructureNode) bool {
	return n.Tag != "a" && n.Type != "submit" && n.Type != "reset" && n.Type != "file" && !n.Document
}

func recoveredBrowserID(identities map[string]string, node formStructureNode) string {
	if id := identities[node.Proxy]; id != "" {
		return id
	}
	if id := identities[node.Ref]; id != "" {
		return id
	}
	return node.Ref
}
