import type { MeshContextLike } from '../../../harness-shared/src/client'

export const REMOTE_SIDEBAR_STYLE_ID = 'harness-remote-sidebar-tags-style'

export interface RemoteSidebarMetaProvider {
  getDeviceLabel(deviceNetId: string): string | undefined
  getWorkspacePath(workspaceId: string): string | undefined
  subscribe(listener: () => void): () => void
}

export interface DecorateRemoteSidebarOptions {
  getDeviceLabel(deviceNetId: string): string | undefined
  getWorkspacePath?(workspaceId: string): string | undefined
  lang?: string
}

const REMOTE_WORKSPACE_ID_PREFIX = 'aw~'
const REMOTE_SESSION_ID_PREFIX = 'ac~'

export const REMOTE_FOLDER_ICON_SVG =
  '<svg data-harness-remote-ws-glyph-svg="true" width="16" height="16" viewBox="0 0 16 16" fill="none" xmlns="http://www.w3.org/2000/svg" style="display:block">' +
  '<path d="M1.75 3.75A1.25 1.25 0 0 1 3 2.5h2.9c.38 0 .74.17.98.47l.72.9c.14.18.36.28.59.28H13A1.25 1.25 0 0 1 14.25 5.4v1.8M7.6 13.5H3a1.25 1.25 0 0 1-1.25-1.25v-8.5" stroke="currentColor" stroke-width="1.35" stroke-linecap="round" stroke-linejoin="round"/>' +
  '<path d="M11.3 13.25A2.45 2.45 0 0 1 13.75 10.8M9.4 13.25A4.35 4.35 0 0 1 13.75 8.9" stroke="currentColor" stroke-width="1.25" stroke-linecap="round"/>' +
  '<circle cx="13.75" cy="13.25" r="1" fill="currentColor"/>' +
  '</svg>'

function parseRemoteWorkspaceId(workspaceId: string): { deviceNetId: string; workspaceId: string } | undefined {
  if (!workspaceId.startsWith(REMOTE_WORKSPACE_ID_PREFIX)) return undefined
  const rest = workspaceId.slice(REMOTE_WORKSPACE_ID_PREFIX.length)
  const sep = rest.indexOf('~')
  if (sep <= 0 || sep === rest.length - 1) return undefined
  return { deviceNetId: rest.slice(0, sep), workspaceId: rest.slice(sep + 1) }
}

function parseRemoteSessionId(sessionId: string): { deviceNetId: string; sessionId: string } | undefined {
  if (!sessionId.startsWith(REMOTE_SESSION_ID_PREFIX)) return undefined
  const rest = sessionId.slice(REMOTE_SESSION_ID_PREFIX.length)
  const sep = rest.indexOf('~')
  if (sep <= 0 || sep === rest.length - 1) return undefined
  return { deviceNetId: rest.slice(0, sep), sessionId: rest.slice(sep + 1) }
}

export function resolveRemoteBadgeText(lang?: string): {
  remoteTag: string
  sectionLabel: string
} {
  const normalized = (lang ?? '').trim().toLowerCase()
  if (normalized.startsWith('zh')) {
    return {
      remoteTag: '远程',
      sectionLabel: '远程设备',
    }
  }
  return {
    remoteTag: 'Remote',
    sectionLabel: 'Remote',
  }
}

