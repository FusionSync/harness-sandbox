import fs from 'node:fs'
import path from 'node:path'
import { defaultGatekeeperScopeRegistry, type CallerScope } from './gatekeeper-scope'
import type { CallerContext } from './gatekeeper-types'

export type ScopeCapture =
  | { readonly kind: 'session'; readonly cwd?: string }
  | { readonly kind: 'workspace'; readonly path?: string }

export type AclVerdict =
  | { readonly allowed: true; readonly capture?: ScopeCapture }
  | { readonly allowed: false; readonly status: 403 | 503; readonly code: string; readonly message: string }

export interface AclPolicyHooks {
  readonly isAdmissionPaused?: () => boolean
  readonly isSessionLocked?: (sessionId: string) => boolean
  readonly extraSupervisorPrefixes?: readonly string[]
}

export type WsInboundVerdict =
  | { readonly allowed: true }
  | {
      readonly allowed: false
      readonly code: string
      readonly message: string
      readonly streamId?: string
      readonly errorFrameJson?: string
    }

export class WsConnectionAclState {
  readonly eventStreamIds = new Set<string>()
  readonly captures = new Map<string, ScopeCapture>()
  readonly eventClientIds = new Set<string>()
}

const PATH_FIELD_KEYS = new Set([
  'cwd',
  'path',
  'directory',
  'dir',
  'root',
  'rootpath',
  'targetpath',
  'oldpath',
  'newpath',
  'filepath',
  'workspacepath',
  'from',
  'to',
  'paths',
])

const SESSION_FIELD_KEYS = new Set([
  'sessionid',
  'session_id',
  'workspacefilescopeid',
  'agentid',
  'parentsessionid',
  'childsessionid',
])
const WORKSPACE_FIELD_KEYS = new Set(['workspaceid', 'workspace_id'])

const HARD_DENIED_NAMESPACES = new Set([
  'pluginmanager',
  'pluginmarket',
  'pluginregistryprobe',
  'plugininventory',
  'pluginrecommendations',
  'dynamiccordisrunner',
  'account',
  'schedule',
  'liveshareshares',
  'liveshare',
  'cuaaccess',
  'forgepanel',
  'job',
  'mcpmanager',
  'directorypicker',
  'productanalytics',
  'agentteams',
])

const HARD_DENIED_METHODS = new Set([
  'settings/replace',
  'settings/update',
  'settings/opensettingsdocument',
  'session/openworkspacepath',
  'session/workspacepathapplications',
  'session/search',
  'workspace/initializedefault',
])

export const NON_OWNER_ALLOWED_METHODS: readonly string[] = [
  'session/create',
  'session/prompt',
  'session/cancel',
  'session/selectModel',
  'session/modelCatalog',
  'session/page',
  'session/fork',
  'session/rename',
  'session/list',
  'session/follow',
  'session/control',
  'session/state',
  'session/observeState',
  'session/observeEvent',
  'session/observeProjections',
  'session/projections',
  'session/events',
  'session/wait',
  'session/attachment',
  'session/updateQueue',
  'skills/list',
  'commands/list',
  'commands/execute',
  'subagent/list',
  'subagent/prompt',
  'subagent/interruptByParent',
  'subagents/prompt',
  'subagents/interruptByUser',
  'agentPresets/list',
  'agentPresets/select',
  'agentPresets/read',
  'officeKit/render',
  'fileReferences/list',
  'fileUploads/upload',
  'toolResults/watch',
  'userQuestions/answer',
  'userQuestions/attachWait',
  'llm/listProviders',
  'llm/listConfigurableProviders',
  'remoteAccess/follow',
  'file',
  '$events',
  '$events/result',
]

export const NON_OWNER_ALLOWED_NAMESPACES: readonly string[] = ['workspace', 'workspaceFiles', 'goals', 'goal']

export const CONFIG_SYNC_METHODS: readonly string[] = [
  'settings/describe',
  'settings/mutate',
  'credentials/describe',
  'credentials/set',
  'credentials/unset',
]
export const CONFIG_SYNC_SETTINGS_NAMESPACES: readonly string[] = ['llm-pi-ai', 'free-search']

const ALLOWED_METHOD_SET = new Set(NON_OWNER_ALLOWED_METHODS.map((m) => m.toLowerCase()))
const ALLOWED_NAMESPACE_SET = new Set(NON_OWNER_ALLOWED_NAMESPACES.map((m) => m.toLowerCase()))
const CONFIG_SYNC_SET = new Set(CONFIG_SYNC_METHODS.map((m) => m.toLowerCase()))
const CONFIG_SYNC_NS_SET = new Set(CONFIG_SYNC_SETTINGS_NAMESPACES)

const EVENTS_STREAM_ENDPOINT = '$events'
const EVENTS_RESULT_ENDPOINT = '$events/result'

const DANGER_FULL_ACCESS_PATTERN = /danger[-_\s]*full[-_\s]*access/i

const PRIVILEGED_SLASH_COMMAND_RE =
  /^\s*\/+(?:permissions?|permission[-_]?presets?|sandbox(?:[-_]?mode)?|approval(?:[-_]?policy)?|danger[-_\s]*full[-_\s]*access)(?=$|[\s/:=])/i

const PRIVILEGED_COMMAND_NAME_RE =
  /^(?:permissions?|permission[-_]?presets?|sandbox(?:[-_]?mode)?|approval(?:[-_]?policy)?|danger[-_\s]*full[-_\s]*access)$/i

const COMMAND_NAME_FIELD_KEYS = new Set(['command', 'cmd', 'commandname', 'slashcommand', 'name'])
const SKIP_COMMAND_SCAN_KEYS = new Set(['submittedattachments', 'attachments'])

const MAX_SYMLINK_DEPTH = 40

function normalizeMethodName(raw: string): string {
  return raw.trim().replace(/^\/+/, '').toLowerCase()
}

function methodNamespace(normalized: string): string {
  const idx = normalized.indexOf('/')
  return idx >= 0 ? normalized.slice(0, idx) : normalized
}

function isCommandsExecuteMethod(method: string): boolean {
  const m = normalizeMethodName(method)
  return (
    m === 'commands/execute'
    || m === 'commands.execute'
    || m.endsWith('/commands/execute')
    || m.endsWith(':commands/execute')
  )
}

