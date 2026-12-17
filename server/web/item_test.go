package web

import "testing"

func TestForgeLinksOnlyForAllowlistedHTTPSOriginsAC4(t *testing.T) {
	rev := "0123456789abcdef0123456789abcdef01234567"
	cases := []struct {
		origin, branch, commit string
	}{
		{"https://github.com/orbelle/satelle-2.git", "https://github.com/orbelle/satelle-2/tree/story/sto_1", "https://github.com/orbelle/satelle-2/commit/" + rev},
		{"https://gitlab.com/o/r", "https://gitlab.com/o/r/-/tree/story/sto_1", "https://gitlab.com/o/r/-/commit/" + rev},
		{"https://bitbucket.org/o/r.git", "https://bitbucket.org/o/r/src/story/sto_1", "https://bitbucket.org/o/r/commits/" + rev},
		{"https://dev.azure.com/org/proj/_git/repo", "https://dev.azure.com/org/proj/_git/repo?version=GBstory%2Fsto_1", "https://dev.azure.com/org/proj/_git/repo/commit/" + rev},
		{"javascript:alert(1)//github.com/o/r", "", ""},
		{"http://github.com/o/r.git", "", ""},
		{"https://bob:ghp_secret@github.com/o/r.git", "", ""},
		{"https://git@github.com/o/r.git", "", ""},
		{"git@github.com:o/r.git", "", ""},
		{"https://github.com:8443/o/r", "", ""},
		{"https://evil.example/o/r", "", ""},
		{"https://github.com.evil.example/o/r", "", ""},
		{"https://github.com/o", "", ""},
		{"https://github.com/o/r/extra", "", ""},
		{"https://github.com/o/r?x=1", "", ""},
		{"https://github.com/o/%22onmouseover", "", ""},
		{"", "", ""},
	}
	for _, c := range cases {
		branch, commit := ForgeLinks(c.origin, "story/sto_1", rev)
		if branch != c.branch || commit != c.commit {
			t.Errorf("AC4: %q links %q %q, want %q %q", c.origin, branch, commit, c.branch, c.commit)
		}
	}
	if b, c := ForgeLinks("https://github.com/o/r", "../x", "not-a-sha"); b != "" || c != "" {
		t.Errorf("AC4: an unsafe branch or revision is linked: %q %q", b, c)
	}
}
