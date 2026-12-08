package browser

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/rs/zerolog/log"
)

const jsSessionDiagnosticHTML = `()=>{
 const copy=document.documentElement.cloneNode(true);
 copy.querySelectorAll('script,style,iframe,frame,object,embed,meta,link').forEach(el=>el.remove());
 for(const el of [copy,...copy.querySelectorAll('*')]){
  if(el.matches('input,textarea,[contenteditable]')){el.removeAttribute('value');el.removeAttribute('checked');el.textContent='';}
  for(const attr of [...el.attributes])if(!['id','class','role','aria-label','aria-hidden','hidden','href','data-automation','data-testid'].includes(attr.name))el.removeAttribute(attr.name);
  if(el.hasAttribute('href')){try{const url=new URL(el.getAttribute('href'),location.href);el.setAttribute('href',url.origin+url.pathname);}catch{el.removeAttribute('href');}}
 }
 return copy.outerHTML;
}`

func sessionDiagnosticError(operation string, err error) {
	log.Warn().Str("operation", operation).Err(err).Msg("session: private diagnostic operation failed")
}

func pruneSessionDiagnostics(root string, now time.Time) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	type entry struct {
		path string
		at   time.Time
	}
	var own []entry
	for _, item := range entries {
		if !item.IsDir() || !strings.HasPrefix(item.Name(), "linkedin-session-probe-") && !strings.HasPrefix(item.Name(), "seek-session-probe-") {
			continue
		}
		info, err := item.Info()
		if err != nil {
			return err
		}
		own = append(own, entry{filepath.Join(root, item.Name()), info.ModTime()})
	}
	sort.Slice(own, func(i, j int) bool { return own[i].at.After(own[j].at) })
	for i, item := range own {
		if i >= 20 || now.Sub(item.at) > 48*time.Hour {
			if err := os.RemoveAll(item.path); err != nil {
				return err
			}
		}
	}
	return nil
}

// Session diagnostics are opt-in private operator artifacts. They do not
// authorize persistence or export browser cookies or storage.
func saveSessionProbeDiagnostic(page *rod.Page, platform string, state LoginState) {
	root := os.Getenv("JOBIFAI_APPLY_DEBUG_DIR")
	if root == "" || page == nil || state != LoginStateNo {
		return
	}
	page = page.Timeout(4 * time.Second)
	info, err := page.Info()
	if err != nil || !platformHostMatch(platform, info.URL) {
		return
	}
	u, err := url.Parse(info.URL)
	if err != nil {
		return
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		sessionDiagnosticError("create root", err)
		return
	}
	dir, err := os.MkdirTemp(root, platform+"-session-probe-")
	if err != nil {
		sessionDiagnosticError("create directory", err)
		return
	}
	defer func() {
		if err := pruneSessionDiagnostics(root, time.Now()); err != nil {
			sessionDiagnosticError("prune", err)
		}
	}()
	metadata, err := json.Marshal(map[string]string{
		"platform": platform, "state": string(state),
		"origin": u.Scheme + "://" + u.Host, "path": u.Path,
	})
	if err == nil {
		if err := os.WriteFile(filepath.Join(dir, "probe.json"), metadata, 0o600); err != nil {
			sessionDiagnosticError("metadata", err)
		}
	}
	if html, err := page.Eval(jsSessionDiagnosticHTML); err == nil {
		if err := os.WriteFile(filepath.Join(dir, "page.html"), []byte(html.Value.String()), 0o600); err != nil {
			sessionDiagnosticError("HTML", err)
		}
	} else {
		sessionDiagnosticError("HTML", err)
	}
	if png, err := page.Screenshot(false, nil); err == nil {
		if err := os.WriteFile(filepath.Join(dir, "page.png"), png, 0o600); err != nil {
			sessionDiagnosticError("screenshot", err)
		}
	} else {
		sessionDiagnosticError("screenshot", err)
	}
}