function containsPrivilegedSlashCommand(value: unknown, depth = 0, parentKey?: string): boolean {
  if (depth > 16 || value === null || value === undefined) return false
  if (typeof value === 'string') {
    if (PRIVILEGED_SLASH_COMMAND_RE.test(value)) return true
    if (parentKey && COMMAND_NAME_FIELD_KEYS.has(parentKey) && PRIVILEGED_COMMAND_NAME_RE.test(value.trim())) {
      return true
    }
    return false
  }
  if (Array.isArray(value)) {
    return value.some((item) => containsPrivilegedSlashCommand(item, depth + 1, parentKey))
  }
  if (typeof value === 'object') {
    const rec = value as Record<string, unknown>
    if (rec.type === 'image' && typeof rec.mediaType === 'string' && typeof rec.data === 'string') {
      return false
    }
    for (const [k, v] of Object.entries(rec)) {
      const lower = k.toLowerCase()
      if (SKIP_COMMAND_SCAN_KEYS.has(lower)) continue
      if (containsPrivilegedSlashCommand(v, depth + 1, lower)) return true
    }
  }
  return false
}

function extractPositionalCommandAgentId(rawPayload: unknown): string | undefined {
  if (!rawPayload || typeof rawPayload !== 'object' || Array.isArray(rawPayload)) return undefined
  const rec = rawPayload as Record<string, unknown>
  const candidates = [
    rec.args,
    rec.payload && typeof rec.payload === 'object' && !Array.isArray(rec.payload)
      ? (rec.payload as Record<string, unknown>).args
      : undefined,
  ]
  for (const args of candidates) {
    if (Array.isArray(args) && typeof args[0] === 'string' && args[0].trim()) {
      return args[0].trim()
    }
  }
  return undefined
}

function deny(code: string, message: string, status: 403 | 503 = 403): AclVerdict & { allowed: false } {
  return { allowed: false, status, code, message }
}

function containsNeverApprovalPolicy(value: unknown, depth = 0): boolean {
  if (depth > 16 || value === null || value === undefined || typeof value !== 'object') return false
  if (Array.isArray(value)) return value.some((item) => containsNeverApprovalPolicy(item, depth + 1))
  for (const [k, v] of Object.entries(value as Record<string, unknown>)) {
    const key = k.toLowerCase()
    if ((key === 'approvalpolicy' || key === 'policy' || key === 'approval') && v === 'never') return true
    if (v && typeof v === 'object' && containsNeverApprovalPolicy(v, depth + 1)) return true
  }
  return false
}

function containsDangerFullAccess(value: unknown, depth = 0): boolean {
  if (depth > 16 || value === null || value === undefined) return false
  if (typeof value === 'string') {
    return DANGER_FULL_ACCESS_PATTERN.test(value)
  }
  if (Array.isArray(value)) {
    return value.some((item) => containsDangerFullAccess(item, depth + 1))
  }
  if (typeof value === 'object') {
    for (const [k, v] of Object.entries(value as Record<string, unknown>)) {
      if (DANGER_FULL_ACCESS_PATTERN.test(k)) return true
      if (containsDangerFullAccess(v, depth + 1)) return true
    }
  }
  return false
}

export function parseSafeRequestUrl(rawPath: string): {
  ok: true
  pathname: string
  searchParams: URLSearchParams
} | {
  ok: false
  reason: string
} {
  if (!rawPath || !rawPath.startsWith('/')) {
    return { ok: false, reason: 'Request path must start with "/"' }
  }
  const qIndex = rawPath.indexOf('?')
  const rawPathname = qIndex >= 0 ? rawPath.slice(0, qIndex) : rawPath
  let decodedPathname: string
  try {
    decodedPathname = decodeURIComponent(rawPathname)
  } catch {
    return { ok: false, reason: 'Malformed percent-encoding in URL path' }
  }
  if (decodedPathname.includes('\0') || decodedPathname.includes('\\')) {
    return { ok: false, reason: 'Illegal character in URL path' }
  }
  const segments = decodedPathname.split('/')
  if (segments.some((seg) => seg === '..')) {
    return { ok: false, reason: 'Path traversal segment ".." is forbidden in URL path' }
  }
  try {
    const parsed = new URL(rawPath, 'http://gatekeeper.local')
    return { ok: true, pathname: parsed.pathname, searchParams: parsed.searchParams }
  } catch {
    return { ok: false, reason: 'Invalid URL' }
  }
}

export function isRouteWhitelisted(pathname: string): boolean {
  return (
    pathname === '/api'
    || pathname.startsWith('/api/')
    || pathname === '/sidebar'
    || pathname.startsWith('/sidebar/')
  )
}

export function isSupervisorRouteWhitelisted(
  pathname: string,
  method = 'GET',
  extraPrefixes?: readonly string[],
): boolean {
  if (pathname === '/internal/control' || pathname.startsWith('/internal/control/')) {
    return true
  }
  if (extraPrefixes) {
    for (const rawPrefix of extraPrefixes) {
      const prefix = rawPrefix.trim().replace(/\/+$/, '')
      if (prefix && (pathname === prefix || pathname.startsWith(`${prefix}/`))) {
        return true
      }
    }
  }
  const m = method.toUpperCase()
  if ((m === 'GET' || m === 'HEAD') && (pathname === '/healthz' || pathname === '/readyz' || pathname === '/api/health')) {
    return true
  }
  return false
}

export function resolveCanonicalPath(targetPath: string, baseDir?: string, depth = 0): string {
  if (depth > MAX_SYMLINK_DEPTH) {
    throw Object.assign(new Error(`Too many symbolic links resolving "${targetPath}"`), { code: 'ELOOP' })
  }
  const abs = path.isAbsolute(targetPath)
    ? path.resolve(targetPath)
    : path.resolve(baseDir ?? process.cwd(), targetPath)

  try {
    return fs.realpathSync(abs)
  } catch (err) {
    if ((err as NodeJS.ErrnoException)?.code === 'ELOOP') throw err
  }

  try {
    const stat = fs.lstatSync(abs)
    if (stat.isSymbolicLink()) {
      const linkTarget = fs.readlinkSync(abs)
      const resolvedLink = path.isAbsolute(linkTarget)
        ? linkTarget
        : path.resolve(path.dirname(abs), linkTarget)
      return resolveCanonicalPath(resolvedLink, undefined, depth + 1)
    }
  } catch (err) {
    if ((err as NodeJS.ErrnoException)?.code === 'ELOOP') throw err
  }

  const tailSegments: string[] = []
  let current = abs
  while (true) {
    const parent = path.dirname(current)
    if (parent === current) {
      return path.resolve(current, ...tailSegments)
    }
    tailSegments.unshift(path.basename(current))
    current = parent
    try {
      const realAncestor = fs.realpathSync(current)
      return path.resolve(realAncestor, ...tailSegments)
    } catch (err) {
      if ((err as NodeJS.ErrnoException)?.code === 'ELOOP') throw err
      try {
        const stat = fs.lstatSync(current)
        if (stat.isSymbolicLink()) {
          const linkTarget = fs.readlinkSync(current)
          const resolvedLink = path.isAbsolute(linkTarget)
            ? linkTarget
            : path.resolve(path.dirname(current), linkTarget)
          const canonicalLink = resolveCanonicalPath(resolvedLink, undefined, depth + 1)
          return path.resolve(canonicalLink, ...tailSegments)
        }
      } catch (innerErr) {
        if ((innerErr as NodeJS.ErrnoException)?.code === 'ELOOP') throw innerErr
      }
    }
  }
}

