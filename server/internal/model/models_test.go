package model

import "testing"

func TestNormalizeGitFingerprint(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "scp ssh",
			raw:  "git@github.com:User/Repo.git",
			want: "github.com/user/repo",
		},
		{
			name: "https with .git",
			raw:  "https://github.com/User/Repo.git",
			want: "github.com/user/repo",
		},
		{
			name: "browser web url with tree branch query and fragment",
			raw:  "https://github.com/KrisDev/AgentPulse/tree/main?tab=readme-ov-file#top",
			want: "github.com/krisdev/agentpulse",
		},
		{
			name: "browser web url with issues path",
			raw:  "https://gitee.com/Org/MyApp/issues/I1234",
			want: "gitee.com/org/myapp",
		},
		{
			name: "gitlab subgroup web url",
			raw:  "https://gitlab.com/Org/SubGroup/Repo/-/merge_requests/12",
			want: "gitlab.com/org/subgroup/repo",
		},
		{
			name: "ssh scheme with port and subgroup",
			raw:  "ssh://git@gitlab.example.com:2222/Org/Sub/Repo.git",
			want: "gitlab.example.com/org/sub/repo",
		},
		{
			name: "git clone command with flags",
			raw:  "git clone --depth 1 -b main https://github.com/KrisDev/AgentPulse.git my-dir",
			want: "github.com/krisdev/agentpulse",
		},
		{
			name: "git clone ssh command",
			raw:  "git clone git@github.com:KrisDev/AgentPulse.git",
			want: "github.com/krisdev/agentpulse",
		},
		{
			name: "root commit hash preserved",
			raw:  "root:ABCDEF1234567890",
			want: "root:abcdef1234567890",
		},
		{
			name: "already normalized",
			raw:  "github.com/user/repo",
			want: "github.com/user/repo",
		},
		{
			name: "empty",
			raw:  "   ",
			want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizeGitFingerprint(tc.raw); got != tc.want {
				t.Fatalf("NormalizeGitFingerprint(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}
