package documents

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/resume"
)

func TestRenderSnapshot_SelectsStoredRendererVersion(t *testing.T) {
	newSnapshot, err := BuildRenderSnapshot("", "")
	require.NoError(t, err)
	require.Equal(t, resume.PDFRendererVersion, newSnapshot.RendererVersion)
	current, err := ParseRenderSnapshot(`{"renderer_version":"jobifai-pdf-v3","section_labels":{"summary":"Saved summary"}}`)
	require.NoError(t, err)
	require.NoError(t, AssertSupportedRenderer(current.RendererVersion))
	options := RenderOptsFromSnapshot(current)
	require.Equal(t, "Saved summary", options.SectionLabels.Summary)
	require.Empty(t, options.SectionOrder, "old snapshots retain legacy rendering order")
	require.Error(t, AssertSupportedRenderer("unknown-renderer"))
	require.Error(t, AssertSupportedRenderer("obsolete-renderer"))
}

func TestRenderSnapshotFreezesSectionOrder(t *testing.T) {
	snap, err := BuildRenderSnapshot("", "")
	require.NoError(t, err)
	snap.SectionOrder, err = resume.OrderedResumeSections([]string{"certifications", "experience"})
	require.NoError(t, err)
	raw, err := snap.JSON()
	require.NoError(t, err)
	stored, err := ParseRenderSnapshot(raw)
	require.NoError(t, err)
	options := RenderOptsFromSnapshot(stored)
	require.Equal(t, snap.SectionOrder, options.SectionOrder)
	options.SectionOrder[0] = "summary"
	require.Equal(t, "certifications", stored.SectionOrder[0], "rendering cannot mutate the snapshot")
	_, err = ParseRenderSnapshot(`{"section_order":["unknown"]}`)
	require.Error(t, err)
	_, err = ParseRenderSnapshot(`{"section_order":["education","education"]}`)
	require.Error(t, err)
}