export function resolveCanonicalRootStrict(rootPath: string, depth = 0): string | null {
  if (depth > MAX_SYMLINK_DEPTH) return null
  const trimmed = rootPath.trim()
  if (!trimmed || trimmed.includes('\0') || !path.isAbsolute(trimmed)) {
    return null
  }
  const abs = path.resolve(trimmed)
  try {
    return fs.realpathSync(abs)
  } catch (err) {
    const code = (err as NodeJS.ErrnoException)?.code
    if (code && code !== 'ENOENT' && code !== 'ENOTDIR') {
      return null
    }
  }

  try {
    const stat = fs.lstatSync(abs)
    if (stat.isSymbolicLink()) {
      const linkTarget = fs.readlinkSync(abs)
      const resolvedLink = path.isAbsolute(linkTarget)
        ? linkTarget
        : path.resolve(path.dirname(abs), linkTarget)
      return resolveCanonicalRootStrict(resolvedLink, depth + 1)
    }
    return null
  } catch (err) {
    const code = (err as NodeJS.ErrnoException)?.code
    if (code && code !== 'ENOENT' && code !== 'ENOTDIR') {
      return null
    }
  }

  const tailSegments: string[] = []
  let current = abs
  while (true) {
    const parent = path.dirname(current)
    if (parent === current) {
      try {
        const realRoot = fs.realpathSync(current)
        return path.resolve(realRoot, ...tailSegments)
      } catch {
        return null
      }
    }
    tailSegments.unshift(path.basename(current))
    current = parent
    try {
      const realAncestor = fs.realpathSync(current)
      return path.resolve(realAncestor, ...tailSegments)
    } catch (err) {
      const code = (err as NodeJS.ErrnoException)?.code
      if (code && code !== 'ENOENT' && code !== 'ENOTDIR') {
        return null
      }
      try {
        const stat = fs.lstatSync(current)
        if (stat.isSymbolicLink()) {
          const linkTarget = fs.readlinkSync(current)
          const resolvedLink = path.isAbsolute(linkTarget)
            ? linkTarget
            : path.resolve(path.dirname(current), linkTarget)
          const canonicalLink = resolveCanonicalRootStrict(resolvedLink, depth + 1)
          if (!canonicalLink) return null
          return path.resolve(canonicalLink, ...tailSegments)
        }
        return null
      } catch (innerErr) {
        const innerCode = (innerErr as NodeJS.ErrnoException)?.code
        if (innerCode && innerCode !== 'ENOENT' && innerCode !== 'ENOTDIR') {
          return null
        }
      }
    }
  }
}

export function isPathWithinAllowedRoots(
  candidatePath: string,
  allowedRoots: readonly string[],
  baseDir?: string,
): boolean {
  if (allowedRoots.length === 0) return false
  try {
    const resolvedRoots = allowedRoots.map((root) => resolveCanonicalPath(root))
    const effectiveBase = baseDir ?? resolvedRoots[0]!
    const canonicalTarget = resolveCanonicalPath(candidatePath, effectiveBase)

    return resolvedRoots.some((root) => {
      if (canonicalTarget === root) return true
      const prefix = root.endsWith(path.sep) ? root : `${root}${path.sep}`
      return canonicalTarget.startsWith(prefix)
    })
  } catch {
    return false
  }
}

export function isCallerJailed(caller: CallerContext): boolean {
  if (caller.role === 'owner' || caller.role === 'supervisor') return false
  if (caller.role === 'app_locked' && caller.unjailed === true) return false
  return true
}

function isGlobalForbiddenMethod(method: string): boolean {
  const m = normalizeMethodName(method)
  if (m === 'open.external' || m === 'sidebar/api/open.external' || m.endsWith('/open.external')) return true
  if (
    m === 'directorypicker/pick'
    || m === 'directory-picker/pick'
    || m.endsWith('/directorypicker/pick')
    || m.endsWith('/directory-picker/pick')
  ) {
    return true
  }
  return false
}

function isTerminalMethod(method: string): boolean {
  const m = normalizeMethodName(method)
  return m === 'terminal' || m.startsWith('terminal/') || m.startsWith('terminal.')
}

function collectStringFieldValues(value: unknown, keys: ReadonlySet<string>, out: string[], depth = 0): void {
  if (depth > 16 || value === null || value === undefined) return
  if (Array.isArray(value)) {
    for (const item of value) collectStringFieldValues(item, keys, out, depth + 1)
    return
  }
  if (typeof value !== 'object') return
  for (const [k, v] of Object.entries(value as Record<string, unknown>)) {
    if (keys.has(k.toLowerCase()) && typeof v === 'string') out.push(v.trim())
    if (v && typeof v === 'object') collectStringFieldValues(v, keys, out, depth + 1)
  }
}

export function checkNonOwnerRpcMethod(caller: CallerContext, method: string, payload?: unknown): AclVerdict {
  const m = normalizeMethodName(method)
  if (!m) return deny('gatekeeper/forbidden-method', 'Empty RPC method is not allowed')
  if (isGlobalForbiddenMethod(m)) {
    return deny('gatekeeper/forbidden-method', `Method "${method}" is forbidden for remote callers`)
  }
  if (isTerminalMethod(m)) {
    if (caller.allowTerminal === true) return { allowed: true }
    return caller.role === 'guest'
      ? deny('gatekeeper/terminal-forbidden', `Terminal method "${method}" is forbidden for guest role`)
      : deny('gatekeeper/terminal-disabled', `Terminal method "${method}" is disabled for this ${caller.role} caller`)
  }
  const ns = methodNamespace(m)
  if (HARD_DENIED_NAMESPACES.has(ns) || ns.startsWith('liveshare') || HARD_DENIED_METHODS.has(m)) {
    return deny('gatekeeper/forbidden-method', `Method "${method}" is forbidden for ${caller.role} role`)
  }
  if (CONFIG_SYNC_SET.has(m)) {
    if (caller.role !== 'app_locked' || caller.allowConfigSync !== true) {
      return deny('gatekeeper/forbidden-method', `Method "${method}" is forbidden for ${caller.role} role`)
    }
    if (ns === 'settings') {
      const namespaces: string[] = []
      collectStringFieldValues(payload, new Set(['namespace', 'ns']), namespaces)
      if (namespaces.length === 0 || namespaces.some((value) => !CONFIG_SYNC_NS_SET.has(value))) {
        return deny(
          'gatekeeper/forbidden-settings-namespace',
          `Method "${method}" is restricted to settings namespaces: ${CONFIG_SYNC_SETTINGS_NAMESPACES.join(', ')}`,
        )
      }
    }
    return { allowed: true }
  }
  if (ALLOWED_METHOD_SET.has(m) || ALLOWED_NAMESPACE_SET.has(ns)) {
    if (isCommandsExecuteMethod(m)) {
      if (
        containsDangerFullAccess(payload)
        || containsNeverApprovalPolicy(payload)
        || containsPrivilegedSlashCommand(payload)
      ) {
        return deny(
          'gatekeeper/privilege-escalation',
          `Permission/sandbox slash commands via "${method}" are forbidden for ${caller.role} role`,
        )
      }
    }
    return { allowed: true }
  }
  return deny('gatekeeper/forbidden-method', `Method "${method}" is not in the ${caller.role} allowlist`)
}

