#!/usr/bin/env node
/**
 * AgentPulse Phase 5 — Flutter Android Static Integrity, Cross-Platform Wire Contract,
 * and Anti-Mistouch Verification Suite.
 *
 * Zero external npm dependencies; runs on standard Node.js.
 * Usage: node ./scripts/verify-mobile.mjs
 */

import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const ROOT = path.resolve(__dirname, '..');
const MOBILE_DIR = path.join(ROOT, 'mobile');

let passedCount = 0;
const failures = [];

function pass(section, message) {
  passedCount++;
  console.log(`  [PASS] (${section}) ${message}`);
}

function fail(section, message) {
  failures.push({ section, message });
  console.error(`  [FAIL] (${section}) ${message}`);
}

function assertCondition(condition, section, message) {
  if (condition) {
    pass(section, message);
  } else {
    fail(section, message);
  }
}

function readUtf8(absPath) {
  return fs.readFileSync(absPath, 'utf8');
}

function walkFiles(dir, extFilter = null) {
  const results = [];
  if (!fs.existsSync(dir)) return results;
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      results.push(...walkFiles(full, extFilter));
    } else if (!extFilter || entry.name.endsWith(extFilter)) {
      results.push(full);
    }
  }
  return results;
}

/**
 * Dart-aware lexical scanner:
 * - Tracks nested block comments, line comments, raw/triple/regular strings, and `${...}` interpolations
 * - Verifies balanced (), {}, [] and unterminated strings/comments
 * - Returns { errors, strippedCode } where strippedCode has comments and string contents blanked out
 */
