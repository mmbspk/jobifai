package documents

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"strings"

	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/resume"
)

// DocxMaxBytes and docxMaxEntryBytes bound what ReadDOCX will unpack, so a
// malformed or hostile archive cannot exhaust memory.
const (
	DocxMaxBytes      = 10 << 20
	docxMaxEntryBytes = 20 << 20
)

// DocxLink is a hyperlink in a DOCX body.
type DocxLink struct {
	Text string
	URL  string
}

// ResumeLines retains the DOCX layout for versions saved before section order
// was snapshotted. New versions use resumeDOCXLinesInOrder.
func ResumeLines(p *domain.ResumeProfile) []string {
	if p == nil {
		return nil
	}
	var out []string
	add := func(s string) {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	pi := p.PersonalInformation
	add(strings.TrimSpace(pi.Name + " " + pi.Surname))
	add(pi.Headline)
	add(strings.Join(nonEmpty(pi.Email, pi.Phone, pi.City, pi.Country), " | "))
	add(p.Summary)
	for _, r := range p.ExperienceDetails {
		add(strings.Join(nonEmpty(r.Position, r.Company, r.EmploymentPeriod), " | "))
		for _, b := range r.KeyResponsibilities {
			add(b)
		}
	}
	for _, e := range p.EducationDetails {
		add(strings.Join(nonEmpty(e.EducationLevel, e.FieldOfStudy, e.Institution, e.YearOfCompletion), " | "))
	}
	for _, c := range p.Certifications {
		add(strings.Join(nonEmpty(c.Name, c.Issuer, c.Date), " | "))
	}
	if len(p.Skills) > 0 {
		add(strings.Join(p.Skills, ", "))
	}
	return out
}

func resumeDOCXLinesInOrder(p *domain.ResumeProfile, priority []string) ([]string, error) {
	if len(priority) == 0 {
		return ResumeLines(p), nil
	}
	order, err := resume.OrderedResumeSections(priority)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, nil
	}
	var lines []string
	add := func(values ...string) {
		if line := strings.Join(nonEmpty(values...), " | "); line != "" {
			lines = append(lines, line)
		}
	}
	pi := p.PersonalInformation
	add(strings.TrimSpace(pi.Name + " " + pi.Surname))
	add(pi.Headline)
	add(pi.Email, pi.PhonePrefix+pi.Phone, pi.City, pi.Country)
	for _, section := range order {
		switch section {
		case "summary":
			add(p.Summary)
		case "skills":
			for _, skill := range p.Skills {
				add(skill)
			}
		case "experience":
			for _, role := range p.ExperienceDetails {
				add(role.Position, role.Company, role.Location, role.EmploymentPeriod)
				for _, bullet := range role.KeyResponsibilities {
					add(bullet)
				}
			}
		case "education":
			for _, education := range p.EducationDetails {
				add(education.EducationLevel, education.FieldOfStudy, education.Institution, education.Location, education.StartDate, education.YearOfCompletion)
				add(education.Thesis)
			}
		case "certifications":
			for _, credential := range p.Certifications {
				add(credential.Name, credential.Issuer, credential.Date)
				add(credential.Link)
			}
		case "projects":
			for _, project := range p.Projects {
				add(project.Name, strings.Join(project.Technologies, ", "))
				add(project.Link)
				add(project.Description)
			}
		case "publications":
			for _, publication := range p.Publications {
				add(publication.Authors, publication.Title, publication.Journal, publication.Year, publication.DOI, publication.Status)
			}
		case "presentations":
			for _, presentation := range p.Presentations {
				add(presentation.Year, presentation.Title, presentation.Conference, presentation.Role)
			}
		case "grants":
			for _, grant := range p.Grants {
				add(grant.Year, grant.Funder, grant.Project, grant.Amount)
			}
		case "languages":
			for _, language := range p.Languages {
				add(language.Language, language.Proficiency)
			}
		}
	}
	return lines, nil
}

// ResumePDFTokens returns the individual field values in the order the PDF
// template renders them. Verification matches these rather than the DOCX
// lines, because the PDF lays fields out as separate elements and sections in a
// different order.
func ResumePDFTokens(p *domain.ResumeProfile) []string {
	tokens, _ := resumePDFTokensInOrder(p, nil)
	return tokens
}

func resumePDFTokensInOrder(p *domain.ResumeProfile, priority []string) ([]string, error) {
	order, err := resume.OrderedResumeSections(priority)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, nil
	}
	var out []string
	add := func(vals ...string) {
		for _, v := range vals {
			if v = strings.TrimSpace(v); v != "" {
				out = append(out, v)
			}
		}
	}
	pi := p.PersonalInformation
	add(pi.Name+" "+pi.Surname, pi.Headline, pi.Email, pi.PhonePrefix+pi.Phone)
	for _, section := range order {
		switch section {
		case "summary":
			add(p.Summary)
		case "skills":
			add(p.Skills...)
		case "experience":
			for _, r := range p.ExperienceDetails {
				add(r.Position, r.Company, r.Location, r.EmploymentPeriod)
				add(r.KeyResponsibilities...)
			}
		case "certifications":
			for _, c := range p.Certifications {
				add(c.Name, c.Issuer, c.Date)
			}
		case "education":
			for _, e := range p.EducationDetails {
				add(e.Institution, e.YearOfCompletion)
			}
		}
	}
	return out, nil
}

