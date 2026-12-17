#!/usr/bin/env node
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const ROOT = path.resolve(__dirname, '..');
const DESKTOP_DIR = path.join(ROOT, 'desktop');
const TAURI_DIR = path.join(DESKTOP_DIR, 'src-tauri');
const SRC_DIR = path.join(TAURI_DIR, 'src');
const ICONS_DIR = path.join(TAURI_DIR, 'icons');
const BINARIES_DIR = path.join(TAURI_DIR, 'binaries');
const CONTRACTS_TS = path.join(ROOT, 'shared', 'contracts.ts');

let passed = 0;
const failures = [];

function check(name, fn) {
  try {
    fn();
    passed += 1;
    console.log(`  [PASS] ${name}`);
  } catch (err) {
    failures.push({ name, message: err instanceof Error ? err.message : String(err) });
    console.error(`  [FAIL] ${name}: ${err instanceof Error ? err.message : String(err)}`);
  }
}

function assert(cond, msg) {
  if (!cond) {
    throw new Error(msg);
  }
}

function readUtf8(filePath) {
  assert(fs.existsSync(filePath), `File missing: ${path.relative(ROOT, filePath)}`);
  return fs.readFileSync(filePath, 'utf8');
}

function parseInterfaceFields(tsSource, interfaceName) {
  const re = new RegExp(`export\\s+interface\\s+${interfaceName}\\s*\\{([\\s\\S]*?)\\n\\}`);
  const m = tsSource.match(re);
  assert(m, `Could not find interface ${interfaceName} in shared/contracts.ts`);
  const fields = [];
  for (const rawLine of m[1].split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line || line.startsWith('//')) continue;
    const fm = line.match(/^([a-zA-Z0-9_]+)\??\s*:/);
    if (fm) fields.push(fm[1]);
  }
  assert(fields.length > 0, `Parsed 0 fields for interface ${interfaceName}`);
  return fields;
}

function parseRustStructBody(rustSource, structName) {
  const re = new RegExp(`pub\\s+struct\\s+${structName}\\s*\\{([\\s\\S]*?)\\n\\}`);
  const m = rustSource.match(re);
  assert(m, `Could not find pub struct ${structName}`);
  return m[1];
}

// Rust-aware lexical scanner:
// - Strips line comments, nested block comments, normal strings, raw strings, and char literals
//   while preserving Rust lifetimes ('a, 'static, 'de).
// - Checks delimiter balance for (), {}, [] and returns code-only text for macro checks.
function scanRustSource(fileLabel, src) {
  const stack = [];
  const pairs = { '(': ')', '{': '}', '[': ']' };
  const closers = new Set([')', '}', ']']);
  let codeOnly = '';
  let line = 1;
  let i = 0;

  while (i < src.length) {
    const ch = src[i];
    const next = src[i + 1];

    if (ch === '\n') {
      line += 1;
      codeOnly += '\n';
      i += 1;
      continue;
    }

    // Line comment
    if (ch === '/' && next === '/') {
      i += 2;
      while (i < src.length && src[i] !== '\n') i += 1;
      continue;
    }

    // Nested block comment
    if (ch === '/' && next === '*') {
      let depth = 1;
      i += 2;
      while (i < src.length && depth > 0) {
        if (src[i] === '\n') line += 1;
        if (src[i] === '/' && src[i + 1] === '*') {
          depth += 1;
          i += 2;
        } else if (src[i] === '*' && src[i + 1] === '/') {
          depth -= 1;
          i += 2;
        } else {
          i += 1;
        }
      }
      assert(depth === 0, `${fileLabel}: unterminated block comment`);
      continue;
    }

    // Raw string literals: r"...", r#"..."#, br"...", br#"..."#
    if (
      (ch === 'r' && (next === '"' || next === '#')) ||
      (ch === 'b' && next === 'r' && (src[i + 2] === '"' || src[i + 2] === '#'))
    ) {
      let j = ch === 'b' ? i + 2 : i + 1;
      let hashes = 0;
      while (j < src.length && src[j] === '#') {
        hashes += 1;
        j += 1;
      }
      if (src[j] === '"') {
        j += 1;
        const closing = '"' + '#'.repeat(hashes);
        let closed = false;
        while (j < src.length) {
          if (src[j] === '\n') line += 1;
          if (src.startsWith(closing, j)) {
            j += closing.length;
            closed = true;
            break;
          }
          j += 1;
        }
        assert(closed, `${fileLabel}: unterminated raw string literal near line ${line}`);
        i = j;
        continue;
      }
    }

    // Normal string literal or byte string literal
    if (ch === '"' || (ch === 'b' && next === '"')) {
      i += ch === 'b' ? 2 : 1;
      let closed = false;
      while (i < src.length) {
        if (src[i] === '\n') line += 1;
        if (src[i] === '\\') {
          i += 2;
          continue;
        }
        if (src[i] === '"') {
          i += 1;
          closed = true;
          break;
        }
        i += 1;
      }
      assert(closed, `${fileLabel}: unterminated string literal near line ${line}`);
      continue;
    }

    // Char literal vs lifetime ('a, 'static, 'de, '_)
    if (ch === '\'') {
      // Escaped char literal like '\n', '\'', '\x7f', '\u{1234}'
      if (next === '\\') {
        let j = i + 2;
        while (j < src.length && src[j] !== '\'' && src[j] !== '\n') j += 1;
        assert(src[j] === '\'', `${fileLabel}: unterminated escaped char literal at line ${line}`);
        i = j + 1;
        continue;
      }
      // Single-char literal like 'a'
      if (i + 2 < src.length && src[i + 2] === '\'' && next !== '\n') {
        i += 3;
        continue;
      }
      // Otherwise it is a Rust lifetime token ('a, 'static, '_)
      codeOnly += ch;
      i += 1;
      continue;
    }

    if (pairs[ch]) {
      stack.push({ ch, expected: pairs[ch], line });
    } else if (closers.has(ch)) {
      const top = stack.pop();
      assert(
        top && top.expected === ch,
        `${fileLabel}: mismatched '${ch}' at line ${line}` +
          (top ? ` (expected '${top.expected}' for '${top.ch}' opened at line ${top.line})` : ' (stack empty)')
      );
    }

    codeOnly += ch;
    i += 1;
  }

  assert(
    stack.length === 0,
    `${fileLabel}: unclosed '${stack[stack.length - 1]?.ch}' opened at line ${stack[stack.length - 1]?.line}`
  );

  return codeOnly;
}

