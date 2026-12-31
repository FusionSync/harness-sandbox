/**
 * Pure Node.js persistent node identity & Ed25519 challenge-proof keypair management.
 */

import {
  createHash,
  createPrivateKey,
  createPublicKey,
  generateKeyPairSync,
  randomUUID,
  sign as cryptoSign,
  type KeyObject,
} from 'node:crypto'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'

/** File storing the persistent terminal UUIDv4 under stateDir. */
export const TERMINAL_ID_FILENAME = 'terminal-id'
/** File storing the persistent Ed25519 keypair (PEM JSON) under stateDir. */
export const NODE_KEYPAIR_FILENAME = 'node-keypair.json'
/** Restrictive file mode (owner read/write only) for identity state files. */
export const TERMINAL_ID_FILE_MODE = 0o600
export const TERMINAL_STATE_DIR_MODE = 0o700

/** Valid persistent terminal_id: ASCII identifier up to 64 chars (UUIDv4 is 36 chars). */
const TERMINAL_ID_PATTERN = /^[A-Za-z0-9][A-Za-z0-9._-]{7,63}$/

export interface TerminalIdentityRecord {
  readonly terminalId: string
  readonly stateDir: string
  readonly filePath: string
  readonly created: boolean
}

export interface NodeKeyPairRecord {
  readonly publicKeyPem: string
  readonly privateKeyPem: string
  readonly publicKeyBase64: string
  readonly deviceNetId: string
  readonly filePath: string
  readonly created: boolean
  signChallenge(nonceBase64OrBytes: string | Uint8Array): string
}

export interface LoadTerminalIdOptions {
  readonly stateDir?: string
  readonly env?: NodeJS.ProcessEnv
}

export function isValidTerminalId(value: string | null | undefined): value is string {
  return typeof value === 'string' && TERMINAL_ID_PATTERN.test(value.trim())
}

/**
 * Resolve the persistent state directory for node identity and mesh metadata.
 * Priority: explicitDir > HARNESS_STATE_DIR > TERMINAL_STATE_DIR > DSH_HOME/terminal > ~/.harness-terminal
 */
export function resolveTerminalStateDir(
  explicitDir?: string,
  env: NodeJS.ProcessEnv = process.env,
): string {
  const candidate =
    explicitDir?.trim()
    || env.HARNESS_STATE_DIR?.trim()
    || env.TERMINAL_STATE_DIR?.trim()
  if (candidate) {
    return path.resolve(candidate)
  }
  const dshHome = env.DSH_HOME?.trim()
  if (dshHome) {
    return path.resolve(dshHome, 'terminal')
  }
  return path.join(os.homedir(), '.harness-terminal')
}

/**
 * Atomically write a UTF-8 file using writeFile + chmod(mode) + rename in the same directory.
 */
export function atomicWriteFileSync(
  filePath: string,
  content: string,
  mode: number = TERMINAL_ID_FILE_MODE,
): void {
  const dir = path.dirname(filePath)
  fs.mkdirSync(dir, { recursive: true, mode: TERMINAL_STATE_DIR_MODE })
  const tempPath = path.join(
    dir,
    `.${path.basename(filePath)}.tmp.${process.pid}.${randomUUID()}`,
  )
  try {
    fs.writeFileSync(tempPath, content, { encoding: 'utf8', mode })
    if (process.platform !== 'win32') {
      fs.chmodSync(tempPath, mode)
    }
    fs.renameSync(tempPath, filePath)
  } catch (error) {
    try {
      fs.unlinkSync(tempPath)
    } catch {
      // ignore cleanup errors
    }
    throw error
  }
}

/**
 * Load persistent terminal_id from `${stateDir}/terminal-id`, or generate a new UUIDv4
 * and persist it atomically with mode 0600 on first boot.
 */
