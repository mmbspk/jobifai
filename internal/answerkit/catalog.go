package answerkit

import "strings"

// ConceptDefinition describes an information requirement, not question wording.
// Resource names such as skills, countries and employers are qualifiers rather
// than new concepts. Unknown concepts stay unresolved until reviewed. Required
// lists qualifiers a requirement must carry before it may be answered or
// shared; work rights and sponsorship always depend on a country.
type ConceptDefinition struct {
	ID       string
	Kind     string
	Required []string
}

var countryConcepts = []string{"work_rights.status", "work_rights.visa_type", "work_rights.visa_expiry", "work_rights.restrictions", "sponsorship.current", "sponsorship.future"}

// Concepts returns a copy so callers cannot mutate the shared vocabulary.
func Concepts() []ConceptDefinition {
	ids := []string{
		"contact.first_name", "contact.last_name", "contact.full_name", "contact.email", "contact.phone", "contact.address", "contact.city", "contact.country", "contact.postcode", "contact.headline", "contact.link",
		"notice", "availability", "start_date", "salary", "relocation.willing", "relocation.locations", "travel", "working_hours", "commute", "work_arrangement",
		"skill", "skill.duration", "skill.proficiency", "language", "language.proficiency", "education.level", "education.subject", "education.institution", "credential", "employment.position", "employment.company", "employment.period", "project", "experience.duration", "experience.production", "prior_employment", "referral", "clearance.current", "clearance.history",
	}
	out := make([]ConceptDefinition, 0, len(ids)+len(countryConcepts)+3)
	for _, id := range ids {
		out = append(out, ConceptDefinition{ID: id, Kind: "fact"})
	}
	for _, id := range countryConcepts {
		out = append(out, ConceptDefinition{ID: id, Kind: "fact", Required: []string{"country"}})
	}
	return append(out, ConceptDefinition{ID: "verification.permission", Kind: "permission"}, ConceptDefinition{ID: "candidate.summary", Kind: "narrative"}, ConceptDefinition{ID: "cover_letter", Kind: "document"})
}

func lookupConcept(id, kind string) (ConceptDefinition, bool) {
	for _, concept := range Concepts() {
		if concept.ID == id && concept.Kind == kind {
			return concept, true
		}
	}
	return ConceptDefinition{}, false
}

func KnownConcept(id, kind string) bool {
	_, ok := lookupConcept(id, kind)
	return ok
}

// HasRequiredQualifiers reports whether a requirement carries every qualifier
// its concept needs. A sponsorship meaning without a country (or the
// @job.country placeholder) must not be answered from the general default,
// because per-country rows can differ from it.
func HasRequiredQualifiers(r Requirement) bool {
	concept, ok := lookupConcept(r.Concept, r.Kind)
	if !ok {
		return false
	}
	for _, key := range concept.Required {
		if strings.TrimSpace(r.Qualifiers[key]) == "" {
			return false
		}
	}
	return true
}
