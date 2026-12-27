package documents

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	appdb "github.com/user/jobifai/internal/db"
)

type fallbackRenderBiller struct {
	legacyCalls     int
	attributedCalls int
}

func (b *fallbackRenderBiller) BeforeRender(context.Context, string) error {
	return nil
}

func (b *fallbackRenderBiller) RecordRender(context.Context, string, string) error {
	b.legacyCalls++
	return nil
}

func (b *fallbackRenderBiller) RecordRenderWithJob(context.Context, string, string, string) error {
	b.attributedCalls++
	return nil
}

func TestRecordRender_FallsBackWhenAttributionLookupFails(t *testing.T) {
	db, err := appdb.Open(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	biller := &fallbackRenderBiller{}
	svc := &Service{Store: NewStore(db), Biller: biller}
	require.NoError(t, svc.recordRender(context.Background(), "user-a", "missing-version"))
	require.Equal(t, 1, biller.legacyCalls)
	require.Zero(t, biller.attributedCalls)
}