func nonEmpty(vals ...string) []string {
	var out []string
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			out = append(out, strings.TrimSpace(v))
		}
	}
	return out
}

// ResumeLinks returns the profile's hyperlinks.
func ResumeLinks(p *domain.ResumeProfile) []DocxLink {
	if p == nil {
		return nil
	}
	var out []DocxLink
	if v := strings.TrimSpace(p.PersonalInformation.LinkedIn); v != "" {
		out = append(out, DocxLink{"LinkedIn", v})
	}
	if v := strings.TrimSpace(p.PersonalInformation.GitHub); v != "" {
		out = append(out, DocxLink{"GitHub", v})
	}
	return out
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// BuildDOCX writes a minimal, accessible Office Open XML document: one
// paragraph per line followed by one paragraph per link. It makes no provider
// call and reads only the approved content it is given.
func BuildDOCX(lines []string, links []DocxLink) ([]byte, error) {
	if len(lines) == 0 {
		return nil, fmt.Errorf("docx: no content")
	}
	var body strings.Builder
	for _, l := range lines {
		body.WriteString(`<w:p><w:r><w:t xml:space="preserve">` + xmlEscape(l) + `</w:t></w:r></w:p>`)
	}
	var rels strings.Builder
	rels.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`)
	for i, l := range links {
		id := fmt.Sprintf("rIdL%d", i+1)
		rels.WriteString(`<Relationship Id="` + id + `" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/hyperlink" Target="` + xmlEscape(l.URL) + `" TargetMode="External"/>`)
		body.WriteString(`<w:p><w:hyperlink r:id="` + id + `"><w:r><w:t xml:space="preserve">` + xmlEscape(l.Text) + `</w:t></w:r></w:hyperlink></w:p>`)
	}
	rels.WriteString(`</Relationships>`)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := []struct{ name, data string }{
		{"[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`},
		{"_rels/.rels", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`},
		{"word/_rels/document.xml.rels", rels.String()},
		{"word/document.xml", `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body>` + body.String() + `</w:body></w:document>`},
	}
	for _, f := range files {
		w, err := zw.Create(f.name)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write([]byte(f.data)); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ReadDOCX returns the paragraphs and hyperlinks of a DOCX. It rejects
// oversized or malformed input instead of guessing.
func ReadDOCX(data []byte) (lines []string, links []DocxLink, err error) {
	if len(data) > DocxMaxBytes {
		return nil, nil, fmt.Errorf("docx: file is larger than %d bytes", DocxMaxBytes)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, nil, fmt.Errorf("docx: not a valid DOCX file: %w", err)
	}
	read := func(name string) ([]byte, error) {
		for _, f := range zr.File {
			if f.Name != name {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer func() { _ = rc.Close() }()
			raw, err := io.ReadAll(io.LimitReader(rc, docxMaxEntryBytes+1))
			if err != nil {
				return nil, err
			}
			if len(raw) > docxMaxEntryBytes {
				return nil, fmt.Errorf("docx: %s is too large", name)
			}
			return raw, nil
		}
		return nil, fmt.Errorf("docx: %s missing", name)
	}
	doc, err := read("word/document.xml")
	if err != nil {
		return nil, nil, err
	}
	targets := map[string]string{}
	if rels, err := read("word/_rels/document.xml.rels"); err == nil {
		var r struct {
			Rel []struct {
				ID     string `xml:"Id,attr"`
				Target string `xml:"Target,attr"`
			} `xml:"Relationship"`
		}
		if err := xml.Unmarshal(rels, &r); err == nil {
			for _, rel := range r.Rel {
				targets[rel.ID] = rel.Target
			}
		}
	}
	dec := xml.NewDecoder(bytes.NewReader(doc))
	var para strings.Builder
	var linkID, linkText string
	inLink := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("docx: malformed document: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "hyperlink" {
				inLink = true
				linkText = ""
				for _, a := range t.Attr {
					if a.Name.Local == "id" {
						linkID = a.Value
					}
				}
			}
			if t.Name.Local == "t" {
				var s string
				if err := dec.DecodeElement(&s, &t); err != nil {
					return nil, nil, err
				}
				para.WriteString(s)
				if inLink {
					linkText += s
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "hyperlink":
				inLink = false
				if target := targets[linkID]; target != "" {
					links = append(links, DocxLink{Text: linkText, URL: html.UnescapeString(target)})
				}
			case "p":
				if s := strings.TrimSpace(para.String()); s != "" {
					lines = append(lines, s)
				}
				para.Reset()
			}
		}
	}
	if len(lines) == 0 {
		return nil, nil, fmt.Errorf("docx: no readable text")
	}
	return lines, links, nil
}
