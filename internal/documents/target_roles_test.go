package documents_test

import (
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/documents"
	"github.com/user/jobifai/internal/domain"
	"testing"
)

func TestTargetRoleDefaultPolicyMatrix(t *testing.T) {
	for _, resume := range []domain.ResumeDocumentMode{"default", "tailor", "site"} {
		for _, cover := range []domain.CoverDocumentMode{"general_default", "when_required", "when_accepted", "skip_optional"} {
			t.Run(string(resume)+"/"+string(cover), func(t *testing.T) {
				in := baseResolveInput()
				in.Caps.CoverOptional = true
				in.Caps.SiteResumePresent = true
				in.Policies.ResumeMode = resume
				in.Policies.CoverMode = cover
				baseline := (documents.Resolver{}).Resolve(in)
				in.TargetRole = &domain.TargetRole{ID: "role", Title: "Coordinator", ResumeVersionID: "role-resume", CoverVersionID: "role-cover"}
				got := (documents.Resolver{}).Resolve(in)
				if resume == "default" {
					require.Equal(t, "role-resume", got.Resume.VersionID)
					require.Equal(t, "target_role_default", got.Resume.PolicyMode)
				} else {
					require.Equal(t, baseline.Resume, got.Resume)
				}
				if cover == "general_default" {
					require.Equal(t, "role-cover", got.Cover.VersionID)
				} else {
					require.Equal(t, baseline.Cover, got.Cover)
				}
				in.TargetRole.ResumeVersionID = ""
				in.TargetRole.CoverVersionID = ""
				require.Equal(t, baseline, (documents.Resolver{}).Resolve(in))
			})
		}
	}
}
func TestTargetRoleOverridesAndCoverCapabilities(t *testing.T) {
	in := baseResolveInput()
	in.Policies.CoverMode = "general_default"
	in.TargetRole = &domain.TargetRole{ResumeVersionID: "rr", CoverVersionID: "rc"}
	in.Caps.CoverOptional = true
	in.Overrides = documents.ApplicationDocumentOverrides{ResumeVersionID: "explicit"}
	got := (documents.Resolver{}).Resolve(in)
	require.Equal(t, "explicit", got.Resume.VersionID)
	require.Equal(t, "rc", got.Cover.VersionID)
	in.Overrides = documents.ApplicationDocumentOverrides{Frozen: true, ResumeVersionID: "approved", CoverVersionID: "approved-cover"}
	got = (documents.Resolver{}).Resolve(in)
	require.Equal(t, "approved", got.Resume.VersionID)
	require.Equal(t, "approved-cover", got.Cover.VersionID)
	in.Overrides = documents.ApplicationDocumentOverrides{}
	in.Caps.CoverOptional = false
	in.Caps.CoverRequired = false
	in.Caps.ResumeFileSlots = 1
	require.True(t, (documents.Resolver{}).Resolve(in).Cover.Skip)
	in.Caps.Detected = false
	require.True(t, (documents.Resolver{}).Resolve(in).Hold)
}
