package questiontraining

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/user/jobifai/internal/knowledge"
	"github.com/user/jobifai/internal/questions"
)

const ExportSchemaVersion = 1

type ExportRecord struct {
	Source         string                      `json:"source"`
	SemanticFamily string                      `json:"semantic_family"`
	Split          string                      `json:"split"`
	Synthetic      *knowledge.SyntheticExample `json:"synthetic,omitempty"`
	Authorized     *questions.TrainingEventV1  `json:"authorized,omitempty"`
}

type DeletionLineage struct {
	RecordCount int    `json:"record_count"`
	SHA256      string `json:"sha256"`
}

type ExportManifest struct {
	SchemaVersion       int                      `json:"schema_version"`
	DatasetVersion      string                   `json:"dataset_version"`
	InputSnapshotSHA256 string                   `json:"input_snapshot_sha256"`
	DatasetSHA256       string                   `json:"dataset_sha256"`
	EligibilityPolicy   string                   `json:"eligibility_policy"`
	ProvenanceVersions  []string                 `json:"provenance_versions"`
	Seed                int64                    `json:"seed"`
	RecordCount         int                      `json:"record_count"`
	DeduplicatedRecords int                      `json:"deduplicated_records"`
	Splits              map[string]int           `json:"splits"`
	Sources             map[string]int           `json:"sources"`
	Exclusions          knowledge.TrainingCounts `json:"exclusions"`
	DeletionLineage     DeletionLineage          `json:"deletion_lineage"`
}

// BuildExport serializes only the public projections admitted by the
// privileged curator. Private lineage is represented by a one-way digest.
func BuildExport(data knowledge.TrainingDataset, seed int64) ([]byte, ExportManifest, error) {
	var manifest ExportManifest
	records := make([]ExportRecord, 0, len(data.Synthetic)+len(data.Authorized))
	for i := range data.Synthetic {
		example := data.Synthetic[i]
		records = append(records, ExportRecord{
			Source: "synthetic", SemanticFamily: example.Semantic.Requirement.Concept,
			Synthetic: &example,
		})
	}
	for i := range data.Authorized {
		event := data.Authorized[i]
		records = append(records, ExportRecord{
			Source: "authorized_metadata", SemanticFamily: event.Concept,
			Authorized: &event,
		})
	}
	inputRecordCount := len(records)
	unique := make(map[string]ExportRecord, len(records))
	for _, record := range records {
		if record.SemanticFamily == "" || record.SemanticFamily == "unknown" {
			return nil, manifest, errors.New("training record has no reviewed semantic family")
		}
		switch record.Source {
		case "synthetic":
			if record.Synthetic == nil || record.Authorized != nil ||
				record.Synthetic.Semantic.Requirement.Concept != record.SemanticFamily ||
				!questions.Shareable(record.Synthetic.Shape, nil) {
				return nil, manifest, errors.New("synthetic training record failed export validation")
			}
		case "authorized_metadata":
			if record.Authorized == nil || record.Synthetic != nil ||
				record.Authorized.Concept != record.SemanticFamily ||
				record.Authorized.Eligibility != "authorized" || record.Authorized.Verifier != "approved" {
				return nil, manifest, errors.New("authorized training record failed export validation")
			}
		default:
			return nil, manifest, errors.New("training record has an unknown source")
		}
		raw, err := json.Marshal(record)
		if err != nil {
			return nil, manifest, err
		}
		key := string(raw)
		if _, exists := unique[key]; exists {
			continue
		}
		unique[key] = record
	}
	records = records[:0]
	for _, record := range unique {
		record.Split = splitFor(seed, record.SemanticFamily)
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].SemanticFamily != records[j].SemanticFamily {
			return records[i].SemanticFamily < records[j].SemanticFamily
		}
		if records[i].Source != records[j].Source {
			return records[i].Source < records[j].Source
		}
		left, _ := json.Marshal(records[i])
		right, _ := json.Marshal(records[j])
		return string(left) < string(right)
	})
	if err := validatePublicRecords(records); err != nil {
		return nil, manifest, err
	}
	snapshot := append([]ExportRecord(nil), records...)
	for i := range snapshot {
		snapshot[i].Split = ""
	}
	snapshotBytes, err := jsonLines(snapshot)
	if err != nil {
		return nil, manifest, err
	}
	datasetBytes, err := jsonLines(records)
	if err != nil {
		return nil, manifest, err
	}
	manifest = ExportManifest{
		SchemaVersion: ExportSchemaVersion, DatasetVersion: "question-training-v1",
		InputSnapshotSHA256: checksum(snapshotBytes), DatasetSHA256: checksum(datasetBytes),
		EligibilityPolicy:  "qa-training-eligibility-v2",
		ProvenanceVersions: []string{"training-event-v1", "synthetic-question-v1"},
		Seed:               seed, RecordCount: len(records),
		DeduplicatedRecords: inputRecordCount - len(records),
		Splits:              map[string]int{"train": 0, "validation": 0, "held_out": 0},
		Sources:             map[string]int{"synthetic": 0, "authorized_metadata": 0},
		Exclusions: knowledge.TrainingCounts{
			Quarantined: data.Counts.Quarantined, Rejected: data.Counts.Rejected,
		},
		DeletionLineage: DeletionLineage{RecordCount: data.LineageCount(), SHA256: data.LineageDigest()},
	}
	for _, record := range records {
		manifest.Splits[record.Split]++
		manifest.Sources[record.Source]++
	}
	return datasetBytes, manifest, nil
}

func splitFor(seed int64, family string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d\x00%s", seed, family)))
	bucket := int(sum[0]) % 100
	switch {
	case bucket < 70:
		return "train"
	case bucket < 85:
		return "validation"
	default:
		return "held_out"
	}
}

func validatePublicRecords(records []ExportRecord) error {
	seen := map[string]string{}
	for _, record := range records {
		raw, err := json.Marshal(record)
		if err != nil {
			return err
		}
		text := strings.ToLower(string(raw))
		if sensitivePattern.MatchString(string(raw)) {
			return errors.New("training export contains identifier-like content")
		}
		if hasPrivateSourceFields(raw) || strings.Contains(text, `"control_id"`) {
			return errors.New("training export contains restricted source fields")
		}
		if previous, exists := seen[record.SemanticFamily]; exists && previous != record.Split {
			return errors.New("semantic family crosses dataset partitions")
		}
		seen[record.SemanticFamily] = record.Split
	}
	return nil
}

func jsonLines(records []ExportRecord) ([]byte, error) {
	var out []byte
	for _, record := range records {
		raw, err := json.Marshal(record)
		if err != nil {
			return nil, err
		}
		out = append(out, raw...)
		out = append(out, '\n')
	}
	return out, nil
}

func checksum(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
