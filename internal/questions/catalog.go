// Package questions keeps a shared catalog of interpreted question meanings.
// A meaning says what a question asks; it never says what any candidate
// answered. Every use is rechecked against the current control and owned facts.
package questions

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/user/jobifai/internal/answerkit"
)

// Shape is the shareable part of a question: wording, help text, control kind
// and option labels. Option values/IDs, prefills and page identity are private.
type Shape struct {
	Text    string                `json:"text"`
	Help    string                `json:"help,omitempty"`
	Kind    answerkit.ControlKind `json:"kind"`
	Options []string              `json:"options,omitempty"`
}

// OptionMeaning is the interpreted meaning of one normalized option label.
// Decline options ("Prefer not to say") have an Unknown meaning and are never
// selected.
type OptionMeaning struct {
	Label   string          `json:"label"`
	Meaning answerkit.Value `json:"meaning"`
	Decline bool            `json:"decline,omitempty"`
}

type Meaning struct {
	Signature   string                `json:"signature"`
	Requirement answerkit.Requirement `json:"requirement"`
	Options     []OptionMeaning       `json:"options,omitempty"`
	Version     int                   `json:"version"`
}

func normalize(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimRightFunc(s, func(r rune) bool { return r == '*' || r == ':' || r == '?' || unicode.IsSpace(r) })
	return strings.Join(strings.Fields(s), " ")
}

// Normalize returns the canonical shareable shape. Option order is not meaning.
func Normalize(s Shape) Shape {
	out := Shape{Text: normalize(s.Text), Help: normalize(s.Help), Kind: s.Kind}
	for _, o := range s.Options {
		if n := normalize(o); n != "" {
			out.Options = append(out.Options, n)
		}
	}
	sort.Strings(out.Options)
	return out
}

func Signature(s Shape) string {
	raw, _ := json.Marshal(Normalize(s))
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}

var (
	identifierPattern = regexp.MustCompile(`(?i)(?:\b(?:candidate|account|employee|applicant|application|customer|passport|tax|user|employer)[ _-]*(?:id|number|no\b)|\b[0-9a-f]{8}-[0-9a-f-]{20,}|\b[a-z][a-z0-9_-]*[0-9]{4,}[a-z0-9_-]*\b|[a-z0-9-]+\.(?:com|org|net|io|dev|test|example)\b|[\x00-\x08\x0b\x0c\x0e-\x1f@]|\p{Cf})`)
	emailPattern      = regexp.MustCompile(`[^\s@]+@[^\s@]+\.[^\s@]+`)
	urlPattern        = regexp.MustCompile(`(?i)\b(https?://|www\.)`)
	digitsRun         = regexp.MustCompile(`\d[\d\s().+-]{6,}\d`)
)

const maxShareableLength = 600

// Shareable reports whether a shape may enter the global catalog. Wording that
// contains contact details, links, long digit runs, or any of the caller's own
// private tokens (name, email, phone, address...) stays private.
func Shareable(s Shape, privateTokens []string) bool {
	n := Normalize(s)
	if n.Text == "" || !slices.Contains([]answerkit.ControlKind{answerkit.TextControl, answerkit.TextareaControl, answerkit.NumberControl, answerkit.DateControl, answerkit.ChooseOne, answerkit.ChooseMany, answerkit.AutocompleteControl}, n.Kind) {
		return false
	}
	parts := append([]string{n.Text, n.Help}, n.Options...)
	total := 0
	for _, p := range parts {
		total += len(p)
		if identifierPattern.MatchString(p) || emailPattern.MatchString(p) || urlPattern.MatchString(p) || digitsRun.MatchString(p) {
			return false
		}
	}
	if total > maxShareableLength {
		return false
	}
	words := func(text string) string {
		return " " + strings.Join(strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }), " ") + " "
	}
	joined := strings.Join(parts, " ")
	normalizedWords := words(joined)
	for _, token := range privateTokens {
		t := normalize(token)
		if len([]rune(t)) >= 2 && words(t) != "  " && strings.Contains(normalizedWords, words(t)) || len([]rune(t)) >= 6 && strings.Contains(joined, t) {
			return false
		}
	}
	return true
}

