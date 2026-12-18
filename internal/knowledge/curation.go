package knowledge

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/questions"
)

type TrainingCounts struct {
	Eligible    int `json:"eligible"`
	Quarantined int `json:"quarantined"`
	Rejected    int `json:"rejected"`
}

type SyntheticExample struct {
	Shape    questions.Shape           `json:"shape"`
	Language string                    `json:"language"`
	Version  int                       `json:"catalog_version"`
	Semantic questions.Semantic        `json:"semantic"`
	Options  []questions.OptionMeaning `json:"options,omitempty"`
	Verifier string                    `json:"verifier"`
	Fact     answerkit.Value           `json:"synthetic_fact"`
	Answer   string                    `json:"synthetic_answer,omitempty"`
	Choices  []string                  `json:"synthetic_choices,omitempty"`
}

type TrainingDataset struct {
	// Private source IDs distinguish identical public records after a deletion
	// and replacement. Never serialized or returned by the metrics handler.
	lineage    []string
	Counts     TrainingCounts              `json:"counts"`
	Synthetic  []SyntheticExample          `json:"synthetic,omitempty"`
	Authorized []questions.TrainingEventV1 `json:"authorized,omitempty"`
}

// LineageDigest summarizes the private deletion references without exposing
// those references to an export manifest.
func (d TrainingDataset) LineageDigest() string {
	refs := append([]string(nil), d.lineage...)
	sort.Strings(refs)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(refs, "\n"))))
}

func (d TrainingDataset) LineageCount() int { return len(d.lineage) }