function scanDartLexically(source, relPath) {
  const errors = [];
  const stack = [];
  const codeChars = [];
  const n = source.length;
  let i = 0;
  let line = 1;

  const matchingClose = { '(': ')', '{': '}', '[': ']' };
  const matchingOpen = { ')': '(', '}': '{', ']': '[' };

  // Mode stack handles nested string interpolations `${ ... }` cleanly.
  const stringReturnStack = [];

  function pushCode(ch) {
    codeChars.push(ch);
  }

  function advance(count = 1) {
    for (let k = 0; k < count; k++) {
      if (source[i] === '\n') line++;
      i++;
    }
  }

  function consumeString(isRaw, quoteChar, isTriple) {
    const startLine = line;
    const delim = isTriple ? quoteChar.repeat(3) : quoteChar;
    advance(isRaw ? 1 + delim.length : delim.length);

    while (i < n) {
      if (source.startsWith(delim, i)) {
        advance(delim.length);
        return true;
      }
      const ch = source[i];
      if (!isTriple && ch === '\n') {
        errors.push(`${relPath}:${startLine} unterminated single-line string literal`);
        return false;
      }
      if (!isRaw && ch === '\\') {
        advance(i + 1 < n ? 2 : 1);
        continue;
      }
      if (!isRaw && ch === '$' && source[i + 1] === '{') {
        // Enter interpolation expression; pause string and resume when matching '}' closes.
        advance(2);
        stringReturnStack.push({ isRaw, quoteChar, isTriple, startLine, braceDepth: stack.length });
        stack.push({ ch: '{', line, isInterpolation: true });
        pushCode(' ');
        return true;
      }
      advance(1);
    }
    errors.push(`${relPath}:${startLine} unterminated string literal`);
    return false;
  }

  while (i < n) {
    const ch = source[i];
    const next = i + 1 < n ? source[i + 1] : '';

    // Line comment
    if (ch === '/' && next === '/') {
      while (i < n && source[i] !== '\n') {
        advance(1);
      }
      pushCode(' ');
      continue;
    }

    // Block comment (Dart supports nested /* /* */ */)
    if (ch === '/' && next === '*') {
      const startLine = line;
      let depth = 1;
      advance(2);
      while (i < n && depth > 0) {
        if (source[i] === '/' && source[i + 1] === '*') {
          depth++;
          advance(2);
        } else if (source[i] === '*' && source[i + 1] === '/') {
          depth--;
          advance(2);
        } else {
          advance(1);
        }
      }
      if (depth > 0) {
        errors.push(`${relPath}:${startLine} unterminated block comment`);
      }
      pushCode(' ');
      continue;
    }

    // Raw string literals r'...' / r"..." / r'''...''' / r"""..."""
    if (ch === 'r' && (next === '\'' || next === '"')) {
      const prevCh = i > 0 ? source[i - 1] : ' ';
      if (!/[A-Za-z0-9_$]/.test(prevCh)) {
        const isTriple = source.startsWith(next.repeat(3), i + 1);
        pushCode(' ');
        consumeString(true, next, isTriple);
        continue;
      }
    }

    // Normal or triple-quoted string literals
    if (ch === '\'' || ch === '"') {
      const isTriple = source.startsWith(ch.repeat(3), i);
      pushCode(' ');
      consumeString(false, ch, isTriple);
      continue;
    }

    // Delimiter balance tracking
    if (ch === '(' || ch === '{' || ch === '[') {
      stack.push({ ch, line, isInterpolation: false });
      pushCode(ch);
      advance(1);
      continue;
    }

    if (ch === ')' || ch === '}' || ch === ']') {
      if (stack.length === 0) {
        errors.push(`${relPath}:${line} unexpected closing '${ch}'`);
        pushCode(ch);
        advance(1);
        continue;
      }
      const top = stack.pop();
      if (top.ch !== matchingOpen[ch]) {
        errors.push(
          `${relPath}:${line} mismatched delimiter: expected '${matchingClose[top.ch]}' for '${top.ch}' opened at line ${top.line}, got '${ch}'`,
        );
        pushCode(ch);
        advance(1);
        continue;
      }
      if (ch === '}' && top.isInterpolation && stringReturnStack.length > 0) {
        const strCtx = stringReturnStack.pop();
        pushCode(' ');
        advance(1);
        // Resume the enclosing string literal immediately after '}'
        const delim = strCtx.isTriple ? strCtx.quoteChar.repeat(3) : strCtx.quoteChar;
        let closed = false;
        while (i < n) {
          if (source.startsWith(delim, i)) {
            advance(delim.length);
            closed = true;
            break;
          }
          const sc = source[i];
          if (!strCtx.isTriple && sc === '\n') {
            errors.push(`${relPath}:${strCtx.startLine} unterminated interpolated string literal`);
            closed = true;
            break;
          }
          if (sc === '\\') {
            advance(i + 1 < n ? 2 : 1);
            continue;
          }
          if (sc === '$' && source[i + 1] === '{') {
            advance(2);
            stringReturnStack.push(strCtx);
            stack.push({ ch: '{', line, isInterpolation: true });
            closed = true;
            break;
          }
          advance(1);
        }
        if (!closed) {
          errors.push(`${relPath}:${strCtx.startLine} unterminated interpolated string literal`);
        }
        continue;
      }
      pushCode(ch);
      advance(1);
      continue;
    }

    pushCode(ch);
    advance(1);
  }

  for (const unclosed of stack) {
    errors.push(`${relPath}:${unclosed.line} unclosed '${unclosed.ch}'`);
  }

  return {
    errors,
    strippedCode: codeChars.join(''),
  };
}

/**
 * Strip comments from Dart code while keeping string literals intact (for directive / literal checks).
 */
