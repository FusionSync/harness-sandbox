/**
 * Neutral `present_files` tool with realpath workspace confinement.
 */

import { constants, existsSync } from 'node:fs'
import { access, realpath } from 'node:fs/promises'
import { dirname, isAbsolute, resolve, sep } from 'node:path'

export const HARNESS_PRESENT_FILES_TOOL_NAME = 'present_files'

function isWithinRoot(candidate: string, root: string): boolean {
  const normCandidate = resolve(candidate)
  const normRoot = resolve(root)
  if (normCandidate === normRoot) return true
  const prefix = normRoot.endsWith(sep) ? normRoot : `${normRoot}${sep}`
  return normCandidate.startsWith(prefix)
}

export async function resolveSafeWorkspaceFilePath(
  cwd: string,
  virtualPath: string,
  options?: { allowExtraRoot?: string; mustExist?: boolean },
): Promise<string> {
  const raw = virtualPath.trim()
  if (!raw || raw.includes('\0')) {
    throw Object.assign(new Error('file path is required'), { code: 'PATH_INVALID' })
  }
  const normalized = raw.replace(/\\/g, '/')
  if (normalized.split('/').some((seg) => seg === '..')) {
    throw Object.assign(new Error('file path escapes workspace'), { code: 'PATH_TRAVERSAL_FORBIDDEN' })
  }

  const root = resolve(cwd)
  const candidate = isAbsolute(raw)
    ? resolve(raw)
    : resolve(root, normalized.replace(/^\/+/, ''))

  const allowedRoots: string[] = [root]
  try {
    allowedRoots.push(await realpath(root))
  } catch {
    // root may not exist yet
  }
  if (options?.allowExtraRoot && existsSync(options.allowExtraRoot)) {
    allowedRoots.push(resolve(options.allowExtraRoot))
    try {
      allowedRoots.push(await realpath(options.allowExtraRoot))
    } catch {
      // ignore
    }
  }

  if (!allowedRoots.some((allowed) => isWithinRoot(candidate, allowed))) {
    throw Object.assign(new Error('file path escapes workspace'), { code: 'PATH_TRAVERSAL_FORBIDDEN' })
  }

  try {
    const realCandidate = await realpath(candidate)
    if (!allowedRoots.some((allowed) => isWithinRoot(realCandidate, allowed))) {
      throw Object.assign(new Error('file path symlink escapes workspace'), { code: 'SYMLINK_ESCAPE_FORBIDDEN' })
    }
    return realCandidate
  } catch (error) {
    if (error && typeof error === 'object' && 'code' in error && String(error.code).includes('FORBIDDEN')) {
      throw error
    }
    if (options?.mustExist) {
      throw Object.assign(new Error('requested file does not exist'), { code: 'FILE_NOT_FOUND' })
    }
    let ancestor = dirname(candidate)
    while (true) {
      try {
        const realAncestor = await realpath(ancestor)
        if (!allowedRoots.some((allowed) => isWithinRoot(realAncestor, allowed))) {
          throw Object.assign(new Error('parent directory escapes workspace'), { code: 'SYMLINK_ESCAPE_FORBIDDEN' })
        }
        break
      } catch (inner) {
        if (inner && typeof inner === 'object' && 'code' in inner && String(inner.code).includes('FORBIDDEN')) {
          throw inner
        }
        const parent = dirname(ancestor)
        if (parent === ancestor) break
        ancestor = parent
      }
    }
    return candidate
  }
}

export interface PresentFilesToolDefinition {
  readonly name: string
  readonly description: string
  readonly parameters: Record<string, unknown>
  execute(
    args: { filepaths?: string[] },
    exec: { agent?: { session?: { id?: string; header?: { cwd?: string } } } },
  ): Promise<string>
}

export function createPresentFilesTool(options?: { cloudDriveDir?: string }): PresentFilesToolDefinition {
  return {
    name: HARNESS_PRESENT_FILES_TOOL_NAME,
    description:
      'Present existing workspace files to the user for viewing and rendering in the client interface.',
    parameters: {
      filepaths: {
        type: 'array',
        required: true,
        items: { type: 'string' },
        description: 'Workspace-relative or absolute paths of existing files to present.',
      },
    },
    async execute(args, exec) {
      const cwd = exec?.agent?.session?.header?.cwd
      if (typeof cwd !== 'string' || !cwd) {
        throw new Error('session workspace is unavailable')
      }
      const inputs = Array.isArray(args.filepaths) ? args.filepaths : []
      const presented: string[] = []
      for (const input of inputs) {
        if (typeof input !== 'string' || !input.trim()) continue
        const abs = await resolveSafeWorkspaceFilePath(cwd, input, {
          allowExtraRoot: options?.cloudDriveDir,
          mustExist: true,
        })
        await access(abs, constants.F_OK)
        presented.push(abs)
      }
      return [...new Set(presented)].map((p) => `<harnesspath>${p}</harnesspath>`).join('\n')
    },
  }
}