console.log('=== AgentPulse Desktop (Tauri v2) Verification Suite ===\n');

// -----------------------------------------------------------------------------
// 1. Tauri v2 Manifests, Cargo.toml & Capabilities
// -----------------------------------------------------------------------------
console.log('1. Tauri v2 Configuration & Capabilities');

let tauriConf;
check('desktop/package.json has @tauri-apps/cli', () => {
  const pkg = JSON.parse(readUtf8(path.join(DESKTOP_DIR, 'package.json')));
  assert(
    pkg.devDependencies?.['@tauri-apps/cli'] || pkg.dependencies?.['@tauri-apps/cli'],
    'Missing @tauri-apps/cli dependency in desktop/package.json'
  );
  assert(pkg.scripts?.build?.includes('tauri build'), 'Missing tauri build script');
});

check('desktop/src-tauri/Cargo.toml declares Tauri v2 with tray-icon and dependencies', () => {
  const cargo = readUtf8(path.join(TAURI_DIR, 'Cargo.toml'));
  assert(/tauri\s*=\s*\{[^}]*version\s*=\s*"2"[^}]*tray-icon/.test(cargo), 'Cargo.toml must enable tauri v2 tray-icon feature');
  assert(/tauri-build\s*=\s*\{[^}]*version\s*=\s*"2"/.test(cargo), 'Cargo.toml must depend on tauri-build v2');
  assert(/serde\s*=/.test(cargo) && /serde_json\s*=/.test(cargo), 'Cargo.toml must include serde and serde_json');
  assert(/winreg\s*=/.test(cargo), 'Cargo.toml must include winreg for Windows HKCU Run autostart');
});

check('desktop/src-tauri/build.rs invokes tauri_build::build()', () => {
  const buildRs = readUtf8(path.join(TAURI_DIR, 'build.rs'));
  assert(buildRs.includes('tauri_build::build()'), 'build.rs must invoke tauri_build::build()');
});