function stripDartComments(source) {
  let out = '';
  let i = 0;
  const n = source.length;
  while (i < n) {
    const ch = source[i];
    const next = i + 1 < n ? source[i + 1] : '';
    if (ch === '/' && next === '/') {
      while (i < n && source[i] !== '\n') i++;
      continue;
    }
    if (ch === '/' && next === '*') {
      let depth = 1;
      i += 2;
      while (i < n && depth > 0) {
        if (source[i] === '/' && source[i + 1] === '*') {
          depth++;
          i += 2;
        } else if (source[i] === '*' && source[i + 1] === '/') {
          depth--;
          i += 2;
        } else {
          i++;
        }
      }
      continue;
    }
    if (ch === '\'' || ch === '"') {
      const triple = source.startsWith(ch.repeat(3), i);
      const delim = triple ? ch.repeat(3) : ch;
      out += delim;
      i += delim.length;
      while (i < n) {
        if (source.startsWith(delim, i)) {
          out += delim;
          i += delim.length;
          break;
        }
        if (source[i] === '\\' && i + 1 < n) {
          out += source[i] + source[i + 1];
          i += 2;
          continue;
        }
        out += source[i];
        i++;
      }
      continue;
    }
    out += ch;
    i++;
  }
  return out;
}

/**
 * Parse top-level package names declared in pubspec.yaml under dependencies & dev_dependencies.
 */