// shareableRequirement strips scope so employer, job, platform or question
// restrictions from one application can never become global meaning.
func shareableRequirement(r answerkit.Requirement) (answerkit.Requirement, error) {
	r.Scope = answerkit.Scope{}
	if !answerkit.KnownConcept(r.Concept, r.Kind) {
		return r, errors.New("requirement concept is not in the reviewed dictionary")
	}
	if !answerkit.HasRequiredQualifiers(r) {
		return r, errors.New("requirement lacks a qualifier its concept needs, such as a country")
	}
	for k, v := range r.Qualifiers {
		if k == "" || v == "" || len(v) > 120 || emailPattern.MatchString(v) || digitsRun.MatchString(v) {
			return r, errors.New("requirement qualifiers are not shareable")
		}
	}
	return r, nil
}

// A verifier may return structured fields that never appeared in the DOM.
// Only known public units, placeholders and grounded qualifiers may be shared.
func publicParameters(s Shape, r answerkit.Requirement, tokens []string) bool {
	switch r.Unit {
	case "", "days", "weeks", "months", "years", "hours/week", "hours", "percent":
	default:
		return false
	}
	text := normalize(s.Text + " " + s.Help)
	if t := r.Threshold; t != nil {
		if t.Kind != answerkit.Number || t.Validate() != nil || !slices.Contains([]string{"years", "months", "weeks", "days", "hours/week", "percent"}, t.Unit) || !strings.Contains(text, strconv.FormatFloat(*t.Numeric, 'f', -1, 64)) {
			return false
		}
	}
	for k, v := range r.Qualifiers {
		switch k {
		case "country", "skill", "language", "licence", "credential", "issuer", "level", "subject":
			if k == "country" && v == "@job.country" {
				continue
			}
			if normalize(v) == "" || !strings.Contains(text, normalize(v)) || !Shareable(Shape{Kind: answerkit.TextControl, Text: v}, tokens) {
				return false
			}
		case "currency":
			if len(v) != 3 || !strings.Contains(text, strings.ToLower(v)) {
				return false
			}
		case "basis":
			if !slices.Contains([]string{"base", "total"}, v) {
				return false
			}
		case "pay_period":
			if !slices.Contains([]string{"hour", "day", "week", "month", "year"}, v) {
				return false
			}
		case "willing_up_to":
			if Describe(s.Text, s.Help).Requirement.Qualifiers[k] != v {
				return false
			}
		default:
			return false
		}
	}
	return true
}

var ErrNotShareable = errors.New("question meaning is not shareable")

type Store struct{ DB *sql.DB }

// Lookup returns a meaning confirmed by enough distinct users and undisputed.
// Unseen distinguishes a new shape from pending or disputed interpretations.
// A private literal match must never bypass shared review or rejection.
func (s *Store) Unseen(ctx context.Context, shape Shape) bool {
	var seen bool
	err := s.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM question_meanings WHERE signature=?)", Signature(shape)).Scan(&seen)
	return err == nil && !seen
}

func (s *Store) Lookup(ctx context.Context, shape Shape) (Meaning, bool, error) {
	sig := Signature(shape)
	var req, opts string
	var version int
	err := s.DB.QueryRowContext(ctx, `SELECT requirement_json,options_json,version FROM question_meanings WHERE signature=? AND state='verified'`, sig).Scan(&req, &opts, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return Meaning{}, false, nil
	}
	if err != nil {
		return Meaning{}, false, err
	}
	m := Meaning{Signature: sig, Version: version}
	if err := json.Unmarshal([]byte(req), &m.Requirement); err != nil {
		return Meaning{}, false, err
	}
	if err := json.Unmarshal([]byte(opts), &m.Options); err != nil {
		return Meaning{}, false, err
	}
	return m, true, nil
}