export function loadOrCreateTerminalId(
  options: LoadTerminalIdOptions = {},
): TerminalIdentityRecord {
  const stateDir = resolveTerminalStateDir(options.stateDir, options.env)
  const filePath = path.join(stateDir, TERMINAL_ID_FILENAME)

  try {
    const existing = fs.readFileSync(filePath, 'utf8').trim()
    if (isValidTerminalId(existing)) {
      if (process.platform !== 'win32') {
        try {
          fs.chmodSync(filePath, TERMINAL_ID_FILE_MODE)
        } catch {
          // best effort
        }
      }
      return {
        terminalId: existing,
        stateDir,
        filePath,
        created: false,
      }
    }
  } catch (error) {
    const code = (error as NodeJS.ErrnoException | null)?.code
    if (code && code !== 'ENOENT') {
      throw error
    }
  }

  const terminalId = randomUUID()
  atomicWriteFileSync(filePath, `${terminalId}\n`, TERMINAL_ID_FILE_MODE)
  return {
    terminalId,
    stateDir,
    filePath,
    created: true,
  }
}

function buildKeyPairRecord(
  publicKey: KeyObject,
  privateKey: KeyObject,
  filePath: string,
  created: boolean,
): NodeKeyPairRecord {
  const publicKeyPem = publicKey.export({ type: 'spki', format: 'pem' }).toString()
  const privateKeyPem = privateKey.export({ type: 'pkcs8', format: 'pem' }).toString()
  // Extract raw 32-byte Ed25519 public key from SPKI DER (last 32 bytes of 44-byte Ed25519 SPKI).
  const spkiDer = publicKey.export({ type: 'spki', format: 'der' })
  const rawPub = spkiDer.subarray(spkiDer.byteLength - 32)
  const publicKeyBase64 = rawPub.toString('base64')
  const deviceNetId = `dn_${createHash('sha256').update(rawPub).digest('hex').slice(0, 32)}`

  return {
    publicKeyPem,
    privateKeyPem,
    publicKeyBase64,
    deviceNetId,
    filePath,
    created,
    signChallenge(nonceBase64OrBytes: string | Uint8Array): string {
      const nonceBytes = typeof nonceBase64OrBytes === 'string'
        ? Buffer.from(nonceBase64OrBytes, 'base64')
        : Buffer.from(nonceBase64OrBytes)
      const sig = cryptoSign(null, nonceBytes, privateKey)
      return sig.toString('base64')
    },
  }
}

/**
 * Load or generate a persistent Ed25519 keypair for `harness-control` challenge-response proof.
 * Compatible with Go `internal/control/mesh.DefaultProofVerifier` (raw 32-byte Ed25519 or PKIX PEM).
 */
export function loadOrCreateNodeKeyPair(
  options: LoadTerminalIdOptions = {},
): NodeKeyPairRecord {
  const stateDir = resolveTerminalStateDir(options.stateDir, options.env)
  const filePath = path.join(stateDir, NODE_KEYPAIR_FILENAME)

  try {
    const raw = fs.readFileSync(filePath, 'utf8')
    const parsed = JSON.parse(raw) as { publicKeyPem?: unknown; privateKeyPem?: unknown }
    if (typeof parsed.publicKeyPem === 'string' && typeof parsed.privateKeyPem === 'string') {
      const pub = createPublicKey(parsed.publicKeyPem)
      const priv = createPrivateKey(parsed.privateKeyPem)
      return buildKeyPairRecord(pub, priv, filePath, false)
    }
  } catch (error) {
    const code = (error as NodeJS.ErrnoException | null)?.code
    if (code && code !== 'ENOENT') {
      // regenerate if unreadable/corrupt JSON
    }
  }

  const { publicKey, privateKey } = generateKeyPairSync('ed25519')
  const record = buildKeyPairRecord(publicKey, privateKey, filePath, true)
  atomicWriteFileSync(
    filePath,
    JSON.stringify({
      v: 1,
      publicKeyPem: record.publicKeyPem,
      privateKeyPem: record.privateKeyPem,
    }, null, 2) + '\n',
    TERMINAL_ID_FILE_MODE,
  )
  return record
}