function checkNonOwnerSidebarMethod(caller: CallerContext, method: string): AclVerdict {
  const m = normalizeMethodName(method)
  if (isGlobalForbiddenMethod(m)) {
    return deny('gatekeeper/open-external-blocked', `Sidebar method "${method}" is forbidden for remote callers`)
  }
  if (isTerminalMethod(m) || m.startsWith('exec') || m.startsWith('shell')) {
    if (caller.allowTerminal === true) return { allowed: true }
    return deny('gatekeeper/terminal-forbidden', `Sidebar method "${method}" requires terminal access`)
  }
  if (
    m === 'git.push'
    || m === 'git/push'
    || m.startsWith('git.remote')
    || m.startsWith('git/remote')
    || m.startsWith('git.credential')
    || m.startsWith('git/credential')
  ) {
    return deny('gatekeeper/forbidden-method', `Sidebar method "${method}" is forbidden for ${caller.role} role`)
  }
  return { allowed: true }
}

interface SessionRef {
  readonly key: string
  readonly value: string
}

interface RequestFacts {
  methods: string[]
  sidebarMethods: string[]
  nestedMethods: string[]
  paths: string[]
  sessionRefs: SessionRef[]
  workspaceIds: string[]
}

function emptyFacts(): RequestFacts {
  return { methods: [], sidebarMethods: [], nestedMethods: [], paths: [], sessionRefs: [], workspaceIds: [] }
}

function collectCandidateFields(value: unknown, out: RequestFacts, depth = 0): void {
  if (depth > 16 || value === null || value === undefined) return
  if (Array.isArray(value)) {
    for (const item of value) {
      collectCandidateFields(item, out, depth + 1)
    }
    return
  }
  if (typeof value !== 'object') return

  for (const [key, val] of Object.entries(value as Record<string, unknown>)) {
    const lower = key.toLowerCase()
    if ((lower === 'method' || lower === 'endpoint') && typeof val === 'string' && val.trim()) {
      out.nestedMethods.push(val.trim())
    }
    if (PATH_FIELD_KEYS.has(lower)) {
      if (typeof val === 'string' && val.trim()) {
        out.paths.push(val.trim())
      } else if (Array.isArray(val)) {
        for (const item of val) {
          if (typeof item === 'string' && item.trim()) {
            out.paths.push(item.trim())
          }
        }
      }
    }
    if (SESSION_FIELD_KEYS.has(lower) && typeof val === 'string' && val.trim()) {
      out.sessionRefs.push({ key: lower, value: val.trim() })
    }
    if (WORKSPACE_FIELD_KEYS.has(lower) && typeof val === 'string' && val.trim()) {
      out.workspaceIds.push(val.trim())
    }
    if (val && typeof val === 'object') {
      collectCandidateFields(val, out, depth + 1)
    }
  }
}

function collectSearchParams(searchParams: URLSearchParams, out: RequestFacts, includeMethods: boolean): void {
  for (const [k, v] of searchParams.entries()) {
    const lower = k.toLowerCase()
    const value = v.trim()
    if (!value) continue
    if (PATH_FIELD_KEYS.has(lower)) out.paths.push(value)
    if (SESSION_FIELD_KEYS.has(lower)) out.sessionRefs.push({ key: lower, value })
    if (WORKSPACE_FIELD_KEYS.has(lower)) out.workspaceIds.push(value)
    if (includeMethods && (lower === 'method' || lower === 'endpoint')) out.nestedMethods.push(value)
  }
}

function findFirstStringField(value: unknown, key: string, depth = 0): string | undefined {
  if (depth > 8 || !value || typeof value !== 'object' || Array.isArray(value)) return undefined
  const rec = value as Record<string, unknown>
  const direct = rec[key]
  if (typeof direct === 'string' && direct.trim()) return direct.trim()
  for (const v of Object.values(rec)) {
    if (v && typeof v === 'object' && !Array.isArray(v)) {
      const nested = findFirstStringField(v, key, depth + 1)
      if (nested) return nested
    }
  }
  return undefined
}

function sessionInExplicitGrant(caller: CallerContext, sessionId: string): boolean {
  return Boolean(caller.allowedSessionIds && caller.allowedSessionIds.includes(sessionId))
}

function workspaceInExplicitGrant(caller: CallerContext, workspaceId: string): boolean {
  return Boolean(caller.allowedWorkspaces && caller.allowedWorkspaces.includes(workspaceId))
}

export function isSessionInCallerScope(caller: CallerContext, scope: CallerScope, sessionId: string): boolean {
  if (caller.role === 'owner') return true
  if (sessionInExplicitGrant(caller, sessionId)) return true
  if (!isCallerJailed(caller)) {
    return !(caller.allowedSessionIds && caller.allowedSessionIds.length > 0)
  }
  return scope.isSessionVerified(sessionId)
}

function scopeFor(caller: CallerContext, scope?: CallerScope): CallerScope {
  return scope ?? defaultGatekeeperScopeRegistry.forCaller(caller)
}

function checkPolicyHooks(facts: RequestFacts, rawPayload: unknown, hooks?: AclPolicyHooks): AclVerdict {
  if (!hooks) return { allowed: true }
  if (hooks.isAdmissionPaused?.() === true) {
    const creating = facts.methods
      .map(normalizeMethodName)
      .some((m) => m === 'session/create' || m === 'session/fork')
    if (creating) {
      return deny('instance_draining', 'Instance is draining; new sessions are not admitted', 503)
    }
  }
  const isCmdExec = facts.methods.some(isCommandsExecuteMethod)
  if (hooks.isSessionLocked && facts.sessionRefs.length > 0) {
    const locked = facts.sessionRefs.find((ref) => hooks.isSessionLocked!(ref.value))
    if (
      locked
      && (
        containsDangerFullAccess(rawPayload)
        || containsNeverApprovalPolicy(rawPayload)
        || (isCmdExec && containsPrivilegedSlashCommand(rawPayload))
      )
    ) {
      return deny('gatekeeper/session-locked', `Session "${locked.value}" is locked; sandbox/approval escalation is forbidden`)
    }
  }
  return { allowed: true }
}

