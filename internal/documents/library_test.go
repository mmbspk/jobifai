package documents_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/documents"
)

func TestLibrary_PagesSearchAndOwnership(t *testing.T) {
	t.Parallel()
	svc, db, user := newTestService(t, &countingRenderer{})
	ctx := context.Background()
	for i := 0; i < 26; i++ {
		_, err := svc.Store.CreateDocument(ctx, user, documents.KindResume, fmt.Sprintf("Document %02d", i), documents.JobContext{JobTitle: "Product Manager", Company: "Acme"})
		require.NoError(t, err)
	}
	_, err := svc.Store.CreateDocument(ctx, "other-user", documents.KindResume, "Private Acme")
	require.NoError(t, err)
	page, err := svc.Page(ctx, user, documents.LibraryQuery{Limit: 5})
	require.NoError(t, err)
	require.Equal(t, 26, page.Total)
	require.Len(t, page.Documents, 5)
	seen := map[string]bool{}
	for _, count := range []int{5, 10, 10, 1} {
		require.Len(t, page.Documents, count)
		for _, doc := range page.Documents {
			require.False(t, seen[doc.ID], "stable ordering must not duplicate rows with the same timestamp")
			seen[doc.ID] = true
			require.Equal(t, "Acme", doc.Company)
		}
		if page.NextCursor != "" {
			page, err = svc.Page(ctx, user, documents.LibraryQuery{Limit: 10, Cursor: page.NextCursor})
			require.NoError(t, err)
		}
	}
	require.Empty(t, page.NextCursor)
	require.Len(t, seen, 26)
	// Search is applied across the owned library before paging, including legacy titles.
	_, err = db.Exec("UPDATE user_documents SET title='Legacy Co — Accountant',job_title='',company='' WHERE id=?", page.Documents[0].ID)
	require.NoError(t, err)
	for _, search := range []string{"MANAGER acme", "Legacy Accountant", "Private", "%", "_"} {
		result, err := svc.Page(ctx, user, documents.LibraryQuery{Limit: 5, Search: search})
		require.NoError(t, err)
		want := 0
		if search == "MANAGER acme" {
			want = 25
		}
		if search == "Legacy Accountant" {
			want = 1
		}
		require.Equal(t, want, result.MatchingTotal)
		require.Equal(t, 26, result.Total)
	}
	first, err := svc.Page(ctx, user, documents.LibraryQuery{Limit: 5})
	require.NoError(t, err)
	for _, q := range []documents.LibraryQuery{{Limit: 0}, {Limit: 51}, {Limit: 5, Cursor: "bad"}, {Limit: 5, Cursor: first.NextCursor, Search: "Acme"}} {
		_, err := svc.Page(ctx, user, q)
		require.ErrorIs(t, err, documents.ErrInvalidLibraryQuery)
	}
	_, err = svc.Page(ctx, "other-user", documents.LibraryQuery{Limit: 5, Cursor: first.NextCursor})
	require.ErrorIs(t, err, documents.ErrInvalidLibraryQuery)
	doc, err := svc.Store.Document(ctx, user, page.Documents[0].ID)
	require.NoError(t, err)
	require.Equal(t, "Legacy Co — Accountant", doc.Title)
	_, err = svc.Store.Document(ctx, "other-user", doc.ID)
	require.ErrorIs(t, err, documents.ErrNotFound)
	_, err = db.Exec("UPDATE user_documents SET deleted_at=CURRENT_TIMESTAMP WHERE id=?", doc.ID)
	require.NoError(t, err)
	_, err = svc.Store.Document(ctx, user, doc.ID)
	require.ErrorIs(t, err, documents.ErrNotFound)
}

func TestLibrary_SavedVersionContextAndDefaults(t *testing.T) {
	t.Parallel()
	svc, _, user := newTestService(t, &countingRenderer{})
	ctx := context.Background()
	version, err := svc.CreateResumeFromProfile(ctx, user, "My resume", documents.RenderContext{JobContext: documents.JobContext{JobTitle: " Engineer ", Company: " Acme ", JobURL: "https://example.test/job"}})
	require.NoError(t, err)
	require.NoError(t, svc.SetDefault(ctx, user, documents.KindResume, version))
	page, err := svc.Page(ctx, user, documents.LibraryQuery{Limit: 5, Search: "engineer"})
	require.NoError(t, err)
	require.Len(t, page.Documents, 1)
	require.Equal(t, "Engineer", page.Documents[0].JobTitle)
	require.Equal(t, "Acme", page.Documents[0].Company)
	require.Equal(t, "https://example.test/job", page.Documents[0].JobURL)
	require.Equal(t, version, page.Documents[0].Versions[0].ID)
	require.Equal(t, version, page.Defaults.ResumeVersionID)
	_, err = svc.Store.CreateDocument(ctx, user, documents.KindResume, "Bad", documents.JobContext{JobURL: "javascript:alert(1)"})
	require.ErrorIs(t, err, documents.ErrInvalidDocumentInput)
}
