/**
 * Durable JSON-backed session bootstrap store (0 SQLite).
 *
 * - Keeps full opaque `pluginContext` in memory (redacted of sensitive token/secret keys on disk).
 * - Resolves subagent sessions via `resolveSessionLineage(ctx, sessionId)` (max depth 8, cycle-safe).
 * - Serializes per-session writes with an atomic promise lock.
 */

import fs from 'node:fs/promises'
import path from 'node:path'
import {
  atomicWriteFileSync,
  getContextService,
  resolveSessionLineage,
  type DshAgentLike,
  type DshKvTableLike,
  type DshStorageDomainInstanceLike,
  type DshStorageDomainLike,
  type MeshContextLike,
  type SessionBootstrapped,
} from '../../../harness-shared/src/index'

export interface PersistedSessionRecord extends SessionBootstrapped {
  readonly updatedAt: number
}

const SENSITIVE_KEY_RE =
  /token|secret|password|passwd|cookie|authorization|credential|api[-_]?key|private[-_]?key|bearer|signature|ticket/i
const SENSITIVE_VAL_RE = /^\s*(?:bearer|basic|digest|token)\s+\S+/i

export function redactSensitiveFields(value: unknown, depth = 0): unknown {
  if (depth > 16 || value === null || value === undefined) return value
  if (typeof value === 'string') {
    return SENSITIVE_VAL_RE.test(value) ? '' : value
  }
  if (Array.isArray(value)) {
    return value.map((item) => redactSensitiveFields(item, depth + 1))
  }
  if (typeof value === 'object') {
    const out: Record<string, unknown> = {}
    for (const [k, v] of Object.entries(value as Record<string, unknown>)) {
      if (SENSITIVE_KEY_RE.test(k)) {
        continue
      }
      if (typeof v === 'string' && SENSITIVE_VAL_RE.test(v)) {
        continue
      }
      out[k] = redactSensitiveFields(v, depth + 1)
    }
    return out
  }
  return value
}

export function redactSessionRecordForDisk(record: PersistedSessionRecord): PersistedSessionRecord {
  return {
    sessionId: record.sessionId,
    mode: record.mode,
    locked: record.locked,
    pluginContext: redactSensitiveFields(record.pluginContext),
    updatedAt: record.updatedAt,
  }
}

export class HeadlessSessionStore {
  private readonly records = new Map<string, PersistedSessionRecord>()
  private readonly sessionLocks = new Map<string, Promise<unknown>>()
  private readonly persistFilePath?: string
  private domain: DshStorageDomainInstanceLike<string, PersistedSessionRecord> | undefined
  private table: DshKvTableLike<string, PersistedSessionRecord> | undefined
  private opened = false

  constructor(options?: { persistFilePath?: string }) {
    this.persistFilePath = options?.persistFilePath
  }

  get size(): number {
    return this.records.size
  }

  async open(ctx?: MeshContextLike): Promise<void> {
    if (this.opened) return
    this.opened = true

    const storageDomain = getContextService<DshStorageDomainLike>(ctx, 'storageDomain')
    if (storageDomain) {
      try {
        const domain = await storageDomain.open({
          name: 'harness_headless_sessions',
          version: 1,
          invalidRecords: 'backup-and-skip',
        })
        this.domain = domain as DshStorageDomainInstanceLike<string, PersistedSessionRecord>
        this.table = this.domain.table('sessions')
        for (const [key, value] of this.table.entries()) {
          if (value && typeof value.sessionId === 'string' && !this.records.has(key)) {
            this.records.set(key, value)
          }
        }
        return
      } catch {
        // Fall through to file/memory persistence
      }
    }

    if (this.persistFilePath) {
      try {
        const raw = await fs.readFile(this.persistFilePath, 'utf8')
        const parsed = JSON.parse(raw) as Record<string, PersistedSessionRecord>
        if (parsed && typeof parsed === 'object') {
          for (const [sid, rec] of Object.entries(parsed)) {
            if (rec && typeof rec.sessionId === 'string' && !this.records.has(sid)) {
              this.records.set(sid, rec)
            }
          }
        }
      } catch {
        // Ignore ENOENT or unreadable initial file
      }
    }
  }

  async close(): Promise<void> {
    const domain = this.domain
    this.domain = undefined
    this.table = undefined
    this.opened = false
    if (domain) {
      await domain.close().catch(() => undefined)
    }
  }

  getDirect(sessionId: string): PersistedSessionRecord | undefined {
    return this.records.get(sessionId)
  }

  resolve(
    ctx: MeshContextLike | undefined,
    sessionId: string | undefined,
    directAgent?: DshAgentLike,
  ): PersistedSessionRecord | undefined {
    if (!sessionId) return undefined
    const direct = this.records.get(sessionId)
    if (direct) return direct

    const lineage = resolveSessionLineage(ctx, sessionId, { agent: directAgent })
    for (const candidateId of lineage) {
      const found = this.records.get(candidateId)
      if (found) return found
    }
    return undefined
  }

  list(): PersistedSessionRecord[] {
    return [...this.records.values()]
  }

  withSessionLock<T>(sessionId: string, fn: () => Promise<T>): Promise<T> {
    const previous = this.sessionLocks.get(sessionId) ?? Promise.resolve()
    const run = previous.catch(() => undefined).then(fn)
    const settled = run.catch(() => undefined)
    this.sessionLocks.set(sessionId, settled)
    void settled.then(() => {
      if (this.sessionLocks.get(sessionId) === settled) {
        this.sessionLocks.delete(sessionId)
      }
    })
    return run
  }

  async put(record: Omit<PersistedSessionRecord, 'updatedAt'> & { updatedAt?: number }): Promise<PersistedSessionRecord> {
    return await this.withSessionLock(record.sessionId, async () => {
      const normalized: PersistedSessionRecord = {
        sessionId: record.sessionId,
        mode: record.mode,
        locked: record.locked,
        pluginContext: record.pluginContext,
        updatedAt: record.updatedAt ?? Date.now(),
      }
      this.records.set(normalized.sessionId, normalized)
      await this.flushRecordToDisk(normalized)
      return normalized
    })
  }

  async delete(sessionId: string): Promise<boolean> {
    return await this.withSessionLock(sessionId, async () => {
      const existed = this.records.delete(sessionId)
      if (this.table) {
        const diskDeleted = await this.table.delete(sessionId)
        return existed || diskDeleted
      }
      if (this.persistFilePath) {
        await this.flushJsonFile()
      }
      return existed
    })
  }

  clearSecrets(): void {
    for (const [sid, rec] of this.records) {
      this.records.set(sid, redactSessionRecordForDisk(rec))
    }
  }

  clearMemory(): void {
    this.records.clear()
  }

  private async flushRecordToDisk(record: PersistedSessionRecord): Promise<void> {
    const redacted = redactSessionRecordForDisk(record)
    if (this.table) {
      await this.table.put(redacted.sessionId, redacted)
      return
    }
    if (this.persistFilePath) {
      await this.flushJsonFile()
    }
  }

  private async flushJsonFile(): Promise<void> {
    if (!this.persistFilePath) return
    const serialized: Record<string, PersistedSessionRecord> = {}
    for (const [sid, rec] of this.records) {
      serialized[sid] = redactSessionRecordForDisk(rec)
    }
    await fs.mkdir(path.dirname(this.persistFilePath), { recursive: true, mode: 0o700 })
    atomicWriteFileSync(this.persistFilePath, `${JSON.stringify(serialized, null, 2)}\n`, 0o600)
  }
}