// RecordVerified records one user's independently verified interpretation. A
// meaning becomes usable once MinConfirmations distinct users agree. A
// differing interpretation for the same shape marks it disputed: nobody reuses
// it until reviewed, and the existing model path handles the question again.
func (s *Store) RecordVerified(ctx context.Context, user string, shape Shape, req answerkit.Requirement, options []OptionMeaning, privateTokens []string) error {
	if user == "" {
		return errors.New("question sighting requires an owner")
	}
	privateTokens = append(slices.Clone(privateTokens), req.Scope.Employer, req.Scope.Job)
	if !Shareable(shape, privateTokens) || !publicParameters(shape, req, privateTokens) {
		return ErrNotShareable
	}
	req, err := shareableRequirement(req)
	if err != nil {
		return errors.Join(ErrNotShareable, err)
	}
	if shape.Kind == answerkit.ChooseMany {
		// Recompute from the public shape. Never persist a supplied selection.
		derived, ok := ManyOptions(shape, req)
		if !ok {
			return ErrNotShareable
		}
		options = derived
	}
	if shape.Kind == answerkit.ChooseOne {
		derived, ok := DeriveOptionMeanings(req, shape.Options)
		if !ok || len(derived) != len(options) {
			return ErrNotShareable
		}
		// Reject injected option payloads even if their labels look harmless.
		expected := map[string]OptionMeaning{}
		for _, o := range derived {
			o.Label = normalize(o.Label)
			expected[o.Label] = o
		}
		for _, o := range options {
			o.Label = normalize(o.Label)
			if !reflect.DeepEqual(expected[o.Label], o) {
				return ErrNotShareable
			}
			delete(expected, o.Label)
		}
		if len(expected) != 0 {
			return ErrNotShareable
		}
		options = derived
	} else if shape.Kind != answerkit.ChooseMany && (len(options) > 0 || len(shape.Options) > 0) {
		return ErrNotShareable
	}
	norm := Normalize(shape)
	normalized := make([]OptionMeaning, 0, len(options))
	answers := 0
	for _, o := range options {
		label := normalize(o.Label)
		if label == "" || o.Meaning.Validate() != nil || (o.Meaning.Kind == answerkit.Unknown) != o.Decline || o.Decline && !IsDeclineLabel(label) {
			return errors.Join(ErrNotShareable, errors.New("option meaning is incomplete"))
		}
		if !o.Decline {
			answers++
		}
		normalized = append(normalized, OptionMeaning{Label: label, Meaning: o.Meaning, Decline: o.Decline})
	}
	if len(options) > 0 && answers == 0 {
		return errors.Join(ErrNotShareable, errors.New("options offer no answer"))
	}
	sort.Slice(normalized, func(i, j int) bool { return normalized[i].Label < normalized[j].Label })
	shapeJSON, _ := json.Marshal(norm)
	reqJSON, _ := json.Marshal(req)
	optJSON, _ := json.Marshal(normalized)
	sig := Signature(shape)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Write first so this transaction holds the write lock before it reads:
	// concurrent confirmations then serialize instead of failing as busy.
	if _, err = tx.ExecContext(ctx, `INSERT INTO question_meanings(signature,shape_json,requirement_json,options_json) VALUES(?,?,?,?) ON CONFLICT(signature) DO UPDATE SET signature=excluded.signature`, sig, string(shapeJSON), string(reqJSON), string(optJSON)); err != nil {
		return err
	}
	var state, storedReq, storedOpts string
	if err = tx.QueryRowContext(ctx, `SELECT state,requirement_json,options_json FROM question_meanings WHERE signature=?`, sig).Scan(&state, &storedReq, &storedOpts); err != nil {
		return err
	}
	if storedReq == "" {
		// A reset cleared the stored reading: this verified reading becomes
		// the new candidate meaning.
		if _, err = tx.ExecContext(ctx, `UPDATE question_meanings SET shape_json=?,requirement_json=?,options_json=? WHERE signature=?`, string(shapeJSON), string(reqJSON), string(optJSON), sig); err != nil {
			return err
		}
		storedReq, storedOpts = string(reqJSON), string(optJSON)
	}
	agrees := storedReq == string(reqJSON) && storedOpts == string(optJSON)
	switch {
	case state == StateRetired || state == StateDisputed:
		// Retired and disputed meanings change only through an admin reset.
	case !agrees:
		if err = setStateTx(ctx, tx, sig, user, StateDisputed, "A verified reading of this question differs from the stored meaning"); err != nil {
			return err
		}
	default:
		// Count this user's agreement once, however often they confirm it.
		if _, err = tx.ExecContext(ctx, `INSERT INTO question_meaning_confirmations(user_id,signature) VALUES(?,?) ON CONFLICT(user_id,signature) DO NOTHING`, user, sig); err != nil {
			return err
		}
		var confirmations int
		if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM question_meaning_confirmations WHERE signature=?`, sig).Scan(&confirmations); err != nil {
			return err
		}
		var admin bool
		if err = tx.QueryRowContext(ctx, `SELECT is_admin FROM users WHERE id=?`, user).Scan(&admin); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		switch {
		case state != StateCandidate:
		case confirmations >= MinConfirmations:
			if err = setStateTx(ctx, tx, sig, "", StateVerified, "Confirmed by independently verified readings from distinct users"); err != nil {
				return err
			}
		case admin:
			// An admin is an authority: their own independently verified
			// reading is enough. Other accounts still need MinConfirmations.
			if err = setStateTx(ctx, tx, sig, user, StateVerified, "Confirmed by an admin's independently verified reading"); err != nil {
				return err
			}
		}
	}
	if err := sightingTx(ctx, tx, user, sig); err != nil {
		return err
	}
	return tx.Commit()
}

// Meaning states. Only verified meanings answer questions.
const (
	StateCandidate = "candidate"
	StateVerified  = "verified"
	StateDisputed  = "disputed"
	StateRetired   = "retired"
)

// setStateTx changes a meaning's state and records why. user is the actor,
// empty for automatic changes.
func setStateTx(ctx context.Context, tx *sql.Tx, sig, user, state, reason string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE question_meanings SET state=?,state_reason=?,updated_at=CURRENT_TIMESTAMP WHERE signature=?`, state, reason, sig); err != nil {
		return err
	}
	return eventTx(ctx, tx, sig, user, state, reason)
}

