// runtime/serve/bootstrap.mjs — Node >= 22 zero-dependency generic fd3 secret bootstrap.
// Reads one-shot v1 JSON secrets from anonymous pipe fd 3, freezes them onto
// Symbol.for('fusion.secrets'), closes fd 3 immediately, and scrubs secrets
// from uncaught exception reports.

import fs from 'node:fs';

const SECRETS_SYMBOL = Symbol.for('fusion.secrets');
const FD_SECRETS = 3;
const EXIT_CONFIG_ERROR = 78;

const secretLiterals = [];
const extraPatterns = [];

function loadExtraPatterns() {
  const raw = process.env.FUSION_BOOTSTRAP_REDACT_PATTERNS;
  if (!raw) return;
  try {
    const parsed = JSON.parse(raw);
    if (Array.isArray(parsed)) {
      for (const item of parsed) {
        if (item && typeof item.pattern === 'string' && typeof item.replacement === 'string') {
          extraPatterns.push({ re: new RegExp(item.pattern, 'g'), repl: item.replacement });
        }
      }
    }
  } catch {
    // Ignore malformed optional patterns; baseline scrubbing still applies.
  }
}

function redactText(input) {
  let out = String(input ?? '');
  for (const lit of secretLiterals) {
    if (lit && lit.length >= 6) {
      out = out.split(lit).join('[REDACTED]');
    }
  }
  out = out.replace(/(token=)[^&\s"']+/gi, '$1[REDACTED]');
  out = out.replace(/(bearer\s+)[A-Za-z0-9._~+/=-]+/gi, '$1[REDACTED]');
  out = out.replace(/(cookie:\s*)[^\r\n]+/gi, '$1[REDACTED]');
  for (const rule of extraPatterns) {
    out = out.replace(rule.re, rule.repl);
  }
  return out;
}

function readAllFd3() {
  try {
    fs.fstatSync(FD_SECRETS);
  } catch (err) {
    if (err && err.code === 'EBADF') {
      // fd 3 is absent when running outside a supervisor slot; skip cleanly.
      return null;
    }
    throw err;
  }

  const chunks = [];
  const buf = Buffer.allocUnsafe(4096);
  try {
    for (;;) {
      let n = 0;
      try {
        n = fs.readSync(FD_SECRETS, buf, 0, buf.length, null);
      } catch (err) {
        if (err && (err.code === 'EAGAIN' || err.code === 'EINTR')) {
          continue;
        }
        throw err;
      }
      if (n === 0) {
        break;
      }
      chunks.push(Buffer.from(buf.subarray(0, n)));
    }
  } finally {
    try {
      fs.closeSync(FD_SECRETS);
    } catch {
      // ignore close errors
    }
  }
  return Buffer.concat(chunks).toString('utf8');
}

function bootstrapSecrets() {
  let raw;
  try {
    raw = readAllFd3();
  } catch (err) {
    process.stderr.write(`fusion-bootstrap: failed to read fd 3: ${redactText(err?.message || err)}\n`);
    process.exit(EXIT_CONFIG_ERROR);
  }

  if (raw === null) {
    return;
  }

  let parsed;
  try {
    parsed = JSON.parse(raw);
  } catch (err) {
    process.stderr.write(`fusion-bootstrap: invalid fd 3 JSON payload: ${redactText(err?.message || err)}\n`);
    process.exit(EXIT_CONFIG_ERROR);
  }

  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed) || parsed.v !== 1) {
    process.stderr.write('fusion-bootstrap: fd 3 payload failed v1 schema validation\n');
    process.exit(EXIT_CONFIG_ERROR);
  }

  const frozenCopy = {};
  for (const [k, v] of Object.entries(parsed)) {
    frozenCopy[k] = v;
    if (k !== 'socket' && typeof v === 'string' && v.length >= 6) {
      secretLiterals.push(v);
    }
  }

  const frozen = Object.freeze(frozenCopy);

  Object.defineProperty(globalThis, SECRETS_SYMBOL, {
    value: frozen,
    writable: false,
    enumerable: false,
    configurable: false,
  });
}

function installExceptionHandlers() {
  const reportFatal = (kind, err) => {
    const name = err instanceof Error ? err.name : typeof err;
    const msg = err instanceof Error ? err.message : String(err);
    const stack = err instanceof Error && err.stack ? err.stack : '';
    process.stderr.write(
      `fusion-serve fatal (${kind}): ${redactText(name)}: ${redactText(msg)}\n${redactText(stack)}\n`,
    );
    process.exit(1);
  };

  process.on('uncaughtException', (err) => reportFatal('uncaughtException', err));
  process.on('unhandledRejection', (reason) => reportFatal('unhandledRejection', reason));
}

process.title = 'fusion-serve';
loadExtraPatterns();
bootstrapSecrets();
installExceptionHandlers();
