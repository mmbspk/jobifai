package documents

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"
)

var ErrInvalidLibraryQuery = errors.New("invalid document library query")
var ErrInvalidDocumentInput = errors.New("invalid document details")

func (j JobContext) canonical() JobContext {
	return JobContext{JobTitle: strings.TrimSpace(j.JobTitle), Company: strings.TrimSpace(j.Company), JobID: strings.TrimSpace(j.JobID), JobURL: strings.TrimSpace(j.JobURL)}
}
func (j JobContext) Validate() error {
	if utf8.RuneCountInString(j.JobTitle) > 200 || utf8.RuneCountInString(j.Company) > 200 || len(j.JobID) > 200 || len(j.JobURL) > 2048 {
		return fmt.Errorf("%w: job details are too long", ErrInvalidDocumentInput)
	}
	if j.JobURL != "" {
		u, err := url.Parse(j.JobURL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return fmt.Errorf("%w: use an http or https job URL", ErrInvalidDocumentInput)
		}
	}
	return nil
}

type LibraryQuery struct {
	Limit          int
	Cursor, Search string
}
type libraryCursor struct{ User, Search, UpdatedAt, ID string }

const documentColumns = "id,kind,title,created_at,updated_at,job_title,company,job_id,job_url"

type documentScanner interface{ Scan(...any) error }

func scanDocument(row documentScanner) (Document, error) {
	var d Document
	err := row.Scan(&d.ID, &d.Kind, &d.Title, &d.CreatedAt, &d.UpdatedAt, &d.JobTitle, &d.Company, &d.JobID, &d.JobURL)
	return d, err
}

func (s *Store) Document(ctx context.Context, userID, id string) (Document, error) {
	d, err := scanDocument(s.db.QueryRowContext(ctx, "SELECT "+documentColumns+" FROM user_documents WHERE id=? AND user_id=? AND deleted_at IS NULL", id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	if err != nil {
		return d, err
	}
	d.Versions, err = s.listVersions(ctx, id, userID)
	return d, err
}

func (s *Store) Page(ctx context.Context, userID string, q LibraryQuery) (DocumentPage, error) {
	out := DocumentPage{ListResponse: ListResponse{Documents: []Document{}}}
	q.Search = strings.Join(strings.Fields(strings.ToLower(q.Search)), " ")
	if q.Limit < 1 || q.Limit > 50 || utf8.RuneCountInString(q.Search) > 200 {
		return out, ErrInvalidLibraryQuery
	}
	condition := "user_id=? AND deleted_at IS NULL"
	args := []any{userID}
	escape := strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)
	for _, term := range strings.Fields(q.Search) {
		condition += ` AND LOWER(title || ' ' || job_title || ' ' || company) LIKE ? ESCAPE '\'`
		args = append(args, "%"+escape.Replace(term)+"%")
	}
	pageCondition := condition
	pageArgs := append([]any(nil), args...)
	if q.Cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(q.Cursor)
		var c libraryCursor
		if err != nil || len(raw) > 1000 || json.Unmarshal(raw, &c) != nil || c.User != userID || c.Search != q.Search || c.UpdatedAt == "" || c.ID == "" {
			return out, ErrInvalidLibraryQuery
		}
		pageCondition += " AND (updated_at<? OR (updated_at=? AND id<?))"
		pageArgs = append(pageArgs, c.UpdatedAt, c.UpdatedAt, c.ID)
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM user_documents WHERE user_id=? AND deleted_at IS NULL", userID).Scan(&out.Total); err != nil {
		return out, err
	}
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM user_documents WHERE "+condition, args...).Scan(&out.MatchingTotal); err != nil {
		return out, err
	}
	pageArgs = append(pageArgs, q.Limit+1)
	rows, err := tx.QueryContext(ctx, "SELECT "+documentColumns+" FROM user_documents WHERE "+pageCondition+" ORDER BY updated_at DESC,id DESC LIMIT ?", pageArgs...)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		d, err := scanDocument(rows)
		if err != nil {
			_ = rows.Close()
			return out, err
		}
		out.Documents = append(out.Documents, d)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return out, err
	}
	if len(out.Documents) > q.Limit {
		out.Documents = out.Documents[:q.Limit]
		last := out.Documents[q.Limit-1]
		raw, _ := json.Marshal(libraryCursor{userID, q.Search, last.UpdatedAt, last.ID})
		out.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
	}
	for i := range out.Documents {
		out.Documents[i].Versions, err = listVersionsFrom(ctx, out.Documents[i].ID, userID, tx)
		if err != nil {
			return out, err
		}
	}
	_ = tx.QueryRowContext(ctx, "SELECT content_version_id FROM user_document_defaults WHERE user_id=? AND kind=?", userID, KindResume).Scan(&out.Defaults.ResumeVersionID)
	_ = tx.QueryRowContext(ctx, "SELECT content_version_id FROM user_document_defaults WHERE user_id=? AND kind=?", userID, KindCoverLetter).Scan(&out.Defaults.CoverLetterVersionID)
	return out, nil
}

func (s *Service) Page(ctx context.Context, userID string, q LibraryQuery) (DocumentPage, error) {
	out, err := s.Store.Page(ctx, userID, q)
	if err != nil {
		return out, err
	}
	if s.DefaultsMeta != nil {
		meta, err := s.DefaultsMeta(userID)
		if err != nil {
			return out, err
		}
		out.Defaults = MergeDefaultsMeta(out.Defaults, CoalesceDefaultsMeta(meta))
	}
	if out.Defaults.ResumeVersionID == "" {
		out.Defaults.ResumeOutdated = false
	}
	if out.Defaults.CoverLetterVersionID == "" {
		out.Defaults.CoverOutdated = false
	}
	if !out.Defaults.ResumeOutdated && !out.Defaults.CoverOutdated {
		out.Defaults.OutdatedReason = ""
	}
	return out, nil
}
