package facts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/user/jobifai/internal/domain"
)

type origin struct {
	Revision string
	Source   string
}
type origins map[string]origin

func profileOrigins(user string, p *domain.ResumeProfile, source string) (origins, error) {
	projection, err := Build(user, *p, domain.WorkPreferences{}, nil, time.Now())
	if err != nil {
		return nil, err
	}
	out := origins{}
	for _, f := range projection.Facts {
		for _, e := range f.Evidence {
			if e.Source == "profile" {
				out[e.Path] = origin{e.Revision, source}
				if e.RecordPath != "" {
					out[e.RecordPath] = origin{e.Revision, source}
				}
			}
		}
	}
	return out, nil
}

func readOrigins(ctx context.Context, tx *sql.Tx, user, id string) (origins, error) {
	var raw string
	err := tx.QueryRowContext(ctx, "SELECT origins_json FROM profile_origins WHERE user_id=? AND import_id=?", user, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out origins
	err = json.Unmarshal([]byte(raw), &out)
	return out, err
}

func writeOrigins(ctx context.Context, tx *sql.Tx, user, id string, o origins) error {
	raw, err := json.Marshal(o)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO profile_origins(user_id,import_id,origins_json) VALUES(?,?,?)", user, id, string(raw))
	return err
}

// CaptureOrigins stores hashes for a server-issued draft, never raw profile text.
func CaptureOrigins(ctx context.Context, tx *sql.Tx, user, id, source string, p *domain.ResumeProfile) error {
	o, err := profileOrigins(user, p, source)
	if err != nil {
		return err
	}
	if err = writeOrigins(ctx, tx, user, id, o); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM profile_origins WHERE user_id=? AND import_id<>'' AND rowid NOT IN (SELECT rowid FROM profile_origins WHERE user_id=? AND import_id<>'' ORDER BY rowid DESC LIMIT 10)`, user, user)
	return err
}

// SaveOrigins preserves matching imports across unrelated edits. A changed
// value loses its origin even if a later manual edit restores the old value.
func SaveOrigins(ctx context.Context, tx *sql.Tx, user, id string, p *domain.ResumeProfile) (bool, error) {
	saved, err := readOrigins(ctx, tx, user, "")
	if err != nil {
		return false, err
	}
	var draft origins
	if id != "" {
		draft, err = readOrigins(ctx, tx, user, id)
		if err != nil {
			return false, err
		}
	}
	if len(saved)+len(draft) == 0 {
		return draft != nil, nil
	}
	current, err := profileOrigins(user, p, "candidate")
	if err != nil {
		return false, err
	}
	for path, v := range current {
		if old := saved[path]; old.Revision == v.Revision {
			current[path] = old
		}
		if imported := draft[path]; imported.Revision == v.Revision {
			current[path] = imported
		}
	}
	if err = writeOrigins(ctx, tx, user, "", current); err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, "UPDATE candidate_fact_projections SET dirty=1 WHERE user_id=?", user)
	return draft != nil, err
}

func (p *Projection) applyOrigins(o origins) {
	for i := range p.Facts {
		for j := range p.Facts[i].Evidence {
			e := &p.Facts[i].Evidence[j]
			if e.Source != "profile" {
				continue
			}
			e.Origin = "candidate"
			v, ok := o[e.RecordPath]
			if !ok {
				v, ok = o[e.Path]
			}
			if ok && v.Revision == e.Revision {
				e.Origin = v.Source
			}
		}
	}
}
