package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/user/jobifai/internal/db"
	"github.com/user/jobifai/internal/eval/questiontraining"
	"github.com/user/jobifai/internal/knowledge"
)

type experimentManifest struct {
	SchemaVersion       int                              `json:"schema_version"`
	DatasetVersion      string                           `json:"dataset_version"`
	InputSnapshotSHA256 string                           `json:"input_snapshot_sha256"`
	DatasetSHA256       string                           `json:"dataset_sha256"`
	ModelSHA256         string                           `json:"model_sha256"`
	EligibilityPolicy   string                           `json:"eligibility_policy"`
	ProvenanceVersions  []string                         `json:"provenance_versions"`
	Seed                int64                            `json:"seed"`
	SplitPolicy         string                           `json:"split_policy"`
	Sources             map[string]int                   `json:"sources"`
	SemanticFamilies    int                              `json:"semantic_families"`
	Exclusions          knowledge.TrainingCounts         `json:"exclusions"`
	DeletionLineage     questiontraining.DeletionLineage `json:"deletion_lineage"`
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: question-training <export|experiment|purge> [flags]")
	}
	switch args[0] {
	case "export":
		return runExport(args[1:])
	case "experiment":
		return runExperiment(args[1:])
	case "purge":
		return runPurge(args[1:])
	default:
		return errors.New("usage: question-training <export|experiment|purge> [flags]")
	}
}

func runExport(args []string) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	dbPath := fs.String("db", envOr("JOBIFAI_DB", "data/jobifai.db"), "SQLite database path")
	admin := fs.String("admin", "", "authorized admin user ID")
	outDir := fs.String("out", "data/eval/private/question_training/export", "restricted output directory (gitignored by default)")
	seed := fs.Int64("seed", 42, "deterministic split seed")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *admin == "" || *outDir == "" {
		return errors.New("export requires --admin and --out")
	}
	database, err := db.Open(*dbPath)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer func() { _ = database.Close() }()
	data, err := knowledge.ExportTraining(context.Background(), database, *admin)
	if err != nil {
		return fmt.Errorf("curate training data: %w", err)
	}
	if err := purgeExport(*outDir); err != nil {
		return fmt.Errorf("remove previous training export: %w", err)
	}
	payload, manifest, err := questiontraining.BuildExport(data, *seed)
	if err != nil {
		return fmt.Errorf("build training export: %w", err)
	}
	if !data.Current(context.Background(), database, *admin) {
		return errors.New("training eligibility changed during export; rerun against a fresh snapshot")
	}
	manifestJSON, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	if err := writeRestricted(*outDir, "dataset.jsonl", payload); err != nil {
		return err
	}
	if err := writeRestricted(*outDir, "manifest.json", append(manifestJSON, '\n')); err != nil {
		return errors.Join(err, purgeExport(*outDir))
	}
	if !data.Current(context.Background(), database, *admin) {
		err := errors.New("training eligibility changed during export; generated files were purged")
		return errors.Join(err, purgeExport(*outDir))
	}
	return nil
}

func runPurge(args []string) error {
	fs := flag.NewFlagSet("purge", flag.ContinueOnError)
	outDir := fs.String("out", "data/eval/private/question_training/export", "restricted output directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *outDir == "" {
		return errors.New("purge requires --out")
	}
	return purgeExport(*outDir)
}

func runExperiment(args []string) error {
	fs := flag.NewFlagSet("experiment", flag.ContinueOnError)
	outDir := fs.String("out", "data/eval/private/question_training/experiment", "restricted output directory (gitignored by default)")
	seed := fs.Int64("seed", 42, "deterministic split seed")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cases, _, err := questiontraining.Fixtures(*seed)
	if err != nil {
		return err
	}
	datasetBytes, err := questiontraining.EncodeCases(cases)
	if err != nil {
		return err
	}
	model, report, err := questiontraining.RunExperiment(*seed)
	if err != nil {
		return err
	}
	modelJSON, err := json.MarshalIndent(model, "", "  ")
	if err != nil {
		return err
	}
	modelJSON = append(modelJSON, '\n')
	reportJSON, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	families := make(map[string]struct{})
	for _, c := range cases {
		families[c.Family] = struct{}{}
	}
	manifest := experimentManifest{
		SchemaVersion: 1, DatasetVersion: "synthetic-question-training-smoke-v2",
		InputSnapshotSHA256: report.DatasetSHA256, DatasetSHA256: checksum(datasetBytes),
		ModelSHA256: checksum(modelJSON), EligibilityPolicy: "synthetic-only-v1",
		ProvenanceVersions: []string{"fixture-v1", "experiment-report-v3", report.PredictionPolicy},
		Seed:               *seed, SplitPolicy: questiontraining.SplitPolicy,
		Sources:          map[string]int{"synthetic_fixture": len(cases)},
		SemanticFamilies: len(families),
		DeletionLineage:  questiontraining.DeletionLineage{RecordCount: 0, SHA256: checksum(nil)},
	}
	manifestJSON, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	artifacts := []struct {
		name    string
		payload []byte
	}{
		{"cases.jsonl", datasetBytes},
		{"model.json", modelJSON},
		{"report.json", append(reportJSON, '\n')},
		{"manifest.json", append(manifestJSON, '\n')},
	}
	for _, artifact := range artifacts {
		if err := writeRestricted(*outDir, artifact.name, artifact.payload); err != nil {
			return err
		}
	}
	return nil
}

func writeRestricted(dir, name string, payload []byte) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create restricted output directory: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("restrict output directory: %w", err)
	}
	path := filepath.Join(dir, name)
	tmp, err := os.CreateTemp(dir, ".question-training-*")
	if err != nil {
		return fmt.Errorf("create temporary export: %w", err)
	}
	tempPath := tmp.Name()
	defer func() { _ = os.Remove(tempPath) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(payload); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write export: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync export: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close export: %w", err)
	}
	if err := os.Rename(tempPath, path); err != nil {
		return fmt.Errorf("publish export: %w", err)
	}
	return nil
}

func purgeExport(dir string) error {
	if dir == "" {
		return errors.New("export directory is required")
	}
	var removeErrors []error
	for _, name := range []string{"dataset.jsonl", "manifest.json"} {
		path := filepath.Join(dir, name)
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			removeErrors = append(removeErrors, fmt.Errorf("remove %s: %w", path, err))
		}
	}
	return errors.Join(removeErrors...)
}

func checksum(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
