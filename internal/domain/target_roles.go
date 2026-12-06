package domain

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
)

func TargetRoleLimit(plan string) int {
	switch plan {
	case QuotaPlanTrial:
		return 2
	case QuotaPlanStarter:
		return 5
	case QuotaPlanPro:
		return 10
	default:
		return 0
	}
}
func RoleTitleKey(title string) string {
	return strings.ToLower(strings.Join(strings.Fields(title), " "))
}

// Legacy titles receive deterministic identities until saved. Explicit identities
// survive renames; positions remains the compatibility projection for search.
func (p *WorkPreferences) NormalizeTargetRoles() {
	if p.TargetRoles == nil {
		p.TargetRoles = []TargetRole{}
		seen := map[string]bool{}
		for _, title := range p.Positions {
			key := RoleTitleKey(title)
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			hash := sha256.Sum256([]byte(key))
			p.TargetRoles = append(p.TargetRoles, TargetRole{ID: "role-" + hex.EncodeToString(hash[:16]), Title: strings.Join(strings.Fields(title), " ")})
		}
	}
	p.Positions = []string{}
	for _, role := range p.TargetRoles {
		p.Positions = append(p.Positions, role.Title)
	}
}
func TargetRolesRevision(roles []TargetRole) string {
	raw, _ := json.Marshal(roles)
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:])
}
func (p WorkPreferences) TargetRoleForKeyword(keyword string) string {
	p.NormalizeTargetRoles()
	for _, role := range p.TargetRoles {
		if RoleTitleKey(role.Title) == RoleTitleKey(keyword) {
			return role.ID
		}
	}
	return ""
}

type targetRoleContextKey struct{}

func WithTargetRole(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, targetRoleContextKey{}, id)
}
func TargetRoleIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(targetRoleContextKey{}).(string)
	return id
}
