package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/handler"
	"github.com/user/jobifai/internal/questions"
)

func TestAdminQuestionMeaningsAreAdminOnlyAndRetireAndResetWork(t *testing.T) {
	svc, db := newTestServices(t)
	catalog := &questions.Store{DB: db}
	svc.QuestionCatalog = catalog
	router := handler.NewRouter(svc)
	candidate := registerAndLogin(t, router, "candidate-meanings@example.com", "password123")
	admin := registerAndLogin(t, router, "admin-meanings@example.com", "password123")
	setUserAdmin(t, db, "admin-meanings@example.com")
	var candidateID, adminID string
	require.NoError(t, db.QueryRow("SELECT id FROM users WHERE email=?", "candidate-meanings@example.com").Scan(&candidateID))
	require.NoError(t, db.QueryRow("SELECT id FROM users WHERE email=?", "admin-meanings@example.com").Scan(&adminID))

	shape := questions.Shape{Text: "How many weeks notice must you give?", Kind: answerkit.TextControl}
	for _, user := range []string{candidateID, adminID} {
		require.NoError(t, catalog.RecordVerified(context.Background(), user, shape, answerkit.Requirement{Concept: "notice", Kind: "fact"}, nil, nil))
	}
	sig := questions.Signature(shape)

	for _, path := range []string{"/api/admin/question-meanings", "/api/admin/question-meanings/events"} {
		require.Equal(t, http.StatusForbidden, authGet(t, router, path, candidate).Code)
		require.Equal(t, http.StatusOK, authGet(t, router, path, admin).Code)
	}
	require.Equal(t, http.StatusBadRequest, authGet(t, router, "/api/admin/question-meanings?state=unknown", admin).Code)
	var list struct {
		Meanings []questions.Entry `json:"meanings"`
	}
	require.NoError(t, json.Unmarshal(authGet(t, router, "/api/admin/question-meanings?state=verified", admin).Body.Bytes(), &list))
	require.Len(t, list.Meanings, 1)
	assert.Equal(t, 2, list.Meanings[0].Confirmations)

	retire := "/api/admin/question-meanings/" + sig + "/retire"
	require.Equal(t, http.StatusForbidden, authPost(t, router, retire, candidate, map[string]string{"reason": "wrong"}).Code)
	require.Equal(t, http.StatusBadRequest, authPost(t, router, retire, admin, map[string]string{"reason": "  "}).Code, "a reason is required")
	require.Equal(t, http.StatusNotFound, authPost(t, router, "/api/admin/question-meanings/unknown/retire", admin, map[string]string{"reason": "wrong"}).Code)
	require.Equal(t, http.StatusOK, authPost(t, router, retire, admin, map[string]string{"reason": "Confuses notice with start date"}).Code)
	_, ok, err := catalog.Lookup(context.Background(), shape)
	require.NoError(t, err)
	assert.False(t, ok, "retiring stops the meaning immediately")

	var events struct {
		Events []questions.Event `json:"events"`
	}
	require.NoError(t, json.Unmarshal(authGet(t, router, "/api/admin/question-meanings/events", admin).Body.Bytes(), &events))
	require.NotEmpty(t, events.Events)
	assert.Equal(t, questions.StateRetired, events.Events[0].Kind)
	assert.Equal(t, "admin-meanings@example.com", events.Events[0].ActorEmail, "the acting admin is shown by email")
	assert.NotContains(t, authGet(t, router, "/api/admin/question-meanings/events", admin).Body.String(), adminID, "account IDs are never sent")

	require.Equal(t, http.StatusOK, authPost(t, router, "/api/admin/question-meanings/"+sig+"/reset", admin, map[string]string{}).Code)
	require.NoError(t, json.Unmarshal(authGet(t, router, "/api/admin/question-meanings?state=candidate", admin).Body.Bytes(), &list))
	require.Len(t, list.Meanings, 1)
	assert.Zero(t, list.Meanings[0].Confirmations)
}