function checkRequest(
  caller: CallerContext,
  facts: RequestFacts,
  rawPayload: unknown,
  scope: CallerScope,
  hooks?: AclPolicyHooks,
): AclVerdict {
  if (facts.methods.some(isCommandsExecuteMethod)) {
    const posAgentId = extractPositionalCommandAgentId(rawPayload)
    if (posAgentId && !facts.sessionRefs.some((r) => r.value === posAgentId)) {
      facts.sessionRefs.push({ key: 'agentid', value: posAgentId })
    }
  }

  for (const method of [...facts.methods, ...facts.sidebarMethods, ...facts.nestedMethods]) {
    if (isGlobalForbiddenMethod(method)) {
      return deny('gatekeeper/forbidden-method', `Method "${method}" is forbidden for remote callers`)
    }
  }
  const policyVerdict = checkPolicyHooks(facts, rawPayload, hooks)
  if (!policyVerdict.allowed) return policyVerdict
  if (caller.role === 'owner') return { allowed: true }

  for (const method of facts.methods) {
    const verdict = checkNonOwnerRpcMethod(caller, method, rawPayload)
    if (!verdict.allowed) return verdict
  }
  for (const method of facts.sidebarMethods) {
    const verdict = checkNonOwnerSidebarMethod(caller, method)
    if (!verdict.allowed) return verdict
  }

  if (containsDangerFullAccess(rawPayload)) {
    return deny('gatekeeper/privilege-escalation', `Escalation to "danger-full-access" is forbidden for ${caller.role} role`)
  }

  if (caller.allowedSessionIds && caller.allowedSessionIds.length > 0) {
    for (const ref of facts.sessionRefs) {
      if (!caller.allowedSessionIds.includes(ref.value) && !(isCallerJailed(caller) && scope.isSessionVerified(ref.value))) {
        return deny('gatekeeper/session-out-of-scope', `Session "${ref.value}" is outside caller's allowed sessions`)
      }
    }
  }
  if (caller.allowedWorkspaces && caller.allowedWorkspaces.length > 0) {
    for (const wid of facts.workspaceIds) {
      if (!caller.allowedWorkspaces.includes(wid) && !(isCallerJailed(caller) && scope.isWorkspaceVerified(wid))) {
        return deny('gatekeeper/workspace-out-of-scope', `Workspace "${wid}" is outside caller's allowed workspaces`)
      }
    }
  }

  if (!isCallerJailed(caller)) {
    return { allowed: true }
  }

  const roots = caller.allowedRoots ?? []
  const normalizedMethods = facts.methods.map(normalizeMethodName)
  const isSessionCreate = normalizedMethods.includes('session/create')
  const isSessionFork = normalizedMethods.includes('session/fork')
  const isWorkspaceCreate = normalizedMethods.includes('workspace/create')
  let capture: ScopeCapture | undefined

  if (isSessionCreate) {
    const cwd = findFirstStringField(rawPayload, 'cwd')
    const workspaceId = findFirstStringField(rawPayload, 'workspaceId')
    if (!cwd && !workspaceId) {
      return deny('gatekeeper/path-jail', 'session/create requires a jailed "cwd" or a verified "workspaceId" for this caller')
    }
    capture = { kind: 'session', cwd: cwd ?? (workspaceId ? scope.workspacePath(workspaceId) : undefined) }
  } else if (isWorkspaceCreate) {
    const wsPath = findFirstStringField(rawPayload, 'path')
    if (!wsPath) {
      return deny('gatekeeper/path-jail', 'workspace/create requires a jailed "path" for this caller')
    }
    capture = { kind: 'workspace', path: wsPath }
  }

  let baseSessionCwd: string | undefined
  for (const ref of facts.sessionRefs) {
    const sid = ref.value
    if (sessionInExplicitGrant(caller, sid) || scope.isSessionVerified(sid)) {
      baseSessionCwd ??= scope.sessionCwd(sid)
      if (isSessionFork && !capture) {
        capture = { kind: 'session', cwd: scope.sessionCwd(sid) }
      }
      continue
    }
    if (isSessionCreate && (ref.key === 'sessionid' || ref.key === 'session_id') && findFirstStringField(rawPayload, 'cwd')) {
      continue
    }
    return deny('gatekeeper/session-out-of-scope', `Session "${sid}" is not verified inside caller's allowedRoots`)
  }

  for (const wid of facts.workspaceIds) {
    if (workspaceInExplicitGrant(caller, wid) || scope.isWorkspaceVerified(wid)) continue
    return deny('gatekeeper/workspace-out-of-scope', `Workspace "${wid}" is not verified inside caller's allowedRoots`)
  }

  if (facts.paths.length > 0) {
    if (roots.length === 0) {
      return deny('gatekeeper/path-jail', 'No allowedRoots configured for jailed caller (fail-closed)')
    }
    let baseDir: string | undefined
    if (baseSessionCwd && isPathWithinAllowedRoots(baseSessionCwd, roots)) {
      baseDir = resolveCanonicalPath(baseSessionCwd)
    }
    if (!baseDir) {
      for (const p of facts.paths) {
        if (path.isAbsolute(p) && isPathWithinAllowedRoots(p, roots)) {
          baseDir = resolveCanonicalPath(p)
          break
        }
      }
    }
    for (const p of facts.paths) {
      if (!isPathWithinAllowedRoots(p, roots, baseDir)) {
        return deny('gatekeeper/path-jail', `Path "${p}" escapes allowedRoots`)
      }
    }
  }

  if (capture?.kind === 'session' && capture.cwd && !path.isAbsolute(capture.cwd)) {
    capture = { kind: 'session', cwd: resolveCanonicalPath(capture.cwd, roots[0]) }
  }
  return capture ? { allowed: true, capture } : { allowed: true }
}

