export interface ParsedGitRepo {
  fingerprint: string;
  repoName: string;
  rawInput: string;
  normalizedFromUrl: boolean;
  isRootHash: boolean;
}

export interface ParsedGitConfigResult {
  remoteName: string;
  remoteUrl: string;
  parsed: ParsedGitRepo;
}

const CLONE_FLAGS_WITH_VALUE = new Set([
  '-b',
  '--branch',
  '--depth',
  '--shallow-since',
  '--shallow-exclude',
  '--reference',
  '--reference-if-able',
  '-o',
  '--origin',
  '-u',
  '--upload-pack',
  '-c',
  '--config',
  '--separate-git-dir',
  '--filter',
  '--template',
  '-j',
  '--jobs',
]);

const FORGE_WEB_SUBPATHS = new Set([
  'tree',
  'blob',
  'commits',
  'commit',
  'pull',
  'pulls',
  'issues',
  'releases',
  'actions',
  'wiki',
  'compare',
  'blame',
  'raw',
  'src',
  'merge_requests',
  'pipelines',
]);

function extractGitCloneTarget(input: string): string {
  const fields = input.trim().split(/\s+/).filter(Boolean);
  if (
    fields.length < 3 ||
    fields[0].toLowerCase() !== 'git' ||
    fields[1].toLowerCase() !== 'clone'
  ) {
    return input;
  }
  for (let i = 2; i < fields.length; i += 1) {
    const tok = fields[i];
    if (tok === '--') {
      return i + 1 < fields.length ? fields[i + 1] : input;
    }
    if (tok.startsWith('-')) {
      if (!tok.includes('=') && CLONE_FLAGS_WITH_VALUE.has(tok)) {
        i += 1;
      }
      continue;
    }
    return tok;
  }
  return input;
}