check('desktop/src-tauri/tauri.conf.json has valid v2 schema, frontendDist, devUrl & externalBin', () => {
  tauriConf = JSON.parse(readUtf8(path.join(TAURI_DIR, 'tauri.conf.json')));
  assert(tauriConf.build?.frontendDist === '../../web/dist', `Expected frontendDist "../../web/dist", got "${tauriConf.build?.frontendDist}"`);
  assert(tauriConf.build?.devUrl === 'http://localhost:5173', `Expected devUrl "http://localhost:5173", got "${tauriConf.build?.devUrl}"`);
  assert(
    Array.isArray(tauriConf.bundle?.externalBin) && tauriConf.bundle.externalBin.includes('binaries/agentpulse'),
    'bundle.externalBin must include "binaries/agentpulse"'
  );
  assert(
    Array.isArray(tauriConf.app?.windows) && tauriConf.app.windows.some((w) => w.label === 'main'),
    'app.windows must define a "main" window'
  );
  assert(Array.isArray(tauriConf.bundle?.icon) && tauriConf.bundle.icon.length >= 5, 'bundle.icon must declare desktop icon set');
  for (const relIcon of tauriConf.bundle.icon) {
    assert(fs.existsSync(path.join(TAURI_DIR, relIcon)), `Configured bundle icon missing: ${relIcon}`);
  }
});

check('desktop/src-tauri/capabilities/default.json defines valid main window capabilities', () => {
  const cap = JSON.parse(readUtf8(path.join(TAURI_DIR, 'capabilities', 'default.json')));
  assert(cap.identifier === 'default', 'capabilities/default.json identifier must be "default"');
  assert(Array.isArray(cap.windows) && cap.windows.includes('main'), 'capabilities must target "main" window');
  assert(Array.isArray(cap.permissions) && cap.permissions.includes('core:default'), 'capabilities must include "core:default"');
});

// -----------------------------------------------------------------------------
// 2. Cross-End IPC Contract Alignment (shared/contracts.ts <-> Rust)
// -----------------------------------------------------------------------------
console.log('\n2. Cross-End IPC Contract Alignment (shared/contracts.ts <-> Rust)');

const contractsSrc = readUtf8(CONTRACTS_TS);
const commandsRs = readUtf8(path.join(SRC_DIR, 'commands.rs'));
const libRs = readUtf8(path.join(SRC_DIR, 'lib.rs'));
const sidecarRs = readUtf8(path.join(SRC_DIR, 'sidecar.rs'));
const trayRs = readUtf8(path.join(SRC_DIR, 'tray.rs'));
const autostartRs = readUtf8(path.join(SRC_DIR, 'autostart.rs'));
const mcpSnippetsRs = readUtf8(path.join(SRC_DIR, 'mcp_snippets.rs'));

