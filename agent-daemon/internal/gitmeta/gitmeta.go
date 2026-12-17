package gitmeta

import (
	"bytes"
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const gitCmdTimeout = 3 * time.Second

// GitInfo contains read-only Git metadata inspected from a local directory.
type GitInfo struct {
	IsGitRepo    bool     `json:"is_git_repo"`
	RepoRoot     string   `json:"repo_root"`
	RemoteURL    string   `json:"remote_url"`
	Fingerprint  string   `json:"fingerprint"`
	RepoName     string   `json:"repo_name"`
	Branch       string   `json:"branch"`
	HeadCommit   string   `json:"head_commit"`
	IsDirty      bool     `json:"is_dirty"`
	TouchedFiles []string `json:"touched_files"`
}

var scpStyleRe = regexp.MustCompile(`^(?:([^@/\s]+)@)?([A-Za-z0-9._-]+):([^/\s].*)$`)

// CanonicalizeRemoteURL normalizes SSH, HTTPS, HTTP, and git:// remote URLs
// into canonical lowercase "host/owner/repo" format for cross-OS project matching.
func CanonicalizeRemoteURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}

	var host, p string

	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return normalizeFallbackPath(s)
		}
		host = u.Hostname()
		p = u.Path
	} else if m := scpStyleRe.FindStringSubmatch(s); m != nil {
		// Distinguish Windows drive letter (e.g. C:\foo) from SCP host:path.
		if len(m[2]) == 1 && (strings.HasPrefix(m[3], `\`) || strings.HasPrefix(m[3], `/`)) {
			return normalizeFallbackPath(s)
		}
		host = m[2]
		p = m[3]
	} else {
		return normalizeFallbackPath(s)
	}

	host = strings.ToLower(strings.TrimSpace(host))
	p = strings.ReplaceAll(p, `\`, "/")
	p = strings.TrimSpace(p)
	p = strings.Trim(p, "/")
	if strings.HasSuffix(strings.ToLower(p), ".git") {
		p = p[:len(p)-4]
	}
	p = strings.Trim(p, "/")
	p = strings.ToLower(p)

	if host == "" {
		return p
	}
	if p == "" {
		return host
	}
	return host + "/" + p
}

func normalizeFallbackPath(s string) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), `\`, "/")
	s = strings.Trim(s, "/")
	if strings.HasSuffix(strings.ToLower(s), ".git") {
		s = s[:len(s)-4]
	}
	return strings.ToLower(strings.Trim(s, "/"))
}

// InspectDir performs read-only git metadata inspection on dir.
// If dir is not inside a git repository or does not exist, it gracefully returns
// a non-git GitInfo with a nil error.
func InspectDir(dir string) (*GitInfo, error) {
	info := &GitInfo{
		TouchedFiles: []string{},
	}
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return info, nil
	}
	cleanDir := filepath.Clean(dir)
	if st, err := os.Stat(cleanDir); err != nil {
		info.RepoName = filepath.Base(cleanDir)
		return info, nil
	} else if !st.IsDir() {
		cleanDir = filepath.Dir(cleanDir)
	}
	info.RepoName = filepath.Base(cleanDir)

	topLevel, err := runGit(cleanDir, "rev-parse", "--show-toplevel")
	if err != nil || topLevel == "" {
		return info, nil
	}

	info.IsGitRepo = true
	info.RepoRoot = filepath.Clean(topLevel)
	info.RepoName = filepath.Base(info.RepoRoot)

	// Remote URL (origin preferred, fallback to first remote).
	remoteURL, err := runGit(info.RepoRoot, "remote", "get-url", "origin")
	if err != nil || remoteURL == "" {
		if remotes, rErr := runGit(info.RepoRoot, "remote"); rErr == nil && remotes != "" {
			first := strings.Fields(remotes)[0]
			if first != "" {
				remoteURL, _ = runGit(info.RepoRoot, "remote", "get-url", first)
			}
		}
	}
	if remoteURL != "" {
		info.RemoteURL = remoteURL
		info.Fingerprint = CanonicalizeRemoteURL(remoteURL)
		if parts := strings.Split(info.Fingerprint, "/"); len(parts) > 0 && parts[len(parts)-1] != "" {
			info.RepoName = parts[len(parts)-1]
		}
	}

	// Fallback fingerprint to root commit SHA when no remote exists.
	if info.Fingerprint == "" {
		if roots, rErr := runGit(info.RepoRoot, "rev-list", "--max-parents=0", "HEAD"); rErr == nil && roots != "" {
			lines := strings.Split(roots, "\n")
			rootSHA := strings.TrimSpace(lines[0])
			if rootSHA != "" {
				info.Fingerprint = "root:" + strings.ToLower(rootSHA)
			}
		}
	}

	if branch, bErr := runGit(info.RepoRoot, "rev-parse", "--abbrev-ref", "HEAD"); bErr == nil {
		info.Branch = branch
	}
	if head, hErr := runGit(info.RepoRoot, "rev-parse", "--short", "HEAD"); hErr == nil {
		info.HeadCommit = head
	}

	if statusOut, sErr := runGitRaw(info.RepoRoot, "status", "--porcelain"); sErr == nil {
		files := parsePorcelainFiles(statusOut)
		info.TouchedFiles = files
		info.IsDirty = len(files) > 0
	}

	return info, nil
}

func parsePorcelainFiles(raw string) []string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(raw, "\n")
	files := make([]string, 0, len(lines))
	seen := make(map[string]struct{})
	for _, line := range lines {
		if len(line) < 4 {
			continue
		}
		// Standard porcelain v1 format: XY <path> (or XY <orig> -> <new>)
		entry := strings.TrimSpace(line[3:])
		if idx := strings.Index(entry, " -> "); idx >= 0 {
			entry = strings.TrimSpace(entry[idx+4:])
		}
		entry = strings.Trim(entry, `"`)
		entry = strings.ReplaceAll(entry, `\`, "/")
		if entry == "" {
			continue
		}
		if _, dup := seen[entry]; !dup {
			seen[entry] = struct{}{}
			files = append(files, entry)
		}
	}
	return files
}

func runGit(dir string, args ...string) (string, error) {
	out, err := runGitRaw(dir, args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

func runGitRaw(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitCmdTimeout)
	defer cancel()

	fullArgs := append([]string{"-C", dir}, args...)
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return stdout.String(), nil
}
