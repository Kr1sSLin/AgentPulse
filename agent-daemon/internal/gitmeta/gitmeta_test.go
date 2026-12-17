package gitmeta

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCanonicalizeRemoteURL(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "scp ssh github with .git",
			raw:  "git@github.com:User/Repo.git",
			want: "github.com/user/repo",
		},
		{
			name: "scp ssh github without .git",
			raw:  "git@github.com:User/Repo",
			want: "github.com/user/repo",
		},
		{
			name: "ssh scheme with port",
			raw:  "ssh://git@gitlab.com:22/User/Repo.git",
			want: "gitlab.com/user/repo",
		},
		{
			name: "ssh scheme with nested subgroups and custom port",
			raw:  "ssh://git@gitlab.example.com:2222/Org/SubGroup/Repo.git/",
			want: "gitlab.example.com/org/subgroup/repo",
		},
		{
			name: "https standard with .git",
			raw:  "https://github.com/User/Repo.git",
			want: "github.com/user/repo",
		},
		{
			name: "https with auth port and trailing slash",
			raw:  "https://token:x-oauth-basic@github.com:443/User/Repo.git/",
			want: "github.com/user/repo",
		},
		{
			name: "http without .git",
			raw:  "http://GitHub.com/User/Repo/",
			want: "github.com/user/repo",
		},
		{
			name: "git scheme",
			raw:  "git://github.com/User/Repo.git",
			want: "github.com/user/repo",
		},
		{
			name: "whitespace around url",
			raw:  "  https://github.com/AgentPulse/Core.git  \n",
			want: "github.com/agentpulse/core",
		},
		{
			name: "browser url with tree subpath query and fragment",
			raw:  "https://github.com/KrisDev/AgentPulse/tree/main?tab=readme#top",
			want: "github.com/krisdev/agentpulse",
		},
		{
			name: "gitlab subgroup web url",
			raw:  "https://gitlab.com/Org/SubGroup/Repo/-/tree/main",
			want: "gitlab.com/org/subgroup/repo",
		},
		{
			name: "pasted git clone command",
			raw:  "git clone --depth 1 -b dev git@github.com:KrisDev/AgentPulse.git local-dir",
			want: "github.com/krisdev/agentpulse",
		},
		{
			name: "root commit hash preserved",
			raw:  "root:ABCDEF123456",
			want: "root:abcdef123456",
		},
		{
			name: "empty",
			raw:  "",
			want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := CanonicalizeRemoteURL(tc.raw)
			if got != tc.want {
				t.Fatalf("CanonicalizeRemoteURL(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestInspectDirNonGitAndGitRepo(t *testing.T) {
	// 1. Non-git directory returns gracefully with IsGitRepo=false.
	nonGitDir := t.TempDir()
	info, err := InspectDir(nonGitDir)
	if err != nil {
		t.Fatalf("InspectDir non-git returned unexpected error: %v", err)
	}
	if info.IsGitRepo {
		t.Fatalf("expected IsGitRepo=false for non-git dir")
	}
	if info.Fingerprint != "" {
		t.Fatalf("expected empty fingerprint for non-git dir, got %q", info.Fingerprint)
	}

	// Ensure git binary is available before running real repo checks.
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not in PATH")
	}

	// 2. Real git repo WITHOUT remote -> fallback to root:<root_commit_sha>.
	repoDir := t.TempDir()
	mustGit(t, repoDir, "init", "-b", "main")
	mustGit(t, repoDir, "config", "user.email", "test@agentpulse.local")
	mustGit(t, repoDir, "config", "user.name", "AgentPulse Test")

	readmePath := filepath.Join(repoDir, "README.md")
	if err := os.WriteFile(readmePath, []byte("# Hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, repoDir, "add", "README.md")
	mustGit(t, repoDir, "commit", "-m", "initial commit")

	// Check clean repo without remote.
	info, err = InspectDir(repoDir)
	if err != nil {
		t.Fatalf("InspectDir repo without remote failed: %v", err)
	}
	if !info.IsGitRepo {
		t.Fatalf("expected IsGitRepo=true")
	}
	if !strings.HasPrefix(info.Fingerprint, "root:") || len(info.Fingerprint) < 45 {
		t.Fatalf("expected root:<sha> fingerprint, got %q", info.Fingerprint)
	}
	if info.Branch != "main" {
		t.Fatalf("expected branch main, got %q", info.Branch)
	}
	if info.HeadCommit == "" {
		t.Fatalf("expected non-empty HeadCommit")
	}
	if info.IsDirty {
		t.Fatalf("expected clean repo, got IsDirty=true (touched=%v)", info.TouchedFiles)
	}

	// 3. Add remote origin and make repo dirty (modified + untracked file) and inspect from subdir.
	mustGit(t, repoDir, "remote", "add", "origin", "git@github.com:KrisDev/AgentPulse.git")
	if err := os.WriteFile(readmePath, []byte("# Hello Updated\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	subDir := filepath.Join(repoDir, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	newFile := filepath.Join(subDir, "notes.txt")
	if err := os.WriteFile(newFile, []byte("untracked\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	info, err = InspectDir(subDir)
	if err != nil {
		t.Fatalf("InspectDir subdir failed: %v", err)
	}
	if !info.IsGitRepo {
		t.Fatalf("expected IsGitRepo=true")
	}
	if info.Fingerprint != "github.com/krisdev/agentpulse" {
		t.Fatalf("expected fingerprint github.com/krisdev/agentpulse, got %q", info.Fingerprint)
	}
	if info.RepoName != "AgentPulse" {
		t.Fatalf("expected preserved repo name AgentPulse, got %q", info.RepoName)
	}
	if !info.IsDirty {
		t.Fatalf("expected IsDirty=true")
	}
	if len(info.TouchedFiles) < 2 {
		t.Fatalf("expected at least 2 touched files, got %v", info.TouchedFiles)
	}
}

func TestScanDirForRepos(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not in PATH")
	}

	workspace := t.TempDir()
	// Repo A: has remote origin
	repoA := filepath.Join(workspace, "alpha-app")
	if err := os.MkdirAll(repoA, 0o755); err != nil {
		t.Fatal(err)
	}
	mustGit(t, repoA, "init", "-b", "main")
	mustGit(t, repoA, "remote", "add", "origin", "https://github.com/KrisDev/AlphaApp.git")

	// Repo B: local-only repo (no remote, has root commit) nested inside group/
	repoB := filepath.Join(workspace, "group", "beta-local")
	if err := os.MkdirAll(repoB, 0o755); err != nil {
		t.Fatal(err)
	}
	mustGit(t, repoB, "init", "-b", "main")
	mustGit(t, repoB, "config", "user.email", "test@agentpulse.local")
	mustGit(t, repoB, "config", "user.name", "AgentPulse Test")
	if err := os.WriteFile(filepath.Join(repoB, "README.md"), []byte("beta\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, repoB, "add", "README.md")
	mustGit(t, repoB, "commit", "-m", "init")

	// Ignored directory inside node_modules should not be scanned
	ignoredRepo := filepath.Join(workspace, "node_modules", "ignored-pkg")
	if err := os.MkdirAll(ignoredRepo, 0o755); err != nil {
		t.Fatal(err)
	}
	mustGit(t, ignoredRepo, "init", "-b", "main")

	repos, err := ScanDirForRepos(workspace, 2)
	if err != nil {
		t.Fatalf("ScanDirForRepos failed: %v", err)
	}
	if len(repos) != 2 {
		t.Fatalf("expected 2 discovered repos, got %d: %+v", len(repos), repos)
	}
	if repos[0].Fingerprint != "github.com/krisdev/alphaapp" || repos[0].RepoName != "AlphaApp" {
		t.Fatalf("unexpected first repo: %+v", repos[0])
	}
	if !strings.HasPrefix(repos[1].Fingerprint, "root:") || repos[1].RepoName != "beta-local" {
		t.Fatalf("unexpected second repo: %+v", repos[1])
	}

	// Scanning directly inside a git repo returns that repo itself
	single, err := ScanDirForRepos(repoA, 2)
	if err != nil {
		t.Fatalf("ScanDirForRepos(repoA) failed: %v", err)
	}
	if len(single) != 1 || single[0].Fingerprint != "github.com/krisdev/alphaapp" {
		t.Fatalf("expected single repoA result, got %+v", single)
	}
}

func mustGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}
