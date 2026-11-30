package bot

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/go-rod/rod"
	"github.com/google/uuid"
	"github.com/user/jobifai/internal/documents"
)

type legacyStepDocumentKey struct{}
type legacyDocumentWitness struct {
	token, path string
	page        *rod.Page
}
type legacyStepDocuments struct {
	retry    bool
	accepted map[string]legacyDocumentWitness
}

func legacyStepDocumentsFrom(ctx context.Context) *legacyStepDocuments {
	state, _ := ctx.Value(legacyStepDocumentKey{}).(*legacyStepDocuments)
	return state
}
func legacyDocumentKey(field formField) string {
	return fmt.Sprintf("%s/%d/%s", field.ID, field.Index, field.DocumentKind)
}
func (s *legacyStepDocuments) release(ctx context.Context) {
	for _, witness := range s.accepted {
		_, _ = witness.page.Context(context.WithoutCancel(ctx)).Timeout(time.Second).Eval(`token=>{globalThis.__jobifaiLegacyStepDocuments?.delete(token);}`, witness.token)
	}
}

// Only a completed upload can create this execution-only witness. Preserve the
// exact owned input and immutable File object, rather than trusting HasFile or
// a filename on a different saved document.
func rememberLegacyStepDocument(ctx context.Context, page *rod.Page, field formField, path string) error {
	state := legacyStepDocumentsFrom(ctx)
	if state == nil || field.UploadViaButton {
		return nil
	}
	stat, err := os.Stat(path)
	if err != nil {
		return nil
	} // no replay capability when source proof is unavailable
	if err := checkRecoveryBrowserGuard(ctx); err != nil {
		return err
	}
	token := uuid.NewString()
	accepted, err := page.Context(ctx).Eval(jsLegacyDocumentWitness, field, token, filepath.Base(path), stat.Size(), true)
	if err != nil {
		return err
	}
	if accepted != nil && accepted.Value.Bool() {
		state.accepted[legacyDocumentKey(field)] = legacyDocumentWitness{token: token, path: path, page: page}
	}
	return nil
}
func legacyStepDocumentStillAccepted(ctx context.Context, page *rod.Page, lazy *lazyDocGen, field formField) (bool, error) {
	state := legacyStepDocumentsFrom(ctx)
	if state == nil || lazy == nil {
		return false, nil
	}
	witness, ok := state.accepted[legacyDocumentKey(field)]
	if !ok {
		return false, nil
	}
	resume, cover := lazy.peek()
	path := resume
	if field.DocumentKind == documents.KindCoverLetter {
		path = cover
	}
	if path == "" || path != witness.path {
		return false, nil
	}
	if err := checkRecoveryBrowserGuard(ctx); err != nil {
		return false, err
	}
	verified, err := page.Context(ctx).Eval(jsLegacyDocumentWitness, field, witness.token, "", 0, false)
	if err != nil {
		return false, err
	}
	return verified != nil && verified.Value.Bool(), nil
}

const jsLegacyDocumentWitness = `(field,token,filename,size,capture)=>{` + jsLinkedInApplyContainerFn + `
 const scope=resolveApplyFormContainer();if(!scope)return false;
 const inputs=documentUploadInputs(scope),matches=field.id?inputs.filter(el=>el.id===field.id):inputs.filter((_,index)=>index===field.index);
 if(matches.length!==1)return false;const input=matches[0];
 if(!input.isConnected||!scope.contains(input)||input.files?.length!==1)return false;
 const file=input.files[0];
 if(capture){
  if(file.name!==filename||file.size!==size)return false;
  if(!(globalThis.__jobifaiLegacyStepDocuments instanceof Map))globalThis.__jobifaiLegacyStepDocuments=new Map();
  globalThis.__jobifaiLegacyStepDocuments.set(token,{input,file});return true;
 }
 const witness=globalThis.__jobifaiLegacyStepDocuments?.get(token);
 return !!witness&&witness.input===input&&witness.file===file;
}`