function stripQuotes(s: string): string {
  return s.trim().replace(/^["']+|["']+$/g, '').trim();
}

function stripGitForgeWebSubpath(repoPath: string): string {
  const parts = repoPath
    .replace(/^\/+|\/+$/g, '')
    .split('/')
    .filter(Boolean);
  if (parts.length < 3) {
    return parts.join('/');
  }
  for (let i = 2; i < parts.length; i += 1) {
    if (parts[i] === '-') {
      return parts.slice(0, i).join('/');
    }
  }
  if (FORGE_WEB_SUBPATHS.has(parts[2].toLowerCase())) {
    return parts.slice(0, 2).join('/');
  }
  return parts.join('/');
}

function isAllDigits(s: string): boolean {
  return /^\d+$/.test(s);
}

/**
 * Parses any Git repository URL (HTTPS/HTTP/SSH/git://), browser page URL,
 * pasted `git clone ...` command, canonical fingerprint, or `root:<sha>` hash
 * into a unified fingerprint and display-cased repository name.
 * Matches server `model.NormalizeGitFingerprint` and daemon `gitmeta.CanonicalizeRemoteURL`.
 */
export function parseGitRepoInput(raw: string): ParsedGitRepo {
  const trimmed = raw.trim();
  if (!trimmed) {
    return {
      fingerprint: '',
      repoName: '',
      rawInput: raw,
      normalizedFromUrl: false,
      isRootHash: false,
    };
  }

  let s = stripQuotes(extractGitCloneTarget(trimmed));
  if (!s) {
    return {
      fingerprint: '',
      repoName: '',
      rawInput: raw,
      normalizedFromUrl: false,
      isRootHash: false,
    };
  }

  const lowerInit = s.toLowerCase();
  if (
    lowerInit.startsWith('root:') ||
    lowerInit.startsWith('commit:') ||
    lowerInit.startsWith('sha1:') ||
    lowerInit.startsWith('sha256:')
  ) {
    return {
      fingerprint: lowerInit,
      repoName: '',
      rawInput: raw,
      normalizedFromUrl: lowerInit !== trimmed,
      isRootHash: true,
    };
  }

  const qIdx = s.search(/[?#]/);
  if (qIdx >= 0) {
    s = s.slice(0, qIdx);
  }

  let host = '';
  let repoPath = '';

  const schemeMatch = s.match(/^(https?|ssh|git):\/\/(.*)$/i);
  if (schemeMatch) {
    let rest = schemeMatch[2];
    const firstSlash = rest.indexOf('/');
    const authority = firstSlash >= 0 ? rest.slice(0, firstSlash) : rest;
    repoPath = firstSlash >= 0 ? rest.slice(firstSlash + 1) : '';

    // Strip userinfo (e.g. git@ or token:x-oauth-basic@)
    const atIdx = authority.lastIndexOf('@');
    let hostPort = atIdx >= 0 ? authority.slice(atIdx + 1) : authority;
    // Strip :port (excluding IPv6 bracket hosts)
    if (hostPort.startsWith('[')) {
      const endBracket = hostPort.indexOf(']');
      host = endBracket >= 0 ? hostPort.slice(1, endBracket) : hostPort;
    } else {
      const colonIdx = hostPort.indexOf(':');
      host = colonIdx >= 0 ? hostPort.slice(0, colonIdx) : hostPort;
    }
  } else {
    // Strip userinfo before first '/' or ':'
    const atIdx = s.indexOf('@');
    const firstSlash = s.indexOf('/');
    const firstColon = s.indexOf(':');
    if (
      atIdx >= 0 &&
      (firstSlash === -1 || atIdx < firstSlash) &&
      (firstColon === -1 || atIdx < firstColon)
    ) {
      s = s.slice(atIdx + 1);
    }

    // Handle SCP-like "host:owner/repo" or "host:port/owner/repo" (but not Windows "C:\foo")
    const colonIdx = s.indexOf(':');
    const slashIdx = s.indexOf('/');
    const isWindowsDrive =
      colonIdx === 1 && (s[2] === '\\' || s[2] === '/');

    if (!isWindowsDrive && colonIdx > 0 && (slashIdx === -1 || colonIdx < slashIdx)) {
      host = s.slice(0, colonIdx);
      const rest = s.slice(colonIdx + 1);
      const nextSlash = rest.indexOf('/');
      if (nextSlash > 0 && isAllDigits(rest.slice(0, nextSlash))) {
        repoPath = rest.slice(nextSlash + 1);
      } else {
        repoPath = rest.replace(/^\/+/, '');
      }
    } else {
      const normalizedSlashes = s.replace(/\\/g, '/').replace(/^\/+|\/+$/g, '');
      const idx = normalizedSlashes.indexOf('/');
      if (idx > 0) {
        host = normalizedSlashes.slice(0, idx);
        repoPath = normalizedSlashes.slice(idx + 1);
      } else {
        repoPath = normalizedSlashes;
      }
    }
  }

  host = host.trim();
  repoPath = repoPath.replace(/\\/g, '/').trim().replace(/^\/+|\/+$/g, '');
  repoPath = stripGitForgeWebSubpath(repoPath);
  if (repoPath.toLowerCase().endsWith('.git')) {
    repoPath = repoPath.slice(0, -4);
  }
  repoPath = repoPath.replace(/^\/+|\/+$/g, '');

  const pathParts = repoPath.split('/').filter(Boolean);
  const repoName = pathParts.length > 0 ? pathParts[pathParts.length - 1] : '';

  const lowerHost = host.toLowerCase();
  const lowerPath = repoPath.toLowerCase();
  const fingerprint = lowerHost
    ? lowerPath
      ? `${lowerHost}/${lowerPath}`
      : lowerHost
    : lowerPath;

  return {
    fingerprint,
    repoName,
    rawInput: raw,
    normalizedFromUrl: Boolean(fingerprint) && fingerprint !== trimmed,
    isRootHash: false,
  };
}

/**
 * Parses a local `.git/config` file entirely client-side to extract the remote URL
 * (`origin` preferred, falling back to the first `[remote "..."]` section).
 */
export function parseGitConfigText(configText: string): ParsedGitConfigResult | null {
  const lines = configText.replace(/\r\n/g, '\n').split('\n');
  let currentRemote: string | null = null;
  const remotes: Array<{ name: string; url: string }> = [];

  for (const rawLine of lines) {
    const line = rawLine.trim();
    if (!line || line.startsWith('#') || line.startsWith(';')) {
      continue;
    }
    const sectionMatch = line.match(/^\[([^\]]+)\]$/);
    if (sectionMatch) {
      const header = sectionMatch[1].trim();
      const remoteMatch = header.match(/^remote\s+"([^"]+)"$/i);
      currentRemote = remoteMatch ? remoteMatch[1] : null;
      continue;
    }
    if (currentRemote) {
      const kvMatch = line.match(/^url\s*=\s*(.+)$/i);
      if (kvMatch) {
        let val = kvMatch[1].trim();
        // Strip unquoted trailing comments
        if (!val.startsWith('"') && !val.startsWith("'")) {
          const commentIdx = val.search(/\s+[#;]/);
          if (commentIdx >= 0) {
            val = val.slice(0, commentIdx).trim();
          }
        }
        val = stripQuotes(val);
        if (val) {
          remotes.push({ name: currentRemote, url: val });
        }
      }
    }
  }

  if (remotes.length === 0) {
    return null;
  }

  const preferred =
    remotes.find((r) => r.name.toLowerCase() === 'origin') ?? remotes[0];
  return {
    remoteName: preferred.name,
    remoteUrl: preferred.url,
    parsed: parseGitRepoInput(preferred.url),
  };
}

export function normalizeWorkspacePathKey(p: string): string {
  const clean = p.trim().replace(/\\/g, '/').replace(/\/+$/, '');
  // Treat Windows drive paths case-insensitively
  return /^[a-zA-Z]:/.test(clean) ? clean.toLowerCase() : clean;
}
