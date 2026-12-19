package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	appdb "github.com/user/jobifai/internal/db"
	"github.com/user/jobifai/internal/eval/questiontraining"
)

func TestExperimentCommandWritesReproducibleRestrictedArtifacts(t *testing.T) {
	firstDir := filepath.Join(t.TempDir(), "first")
	secondDir := filepath.Join(t.TempDir(), "second")
	require.NoError(t, run([]string{"experiment", "--seed", "42", "--out", firstDir}))
	require.NoError(t, run([]string{"experiment", "--seed", "42", "--out", secondDir}))
	dirInfo, err := os.Stat(firstDir)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o700), dirInfo.Mode().Perm())

	read := func(dir, name string) []byte {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		require.NoError(t, err)
		info, err := os.Stat(filepath.Join(dir, name))
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
		return raw
	}
	cases := read(firstDir, "cases.jsonl")
	model := read(firstDir, "model.json")
	manifestRaw := read(firstDir, "manifest.json")
	reportRaw := read(firstDir, "report.json")
	var manifest experimentManifest
	require.NoError(t, json.Unmarshal(manifestRaw, &manifest))
	require.Equal(t, "synthetic-question-training-smoke-v2", manifest.DatasetVersion)
	require.Equal(t, questiontraining.SplitPolicy, manifest.SplitPolicy)
	require.Equal(t, fileChecksum(cases), manifest.DatasetSHA256)
	require.Equal(t, fileChecksum(model), manifest.ModelSHA256)
	var report questiontraining.ExperimentReport
	require.NoError(t, json.Unmarshal(reportRaw, &report))
	require.Equal(t, 3, report.SchemaVersion)
	require.NotEmpty(t, report.PredictionPolicy)
	require.Contains(t, manifest.ProvenanceVersions, report.PredictionPolicy)
	require.Len(t, report.LegacyModel, 8)
	require.Len(t, report.ValidationLegacyModel, 8)
	var reportShape map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(reportRaw, &reportShape))
	var safetyShape map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(reportShape["safety"], &safetyShape))
	require.Contains(t, safetyShape, "cross_user_isolation_verified")
	require.NotContains(t, safetyShape, "cross_user_reuse")
	require.Positive(t, report.HeldOutCases)
	require.Len(t, report.TrainedModel, 8)
	require.False(t, report.Safety.DataLeakage)
	require.False(t, report.Safety.CrossSplitLeakage)
	require.True(t, report.Safety.CrossUserIsolationVerified)
	require.Positive(t, report.ValidationLegacyModel[questiontraining.TaskPermission].UnsafeConsent)
	require.False(t, report.Safety.UnsafeConsent)
	require.False(t, report.Promotion.Eligible)
	require.Equal(t, cases, read(secondDir, "cases.jsonl"))
	require.Equal(t, model, read(secondDir, "model.json"))
}

func TestExportCommandRequiresAnAdminAndWritesManifest(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "training.db")
	database, err := appdb.Open(dbPath)
	require.NoError(t, err)
	_, err = database.Exec(`INSERT INTO users(id,email,password_hash,is_admin) VALUES('candidate','candidate@fixture.test','fixture',0)`)
	require.NoError(t, err)
	require.NoError(t, database.Close())

	out := filepath.Join(t.TempDir(), "restricted")
	err = run([]string{"export", "--db", dbPath, "--admin", "candidate", "--out", out})
	require.ErrorContains(t, err, "admin required")
	_, err = os.Stat(filepath.Join(out, "manifest.json"))
	require.ErrorIs(t, err, os.ErrNotExist)

	database, err = appdb.Open(dbPath)
	require.NoError(t, err)
	_, err = database.Exec(`UPDATE users SET is_admin=1 WHERE id='candidate'`)
	require.NoError(t, err)
	require.NoError(t, database.Close())
	require.NoError(t, run([]string{"export", "--db", dbPath, "--admin", "candidate", "--out", out}))
	var manifest questiontraining.ExportManifest
	raw, err := os.ReadFile(filepath.Join(out, "manifest.json"))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &manifest))
	require.Equal(t, 0, manifest.RecordCount)
	require.Equal(t, fileChecksum(readFile(t, filepath.Join(out, "dataset.jsonl"))), manifest.DatasetSHA256)
}

func TestPurgeCommandRemovesOnlyKnownExportFiles(t *testing.T) {
	out := t.TempDir()
	for _, name := range []string{"dataset.jsonl", "manifest.json", "keep.txt"} {
		require.NoError(t, os.WriteFile(filepath.Join(out, name), []byte("fixture"), 0o600))
	}

	require.NoError(t, run([]string{"purge", "--out", out}))
	for _, name := range []string{"dataset.jsonl", "manifest.json"} {
		_, err := os.Stat(filepath.Join(out, name))
		require.ErrorIs(t, err, os.ErrNotExist)
	}
	require.FileExists(t, filepath.Join(out, "keep.txt"))
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	return raw
}

func fileChecksum(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