func eventTx(ctx context.Context, tx *sql.Tx, sig, user, kind, reason string) error {
	var actor any
	if user != "" {
		actor = user
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO question_meaning_events(signature,user_id,kind,reason) VALUES(?,?,?,?)`, sig, actor, kind, reason)
	return err
}

// MinConfirmations is how many distinct users' independently verified
// readings must agree before a meaning answers anyone's questions. One
// admin's verified reading, or an admin's approval, is also enough.
const MinConfirmations = 2

// RecordSighting counts an owned encounter with an already catalogued shape.
// Shapes not in the catalog are ignored; their wording is never stored here.
func (s *Store) RecordSighting(ctx context.Context, user string, shape Shape) error {
	if user == "" {
		return errors.New("question sighting requires an owner")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := sightingTx(ctx, tx, user, Signature(shape)); err != nil {
		return err
	}
	return tx.Commit()
}

func sightingTx(ctx context.Context, tx *sql.Tx, user, sig string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO question_meaning_sightings(user_id,signature) SELECT ?,signature FROM question_meanings WHERE signature=?
 ON CONFLICT(user_id,signature) DO UPDATE SET seen_count=seen_count+1,last_seen_at=CURRENT_TIMESTAMP`, user, sig)
	return err
}

// Seen returns how often this owner has encountered the shape.
func (s *Store) Seen(ctx context.Context, user string, shape Shape) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT seen_count FROM question_meaning_sightings WHERE user_id=? AND signature=?`, user, Signature(shape)).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

// Bind applies the current application's context to a catalogued requirement.
// Qualifier values of the form "@job.country" resolve from context; an
// unresolved placeholder fails closed rather than matching any value.
func Bind(m Meaning, scope answerkit.Scope, context map[string]string) (answerkit.Requirement, bool) {
	req := m.Requirement
	req.Scope = scope
	if len(req.Qualifiers) > 0 {
		bound := make(map[string]string, len(req.Qualifiers))
		for k, v := range req.Qualifiers {
			if strings.HasPrefix(v, "@") {
				resolved := strings.TrimSpace(context[strings.TrimPrefix(v, "@")])
				if resolved == "" {
					return answerkit.Requirement{}, false
				}
				v = resolved
			}
			bound[k] = v
		}
		req.Qualifiers = bound
	}
	return req, true
}

// Options attaches catalogued option meanings to the CURRENT labels. Any
// current label without a catalogued meaning makes the control incomplete.
func Options(m Meaning, current []answerkit.Option) ([]answerkit.Option, bool) {
	byLabel := make(map[string]OptionMeaning, len(m.Options))
	for _, o := range m.Options {
		if _, exists := byLabel[normalize(o.Label)]; exists {
			return nil, false
		}
		byLabel[normalize(o.Label)] = o
	}
	// Pay bands are read again from the current labels, so a band stored
	// before a reading rule was tightened (such as "€100.000" taken as 100)
	// never answers.
	if m.Requirement.Concept == "salary" {
		labels := make([]string, len(current))
		for i, o := range current {
			labels[i] = o.Label
		}
		if _, ok := DeriveOptionMeanings(m.Requirement, labels); !ok {
			return nil, false
		}
	}
	out := make([]answerkit.Option, len(current))
	seen := map[string]bool{}
	for i, o := range current {
		label := normalize(o.Label)
		if label == "" || seen[label] {
			return nil, false
		}
		seen[label] = true
		meaning, ok := byLabel[label]
		if !ok {
			return nil, false
		}
		o.Meaning, o.Decline = meaning.Meaning, meaning.Decline
		out[i] = o
	}
	return out, true
}