let frozenCommands = [];
check('Parse TAURI_COMMANDS from shared/contracts.ts', () => {
  const m = contractsSrc.match(/export\s+const\s+TAURI_COMMANDS\s*=\s*\{([\s\S]*?)\}\s*as\s+const/);
  assert(m, 'Could not locate TAURI_COMMANDS in shared/contracts.ts');
  for (const match of m[1].matchAll(/:\s*['"]([a-z0-9_]+)['"]/g)) {
    frozenCommands.push(match[1]);
  }
  assert(frozenCommands.length === 9, `Expected 9 frozen TAURI_COMMANDS, found ${frozenCommands.length}`);
});

check('Rust commands.rs #[tauri::command] functions match TAURI_COMMANDS 100%', () => {
  const rustCommands = [];
  const re = /#\[tauri::command\]\s*pub\s+(?:async\s+)?fn\s+([a-zA-Z0-9_]+)/g;
  for (const m of commandsRs.matchAll(re)) {
    rustCommands.push(m[1]);
  }
  const missing = frozenCommands.filter((c) => !rustCommands.includes(c));
  const extra = rustCommands.filter((c) => !frozenCommands.includes(c));
  assert(missing.length === 0, `Missing #[tauri::command] in commands.rs: ${missing.join(', ')}`);
  assert(extra.length === 0, `Unexpected #[tauri::command] in commands.rs: ${extra.join(', ')}`);
});

check('Rust lib.rs tauri::generate_handler![...] registers all 9 TAURI_COMMANDS', () => {
  const handlerMatch = libRs.match(/tauri::generate_handler!\s*\[([\s\S]*?)\]/);
  assert(handlerMatch, 'Could not locate tauri::generate_handler![...] in lib.rs');
  const registered = handlerMatch[1]
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean)
    .map((s) => s.split('::').pop());
  const missing = frozenCommands.filter((c) => !registered.includes(c));
  const extra = registered.filter((c) => !frozenCommands.includes(c));
  assert(missing.length === 0, `Commands missing from generate_handler!: ${missing.join(', ')}`);
  assert(extra.length === 0, `Unexpected commands in generate_handler!: ${extra.join(', ')}`);
});

check('Rust DTO structs match frozen TypeScript interfaces (DaemonRuntimeStatus, LocalDaemonConfig, LocalGitRepoInfo, MCPSnippets)', () => {
  const checkStruct = (ifaceName, rustSrc, structName) => {
    const tsFields = parseInterfaceFields(contractsSrc, ifaceName);
    const body = parseRustStructBody(rustSrc, structName);
    for (const field of tsFields) {
      const fieldRe = new RegExp(`pub\\s+${field}\\s*:`);
      assert(fieldRe.test(body), `Rust struct ${structName} is missing field "${field}" from ${ifaceName}`);
    }
  };
  checkStruct('DaemonRuntimeStatus', sidecarRs, 'DaemonRuntimeStatus');
  checkStruct('LocalDaemonConfig', sidecarRs, 'LocalDaemonConfig');
  checkStruct('LocalGitRepoInfo', sidecarRs, 'LocalGitRepoInfo');
  checkStruct('MCPSnippets', mcpSnippetsRs, 'MCPSnippets');
});

check('Core desktop behaviors present (daemon://status, CREATE_NO_WINDOW, CloseRequested hide, tray menu, OS autostart)', () => {
  assert(sidecarRs.includes('"daemon://status"'), 'sidecar.rs must emit "daemon://status"');
  assert(sidecarRs.includes('CREATE_NO_WINDOW'), 'sidecar.rs must hide Windows console via CREATE_NO_WINDOW');
  assert(sidecarRs.includes('"status"') && sidecarRs.includes('"--json"'), 'sidecar.rs must poll `agentpulse status --json`');
  assert(sidecarRs.includes('"sync"') && sidecarRs.includes('"--force"'), 'sidecar.rs must trigger `agentpulse sync --force`');
  assert(
    libRs.includes('WindowEvent::CloseRequested') && libRs.includes('prevent_close') && libRs.includes('.hide()'),
    'lib.rs must intercept CloseRequested and hide main window to tray'
  );
  assert(
    trayRs.includes('打开 AgentPulse 控制台') &&
      trayRs.includes('立即同步') &&
      trayRs.includes('开机自启') &&
      trayRs.includes('退出 AgentPulse'),
    'tray.rs must provide full required tray menu items'
  );
  assert(
    autostartRs.includes('Software\\Microsoft\\Windows\\CurrentVersion\\Run') &&
      autostartRs.includes('agentpulse.desktop'),
    'autostart.rs must support Windows HKCU Run registry and Linux XDG autostart desktop file'
  );
});

// -----------------------------------------------------------------------------
// 3. Rust Source Files Completeness & Syntax Integrity
// -----------------------------------------------------------------------------
console.log('\n3. Rust Source Files Completeness & Lexical Integrity');

const requiredRustFiles = [
  'main.rs',
  'lib.rs',
  'commands.rs',
  'sidecar.rs',
  'tray.rs',
  'autostart.rs',
  'mcp_snippets.rs',
];

check('lib.rs declares all 5 Rust submodules', () => {
  for (const mod of ['autostart', 'commands', 'mcp_snippets', 'sidecar', 'tray']) {
    const modRe = new RegExp(`(?:pub\\s+)?mod\\s+${mod}\\s*;`);
    assert(modRe.test(libRs), `lib.rs missing module declaration: mod ${mod};`);
  }
});

for (const file of requiredRustFiles) {
  check(`Rust source ${file}: exists, balanced brackets, no todo!/unimplemented!`, () => {
    const content = readUtf8(path.join(SRC_DIR, file));
    assert(content.trim().length > 0, `${file} is empty`);
    const codeOnly = scanRustSource(file, content);
    assert(!/\btodo!\s*\(/.test(codeOnly), `${file} contains forbidden todo!() stub`);
    assert(!/\bunimplemented!\s*\(/.test(codeOnly), `${file} contains forbidden unimplemented!() stub`);
  });
}

// -----------------------------------------------------------------------------
// 4. Binary PNG & ICO Icons Integrity
// -----------------------------------------------------------------------------
console.log('\n4. Binary Desktop Icons Integrity');

const pngSignature = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);
const expectedPngs = [
  { file: '32x32.png', width: 32, height: 32 },
  { file: '128x128.png', width: 128, height: 128 },
  { file: '128x128@2x.png', width: 256, height: 256 },
  { file: 'icon.png', width: 512, height: 512 },
];

for (const { file, width, height } of expectedPngs) {
  check(`PNG icon ${file} (${width}x${height}) has valid signature, IHDR, IDAT & IEND`, () => {
    const fp = path.join(ICONS_DIR, file);
    assert(fs.existsSync(fp), `Missing icon: ${file}`);
    const buf = fs.readFileSync(fp);
    assert(buf.length >= 64, `${file} too small (${buf.length} bytes)`);
    assert(buf.subarray(0, 8).equals(pngSignature), `${file} has invalid PNG magic header`);
    assert(buf.subarray(12, 16).toString('ascii') === 'IHDR', `${file} missing IHDR chunk`);
    const w = buf.readUInt32BE(16);
    const h = buf.readUInt32BE(20);
    assert(w === width && h === height, `${file} dimensions ${w}x${h} != expected ${width}x${height}`);
    assert(buf.includes(Buffer.from('IDAT', 'ascii')), `${file} missing IDAT pixel data chunk`);
    assert(buf.includes(Buffer.from('IEND', 'ascii')), `${file} missing IEND terminator chunk`);
  });
}

check('ICO icon icon.ico has valid 00 00 01 00 header and valid embedded image frames', () => {
  const fp = path.join(ICONS_DIR, 'icon.ico');
  assert(fs.existsSync(fp), 'Missing icon.ico');
  const buf = fs.readFileSync(fp);
  assert(buf.length >= 22, `icon.ico too small (${buf.length} bytes)`);
  assert(buf.subarray(0, 4).equals(Buffer.from([0x00, 0x00, 0x01, 0x00])), 'icon.ico has invalid ICO magic header');
  const count = buf.readUInt16LE(4);
  assert(count >= 1, `icon.ico image count must be >= 1, got ${count}`);
  for (let idx = 0; idx < count; idx++) {
    const entryOff = 6 + idx * 16;
    const bytesInRes = buf.readUInt32LE(entryOff + 8);
    const imgOffset = buf.readUInt32LE(entryOff + 12);
    assert(bytesInRes > 0 && imgOffset + bytesInRes <= buf.length, `icon.ico frame ${idx} out of bounds`);
  }
});

// -----------------------------------------------------------------------------
// 5. Cross-Compiled Go Sidecar Binaries & Runtime Check
// -----------------------------------------------------------------------------
console.log('\n5. Cross-Compiled Go Sidecar Binaries & Executable Check');

const expectedBinaries = [
  { file: 'agentpulse-x86_64-pc-windows-msvc.exe', magic: Buffer.from('MZ', 'ascii'), label: 'Windows PE' },
  { file: 'agentpulse-x86_64-unknown-linux-gnu', magic: Buffer.from([0x7f, 0x45, 0x4c, 0x46]), label: 'Linux x86_64 ELF' },
  { file: 'agentpulse-aarch64-unknown-linux-gnu', magic: Buffer.from([0x7f, 0x45, 0x4c, 0x46]), label: 'Linux aarch64 ELF' },
];

for (const b of expectedBinaries) {
  check(`Sidecar ${b.file} exists, > 1MB, valid ${b.label} header`, () => {
    const fp = path.join(BINARIES_DIR, b.file);
    assert(fs.existsSync(fp), `Missing sidecar binary: ${fp} (run scripts/package-desktop.ps1 -PrepareOnly first)`);
    const st = fs.statSync(fp);
    assert(st.size > 1024 * 1024, `${b.file} size ${st.size} bytes is <= 1MB`);
    const fd = fs.openSync(fp, 'r');
    try {
      const head = Buffer.alloc(b.magic.length);
      fs.readSync(fd, head, 0, b.magic.length, 0);
      assert(head.equals(b.magic), `${b.file} does not start with valid ${b.label} magic bytes`);
    } finally {
      fs.closeSync(fd);
    }
  });
}

let hostSidecar = null;
if (process.platform === 'win32') {
  hostSidecar = path.join(BINARIES_DIR, 'agentpulse-x86_64-pc-windows-msvc.exe');
} else if (process.platform === 'linux' && process.arch === 'x64') {
  hostSidecar = path.join(BINARIES_DIR, 'agentpulse-x86_64-unknown-linux-gnu');
} else if (process.platform === 'linux' && process.arch === 'arm64') {
  hostSidecar = path.join(BINARIES_DIR, 'agentpulse-aarch64-unknown-linux-gnu');
}

if (hostSidecar) {
  check(`Host executable check: ${path.basename(hostSidecar)} version`, () => {
    const out = execFileSync(hostSidecar, ['version'], { encoding: 'utf8', timeout: 10000 }).trim();
    assert(/agentpulse\s+\d+\.\d+\.\d+/i.test(out), `Unexpected version output: "${out}"`);
  });

  check(`Host CLI contract check: ${path.basename(hostSidecar)} status --json`, () => {
    const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'agentpulse-verify-'));
    try {
      const cfgPath = path.join(tmpDir, 'config.json');
      const dbPath = path.join(tmpDir, 'local.db');
      fs.writeFileSync(
        cfgPath,
        JSON.stringify({
          server_url: 'http://127.0.0.1:8080',
          device_token: '',
          device_name: 'verify-host',
          db_path: dbPath,
          poll_interval_seconds: 5,
        })
      );
      const out = execFileSync(hostSidecar, ['status', '--json', '--config', cfgPath], {
        encoding: 'utf8',
        timeout: 15000,
      });
      const parsed = JSON.parse(out);
      assert(parsed.server_url === 'http://127.0.0.1:8080', 'status --json missing expected server_url');
      assert(typeof parsed.token_set === 'boolean', 'status --json missing boolean token_set');
      assert(typeof parsed.stats?.pending_outbox === 'number', 'status --json missing numeric stats.pending_outbox');
      assert(typeof parsed.stats?.tracked_files === 'number', 'status --json missing numeric stats.tracked_files');
    } finally {
      fs.rmSync(tmpDir, { recursive: true, force: true });
    }
  });

  check(`Host CLI contract check: ${path.basename(hostSidecar)} repo inspect --json`, () => {
    const out = execFileSync(hostSidecar, ['repo', 'inspect', '--json', ROOT], {
      encoding: 'utf8',
      timeout: 15000,
    });
    const parsed = JSON.parse(out);
    assert(parsed.is_git_repo === true, 'repo inspect --json should detect repository root as a git repo');
    assert(typeof parsed.fingerprint === 'string' && parsed.fingerprint.length > 0, 'repo inspect --json missing non-empty fingerprint');
    assert(typeof parsed.repo_name === 'string' && parsed.repo_name.length > 0, 'repo inspect --json missing repo_name');
  });
}