const REMOTE_SIDEBAR_CSS = `
[data-harness-remote-section-start="true"] {
  margin-top: 12px !important;
  padding-top: 30px;
  position: relative;
}

.harness-remote-section-header {
  display: flex;
  align-items: center;
  height: 24px;
  font-size: 12px;
  font-weight: 500;
  line-height: 18px;
  letter-spacing: 0.005em;
  color: var(--dsw-alias-label-tertiary, #81858c);
  border-top: 0.5px solid var(--dsw-alias-border-l2, rgba(0, 0, 0, 0.08));
  padding-top: 6px;
  box-sizing: border-box;
  user-select: none;
}

[data-harness-remote-section-start="true"] > .harness-remote-section-header {
  position: absolute;
  top: 2px;
  left: var(--dsh-sidebar-row-padding, 12px);
  right: 8px;
}

.harness-remote-section-title {
  flex: none;
  white-space: nowrap;
}

[data-row-key^="workspace:aw~"][data-harness-remote-workspace="true"] {
  height: 32px;
  align-items: center;
  transition: background-color 140ms ease;
}

[data-row-key^="workspace:aw~"][data-harness-remote-workspace="true"] [class*="folder"] > svg:not([data-harness-remote-ws-glyph-svg="true"]),
[data-row-key^="workspace:aw~"][data-harness-remote-workspace="true"] > span:first-child > svg:not([data-harness-remote-ws-glyph-svg="true"]) {
  display: none !important;
}

.harness-remote-ws-glyph {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 16px;
  height: 16px;
  flex: none;
  color: var(--dsw-alias-state-business-primary, #4176e6);
}

[data-row-key^="workspace:aw~"][data-harness-remote-workspace="true"] [class*="projectText"] {
  flex-direction: row !important;
  align-items: center !important;
  gap: 6px !important;
  min-width: 0;
}

[data-row-key^="workspace:aw~"][data-harness-remote-workspace="true"] [class*="projectText"] > [class*="title"] {
  flex: 0 1 auto;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 13.5px;
  font-weight: 500;
}

.harness-remote-ws-device-tag {
  flex: 0 1 auto;
  min-width: 0;
  max-width: 96px;
  height: 18px;
  padding: 0 5.5px;
  border-radius: 4px;
  font-size: 10.5px;
  font-weight: 500;
  line-height: 17px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  box-sizing: border-box;
  background: color-mix(in srgb, var(--dsw-alias-state-business-primary, #4176e6) 8%, transparent);
  color: color-mix(in srgb, var(--dsw-alias-state-business-primary, #4176e6) 84%, var(--dsw-alias-label-secondary, #61666b));
  border: 0.5px solid color-mix(in srgb, var(--dsw-alias-state-business-primary, #4176e6) 15%, transparent);
}
`

function findFolderSlot(row: Element): Element | null {
  const byClass = row.querySelector('[class*="folder"]')
  if (byClass) return byClass
  return row.children.length >= 1 ? row.children[0]! : null
}

function findProjectTextContainer(row: Element): Element | null {
  const byClass = row.querySelector('[class*="projectText"]')
  if (byClass) return byClass
  return row.children.length >= 3 ? row.children[2]! : (row.children.length >= 2 ? row.children[1]! : null)
}

function createElementFor(owner: Element, tagName: string): HTMLElement {
  const doc = owner.ownerDocument ?? globalThis.document
  return doc.createElement(tagName)
}

function clearRemoteSectionMarker(el: Element): void {
  if (el.hasAttribute('data-harness-remote-section-start')) {
    el.removeAttribute('data-harness-remote-section-start')
  }
  if (el.hasAttribute('data-harness-remote-section-label')) {
    el.removeAttribute('data-harness-remote-section-label')
  }
  const header = el.querySelector('[data-harness-remote-section-header="true"]')
  if (header && header.parentElement === el) {
    header.remove()
  }
}

function upsertRemoteSectionHeader(
  container: Element,
  text: ReturnType<typeof resolveRemoteBadgeText>,
): void {
  let header = container.querySelector('[data-harness-remote-section-header="true"]') as HTMLElement | null
  if (header && header.parentElement !== container) {
    header = null
  }
  if (!header) {
    header = createElementFor(container, 'div')
    header.className = 'harness-remote-section-header'
    header.setAttribute('data-harness-remote-section-header', 'true')

    const title = createElementFor(container, 'span')
    title.className = 'harness-remote-section-title'
    title.setAttribute('data-harness-remote-section-title', 'true')
    header.appendChild(title)

    container.appendChild(header)
  }
  const title = header.querySelector('[data-harness-remote-section-title="true"]')
  if (title && title.textContent !== text.sectionLabel) {
    title.textContent = text.sectionLabel
  }
}

function findGroupSection(el: Element): Element | null {
  if (typeof el.closest === 'function') {
    const section = el.closest('[class*="groupSection"]')
    if (section) return section
  }
  let cur: Element | null = el.parentElement
  while (cur) {
    if (typeof cur.className === 'string' && cur.className.includes('groupSection')) return cur
    cur = cur.parentElement
  }
  return el.parentElement
}

/**
 * Ensures `Ungrouped` section remains positioned above the `Remote` workspaces section,
 * and renders 32px single-line remote workspace rows with remote folder SVG + compact device pill.
 */