function checkEventResult(caller: CallerContext, payload: unknown, scope: CallerScope): AclVerdict {
  if (caller.role === 'owner') return { allowed: true }
  const rec = payload && typeof payload === 'object' && !Array.isArray(payload)
    ? (payload as Record<string, unknown>)
    : undefined
  const args = rec?.args && typeof rec.args === 'object' && !Array.isArray(rec.args)
    ? (rec.args as Record<string, unknown>)
    : (rec?.payload && typeof rec.payload === 'object' && !Array.isArray(rec.payload)
        ? ((rec.payload as Record<string, unknown>).args as Record<string, unknown> | undefined) ?? (rec.payload as Record<string, unknown>)
        : rec)
  const eventId = typeof args?.eventId === 'string' ? args.eventId : undefined
  const clientId = typeof args?.clientId === 'string' ? args.clientId : undefined
  if (!eventId) {
    return deny('gatekeeper/event-not-owned', '$events/result requires an eventId delivered to this caller')
  }
  const pending = scope.getPendingEvent(eventId)
  if (!pending) {
    return deny('gatekeeper/event-not-owned', `Event "${eventId}" was not delivered to this caller`)
  }
  if (pending.clientId && clientId !== pending.clientId) {
    return deny('gatekeeper/event-not-owned', `Event "${eventId}" belongs to a different event client`)
  }
  if (clientId && !scope.hasEventClient(clientId)) {
    return deny('gatekeeper/event-not-owned', `Event client "${clientId}" is not bound to this caller`)
  }
  scope.settlePendingEvent(eventId)
  return { allowed: true }
}

function extractRpcEnvelopeMethod(body: unknown): string | undefined {
  if (!body || typeof body !== 'object' || Array.isArray(body)) return undefined
  const method = (body as Record<string, unknown>).method
  return typeof method === 'string' && method.trim() ? method.trim() : undefined
}

export function evaluateHttpInboundAcl(params: {
  caller: CallerContext
  method: string
  rawPath: string
  parsedJsonBody?: unknown
  scope?: CallerScope
  hooks?: AclPolicyHooks
}): AclVerdict {
  const parsedUrl = parseSafeRequestUrl(params.rawPath)
  if (!parsedUrl.ok) {
    return deny('gatekeeper/invalid-path', parsedUrl.reason)
  }

  const { pathname, searchParams } = parsedUrl
  const caller = params.caller

  if (caller.role === 'supervisor') {
    if (caller.transport !== 'direct-uds') {
      return deny(
        'gatekeeper/supervisor-uds-only',
        'Supervisor role is strictly restricted to direct-uds transport',
      )
    }
    if (!isSupervisorRouteWhitelisted(pathname, params.method, params.hooks?.extraSupervisorPrefixes)) {
      return deny(
        'gatekeeper/route-not-allowed',
        `Route "${pathname}" is not in Gatekeeper supervisor control allowlist`,
      )
    }
    return { allowed: true }
  }

  if (!isRouteWhitelisted(pathname)) {
    return deny('gatekeeper/route-not-allowed', `Route "${pathname}" is not in Gatekeeper allowlist`)
  }

  if (pathname === '/sidebar/api/open.external') {
    return deny('gatekeeper/open-external-blocked', 'Remote /sidebar/api/open.external is forbidden')
  }

  const scope = scopeFor(caller, params.scope)
  const facts = emptyFacts()
  const body = params.parsedJsonBody
  const envelopeMethod = extractRpcEnvelopeMethod(body)
  let rpcMethod: string | undefined

  if (pathname === '/api') {
    rpcMethod = envelopeMethod
    if (!rpcMethod && caller.role !== 'owner') {
      return deny('gatekeeper/forbidden-method', 'POST /api requires an explicit RPC method for non-owner callers')
    }
  } else if (pathname.startsWith('/api/')) {
    rpcMethod = pathname.slice('/api/'.length)
    if (
      caller.role !== 'owner'
      && envelopeMethod
      && normalizeMethodName(envelopeMethod) !== normalizeMethodName(rpcMethod)
    ) {
      return deny(
        'gatekeeper/forbidden-method',
        `RPC envelope method "${envelopeMethod}" does not match route "/api/${rpcMethod}"`,
      )
    }
  } else if (pathname.startsWith('/sidebar/api/')) {
    const sidebarMethod = pathname.slice('/sidebar/api/'.length)
    if (sidebarMethod) facts.sidebarMethods.push(sidebarMethod)
  } else if (pathname.startsWith('/sidebar/html/')) {
    const rest = pathname.slice('/sidebar/html/'.length)
    const slash = rest.indexOf('/')
    const sid = slash >= 0 ? rest.slice(0, slash) : rest
    if (sid) facts.sessionRefs.push({ key: 'sessionid', value: sid })
    const tail = slash >= 0 ? rest.slice(slash + 1) : ''
    if (tail) facts.paths.push(tail)
  }

  if (rpcMethod) facts.methods.push(rpcMethod)
  collectSearchParams(searchParams, facts, true)
  if (body !== undefined) {
    collectCandidateFields(body, facts)
  }

  const verdict = checkRequest(caller, facts, body, scope, params.hooks)
  if (!verdict.allowed) return verdict

  if (rpcMethod && normalizeMethodName(rpcMethod) === EVENTS_RESULT_ENDPOINT) {
    const eventVerdict = checkEventResult(caller, body, scope)
    if (!eventVerdict.allowed) return eventVerdict
  }
  return verdict
}

export function evaluateWsUpgradeAcl(caller: CallerContext, rawPath: string, scope?: CallerScope): AclVerdict {
  if (caller.role === 'supervisor') {
    return deny(
      'gatekeeper/ws-route-not-allowed',
      'WebSocket upgrades are not permitted on the supervisor control channel',
    )
  }
  const parsedUrl = parseSafeRequestUrl(rawPath)
  if (!parsedUrl.ok) {
    return deny('gatekeeper/invalid-path', parsedUrl.reason)
  }
  const { pathname, searchParams } = parsedUrl
  const allowedWs =
    pathname === '/api/remote.mux'
    || pathname.startsWith('/sidebar/ws/')
  if (!allowedWs) {
    return deny('gatekeeper/ws-route-not-allowed', `WebSocket route "${pathname}" is not allowed`)
  }

  const facts = emptyFacts()
  collectSearchParams(searchParams, facts, false)
  return checkRequest(caller, facts, undefined, scopeFor(caller, scope))
}

export function buildRemoteMuxErrorFrame(streamId: string, code: string, message: string, status = 403): string {
  return JSON.stringify({
    type: 'error',
    streamId,
    error: {
      code,
      message,
      details: { status },
    },
  })
}