// Reconstruct from the closed English grammar and fixture values. Never
// serialize the database's requirement, option payloads or control IDs.
func synthetic(sig, shapeJSON, reqJSON, optionsJSON string, version int) (SyntheticExample, bool) {
	var shape questions.Shape
	var stored answerkit.Requirement
	var options []questions.OptionMeaning
	var empty SyntheticExample
	if version != 1 || json.Unmarshal([]byte(shapeJSON), &shape) != nil || json.Unmarshal([]byte(reqJSON), &stored) != nil || json.Unmarshal([]byte(optionsJSON), &options) != nil {
		return empty, false
	}
	shape = questions.Normalize(shape)
	if questions.Signature(shape) != sig || !questions.Shareable(shape, nil) {
		return empty, false
	}
	switch shape.Help {
	case "", "select one", "select all that apply", "whole months":
	default:
		return empty, false
	}
	sem := questions.Describe(shape.Text, "")
	req := sem.Requirement
	if sem.Key() == "" || !reflect.DeepEqual(stored, req) || shape.Help == "whole months" && req.Unit != "months" {
		return empty, false
	}
	var value answerkit.Value
	switch req.Concept {
	case "notice":
		unit := req.Unit
		if unit == "" {
			unit = "months"
		}
		value = answerkit.Value{Kind: answerkit.Number, Numeric: newFloat(3), Unit: unit}
	case "working_hours":
		value = answerkit.Value{Kind: answerkit.Number, Numeric: newFloat(40), Unit: req.Unit}
	case "start_date":
		value = answerkit.Value{Kind: answerkit.Date, String: "2030-01-01"}
	case "relocation.willing", "travel":
		yes := true
		value = answerkit.Value{Kind: answerkit.Boolean, Bool: &yes}
	case "work_arrangement":
		value = answerkit.Value{Kind: answerkit.Set, Items: []string{"hybrid"}}
	default:
		return empty, false
	}
	var derived []questions.OptionMeaning
	var ok bool
	switch shape.Kind {
	case answerkit.ChooseMany:
		derived, ok = questions.ManyOptions(shape, req)
	case answerkit.ChooseOne:
		derived, ok = questions.DeriveOptionMeanings(req, shape.Options)
	case answerkit.NumberControl, answerkit.DateControl, answerkit.TextControl, answerkit.TextareaControl:
		ok = len(shape.Options) == 0
	default:
		return empty, false
	}
	if !ok || len(options) != len(derived) {
		return empty, false
	}
	sort.Slice(derived, func(i, j int) bool { return derived[i].Label < derived[j].Label })
	control := answerkit.ControlSpec{Kind: shape.Kind, Unit: req.Unit}
	fact := answerkit.Fact{Owner: "fixture", ID: "fixture", Kind: "fact", Authority: "supplied", Status: "current", Concept: req.Concept, Qualifiers: req.Qualifiers, Value: value, Evidence: []answerkit.Evidence{{Source: "profile", Path: "/synthetic", Revision: "v1"}}}
	for i, o := range derived {
		if !reflect.DeepEqual(o, options[i]) {
			return empty, false
		}
		control.Options = append(control.Options, answerkit.Option{ID: o.Label, Label: o.Label, Meaning: o.Meaning, Decline: o.Decline})
		if req.Concept == "work_arrangement" {
			fact.OptionDomain = append(fact.OptionDomain, o.Meaning.String)
		}
	}
	result := answerkit.Render("fixture", fact, req, control, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	if result.Outcome != answerkit.Supported {
		return empty, false
	}
	return SyntheticExample{Shape: shape, Language: "en", Version: version, Semantic: sem, Options: derived, Verifier: "verified", Fact: value, Answer: result.Text, Choices: result.Selected}, true
}

func newFloat(n float64) *float64 { return &n }

// ExportTraining builds a fresh, privileged snapshot. There is no persistent
// export or HTTP download. Never reuse a snapshot for a subsequent run.
func ExportTraining(ctx context.Context, db *sql.DB, actor string) (TrainingDataset, error) {
	if actor == "" {
		return TrainingDataset{}, errors.New("admin required")
	}
	return curate(ctx, db, actor, "1900-01-01")
}

func CountTraining(ctx context.Context, db *sql.DB, since string) (TrainingCounts, error) {
	data, err := curate(ctx, db, "", since)
	return data.Counts, err
}

func curate(ctx context.Context, db *sql.DB, actor, since string) (TrainingDataset, error) {
	var empty, out TrainingDataset
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return empty, err
	}
	defer func() { _ = tx.Rollback() }()
	if actor != "" {
		var admin bool
		if tx.QueryRowContext(ctx, "SELECT is_admin FROM users WHERE id=?", actor).Scan(&admin) != nil || !admin {
			return empty, errors.New("admin required")
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT signature,shape_json,requirement_json,options_json,version,state,
 (SELECT COUNT(*) FROM question_meaning_confirmations c WHERE c.signature=m.signature)>=?,
 EXISTS(SELECT 1 FROM question_meaning_rejections r WHERE r.signature=m.signature)
 FROM question_meanings m WHERE updated_at>=? ORDER BY signature`, questions.MinConfirmations, since)
	if err != nil {
		return empty, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var sig, shape, req, opts, state string
		var version int
		var supported, rejected bool
		if err = rows.Scan(&sig, &shape, &req, &opts, &version, &state, &supported, &rejected); err != nil {
			return empty, err
		}
		switch {
		case rejected || state != questions.StateVerified && state != questions.StateCandidate:
			out.Counts.Rejected++
		case state == questions.StateCandidate || !supported:
			out.Counts.Quarantined++
		default:
			example, ok := synthetic(sig, shape, req, opts, version)
			if !ok {
				out.Counts.Rejected++
				continue
			}
			out.Counts.Eligible++
			if actor != "" {
				out.lineage = append(out.lineage, sig)
				out.Synthetic = append(out.Synthetic, example)
			}
		}
	}
	if err = rows.Err(); err != nil {
		return empty, err
	}
	events, err := tx.QueryContext(ctx, `SELECT e.id,e.metadata,
 EXISTS(SELECT 1 FROM confirmed_application_answers a JOIN application_answer_reviews r ON r.id=a.review_id AND r.user_id=a.user_id
 WHERE a.user_id=e.user_id AND a.id=e.confirmation_id AND a.revision=e.confirmation_revision AND a.status='active'
 AND r.lifecycle='resolved' AND r.revision=e.review_revision AND json_extract(a.meaning_json,'$.kind')='fact'),
 g.event_id IS NOT NULL OR c.withdrawn_at IS NOT NULL OR c.rejected_at IS NOT NULL,
 EXISTS(SELECT 1 FROM users u WHERE u.id=g.reviewer_id AND u.id<>e.user_id AND u.is_admin=1
 AND g.purpose='qa_metadata_v1' AND g.withdrawn_at IS NULL
 AND (c.event_id IS NULL OR (c.receipt_digest=g.receipt_digest AND c.withdrawn_at IS NULL AND c.rejected_at IS NULL AND c.consented_at BETWEEN e.created_at AND g.reviewed_at))
 AND datetime(g.reviewed_at) BETWEEN e.created_at AND CURRENT_TIMESTAMP
 AND datetime(g.expires_at)>CURRENT_TIMESTAMP AND datetime(g.expires_at)<=datetime(e.created_at,'+30 days'))
 FROM question_training_events e LEFT JOIN question_training_grants g ON g.event_id=e.id
 LEFT JOIN question_training_consents c ON c.event_id=e.id
 WHERE e.created_at>=? AND e.created_at>datetime('now','-30 days') ORDER BY e.id`, since)
	if err != nil {
		return empty, err
	}
	defer func() { _ = events.Close() }()
	for events.Next() {
		var id, raw string
		var active, decided, approved bool
		if err = events.Scan(&id, &raw, &active, &decided, &approved); err != nil {
			return empty, err
		}
		var event questions.TrainingEventV1
		switch {
		case !active || json.Unmarshal([]byte(raw), &event) != nil || !event.Reviewable() || decided && !approved:
			out.Counts.Rejected++
		case !approved:
			out.Counts.Quarantined++
		default:
			event.Eligibility = "authorized"
			event.Verifier = "approved"
			out.Counts.Eligible++
			if actor != "" {
				out.lineage = append(out.lineage, id)
				out.Authorized = append(out.Authorized, event)
			}
		}
	}
	if err = events.Err(); err != nil {
		return empty, err
	}
	if err = tx.Commit(); err != nil {
		return empty, err
	}
	return out, nil
}

// Current rechecks both private lineage and public content before use.
// An unavailable ledger or lost admin role invalidates the entire snapshot.
func (d TrainingDataset) Current(ctx context.Context, db *sql.DB, actor string) bool {
	latest, err := ExportTraining(ctx, db, actor)
	return err == nil && reflect.DeepEqual(d, latest)
}