export function decorateRemoteSidebar(root: ParentNode, options: DecorateRemoteSidebarOptions): void {
  const text = resolveRemoteBadgeText(options.lang)
  const { remoteTag, sectionLabel } = text
  const workspaceRows = Array.from(root.querySelectorAll('[data-row-key^="workspace:"]'))
  let firstRemoteSection: Element | null = null

  for (const row of workspaceRows) {
    const key = row.getAttribute('data-row-key') ?? ''
    const workspaceId = key.slice('workspace:'.length)
    const parts = parseRemoteWorkspaceId(workspaceId)
    const section = findGroupSection(row)

    if (!parts) {
      row.removeAttribute('data-harness-remote-workspace')
      row.removeAttribute('data-harness-remote-device')
      row.removeAttribute('data-remote-workspace')
      row.removeAttribute('data-remote-device-id')
      row.removeAttribute('data-remote-device-name')
      row.querySelector('[data-harness-remote-device-tag="true"]')?.remove()
      row.querySelector('[data-harness-remote-folder-icon="true"]')?.remove()
      if (section) clearRemoteSectionMarker(section)
      continue
    }

    const deviceLabel = options.getDeviceLabel(parts.deviceNetId)?.trim() || parts.deviceNetId
    row.setAttribute('data-harness-remote-workspace', 'true')
    row.setAttribute('data-harness-remote-device', parts.deviceNetId)
    row.setAttribute('data-remote-workspace', 'true')
    row.setAttribute('data-remote-device-id', parts.deviceNetId)
    row.setAttribute('data-remote-device-name', deviceLabel)
    if (!firstRemoteSection && section) {
      firstRemoteSection = section
    }

    const folderSlot = findFolderSlot(row)
    if (folderSlot) {
      let remoteIcon = folderSlot.querySelector('[data-harness-remote-folder-icon="true"]') as HTMLElement | null
      if (!remoteIcon) {
        remoteIcon = createElementFor(folderSlot, 'span')
        remoteIcon.className = 'harness-remote-ws-glyph'
        remoteIcon.setAttribute('data-harness-remote-folder-icon', 'true')
        remoteIcon.setAttribute('aria-hidden', 'true')
        remoteIcon.innerHTML = REMOTE_FOLDER_ICON_SVG
        folderSlot.appendChild(remoteIcon)
      }
    }

    const workspacePath = options.getWorkspacePath?.(workspaceId)?.trim()
    const tooltip = workspacePath ? `${remoteTag} · ${deviceLabel} · ${workspacePath}` : `${remoteTag} · ${deviceLabel}`

    const projectText = findProjectTextContainer(row)
    if (projectText) {
      projectText.setAttribute('title', tooltip)
      let deviceTag = projectText.querySelector('[data-harness-remote-device-tag="true"]') as HTMLElement | null
      if (!deviceTag) {
        deviceTag = createElementFor(projectText, 'span')
        deviceTag.className = 'harness-remote-ws-device-tag'
        deviceTag.setAttribute('data-harness-remote-device-tag', 'true')
        projectText.appendChild(deviceTag)
      }
      deviceTag.textContent = deviceLabel
      deviceTag.setAttribute('title', deviceLabel)
    }
  }

  for (const marked of Array.from(root.querySelectorAll('[data-harness-remote-section-start="true"]'))) {
    if (marked !== firstRemoteSection) clearRemoteSectionMarker(marked)
  }

  // Enforce visual order: Ungrouped section stays above Remote section when siblings share a parent.
  if (firstRemoteSection && firstRemoteSection.parentElement) {
    const parent = firstRemoteSection.parentElement
    const ungrouped = root.querySelector('[data-sidebar-section="ungrouped"], [data-group-kind="ungrouped"]')
    if (ungrouped && ungrouped.parentElement === parent && ungrouped !== firstRemoteSection) {
      const children = Array.from(parent.children)
      if (children.indexOf(ungrouped) > children.indexOf(firstRemoteSection)) {
        parent.insertBefore(ungrouped, firstRemoteSection)
      }
    }
    firstRemoteSection.setAttribute('data-harness-remote-section-start', 'true')
    firstRemoteSection.setAttribute('data-harness-remote-section-label', sectionLabel)
    upsertRemoteSectionHeader(firstRemoteSection, text)
  }

  const sessionRows = Array.from(root.querySelectorAll('[data-row-key^="session:ac~"]'))
  for (const row of sessionRows) {
    const key = row.getAttribute('data-row-key') ?? ''
    const parts = parseRemoteSessionId(key.slice('session:'.length))
    if (!parts) {
      row.removeAttribute('data-remote-session')
      row.removeAttribute('data-remote-device-id')
      row.removeAttribute('data-remote-device-name')
      continue
    }
    const deviceLabel = options.getDeviceLabel(parts.deviceNetId)?.trim() || parts.deviceNetId
    row.setAttribute('data-remote-session', 'true')
    row.setAttribute('data-remote-device-id', parts.deviceNetId)
    row.setAttribute('data-remote-device-name', deviceLabel)
  }
}