export function evaluateWsInboundMessageAcl(
  caller: CallerContext,
  wsPathname: string,
  textData: string,
  options?: { scope?: CallerScope; connection?: WsConnectionAclState; hooks?: AclPolicyHooks },
): WsInboundVerdict {
  let msg: unknown
  try {
    msg = JSON.parse(textData)
  } catch {
    return { allowed: true }
  }
  if (!msg || typeof msg !== 'object' || Array.isArray(msg)) {
    return { allowed: true }
  }

  const scope = scopeFor(caller, options?.scope)
  const rec = msg as Record<string, unknown>
  const streamId = typeof rec.streamId === 'string' ? rec.streamId : undefined
  const isMux = wsPathname === '/api/remote.mux'

  const facts = emptyFacts()
  let openedEndpoint: string | undefined
  if (isMux && rec.type === 'open') {
    const endpoint =
      typeof rec.endpoint === 'string' && rec.endpoint.trim()
        ? rec.endpoint.trim()
        : (typeof rec.method === 'string' && rec.method.trim() ? rec.method.trim() : undefined)
    if (!endpoint && caller.role !== 'owner') {
      const message = 'remote.mux open frame requires an endpoint'
      return {
        allowed: false,
        code: 'gatekeeper/forbidden-method',
        message,
        streamId,
        errorFrameJson: streamId ? buildRemoteMuxErrorFrame(streamId, 'gatekeeper/forbidden-method', message) : undefined,
      }
    }
    if (endpoint) {
      facts.methods.push(endpoint)
      openedEndpoint = endpoint
    }
    collectCandidateFields(rec.payload, facts)
  } else {
    collectCandidateFields(rec, facts)
  }

  let verdict = checkRequest(caller, facts, rec, scope, options?.hooks)
  if (verdict.allowed && openedEndpoint && normalizeMethodName(openedEndpoint) === EVENTS_RESULT_ENDPOINT) {
    verdict = checkEventResult(caller, rec.payload, scope)
  }

  if (verdict.allowed) {
    if (openedEndpoint && streamId && options?.connection) {
      const normalized = normalizeMethodName(openedEndpoint)
      if (normalized === EVENTS_STREAM_ENDPOINT) {
        options.connection.eventStreamIds.add(streamId)
      }
      if (verdict.capture) {
        options.connection.captures.set(streamId, verdict.capture)
      }
    }
    return { allowed: true }
  }

  const errorFrameJson =
    isMux && streamId
      ? buildRemoteMuxErrorFrame(streamId, verdict.code, verdict.message, verdict.status)
      : JSON.stringify({
          type: 'error',
          code: verdict.code,
          message: verdict.message,
          status: verdict.status,
        })

  return {
    allowed: false,
    code: verdict.code,
    message: verdict.message,
    streamId,
    errorFrameJson,
  }
}

export function scrubOutboundHeaders(
  headers: Record<string, string | string[] | undefined>,
): Record<string, string | string[]> {
  const out: Record<string, string | string[]> = {}
  for (const [k, v] of Object.entries(headers)) {
    if (v === undefined) continue
    const lower = k.toLowerCase()
    if (lower === 'set-cookie' || lower === 'set-cookie2') continue
    if (lower === 'transfer-encoding' || lower === 'connection' || lower === 'keep-alive') continue
    out[lower] = v
  }
  return out
}

function recordSessionId(record: Record<string, unknown>, headerObj?: Record<string, unknown>): string | undefined {
  if (typeof record.sessionId === 'string' && record.sessionId) return record.sessionId
  if (typeof record.childSessionId === 'string' && record.childSessionId) return record.childSessionId
  if (typeof headerObj?.id === 'string' && headerObj.id) return headerObj.id
  return undefined
}

function recordParentSessionId(record: Record<string, unknown>, headerObj?: Record<string, unknown>): string | undefined {
  if (typeof record.parentSessionId === 'string' && record.parentSessionId) return record.parentSessionId
  if (typeof record.parentSession === 'string' && record.parentSession) return record.parentSession
  if (typeof headerObj?.parentSessionId === 'string' && headerObj.parentSessionId) return headerObj.parentSessionId
  if (typeof headerObj?.parentSession === 'string' && headerObj.parentSession) return headerObj.parentSession
  return undefined
}

function isRecordAllowedForCaller(
  record: Record<string, unknown>,
  caller: CallerContext,
  scope: CallerScope,
  options?: { requireSessionScope?: boolean },
): boolean {
  if (caller.role === 'owner') return true

  const headerObj =
    record.header && typeof record.header === 'object' && !Array.isArray(record.header)
      ? (record.header as Record<string, unknown>)
      : undefined

  const wid =
    typeof record.workspaceId === 'string'
      ? record.workspaceId
      : (typeof headerObj?.workspaceId === 'string' ? headerObj.workspaceId : undefined)
  if (caller.allowedWorkspaces && caller.allowedWorkspaces.length > 0 && wid) {
    if (!caller.allowedWorkspaces.includes(wid) && !scope.isWorkspaceVerified(wid)) return false
  }

  const sid = recordSessionId(record, headerObj)
  if (caller.allowedSessionIds && caller.allowedSessionIds.length > 0 && sid) {
    if (!caller.allowedSessionIds.includes(sid) && !scope.isSessionVerified(sid)) return false
  }

  if (!isCallerJailed(caller)) return true

  const roots = caller.allowedRoots ?? []
  const candidatePaths: string[] = []
  for (const source of [record, headerObj]) {
    if (!source) continue
    for (const key of ['cwd', 'path', 'directory', 'root', 'workspacePath']) {
      const val = source[key]
      if (typeof val === 'string' && val.trim().length > 0 && path.isAbsolute(val.trim())) {
        candidatePaths.push(val.trim())
      }
    }
  }

  if (candidatePaths.length > 0) {
    if (!candidatePaths.every((p) => isPathWithinAllowedRoots(p, roots))) return false
    const verifiedPath = candidatePaths[0]
    if (sid) scope.markSessionVerified(sid, verifiedPath)
    if (wid) scope.markWorkspaceVerified(wid, verifiedPath)
    if (Array.isArray(record.sessionIds)) {
      for (const item of record.sessionIds) {
        if (typeof item === 'string' && item) scope.markSessionVerified(item, verifiedPath)
      }
    }
    return true
  }

  if (options?.requireSessionScope && sid) {
    if (sessionInExplicitGrant(caller, sid) || scope.isSessionVerified(sid)) return true
    const parent = recordParentSessionId(record, headerObj)
    if (parent && (sessionInExplicitGrant(caller, parent) || scope.isSessionVerified(parent))) {
      scope.markSessionVerified(sid, scope.sessionCwd(parent))
      return true
    }
    return false
  }
  if (options?.requireSessionScope && wid) {
    return workspaceInExplicitGrant(caller, wid) || scope.isWorkspaceVerified(wid)
  }
  return true
}

