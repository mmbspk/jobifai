package answerkit

// ConceptDefinition describes an information requirement, not question wording.
// Resource names such as skills, countries and employers are qualifiers rather
// than new concepts. Unknown concepts stay unresolved until reviewed.
type ConceptDefinition struct {
	ID   string
	Kind string
}

// Concepts returns a copy so callers cannot mutate the shared vocabulary.
func Concepts() []ConceptDefinition {
	ids := []string{
		"contact.first_name", "contact.last_name", "contact.full_name", "contact.email", "contact.phone", "contact.address", "contact.city", "contact.country", "contact.postcode", "contact.headline", "contact.link",
		"notice", "availability", "start_date", "salary", "work_rights.status", "work_rights.visa_type", "work_rights.visa_expiry", "work_rights.restrictions", "sponsorship.current", "sponsorship.future", "relocation.willing", "relocation.locations", "travel", "working_hours", "commute", "work_arrangement",
		"skill", "skill.duration", "skill.proficiency", "language", "language.proficiency", "education.level", "education.subject", "education.institution", "credential", "employment.position", "employment.company", "employment.period", "project", "experience.duration", "experience.production", "prior_employment", "referral", "clearance.current", "clearance.history",
	}
	out := make([]ConceptDefinition, 0, len(ids)+3)
	for _, id := range ids {
		out = append(out, ConceptDefinition{ID: id, Kind: "fact"})
	}
	return append(out, ConceptDefinition{"verification.permission", "permission"}, ConceptDefinition{"candidate.summary", "narrative"}, ConceptDefinition{"cover_letter", "document"})
}

func KnownConcept(id, kind string) bool {
	for _, concept := range Concepts() {
		if concept.ID == id && concept.Kind == kind {
			return true
		}
	}
	return false
}