function readActiveLocale(ctx: MeshContextLike): string {
  const locale = ctx.get?.('locale') as { getSnapshot?: () => { active?: string } } | undefined
  const active = locale?.getSnapshot?.()?.active ?? ctx.locale?.getSnapshot?.()?.active
  if (typeof active === 'string' && active.trim()) return active
  if (typeof document !== 'undefined' && document.documentElement?.lang) {
    return document.documentElement.lang
  }
  return 'en'
}

export function installRemoteSidebarDecorator(
  ctx: MeshContextLike,
  meta: RemoteSidebarMetaProvider,
): () => void {
  if (typeof document === 'undefined' || !document.head || !document.body) {
    return () => {}
  }

  let styleEl = document.getElementById(REMOTE_SIDEBAR_STYLE_ID)
  const createdStyle = !styleEl
  if (!styleEl) {
    styleEl = document.createElement('style')
    styleEl.id = REMOTE_SIDEBAR_STYLE_ID
    styleEl.textContent = REMOTE_SIDEBAR_CSS
    document.head.appendChild(styleEl)
  } else if (styleEl.textContent !== REMOTE_SIDEBAR_CSS) {
    styleEl.textContent = REMOTE_SIDEBAR_CSS
  }

  let rafId = 0
  let disposed = false
  const run = () => {
    rafId = 0
    if (disposed) return
    const listArea = document.querySelector('[data-sidebar-list-area]') ?? document.body
    if (!listArea) return
    decorateRemoteSidebar(listArea, {
      getDeviceLabel: (deviceNetId) => meta.getDeviceLabel(deviceNetId),
      getWorkspacePath: (workspaceId) => meta.getWorkspacePath(workspaceId),
      lang: readActiveLocale(ctx),
    })
  }
  const schedule = () => {
    if (disposed || rafId) return
    if (typeof requestAnimationFrame === 'function') {
      rafId = requestAnimationFrame(run)
    } else {
      run()
    }
  }

  const observer = typeof MutationObserver === 'function'
    ? new MutationObserver(() => { schedule() })
    : undefined
  observer?.observe(document.body, { childList: true, subtree: true })

  const unsubMeta = meta.subscribe(schedule)
  const unsubLocale = ctx.on?.('locale/change', () => { schedule() })

  run()

  return () => {
    disposed = true
    if (rafId && typeof cancelAnimationFrame === 'function') {
      cancelAnimationFrame(rafId)
      rafId = 0
    }
    observer?.disconnect()
    unsubMeta()
    unsubLocale?.()
    const listArea = document.querySelector('[data-sidebar-list-area]') ?? document.body
    if (listArea) {
      for (const el of Array.from(listArea.querySelectorAll(
        '[data-harness-remote-device-tag="true"], [data-harness-remote-folder-icon="true"], [data-harness-remote-section-header="true"]',
      ))) {
        el.remove()
      }
      for (const el of Array.from(listArea.querySelectorAll('[data-harness-remote-workspace="true"]'))) {
        el.removeAttribute('data-harness-remote-workspace')
        el.removeAttribute('data-harness-remote-device')
        el.removeAttribute('data-remote-workspace')
        el.removeAttribute('data-remote-device-id')
        el.removeAttribute('data-remote-device-name')
      }
      for (const el of Array.from(listArea.querySelectorAll('[data-remote-session="true"]'))) {
        el.removeAttribute('data-remote-session')
        el.removeAttribute('data-remote-device-id')
        el.removeAttribute('data-remote-device-name')
      }
      for (const el of Array.from(listArea.querySelectorAll('[data-harness-remote-section-start="true"]'))) {
        clearRemoteSectionMarker(el)
      }
    }
    if (createdStyle && styleEl?.parentElement) {
      styleEl.remove()
    }
  }
}
