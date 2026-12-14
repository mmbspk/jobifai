package domain

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestApplicationAnswerCategoriesStayDistinct(t *testing.T) {
	for reason, want := range map[string]string{
		ApplicationAnswerMissingFactReason:  ApplicationAnswerCategoryMissing,
		ApplicationAnswerPermissionReason:   ApplicationAnswerCategoryPermission,
		ApplicationAnswerConflictReason:     ApplicationAnswerCategoryConflict,
		ApplicationAnswerCompositionReason:  ApplicationAnswerCategoryWritten,
		ApplicationAnswerUnverifiedReason:   ApplicationAnswerCategoryUnverified,
		"Optional question left blank; ...": "",
	} {
		assert.Equal(t, want, ApplicationAnswerCategory("required", reason), reason)
	}
	assert.Empty(t, ApplicationAnswerCategory("used", ApplicationAnswerPermissionReason), "a review that asks for nothing has no category")
}
