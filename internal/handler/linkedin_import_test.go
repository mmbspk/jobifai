package handler

import (
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func TestLinkedInMember(t *testing.T) {
	require.Equal(t, "https://www.linkedin.com/in/a-b/", memberURL("linkedin.com/in/a-b?trk=x"))
	for _, v := range []string{"http://linkedin.com/in/me", "https://linkedin.com.evil.com/in/me", "https://user@linkedin.com/in/me", "linkedin.com/jobs", "linkedin.com/in/a%2Fb", "linkedin.com:443/in/a"} {
		require.Empty(t, memberURL(v))
	}
	require.Empty(t, memberHTML(strings.NewReader("<main><h1>Sign in</h1></main>")))
	require.Equal(t, "Alex\nDeveloper", memberHTML(strings.NewReader(`<main><h1>Alex</h1><section class="experience">Developer<script>secret</script></section><aside>Other</aside></main>`)))
}
