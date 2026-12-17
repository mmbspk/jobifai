package handler

import (
	"errors"
	"strings"

	"github.com/go-rod/rod"
	"github.com/user/jobifai/internal/domain"
)

type memberSection struct {
	Text  string
	Kind  string
	Count int
}

type memberImport struct {
	Link      string
	Text      string
	Skills    []string
	Projects  []domain.Project
	Languages []domain.Language
}

// Keep enumerated lists intact even when the model summarizes long input.
func (m memberImport) apply(p *domain.ResumeProfile) {
	p.PersonalInformation.LinkedIn = m.Link
	if len(m.Skills) > 0 {
		p.Skills = m.Skills
	}
	if len(m.Projects) > 0 {
		p.Projects = m.Projects
	}
	if len(m.Languages) > 0 {
		p.Languages = m.Languages
	}
}

func (m *memberImport) addRows(kind string, rows []string) {
	for _, row := range rows {
		title, body, _ := strings.Cut(row, "\n")
		body = strings.TrimSpace(body)
		switch kind {
		case "skills":
			m.Skills = append(m.Skills, title)
		case "languages":
			m.Languages = append(m.Languages, domain.Language{Language: title, Proficiency: body})
		case "projects":
			body, _, _ = strings.Cut(body, "\nOther contributors")
			m.Projects = append(m.Projects, domain.Project{Name: title, Description: strings.TrimSpace(body)})
		}
	}
}

var errPartialMember = errors.New("LinkedIn did not load every entry. Retry or paste your full profile text")

func readMemberSections(page *rod.Page, link string) (memberImport, error) {
	result, err := page.Eval(memberScript, link)
	if err != nil {
		return memberImport{}, nil
	}
	var sections []memberSection
	if result.Value.Unmarshal(&sections) != nil || len(sections) < 2 {
		return memberImport{}, nil
	}
	m := memberImport{Link: link}
	var parts []string
	for _, section := range sections {
		switch section.Kind {
		case "skills", "projects", "languages", "experience", "education", "certifications", "publications", "volunteering", "honors":
		default:
			parts = append(parts, section.Text)
			continue
		}
		// Construct the destination from the verified profile and a fixed section
		// name. Never navigate to arbitrary links or edit forms in a profile.
		target := link + "details/" + section.Kind + "/"
		if page.Navigate(target) != nil {
			return memberImport{}, errPartialMember
		}
		detail, err := page.Eval(detailScript, target, section.Count)
		var rows []string
		if err == nil {
			err = detail.Value.Unmarshal(&rows)
		}
		if err != nil || len(rows) == 0 || section.Count > 0 && len(rows) != section.Count {
			return memberImport{}, errPartialMember
		}
		switch section.Kind {
		case "skills", "projects", "languages":
			m.addRows(section.Kind, rows)
		default:
			parts = append(parts, section.Kind+"\n"+strings.Join(rows, "\n\n"))
		}
	}
	m.Text = strings.Join(parts, "\n\n")
	return m, nil
}

const expandDescriptions = `
 const pause=ms=>new Promise(resolve=>setTimeout(resolve,ms))
 async function expand(section){
   let clicked=false
   for(const button of section.querySelectorAll('button')){
     if(button.closest('aside,form') || !/^(?:…|\.\.\.)?\s*(?:more|mehr)$/i.test(button.innerText.trim())) continue
     if(!/^(?:…|\.\.\.)/.test(button.innerText.trim()) && button.getAttribute('aria-expanded')!=='false') continue
     button.click()
     clicked=true
   }
   if(clicked) await pause(180)
 }
`

const detailScript = `async (target,count) => {` + expandDescriptions + `
 const matches=()=>location.origin+location.pathname.replace(/\/?$/,'/')===target
 // Edit links identify individual entries. Read their enclosing text only.
 const entries=new Map()
 const scrollForMore=root=>{
   let scroller=root
   while(scroller && !(scroller.scrollHeight>scroller.clientHeight && /auto|scroll/.test(getComputedStyle(scroller).overflowY))) scroller=scroller.parentElement
   if(scroller) scroller.scrollBy(0,Math.max(350,scroller.clientHeight*0.85))
   else window.scrollBy(0,Math.max(350,window.innerHeight*0.85))
 }
 // Allow the full bounded startup window. Only count stalled passes after the first row.
 let idle=0
 for(let pass=0;pass<55 && idle<7;pass++){
   await pause(350)
   if(!matches()) return []
   const root=document.querySelector('main,[role="main"]')
   if(!root){
     if(entries.size) idle++
     scrollForMore(null)
     continue
   }
   const anchors=[...root.querySelectorAll('a[href]')].filter(a=>!a.closest('aside') &&
     a.href.startsWith(target+'edit/forms/') && !/\/new\/?$/.test(a.pathname))
   if(!anchors.length){
     if(entries.size) idle++
     scrollForMore(root)
     continue
   }
   const section=anchors[0].closest('section')
   if(!section) return []
   await expand(section)
   const before=entries.size
   for(const a of anchors){
     if(!section.contains(a)) continue
     let item=a
     while(item && item!==section && !item.innerText.trim()) item=item.parentElement
     if(!item || item===section) continue
     const text=item.innerText.trim()
     if(text && (!entries.has(a.pathname) || text.length>entries.get(a.pathname).length)) entries.set(a.pathname,text)
   }
   if(count && entries.size>=count) break
   idle=before && before===entries.size?idle+1:0
   anchors[anchors.length-1].scrollIntoView({block:'center'})
 }
 return matches()?[...entries.values()]:[]
}`
