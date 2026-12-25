package documents

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPDFVerificationCacheKeyChangesForEveryValidationInput(t *testing.T) {
	base := InsertVersionParams{
		RendererVersion: "renderer-a",
		StyleName:       "simple",
		CSSFilePath:     "styles/simple.css",
		CSSSnapshot:     "body { color: black }",
	}
	data := []byte("%PDF-1.4 fixture")
	expected := []string{"Candidate Name", "Role"}
	key := pdfVerificationCacheKey("user-a", data, expected, base, "policy-a", 1024)

	cases := []struct {
		name     string
		userID   string
		data     []byte
		expected []string
		version  InsertVersionParams
		policy   string
		maxBytes int
	}{
		{name: "owner", userID: "user-b", data: data, expected: expected, version: base, policy: "policy-a", maxBytes: 1024},
		{name: "content", userID: "user-a", data: []byte("%PDF-1.5 fixture"), expected: expected, version: base, policy: "policy-a", maxBytes: 1024},
		{name: "expected text", userID: "user-a", data: data, expected: []string{"Candidate Name", "New Role"}, version: base, policy: "policy-a", maxBytes: 1024},
		{name: "renderer", userID: "user-a", data: data, expected: expected, version: withVersion(base, func(p *InsertVersionParams) { p.RendererVersion = "renderer-b" }), policy: "policy-a", maxBytes: 1024},
		{name: "style", userID: "user-a", data: data, expected: expected, version: withVersion(base, func(p *InsertVersionParams) { p.StyleName = "classic" }), policy: "policy-a", maxBytes: 1024},
		{name: "stylesheet path", userID: "user-a", data: data, expected: expected, version: withVersion(base, func(p *InsertVersionParams) { p.CSSFilePath = "styles/classic.css" }), policy: "policy-a", maxBytes: 1024},
		{name: "stylesheet content", userID: "user-a", data: data, expected: expected, version: withVersion(base, func(p *InsertVersionParams) { p.CSSSnapshot = "body { color: navy }" }), policy: "policy-a", maxBytes: 1024},
		{name: "policy", userID: "user-a", data: data, expected: expected, version: base, policy: "policy-b", maxBytes: 1024},
		{name: "size limit", userID: "user-a", data: data, expected: expected, version: base, policy: "policy-a", maxBytes: 2048},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := pdfVerificationCacheKey(tc.userID, tc.data, tc.expected, tc.version, tc.policy, tc.maxBytes)
			require.NotEqual(t, key, got)
		})
	}
}

func withVersion(version InsertVersionParams, change func(*InsertVersionParams)) InsertVersionParams {
	change(&version)
	return version
}

func TestPDFVerificationCacheReusesReportsWithoutSharingMutableIssues(t *testing.T) {
	svc := &Service{Store: NewStore(nil)}
	version := InsertVersionParams{RendererVersion: "renderer-a", StyleName: "simple"}
	data := []byte("not a PDF")
	expected := []string{"Candidate Name"}

	first, hit := svc.verifyPDFWithCache("user-a", data, expected, version)
	require.False(t, hit)
	require.True(t, first.Rejected())

	second, hit := svc.verifyPDFWithCache("user-a", data, expected, version)
	require.True(t, hit)
	require.Equal(t, first, second)
	second.Issues[0].Message = "caller mutation"

	third, hit := svc.verifyPDFWithCache("user-a", data, expected, version)
	require.True(t, hit)
	require.Equal(t, first, third, "cached report slices must not be mutable by callers")

	otherUser, hit := svc.verifyPDFWithCache("user-b", data, expected, version)
	require.False(t, hit, "validation results must not cross user boundaries")
	require.Equal(t, first, otherUser)

	changedStyle := version
	changedStyle.StyleName = "classic"
	_, hit = svc.verifyPDFWithCache("user-a", data, expected, changedStyle)
	require.False(t, hit, "changed style must trigger validation")
}

func TestPDFVerificationCacheIsBoundedAndSkipsOversizedReports(t *testing.T) {
	cache := newPDFVerificationCache(2)
	cache.put("one", PDFReport{Bytes: 1})
	cache.put("two", PDFReport{Bytes: 2})
	_, ok := cache.get("one")
	require.True(t, ok)
	cache.put("three", PDFReport{Bytes: 3})
	_, ok = cache.get("two")
	require.False(t, ok, "least-recently-used entry should be evicted")

	issues := make([]PDFIssue, pdfVerificationCacheableIssues+1)
	cache.put("large-report", PDFReport{Issues: issues})
	_, ok = cache.get("large-report")
	require.False(t, ok, "large reports must not grow the process cache without bound")
}
