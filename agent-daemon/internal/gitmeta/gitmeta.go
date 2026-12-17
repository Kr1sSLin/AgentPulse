package gitmeta

import (
	"bytes"
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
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

var skippedScanDirs = map[string]struct{}{
	".git":         {},
	"node_modules": {},
	"target":       {},
	"dist":         {},
	"build":        {},
	"vendor":       {},
	".venv":        {},
	"venv":         {},
	"__pycache__":  {},
	".idea":        {},
	".vscode":      {},
	".next":        {},
	".nuxt":        {},
	"bin":          {},
	"obj":          {},
}

// CanonicalizeRemoteURL normalizes SSH, HTTPS, HTTP, git:// remote URLs,
// browser repository URLs, or pasted `git clone` commands into canonical
// lowercase "host/owner/repo" format for cross-OS project matching.
func CanonicalizeRemoteURL(raw string) string {
	host, repoPath, preserved := parseRemoteHostAndPath(raw)
	if preserved != "" {
		return preserved
	}
	host = strings.ToLower(host)
	repoPath = strings.ToLower(repoPath)
	if host == "" {
		return repoPath
	}
	if repoPath == "" {
		return host
	}
	return host + "/" + repoPath
}

// ExtractRepoName returns the display-cased repository name from a remote URL when available.
func ExtractRepoName(raw string) string {
	_, repoPath, preserved := parseRemoteHostAndPath(raw)
	if preserved != "" || repoPath == "" {
		return ""
	}
	parts := strings.Split(repoPath, "/")
	if len(parts) == 0 {
		return ""
	}
	return parts[len(parts)-1]
}

func parseRemoteHostAndPath(raw string) (host, repoPath, preserved string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", ""
	}
	s = extractGitCloneTarget(s)
	s = strings.Trim(strings.TrimSpace(s), `"'`)
	if s == "" {
		return "", "", ""
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "root:") || strings.HasPrefix(lower, "commit:") || strings.HasPrefix(lower, "sha1:") || strings.HasPrefix(lower, "sha256:") {
		return "", "", lower
	}

	if idx := strings.IndexAny(s, "?#"); idx >= 0 {
		s = s[:idx]
	}

	var p string
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return "", normalizeFallbackPath(s), ""
		}
		host = u.Hostname()
		p = u.Path
	} else if m := scpStyleRe.FindStringSubmatch(s); m != nil {
		// Distinguish Windows drive letter (e.g. C:\foo) from SCP host:path.
		if len(m[2]) == 1 && (strings.HasPrefix(m[3], `\`) || strings.HasPrefix(m[3], `/`)) {
			return "", normalizeFallbackPath(s), ""
		}
		host = m[2]
		p = m[3]
	} else {
		cleaned := strings.ReplaceAll(strings.TrimSpace(s), `\`, "/")
		cleaned = strings.Trim(cleaned, "/")
		if slashIdx := strings.Index(cleaned, "/"); slashIdx > 0 {
			host = cleaned[:slashIdx]
			p = cleaned[slashIdx+1:]
		} else {
			return "", normalizeFallbackPath(s), ""
		}
	}

	host = strings.TrimSpace(host)
	p = strings.ReplaceAll(p, `\`, "/")
	p = strings.TrimSpace(p)
	p = strings.Trim(p, "/")
	p = stripGitForgeWebSubpath(p)
	if strings.HasSuffix(strings.ToLower(p), ".git") {
		p = p[:len(p)-4]
	}
	p = strings.Trim(p, "/")
	return host, p, ""
}

func extractGitCloneTarget(s string) string {
	fields := strings.Fields(s)
	if len(fields) < 3 || !strings.EqualFold(fields[0], "git") || !strings.EqualFold(fields[1], "clone") {
		return s
	}
	flagsWithValue := map[string]struct{}{
		"-b": {}, "--branch": {},
		"--depth": {}, "--shallow-since": {}, "--shallow-exclude": {},
		"--reference": {}, "--reference-if-able": {},
		"-o": {}, "--origin": {},
		"-u": {}, "--upload-pack": {},
		"-c": {}, "--config": {},
		"--separate-git-dir": {}, "--filter": {}, "--template": {},
		"-j": {}, "--jobs": {},
	}
	for i := 2; i < len(fields); i++ {
		tok := fields[i]
		if tok == "--" {
			if i+1 < len(fields) {
				return fields[i+1]
			}
			break
		}
		if strings.HasPrefix(tok, "-") {
			if !strings.Contains(tok, "=") {
				if _, needsVal := flagsWithValue[tok]; needsVal {
					i++
				}
			}
			continue
		}
		return tok
	}
	return s
}

func stripGitForgeWebSubpath(repoPath string) string {
	rawParts := strings.Split(strings.Trim(repoPath, "/"), "/")
	parts := make([]string, 0, len(rawParts))
	for _, p := range rawParts {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) < 3 {
		return strings.Join(parts, "/")
	}
	for i := 2; i < len(parts); i++ {
		if parts[i] == "-" {
			return strings.Join(parts[:i], "/")
		}
	}
	switch strings.ToLower(parts[2]) {
	case "tree", "blob", "commits", "commit", "pull", "pulls", "issues",
		"releases", "actions", "wiki", "compare", "blame", "raw", "src",
		"merge_requests", "pipelines":
		return strings.Join(parts[:2], "/")
	}
	return strings.Join(parts, "/")
}

func normalizeFallbackPath(s string) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), `\`, "/")
	s = strings.Trim(s, "/")
	if strings.HasSuffix(strings.ToLower(s), ".git") {
		s = s[:len(s)-4]
	}
	return strings.Trim(s, "/")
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
		if name := ExtractRepoName(remoteURL); name != "" {
			info.RepoName = name
		} else if parts := strings.Split(info.Fingerprint, "/"); len(parts) > 0 && parts[len(parts)-1] != "" {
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

// ScanDirForRepos discovers Git repositories at or beneath rootDir up to maxDepth directory levels.
// If rootDir itself is inside a Git repository, it returns that repository directly.
// Otherwise it searches subdirectories without descending inside already-found repositories.
func ScanDirForRepos(rootDir string, maxDepth int) ([]GitInfo, error) {
	rootDir = strings.TrimSpace(rootDir)
	if rootDir == "" {
		return []GitInfo{}, nil
	}
	cleanRoot := filepath.Clean(rootDir)
	st, err := os.Stat(cleanRoot)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		cleanRoot = filepath.Dir(cleanRoot)
	}
	if maxDepth <= 0 {
		maxDepth = 2
	}
	if maxDepth > 5 {
		maxDepth = 5
	}

	// If the chosen directory itself is already inside a Git repository, inspect and return it.
	if selfInfo, _ := InspectDir(cleanRoot); selfInfo != nil && selfInfo.IsGitRepo {
		return []GitInfo{*selfInfo}, nil
	}

	const maxDiscoveredRepos = 200
	results := make([]GitInfo, 0)
	seenRoots := make(map[string]struct{})

	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth > maxDepth || len(results) >= maxDiscoveredRepos {
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, entry := range entries {
			if len(results) >= maxDiscoveredRepos {
				return
			}
			if !entry.IsDir() {
				continue
			}
			name := entry.Name()
			if _, skip := skippedScanDirs[strings.ToLower(name)]; skip {
				continue
			}
			// Skip hidden directories except at depth 0 if user explicitly points at one.
			if strings.HasPrefix(name, ".") {
				continue
			}

			child := filepath.Join(dir, name)
			if hasGitMarker(child) {
				info, _ := InspectDir(child)
				if info != nil && info.IsGitRepo {
					key := strings.ToLower(filepath.ToSlash(filepath.Clean(info.RepoRoot)))
					if _, dup := seenRoots[key]; !dup {
						seenRoots[key] = struct{}{}
						results = append(results, *info)
					}
					continue
				}
			}
			if depth < maxDepth {
				walk(child, depth+1)
			}
		}
	}

	walk(cleanRoot, 1)

	sort.Slice(results, func(i, j int) bool {
		li := strings.ToLower(results[i].RepoName)
		lj := strings.ToLower(results[j].RepoName)
		if li != lj {
			return li < lj
		}
		return results[i].RepoRoot < results[j].RepoRoot
	})
	return results, nil
}

func hasGitMarker(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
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
