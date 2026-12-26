package documents_test

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	appdb "github.com/user/jobifai/internal/db"
	"github.com/user/jobifai/internal/documents"
)

func TestOriginalVerificationReuseStillChecksOwnerAndBytes(t *testing.T) {
	ctx := context.Background()
	svc, quota, meter, db, owner := newRealIntegrationService(t)
	svc.ServerWork = meter
	before, err := quota.RowForUser(owner)
	require.NoError(t, err)
	for _, raw := range [][]byte{validPDF("First"), validPDF("Second"), []byte("%PDF-unreadable")} {
		id, err := svc.StoreOriginalUpload(ctx, owner, "cv.pdf", "application/pdf", bytes.NewReader(raw))
		require.NoError(t, err)
		for range 2 {
			got, err := svc.UploadPayloadForVersion(ctx, owner, id)
			if bytes.Equal(raw, []byte("%PDF-unreadable")) {
				require.Error(t, err)
				require.Empty(t, got.Data)
			} else {
				require.NoError(t, err)
				require.Equal(t, raw, got.Data)
			}
		}
		_, err = svc.UploadPayloadForVersion(ctx, "other", id)
		require.Error(t, err)
	}
	for _, category := range []string{"pdf_verification", "pdf_verification_cache_hit"} {
		var events, failed int
		require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*),SUM(success=0) FROM resource_usage_events WHERE user_id=? AND work_category=? AND pricing_status='unpriced'`, owner, category).Scan(&events, &failed))
		require.Equal(t, 3, events)
		require.Equal(t, 1, failed)
	}
	after, err := quota.RowForUser(owner)
	require.NoError(t, err)
	require.Equal(t, before.TrialRemainingCredits, after.TrialRemainingCredits)
}

func TestVerifyOriginalBeforeUpload(t *testing.T) {
	ctx := context.Background()
	svc, _, owner := newTestService(t, &countingRenderer{})
	doc, err := documents.BuildDOCX([]string{"Resume"}, nil)
	require.NoError(t, err)
	for _, tc := range []struct {
		name, media string
		data        []byte
		ok          bool
	}{
		{"valid.pdf", "application/pdf", validPDF("Resume"), true},
		{"valid.docx", "application/octet-stream", doc, true},
		{"invalid.pdf", "application/pdf", []byte("%PDF-broken"), false},
		{"fake.docx", "application/octet-stream", validPDF("Resume"), false},
		{"wrong.pdf", "application/msword", validPDF("Resume"), false},
	} {
		id, err := svc.StoreOriginalUpload(ctx, owner, tc.name, tc.media, bytes.NewReader(tc.data))
		require.NoError(t, err)
		payload, err := svc.UploadPayloadForVersion(ctx, owner, id)
		if tc.ok {
			require.NoError(t, err)
			require.Equal(t, tc.data, payload.Data)
		} else {
			require.Error(t, err)
			require.Empty(t, payload.Data)
		}
	}
}

func TestService_StoreOriginalUpload_ReferenceIntegrity(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc, db, userID := newTestService(t, &countingRenderer{})

	versionID, err := svc.StoreOriginalUpload(ctx, userID, "resume.pdf", "application/pdf", bytes.NewReader([]byte("raw-bytes")))
	require.NoError(t, err)

	detail, err := svc.GetVersion(ctx, userID, versionID)
	require.NoError(t, err)
	var ref documents.OriginalFileRef
	require.NoError(t, json.Unmarshal([]byte(detail.ContentJSON), &ref))
	require.NotEmpty(t, ref.OriginalFileID)

	var rowID string
	err = db.QueryRow(`SELECT id FROM document_original_files WHERE content_version_id = ?`, versionID).Scan(&rowID)
	require.NoError(t, err)
	require.Equal(t, ref.OriginalFileID, rowID)
}

func TestStore_InsertOriginalFile_UsesProvidedID(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := appdb.Open(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	store := documents.NewStore(db)
	userID := "u1"
	docID, err := store.CreateDocument(ctx, userID, documents.KindOriginalUpload, "f")
	require.NoError(t, err)
	vID, _, err := store.InsertVersion(ctx, documents.InsertVersionParams{
		DocumentID: docID, UserID: userID, Source: documents.SourceOriginalUpload,
		ContentKind: documents.ContentOriginalFileRef, ContentJSON: `{}`,
	})
	require.NoError(t, err)
	const want = "orig-fixed-id"
	require.NoError(t, store.InsertOriginalFile(ctx, userID, want, docID, vID, "f.pdf", "application/pdf", "k", "sha", 1))
	var got string
	require.NoError(t, db.QueryRow(`SELECT id FROM document_original_files WHERE id = ?`, want).Scan(&got))
	require.Equal(t, want, got)
}