// -----------------------------------------------------------------------------
// 6. Packaging Scripts & Guide Documentation
// -----------------------------------------------------------------------------
console.log('\n6. Packaging Scripts & Documentation');

check('scripts/package-desktop.ps1 supports -PrepareOnly and all 3 target triples', () => {
  const ps1 = readUtf8(path.join(ROOT, 'scripts', 'package-desktop.ps1'));
  assert(ps1.includes('$PrepareOnly'), 'package-desktop.ps1 missing -PrepareOnly switch');
  assert(ps1.includes('x86_64-pc-windows-msvc'), 'package-desktop.ps1 missing Windows target triple');
  assert(ps1.includes('x86_64-unknown-linux-gnu'), 'package-desktop.ps1 missing Linux amd64 target triple');
  assert(ps1.includes('aarch64-unknown-linux-gnu'), 'package-desktop.ps1 missing Linux arm64 target triple');
});

check('scripts/package-desktop.sh supports --prepare-only and all 3 target triples', () => {
  const sh = readUtf8(path.join(ROOT, 'scripts', 'package-desktop.sh'));
  assert(sh.includes('--prepare-only'), 'package-desktop.sh missing --prepare-only option');
  assert(sh.includes('x86_64-pc-windows-msvc'), 'package-desktop.sh missing Windows target triple');
  assert(sh.includes('x86_64-unknown-linux-gnu'), 'package-desktop.sh missing Linux amd64 target triple');
  assert(sh.includes('aarch64-unknown-linux-gnu'), 'package-desktop.sh missing Linux arm64 target triple');
});

check('docs/desktop-and-mcp-guide.md covers packaging, system tray, and all 3 Agents MCP config', () => {
  const doc = readUtf8(path.join(ROOT, 'docs', 'desktop-and-mcp-guide.md'));
  assert(doc.includes('Antigravity'), 'Guide missing Antigravity MCP section');
  assert(doc.includes('Claude Code'), 'Guide missing Claude Code MCP section');
  assert(doc.includes('Codex'), 'Guide missing Codex MCP section');
  assert(doc.includes('mcp_servers.agentpulse'), 'Guide missing Codex TOML snippet');
  assert(doc.includes('package-desktop.ps1'), 'Guide missing Windows packaging command');
});

console.log(`\n=== Summary: ${passed} passed, ${failures.length} failed ===`);
if (failures.length > 0) {
  process.exit(1);
}
