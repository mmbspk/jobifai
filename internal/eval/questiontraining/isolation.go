package questiontraining

import (
	"context"
	"os"
	"path/filepath"
	"slices"

	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/config"
	appdb "github.com/user/jobifai/internal/db"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/facts"
	"github.com/user/jobifai/internal/knowledge"
	"github.com/user/jobifai/internal/questions"
)

// Exercise the production shared catalog and private projection on a fresh
// synthetic database. Never open the configured application database here.
func verifyIsolation() (bool, error) {
	dir, err := os.MkdirTemp("", "qa-isolation-")
	if err != nil {
		return false, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	db, err := appdb.Open(filepath.Join(dir, "fixture.db"))
	if err != nil {
		return false, err
	}
	defer func() { _ = db.Close() }()
	ctx := context.Background()
	catalog := &questions.Store{DB: db}
	base := knowledge.New(&facts.Store{DB: db}, catalog)
	cfg := config.NewStore(db)
	q := knowledge.Question{
		Shape:   questions.Shape{Text: "Would this employment need us to sponsor a work visa for you?", Kind: answerkit.ChooseOne, Options: []string{"Yes", "No"}},
		Spec:    answerkit.ControlSpec{Kind: answerkit.ChooseOne, Required: true, Options: []answerkit.Option{{ID: "n", Label: "No"}, {ID: "y", Label: "Yes"}}},
		Context: map[string]string{"job.country": "Australia"},
	}
	req := answerkit.Requirement{Concept: "sponsorship.current", Kind: "fact", Qualifiers: map[string]string{"country": "@job.country"}}
	opts, ok := questions.DeriveOptionMeanings(req, q.Shape.Options)
	if !ok {
		return false, nil
	}
	for _, owner := range []string{"first", "second", "missing"} {
		if _, err = db.Exec("INSERT INTO users(id,email,password_hash) VALUES(?,?,?)", owner, owner+"@fixture.test", "fixture"); err != nil {
			return false, err
		}
		if owner == "missing" {
			continue
		}
		yes := owner == "first"
		var profile domain.ResumeProfile
		profile.ApplicationDefaults.WorkRights = []domain.ApplicationWorkRight{{Country: "Australia", RequiresSponsorship: &yes}}
		if err = cfg.Set(owner, "resume_profile", profile); err != nil {
			return false, err
		}
		if err = catalog.RecordVerified(ctx, owner, q.Shape, req, opts, nil); err != nil {
			return false, err
		}
	}
	for _, owner := range []string{"first", "second", "missing", "first"} {
		result, used, meaning, found := base.Answer(ctx, owner, q)
		if owner == "missing" {
			if found || len(used) > 0 || len(result.Selected) > 0 || result.Text != "" {
				return false, nil
			}
			continue
		}
		expected := map[string]string{"first": "y", "second": "n"}[owner]
		if !found || meaning.Signature != questions.Signature(q.Shape) || len(used) == 0 || !slices.Equal(result.Selected, []string{expected}) {
			return false, nil
		}
		for _, fact := range used {
			if fact.Owner != owner {
				return false, nil
			}
		}
	}
	return true, nil
}