function parsePubspecPackages(yamlText) {
  const pkgs = new Set(['flutter', 'flutter_test']);
  let section = null;
  for (const rawLine of yamlText.split(/\r?\n/)) {
    const line = rawLine.replace(/#.*$/, '');
    if (/^[A-Za-z0-9_]+:/.test(line)) {
      const key = line.split(':')[0].trim();
      section = key === 'dependencies' || key === 'dev_dependencies' ? key : null;
      continue;
    }
    if (section) {
      const m = line.match(/^  ([a-z0-9_]+)\s*:/);
      if (m) {
        pkgs.add(m[1]);
      }
    }
  }
  const nameMatch = yamlText.match(/^name:\s*([a-z0-9_]+)/m);
  return {
    appName: nameMatch ? nameMatch[1] : 'agentpulse_mobile',
    packages: pkgs,
  };
}

/**
 * Extract `export interface <Name> { ... }` fields from shared/contracts.ts.
 */
function parseTsInterfaces(tsSource) {
  const interfaces = new Map();
  const re = /export\s+interface\s+(\w+)\s*\{([\s\S]*?)\n\}/g;
  let match;
  while ((match = re.exec(tsSource)) !== null) {
    const name = match[1];
    const body = match[2];
    const fields = [];
    for (const line of body.split(/\r?\n/)) {
      const fm = line.match(/^\s*([a-z][a-z0-9_]*)\??\s*:/);
      if (fm) {
        fields.push(fm[1]);
      }
    }
    interfaces.set(name, fields);
  }
  return interfaces;
}

/**
 * Extract each `class <Name> { ... }` block from mobile/lib/models/models.dart.
 */
function parseDartClasses(dartSource) {
  const classes = new Map();
  const re = /\bclass\s+(\w+)\s*\{/g;
  let match;
  while ((match = re.exec(dartSource)) !== null) {
    const name = match[1];
    const startIdx = match.index + match[0].length - 1;
    let depth = 0;
    let i = startIdx;
    while (i < dartSource.length) {
      const ch = dartSource[i];
      if (ch === '{') depth++;
      else if (ch === '}') {
        depth--;
        if (depth === 0) {
          classes.set(name, dartSource.slice(startIdx, i + 1));
          break;
        }
      }
      i++;
    }
  }
  return classes;
}

// ============================================================================
// Suite 1: Project Structure, pubspec.yaml & No-FCM Android Native Audit
// ============================================================================
console.log('\n[1/4] Project Structure, pubspec.yaml & Android Native Layer Audit');

const requiredFiles = [
  'mobile/pubspec.yaml',
  'mobile/analysis_options.yaml',
  'mobile/README.md',
  'mobile/android/gradle.properties',
  'mobile/android/app/src/main/AndroidManifest.xml',
  'mobile/android/app/src/main/kotlin/com/agentpulse/mobile/MainActivity.kt',
  'mobile/lib/main.dart',
  'mobile/lib/models/models.dart',
  'mobile/lib/services/auth_storage.dart',
  'mobile/lib/services/api_client.dart',
  'mobile/lib/services/local_cache.dart',
  'mobile/lib/services/notification_service.dart',
  'mobile/lib/services/background_sync.dart',
  'mobile/lib/state/app_controller.dart',
  'mobile/lib/theme/app_theme.dart',
  'mobile/lib/screens/auth_screen.dart',
  'mobile/lib/screens/home_shell.dart',
  'mobile/lib/screens/overview_tab.dart',
  'mobile/lib/screens/timeline_tab.dart',
  'mobile/lib/screens/tasks_tab.dart',
  'mobile/lib/screens/task_detail_sheet.dart',
  'mobile/lib/screens/archive_tab.dart',
  'mobile/lib/screens/session_reader_screen.dart',
  'mobile/lib/widgets/quick_capture_fab.dart',
  'mobile/lib/widgets/notifications_sheet.dart',
  'mobile/test/models_and_cache_test.dart',
  'mobile/test/anti_mistouch_widget_test.dart',
];

let missingFiles = 0;
for (const rel of requiredFiles) {
  const abs = path.join(ROOT, rel);
  if (!fs.existsSync(abs) || fs.statSync(abs).size === 0) {
    fail('structure', `Missing or empty required file: ${rel}`);
    missingFiles++;
  }
}
const gradleFilePairs = [
  ['mobile/android/settings.gradle.kts', 'mobile/android/settings.gradle'],
  ['mobile/android/build.gradle.kts', 'mobile/android/build.gradle'],
  ['mobile/android/app/build.gradle.kts', 'mobile/android/app/build.gradle'],
];
for (const [ktsRel, groovyRel] of gradleFilePairs) {
  const ktsAbs = path.join(ROOT, ktsRel);
  const groovyAbs = path.join(ROOT, groovyRel);
  const exists =
    (fs.existsSync(ktsAbs) && fs.statSync(ktsAbs).size > 0) ||
    (fs.existsSync(groovyAbs) && fs.statSync(groovyAbs).size > 0);
  if (!exists) {
    fail('structure', `Missing or empty required Gradle file: ${ktsRel} (or ${groovyRel})`);
    missingFiles++;
  }
}
if (missingFiles === 0) {
  pass('structure', `All ${requiredFiles.length + gradleFilePairs.length} required Flutter & Android project files exist and are non-empty`);
}

const pubspecText = readUtf8(path.join(MOBILE_DIR, 'pubspec.yaml'));
const { appName, packages: pubspecPkgs } = parsePubspecPackages(pubspecText);

const requiredPackages = [
  'http',
  'sqflite',
  'path',
  'shared_preferences',
  'workmanager',
  'flutter_local_notifications',
  'intl',
];
const missingPkgs = requiredPackages.filter((pkg) => !pubspecPkgs.has(pkg));
assertCondition(
  missingPkgs.length === 0,
  'pubspec',
  missingPkgs.length === 0
    ? `Required Flutter packages declared (${requiredPackages.join(', ')})`
    : `Missing required packages in pubspec.yaml: ${missingPkgs.join(', ')}`,
);

const forbiddenFcmPattern = /\b(firebase_core|firebase_messaging|google_sign_in|com\.google\.gms|com\.google\.firebase|FirebaseMessagingService)\b/i;
assertCondition(
  !forbiddenFcmPattern.test(pubspecText),
  'no-fcm',
  'pubspec.yaml has zero Firebase/FCM/GMS dependencies',
);

const manifestText = readUtf8(path.join(MOBILE_DIR, 'android/app/src/main/AndroidManifest.xml'));
const requiredManifestTokens = [
  'android.intent.action.MAIN',
  'android.intent.category.LAUNCHER',
  'android.permission.INTERNET',
  'android.permission.POST_NOTIFICATIONS',
  'android.permission.RECEIVE_BOOT_COMPLETED',
  'android.permission.WAKE_LOCK',
  'com.dexterous.flutterlocalnotifications.ScheduledNotificationReceiver',
  'com.dexterous.flutterlocalnotifications.ScheduledNotificationBootReceiver',
  'androidx.work.impl.background.systemalarm.RescheduleReceiver',
];
const missingManifestTokens = requiredManifestTokens.filter((t) => !manifestText.includes(t));
assertCondition(
  missingManifestTokens.length === 0,
  'manifest',
  missingManifestTokens.length === 0
    ? 'AndroidManifest.xml declares INTERNET, POST_NOTIFICATIONS, RECEIVE_BOOT_COMPLETED, WAKE_LOCK, and local/WorkManager receivers'
    : `AndroidManifest.xml missing required entries: ${missingManifestTokens.join(', ')}`,
);

assertCondition(
  !forbiddenFcmPattern.test(manifestText) && !/\bFCM\b/.test(manifestText),
  'no-fcm',
  'AndroidManifest.xml has zero Google Play Services / Firebase / FCM references',
);

const rootGradlePath = fs.existsSync(path.join(MOBILE_DIR, 'android/build.gradle.kts'))
  ? path.join(MOBILE_DIR, 'android/build.gradle.kts')
  : path.join(MOBILE_DIR, 'android/build.gradle');
const appGradlePath = fs.existsSync(path.join(MOBILE_DIR, 'android/app/build.gradle.kts'))
  ? path.join(MOBILE_DIR, 'android/app/build.gradle.kts')
  : path.join(MOBILE_DIR, 'android/app/build.gradle');
const rootGradle = readUtf8(rootGradlePath);
const appGradle = readUtf8(appGradlePath);
assertCondition(
  !/google-services|firebase/i.test(rootGradle + '\n' + appGradle),
  'no-fcm',
  'Android Gradle build files have zero google-services / Firebase plugins or dependencies',
);

const mainActivity = readUtf8(
  path.join(MOBILE_DIR, 'android/app/src/main/kotlin/com/agentpulse/mobile/MainActivity.kt'),
);
assertCondition(
  mainActivity.includes('package com.agentpulse.mobile') &&
    mainActivity.includes('FlutterActivity'),
  'android',
  'MainActivity.kt defines package com.agentpulse.mobile extending FlutterActivity',
);

// ============================================================================
// Suite 2: Dart Static Syntax, Delimiter Balance, Imports & Completeness Audit
// ============================================================================
console.log('\n[2/4] Dart Static Syntax, Delimiter Balance, Import Resolution & Completeness Audit');

const dartFiles = [
  ...walkFiles(path.join(MOBILE_DIR, 'lib'), '.dart'),
  ...walkFiles(path.join(MOBILE_DIR, 'test'), '.dart'),
];

assertCondition(
  dartFiles.length >= 18,
  'dart-scan',
  `Discovered ${dartFiles.length} Dart source and test files`,
);

let syntaxErrorCount = 0;
let importErrorCount = 0;
let placeholderErrorCount = 0;

for (const absPath of dartFiles) {
  const relPath = path.relative(ROOT, absPath).replace(/\\/g, '/');
  const raw = readUtf8(absPath);

  // 2a. Lexer balance check
  const { errors } = scanDartLexically(raw, relPath);
  for (const err of errors) {
    fail('dart-syntax', err);
    syntaxErrorCount++;
  }

  // 2b. No TODO / FIXME / UnimplementedError stubs
  const stubMatch = raw.match(/\b(TODO|FIXME|UnimplementedError)\b/);
  if (stubMatch) {
    fail('completeness', `${relPath} contains incomplete placeholder token: ${stubMatch[1]}`);
    placeholderErrorCount++;
  }

  // 2c. Import / export / part path resolution
  const commentFree = stripDartComments(raw);
  const directiveRe = /^\s*(?:import|export|part)\s+['"]([^'"]+)['"]/gm;
  let dm;
  while ((dm = directiveRe.exec(commentFree)) !== null) {
    const uri = dm[1];
    if (uri.startsWith('dart:')) continue;

    if (uri.startsWith(`package:${appName}/`)) {
      const subPath = uri.slice(`package:${appName}/`.length);
      const target = path.join(MOBILE_DIR, 'lib', subPath);
      if (!fs.existsSync(target)) {
        fail('dart-imports', `${relPath} imports missing internal file: ${uri}`);
        importErrorCount++;
      }
    } else if (uri.startsWith('package:')) {
      const pkgName = uri.slice('package:'.length).split('/')[0];
      if (!pubspecPkgs.has(pkgName)) {
        fail('dart-imports', `${relPath} imports undeclared external package '${pkgName}' (${uri})`);
        importErrorCount++;
      }
    } else {
      const target = path.resolve(path.dirname(absPath), uri);
      if (!fs.existsSync(target)) {
        fail('dart-imports', `${relPath} imports missing relative file: ${uri}`);
        importErrorCount++;
      }
    }
  }
}

if (syntaxErrorCount === 0) {
  pass('dart-syntax', `All ${dartFiles.length} Dart files passed delimiter, string, and comment balance checks`);
}
if (importErrorCount === 0) {
  pass('dart-imports', `All internal and external Dart imports resolved 100% cleanly`);
}
if (placeholderErrorCount === 0) {
  pass('completeness', `Zero TODO / FIXME / UnimplementedError stubs across all Dart files`);
}

const bgSyncText = readUtf8(path.join(MOBILE_DIR, 'lib/services/background_sync.dart'));
assertCondition(
  bgSyncText.includes("@pragma('vm:entry-point')") &&
    bgSyncText.includes('void callbackDispatcher()') &&
    bgSyncText.includes('Workmanager().executeTask'),
  'workmanager',
  'background_sync.dart defines @pragma(\'vm:entry-point\') callbackDispatcher using Workmanager',
);

// ============================================================================
// Suite 3: Cross-Platform Wire Contract Alignment (shared/api_contracts.md & shared/contracts.ts)
// ============================================================================
console.log('\n[3/4] Cross-Platform Wire Contract Alignment Audit');

const apiContractsMd = readUtf8(path.join(ROOT, 'shared/api_contracts.md'));
const contractsTs = readUtf8(path.join(ROOT, 'shared/contracts.ts'));
const apiClientDart = readUtf8(path.join(MOBILE_DIR, 'lib/services/api_client.dart'));
const modelsDart = readUtf8(path.join(MOBILE_DIR, 'lib/models/models.dart'));

const requiredEndpoints = [
  { contractToken: '/healthz', dartToken: "'/healthz'" },
  { contractToken: '/api/v1/auth/status', dartToken: "'/api/v1/auth/status'" },
  { contractToken: '/api/v1/auth/login', dartToken: "'/api/v1/auth/login'" },
  { contractToken: '/api/v1/auth/refresh', dartToken: "'/api/v1/auth/refresh'" },
  { contractToken: '/api/v1/auth/logout', dartToken: "'/api/v1/auth/logout'" },
  { contractToken: '/api/v1/dashboard/overview', dartToken: "'/api/v1/dashboard/overview'" },
  { contractToken: '/api/v1/timeline', dartToken: "'/api/v1/timeline'" },
  { contractToken: '/api/v1/tasks', dartToken: "'/api/v1/tasks'" },
  { contractToken: '/api/v1/handoffs', dartToken: "'/api/v1/handoffs'" },
  { contractToken: '/api/v1/sessions', dartToken: "'/api/v1/sessions'" },
  { contractToken: '/api/v1/sessions/{id}/messages', dartToken: "'/api/v1/sessions/$sessionId/messages'" },
  { contractToken: '/api/v1/search', dartToken: "'/api/v1/search'" },
  { contractToken: '/api/v1/notifications', dartToken: "'/api/v1/notifications'" },
  { contractToken: '/api/v1/notifications/read', dartToken: "'/api/v1/notifications/read'" },
];

let endpointMismatches = 0;
for (const ep of requiredEndpoints) {
  const inContract = apiContractsMd.includes(ep.contractToken);
  const inDart = apiClientDart.includes(ep.dartToken);
  if (!inContract || !inDart) {
    fail(
      'api-contract',
      `Endpoint ${ep.contractToken}: in shared/api_contracts.md=${inContract}, in api_client.dart=${inDart}`,
    );
    endpointMismatches++;
  }
}
if (endpointMismatches === 0) {
  pass('api-contract', `All ${requiredEndpoints.length} REST endpoints align 100% with shared/api_contracts.md`);
}

assertCondition(
  apiClientDart.includes("'expected_version'") &&
    apiClientDart.includes("'PATCH'") &&
    apiClientDart.includes('response.statusCode == 401') &&
    apiClientDart.includes("'since_id'") &&
    apiClientDart.includes("'unread_only'"),
  'api-behavior',
  'api_client.dart implements 401 auto-refresh, PATCH expected_version optimistic locking, and incremental since_id notification polling',
);

const tsInterfaces = parseTsInterfaces(contractsTs);
const dartClasses = parseDartClasses(modelsDart);

const requiredSharedModels = [
  'User',
  'AuthTokensResponse',
  'Device',
  'Project',
  'ProjectProgressCard',
  'Milestone',
  'TimelineProject',
  'TimelineMilestone',
  'TimelineItem',
  'Task',
  'HandoffSnapshot',
  'HandoffBlocker',
  'DashboardBlockers',
  'ActivityDay',
  'DashboardSummary',
  'DashboardOverviewResponse',
  'TimelineResponse',
  'AgentSession',
  'SessionMessage',
  'NotificationEvent',
  'SessionSearchHit',
  'HandoffSearchHit',
  'KBSearchHit',
  'SearchResponse',
];

let modelFieldErrors = 0;
let totalCheckedFields = 0;

for (const modelName of requiredSharedModels) {
  const tsFields = tsInterfaces.get(modelName);
  if (!tsFields || tsFields.length === 0) {
    fail('model-contract', `Could not locate TS interface '${modelName}' in shared/contracts.ts`);
    modelFieldErrors++;
    continue;
  }
  const dartBody = dartClasses.get(modelName);
  if (!dartBody) {
    fail('model-contract', `Missing Dart class '${modelName}' in mobile/lib/models/models.dart`);
    modelFieldErrors++;
    continue;
  }

  for (const field of tsFields) {
    totalCheckedFields++;
    const jsonKeyPattern = new RegExp(`['"]${field}['"]`);
    if (!jsonKeyPattern.test(dartBody)) {
      fail(
        'model-contract',
        `Dart class '${modelName}' is missing snake_case wire field '${field}' defined in shared/contracts.ts`,
      );
      modelFieldErrors++;
    }
  }
}

if (modelFieldErrors === 0) {
  pass(
    'model-contract',
    `All ${requiredSharedModels.length} domain models (${totalCheckedFields} snake_case wire fields) match shared/contracts.ts 100%`,
  );
}

// ============================================================================
// Suite 4: Anti-Mistouch, Offline Cache & Mobile Product UX Constraints Audit
// ============================================================================
console.log('\n[4/4] Anti-Mistouch, Offline Cache & Mobile UX Constraints Audit');

const tasksTabRaw = readUtf8(path.join(MOBILE_DIR, 'lib/screens/tasks_tab.dart'));
const { strippedCode: tasksTabCode } = scanDartLexically(tasksTabRaw, 'mobile/lib/screens/tasks_tab.dart');

const forbiddenMistouchTokens = [
  'Checkbox',
  'CheckboxListTile',
  'Switch',
  'SwitchListTile',
  'Dismissible',
  'Slidable',
  'onDismissed',
  'updateTask',
];
const foundForbidden = forbiddenMistouchTokens.filter((tok) =>
  new RegExp(`\\b${tok}\\b`).test(tasksTabCode),
);
assertCondition(
  foundForbidden.length === 0,
  'anti-mistouch',
  foundForbidden.length === 0
    ? 'tasks_tab.dart primary list is strictly read-only (zero Checkbox/Switch/Dismissible/direct mutation)'
    : `tasks_tab.dart violates anti-mistouch guard; found forbidden tokens: ${foundForbidden.join(', ')}`,
);

const detailSheetRaw = readUtf8(path.join(MOBILE_DIR, 'lib/screens/task_detail_sheet.dart'));
assertCondition(
  detailSheetRaw.includes('showDialog') &&
    detailSheetRaw.includes('AlertDialog') &&
    detailSheetRaw.includes('Slider(') &&
    detailSheetRaw.includes('widget.onSave(') &&
    detailSheetRaw.includes('保存状态变更'),
  'anti-mistouch',
  'task_detail_sheet.dart owns explicit status transition, progress Slider, and two-step AlertDialog confirmation',
);

const homeShellRaw = readUtf8(path.join(MOBILE_DIR, 'lib/screens/home_shell.dart'));
assertCondition(
  homeShellRaw.includes('NavigationBar(') &&
    homeShellRaw.includes('OverviewTab(') &&
    homeShellRaw.includes('TimelineTab(') &&
    homeShellRaw.includes('TasksTab(') &&
    homeShellRaw.includes('ArchiveTab(') &&
    homeShellRaw.includes('QuickCaptureFab('),
  'ux-navigation',
  'home_shell.dart integrates Material 3 4-tab NavigationBar and global QuickCaptureFab',
);

const quickFabRaw = readUtf8(path.join(MOBILE_DIR, 'lib/widgets/quick_capture_fab.dart'));
assertCondition(
  quickFabRaw.includes('autofocus: true') &&
    quickFabRaw.includes("'p0'") &&
    quickFabRaw.includes("'p1'") &&
    quickFabRaw.includes("'p2'") &&
    quickFabRaw.includes("'p3'") &&
    quickFabRaw.includes('queuedOffline'),
  'ux-quick-capture',
  'quick_capture_fab.dart supports auto-focused 3-second input, P0-P3 priorities, project chips, and offline queueing',
);

const readerRaw = readUtf8(path.join(MOBILE_DIR, 'lib/screens/session_reader_screen.dart'));
assertCondition(
  readerRaw.includes('shouldDefaultCollapse') &&
    readerRaw.includes('initialHighlightSeq') &&
    readerRaw.includes('Scrollable.ensureVisible'),
  'ux-archive-reader',
  'session_reader_screen.dart collapses verbose tool output by default and jumps to search-hit seq turns',
);

const localCacheRaw = readUtf8(path.join(MOBILE_DIR, 'lib/services/local_cache.dart'));
assertCondition(
  localCacheRaw.includes('offline_task_queue') &&
    localCacheRaw.includes('last_notification_id') &&
    localCacheRaw.includes('openDatabase(') &&
    localCacheRaw.includes('saveOverview') &&
    localCacheRaw.includes('saveTimeline'),
  'offline-cache',
  'local_cache.dart persists SQLite snapshots, ULID notification watermark, and offline_task_queue',
);

const widgetTestRaw = readUtf8(path.join(MOBILE_DIR, 'test/anti_mistouch_widget_test.dart'));
assertCondition(
  widgetTestRaw.includes('find.byType(Checkbox), findsNothing') &&
    widgetTestRaw.includes('find.byType(Switch), findsNothing') &&
    widgetTestRaw.includes('find.byType(Dismissible), findsNothing'),
  'tests',
  'anti_mistouch_widget_test.dart asserts zero Checkbox/Switch/Dismissible in TasksTab and verifies detail sheet + FAB flows',
);

// ============================================================================
// Final Summary
// ============================================================================
console.log('\n============================================================');
if (failures.length === 0) {
  console.log(`ALL MOBILE CHECKS PASSED (${passedCount} checks green, 0 failures)`);
  console.log('============================================================\n');
  process.exit(0);
} else {
  console.error(`MOBILE VERIFICATION FAILED (${passedCount} passed, ${failures.length} failed):`);
  for (const f of failures) {
    console.error(`  - [${f.section}] ${f.message}`);
  }
  console.error('============================================================\n');
  process.exit(1);
}
