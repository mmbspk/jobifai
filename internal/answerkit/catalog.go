package answerkit

import "strings"

// ConceptDefinition describes an information requirement, not question wording.
// Resource names such as skills, countries and employers are qualifiers rather
// than new concepts. Unknown concepts stay unresolved until reviewed. Unit is
// the default unit a question about this concept is answered in. Required
// lists qualifiers a requirement must carry before it may be answered or
// shared; work rights and sponsorship always depend on a country.
type ConceptDefinition struct {
	ID       string
	Kind     string
	Unit     string
	Required []string
}

var factConcepts = []string{
	// Contact and identity details supplied in the profile.
	"contact.first_name", "contact.last_name", "contact.full_name", "contact.email", "contact.phone", "contact.address", "contact.city", "contact.country", "contact.postcode", "contact.headline", "contact.link",
	// Availability, pay and work conditions.
	"notice", "availability", "start_date", "salary", "travel", "working_hours", "commute", "work_arrangement", "shift.availability", "employment.type",
	"relocation.willing", "relocation.locations",
	// Skills, languages, education and credentials, across professions.
	"skill", "skill.proficiency", "language", "language.proficiency", "education.level", "education.subject", "education.institution", "education.completed",
	"credential", "licence.driver", "licence.professional", "registration.professional", "vehicle.access", "equipment.operation",
	// Employment history.
	"employment.position", "employment.company", "employment.period", "employment.current", "project", "experience.production", "prior_employment", "referral",
	// Checks the candidate holds. Holding a check is a fact; permission to run
	// one is verification.permission and needs explicit confirmation.
	"clearance.current", "clearance.history", "check.police", "check.working_with_children",
}

// Work rights and sponsorship always depend on a country.
var countryConcepts = []string{"work_rights.status", "work_rights.visa_type", "work_rights.visa_expiry", "work_rights.restrictions", "sponsorship.current", "sponsorship.future"}

var durationConcepts = []string{"skill.duration", "experience.duration"}

// Concepts returns a copy so callers cannot mutate the shared vocabulary.
func Concepts() []ConceptDefinition {
	out := make([]ConceptDefinition, 0, len(factConcepts)+len(countryConcepts)+len(durationConcepts)+3)
	for _, id := range factConcepts {
		out = append(out, ConceptDefinition{ID: id, Kind: "fact"})
	}
	for _, id := range countryConcepts {
		out = append(out, ConceptDefinition{ID: id, Kind: "fact", Required: []string{"country"}})
	}
	for _, id := range durationConcepts {
		out = append(out, ConceptDefinition{ID: id, Kind: "fact", Unit: "years"})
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

// EffectiveUnit is the unit a question is answered in: the control's own
// unit, else the requirement's stated unit, else the concept default.
func EffectiveUnit(req Requirement, control ControlSpec) string {
	if control.Unit != "" {
		return control.Unit
	}
	if req.Unit != "" {
		return req.Unit
	}
	concept, _ := lookupConcept(req.Concept, req.Kind)
	return concept.Unit
}
