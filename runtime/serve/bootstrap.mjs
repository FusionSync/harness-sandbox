// runtime/serve/bootstrap.mjs — Node >= 22 zero-dependency headless fd3 bootstrap.
// Contract: runtime/serve/README.md and docs/architecture/08-stage2-supervisor-and-fullstack-oss-spec.md §1.5.

import fs from 'node:fs';

const SECRETS_SYMBOL = Symbol.for('harness.secrets');
const FD_SECRETS = 3;
const EXIT_CONFIG_ERROR = 78;

const secretLiterals = [];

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
  out = out.replace(/(dsh-auth-[A-Za-z0-9_-]*=)[^;\s]+/g, '$1[REDACTED]');
  return out;
}

function readAllFd3() {
  try {
    fs.fstatSync(FD_SECRETS);
  } catch (err) {
    if (err && err.code === 'EBADF') {
      // fd 3 is absent in standalone_pair local dev mode; skip cleanly.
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
    process.stderr.write(`harness-bootstrap: failed to read fd 3: ${redactText(err?.message || err)}\n`);
    process.exit(EXIT_CONFIG_ERROR);
  }

  if (raw === null) {
    return;
  }

  let parsed;
  try {
    parsed = JSON.parse(raw);
  } catch (err) {
    process.stderr.write(`harness-bootstrap: invalid fd 3 JSON payload: ${redactText(err?.message || err)}\n`);
    process.exit(EXIT_CONFIG_ERROR);
  }

  if (
    !parsed ||
    typeof parsed !== 'object' ||
    parsed.v !== 1 ||
    typeof parsed.gatekeeperToken !== 'string' || parsed.gatekeeperToken.length === 0 ||
    typeof parsed.supervisorToken !== 'string' || parsed.supervisorToken.length === 0 ||
    typeof parsed.internalToken !== 'string' || parsed.internalToken.length === 0 ||
    typeof parsed.socket !== 'string' || parsed.socket.length === 0
  ) {
    process.stderr.write('harness-bootstrap: fd 3 payload failed v1 schema validation\n');
    process.exit(EXIT_CONFIG_ERROR);
  }

  secretLiterals.push(
    parsed.gatekeeperToken,
    parsed.supervisorToken,
    parsed.internalToken,
  );

  const frozen = Object.freeze({
    v: 1,
    gatekeeperToken: parsed.gatekeeperToken,
    supervisorToken: parsed.supervisorToken,
    internalToken: parsed.internalToken,
    socket: parsed.socket,
  });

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
      `harness-serve fatal (${kind}): ${redactText(name)}: ${redactText(msg)}\n${redactText(stack)}\n`,
    );
    process.exit(1);
  };

  process.on('uncaughtException', (err) => reportFatal('uncaughtException', err));
  process.on('unhandledRejection', (reason) => reportFatal('unhandledRejection', reason));
}

process.title = 'harness-serve';
bootstrapSecrets();
installExceptionHandlers();