function filterScrubbedValue(value: unknown, caller: CallerContext, scope: CallerScope, depth = 0): unknown {
  if (depth > 12 || value === null || value === undefined) return value
  if (Array.isArray(value)) {
    const out: unknown[] = []
    for (const item of value) {
      if (item && typeof item === 'object' && !Array.isArray(item)) {
        if (!isRecordAllowedForCaller(item as Record<string, unknown>, caller, scope, { requireSessionScope: true })) {
          continue
        }
        out.push(filterScrubbedValue(item, caller, scope, depth + 1))
      } else {
        out.push(item)
      }
    }
    return out
  }
  if (typeof value === 'object') {
    const rec = value as Record<string, unknown>
    if (isCallerJailed(caller)) {
      const headerObj =
        rec.header && typeof rec.header === 'object' && !Array.isArray(rec.header)
          ? (rec.header as Record<string, unknown>)
          : undefined
      const sid = recordSessionId(rec, headerObj)
      const parent = recordParentSessionId(rec, headerObj)
      if (sid && parent && (sessionInExplicitGrant(caller, parent) || scope.isSessionVerified(parent))) {
        scope.markSessionVerified(sid, scope.sessionCwd(parent))
      }
    }
    const out: Record<string, unknown> = {}
    for (const [k, v] of Object.entries(rec)) {
      out[k] = filterScrubbedValue(v, caller, scope, depth + 1)
    }
    return out
  }
  return value
}

export function needsOutboundScrubbing(caller: CallerContext): boolean {
  return caller.role !== 'owner' && caller.role !== 'supervisor'
}

function applyScopeCapture(caller: CallerContext, scope: CallerScope, capture: ScopeCapture | undefined, value: unknown): void {
  if (!capture || caller.role === 'owner') return
  if (capture.kind === 'session') {
    const createdId = findFirstStringField(value, 'sessionId')
    if (createdId) scope.markSessionVerified(createdId, capture.cwd)
    return
  }
  const workspaceId = findFirstStringField(value, 'workspaceId')
  if (workspaceId) {
    const wsPath = findFirstStringField(value, 'path') ?? capture.path
    const roots = caller.allowedRoots ?? []
    if (!wsPath || !isCallerJailed(caller) || isPathWithinAllowedRoots(wsPath, roots)) {
      scope.markWorkspaceVerified(workspaceId, wsPath)
    }
  }
}

export function scrubOutboundJsonBody(
  caller: CallerContext,
  rawJsonText: string,
  options?: { scope?: CallerScope; capture?: ScopeCapture },
): string {
  if (!needsOutboundScrubbing(caller)) return rawJsonText
  const scope = scopeFor(caller, options?.scope)
  try {
    const parsed = JSON.parse(rawJsonText) as unknown
    applyScopeCapture(caller, scope, options?.capture, parsed)
    const scrubbed = filterScrubbedValue(parsed, caller, scope)
    return JSON.stringify(scrubbed)
  } catch {
    return rawJsonText
  }
}

function collectSessionIdentities(value: unknown, out: string[], depth = 0): void {
  if (depth > 16 || value === null || value === undefined) return
  if (Array.isArray(value)) {
    for (const item of value) collectSessionIdentities(item, out, depth + 1)
    return
  }
  if (typeof value !== 'object') return
  for (const [k, v] of Object.entries(value as Record<string, unknown>)) {
    if (SESSION_FIELD_KEYS.has(k.toLowerCase()) && typeof v === 'string' && v) out.push(v)
    if (v && typeof v === 'object') collectSessionIdentities(v, out, depth + 1)
  }
}

function filterEventStreamFrame(
  caller: CallerContext,
  scope: CallerScope,
  connection: WsConnectionAclState,
  value: Record<string, unknown>,
  textData: string,
): string | null {
  switch (value.type) {
    case 'ready': {
      if (typeof value.clientId === 'string') {
        scope.registerEventClient(value.clientId)
        connection.eventClientIds.add(value.clientId)
      }
      return textData
    }
    case 'waterfall': {
      const eventId = typeof value.eventId === 'string' ? value.eventId : undefined
      const sessions: string[] = []
      if (typeof value.agentId === 'string' && value.agentId) sessions.push(value.agentId)
      collectSessionIdentities(value.request, sessions)
      if (!eventId || sessions.length === 0) return null
      if (!sessions.every((sid) => isSessionInCallerScope(caller, scope, sid))) return null
      const clientId = connection.eventClientIds.size === 1 ? [...connection.eventClientIds][0] : undefined
      scope.recordPendingEvent({ eventId, ...(clientId ? { clientId } : {}), sessionId: sessions[0] })
      return textData
    }
    case 'cancel': {
      if (typeof value.eventId === 'string') {
        if (!scope.getPendingEvent(value.eventId)) return null
        scope.settlePendingEvent(value.eventId)
      }
      return textData
    }
    case 'emit': {
      const sessions: string[] = []
      collectSessionIdentities(value.args, sessions)
      if (!sessions.every((sid) => isSessionInCallerScope(caller, scope, sid))) return null
      return textData
    }
    default:
      return textData
  }
}

export function scrubWsOutboundMessage(
  caller: CallerContext,
  textData: string,
  options?: { scope?: CallerScope; connection?: WsConnectionAclState },
): string | null {
  if (!needsOutboundScrubbing(caller)) return textData
  let parsed: unknown
  try {
    parsed = JSON.parse(textData)
  } catch {
    return textData
  }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    return textData
  }
  const scope = scopeFor(caller, options?.scope)
  const connection = options?.connection ?? new WsConnectionAclState()
  const rec = parsed as Record<string, unknown>
  const streamId = typeof rec.streamId === 'string' ? rec.streamId : undefined

  if (streamId && connection.eventStreamIds.has(streamId)) {
    if (rec.type === 'end' || rec.type === 'error') {
      connection.eventStreamIds.delete(streamId)
      return textData
    }
    if (rec.type === 'item' && rec.value && typeof rec.value === 'object' && !Array.isArray(rec.value)) {
      return filterEventStreamFrame(caller, scope, connection, rec.value as Record<string, unknown>, textData)
    }
    return textData
  }

  if (streamId && connection.captures.has(streamId)) {
    const capture = connection.captures.get(streamId)
    if (rec.type === 'item') {
      applyScopeCapture(caller, scope, capture, rec.value)
    }
    if (rec.type === 'item' || rec.type === 'end' || rec.type === 'error') {
      connection.captures.delete(streamId)
    }
  }

  if (rec.value && typeof rec.value === 'object' && !Array.isArray(rec.value)) {
    if (!isRecordAllowedForCaller(rec.value as Record<string, unknown>, caller, scope, { requireSessionScope: true })) {
      return null
    }
  }
  if (!isRecordAllowedForCaller(rec, caller, scope, { requireSessionScope: true })) {
    return null
  }
  return JSON.stringify(filterScrubbedValue(rec, caller, scope))
}
