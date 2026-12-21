package documents

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/user/jobifai/internal/domain"
)

func TestProfileSnapshotHashIgnoresRecordIDs(t *testing.T) {
	profile := &domain.ResumeProfile{
		ExperienceDetails: []domain.ExperienceDetail{{Company: "Example", Position: "Coordinator"}},
		Certifications:    []domain.Certification{{Name: "Safety Certificate"}},
	}
	withIDs := profile.Clone()
	withIDs.ExperienceDetails[0].ID = "32be1278-8a91-4bc4-a1d4-0b44d1ff0b21"
	withIDs.Certifications[0].ID = "d3cbeb51-a3ce-4b79-82a6-e9723e671623"

	assert.Equal(t, ProfileSnapshotHash(profile), ProfileSnapshotHash(&withIDs))
}
