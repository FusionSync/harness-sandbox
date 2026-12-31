/**
 * Pure native DOM "Devices / 设备互联" management panel for harness-mesh.
 * Zero external UI frameworks (0 Vue / 0 Element / 0 React); styled via DSH CSS variables.
 *
 * Features:
 * - Local node card with `allowRemoteAccess` toggle & inline device displayName editor
 * - `harness-control` pairing / endpoint configuration card (pair with one-time code / generate code)
 * - Live device directory showing `online` / `offline` / `suspended` (Standby Cloud Sandbox) / `waking`
 * - One-click Connect / Wake & Connect / Disconnect
 * - "Add Remote Workspace" shortcut for connected online nodes
 */

export const HARNESS_DEVICES_PANEL_ID = 'harness-devicenet-panel'
export const HARNESS_DEVICES_PANEL_STYLE_ID = 'harness-devicenet-panel-style'
export const HARNESS_REMOTE_FOLDER_PICKER_OPEN_EVENT = 'harness-remote-folder-picker:open'

export const HARNESS_DEVICES_ICON_SVG =
  '<svg width="18" height="18" viewBox="0 0 18 18" fill="none" xmlns="http://www.w3.org/2000/svg">' +
  '<rect x="2" y="2.5" width="6" height="5" rx="1.2" stroke="currentColor" stroke-width="1.35"/>' +
  '<rect x="10" y="10.5" width="6" height="5" rx="1.2" stroke="currentColor" stroke-width="1.35"/>' +
  '<rect x="10" y="2.5" width="6" height="5" rx="1.2" stroke="currentColor" stroke-width="1.35"/>' +
  '<path d="M5 7.5v3.5a2 2 0 0 0 2 2h3M8 5h2" stroke="currentColor" stroke-width="1.35" stroke-linecap="round"/>' +
  '</svg>'

export interface PanelDeviceItem {
  readonly terminalId: string
  readonly deviceNetId: string
  readonly kind: string
  readonly displayName: string
  readonly hostname: string
  readonly isLocal: boolean
  readonly online: boolean
  readonly presence: 'online' | 'offline' | 'suspended' | 'waking'
  readonly allowRemoteAccess: boolean
  readonly connection: 'disconnected' | 'connecting' | 'connected' | 'waking'
  readonly pathKind?: string
  readonly rttMs?: number | null
}

export interface PanelDirectorySnapshot {
  readonly localTerminalId: string
  readonly localDeviceNetId: string
  readonly localDisplayName: string
  readonly allowRemoteAccess: boolean
  readonly controlPlaneUrl: string
  readonly connectedSignaling: boolean
  readonly devices: readonly PanelDeviceItem[]
}

export interface DevicesPanelApi {
  getDirectory(): Promise<PanelDirectorySnapshot>
  refreshDirectory(): Promise<PanelDirectorySnapshot>
  setLocalRemoteAccess(enabled: boolean): Promise<{ enabled: boolean }>
  connectDevice(deviceNetId: string): Promise<{ deviceNetId: string; state: string; waking?: boolean; retryAfterMs?: number }>
  disconnectDevice(deviceNetId: string): Promise<{ deviceNetId: string; state: string }>
  renameDevice(terminalId: string, displayName: string): Promise<{ terminalId: string; displayName: string }>
  pairWithCode?(params: { controlPlaneUrl: string; code: string }): Promise<unknown>
  startPairing?(): Promise<{ code: string; expiresAt: string }>
  openRemoteWorkspacePicker?(deviceNetId: string): void
  getLocale(): string
}

export interface DevicesPanelText {
  panelTitle: string
  subtitle: string
  refresh: string
  localNode: string
  allowRemoteAccess: string
  allowRemoteAccessHint: string
  controlPlaneTitle: string
  controlPlaneUrlPlaceholder: string
  pairingCodePlaceholder: string
  pairButton: string
  generateCodeButton: string
  devicesHeading: string
  noPeers: string
  connect: string
  wakeAndConnect: string
  disconnect: string
  addWorkspace: string
  rename: string
  save: string
  cancel: string
  statusOnline: string
  statusOffline: string
  statusSuspended: string
  statusWaking: string
  connectedBadge: string
  kindDesktop: string
  kindByoServer: string
  kindCloudSandbox: string
  kindAgentSandbox: string
  wakingToast: string
  pairedToast: string
}

export function resolveDevicesPanelText(lang?: string): DevicesPanelText {
  const normalized = (lang ?? '').trim().toLowerCase()
  if (normalized.startsWith('zh')) {
    return {
      panelTitle: '设备互联',
      subtitle: '管理本机接入、自建控制面配对、在线节点与待机云沙箱。',
      refresh: '刷新',
      localNode: '本机节点',
      allowRemoteAccess: '允许其他设备远程接入本机',
      allowRemoteAccessHint: '开启后，同账号设备可通过加密通道访问本机工作区与会话。',
      controlPlaneTitle: '控制面连接与设备配对',
      controlPlaneUrlPlaceholder: '控制面地址，例如 https://control.example.com',
      pairingCodePlaceholder: '输入一次性配对码（如 AB3D-9K2M）',
      pairButton: '配对入网',
      generateCodeButton: '生成配对码',
      devicesHeading: '网格设备列表',
      noPeers: '暂无其他设备，可使用配对码接入自备服务器或拉起云沙箱。',
      connect: '连接',
      wakeAndConnect: '唤醒并连接',
      disconnect: '断开',
      addWorkspace: '添加远程工作区',
      rename: '重命名',
      save: '保存',
      cancel: '取消',
      statusOnline: '在线',
      statusOffline: '离线',
      statusSuspended: '待机休眠',
      statusWaking: '唤醒中…',
      connectedBadge: '已连接',
      kindDesktop: '桌面端',
      kindByoServer: '自备服务器',
      kindCloudSandbox: '云沙箱',
      kindAgentSandbox: '托管智能体',
      wakingToast: '云沙箱正在唤醒，请稍候…',
      pairedToast: '配对成功，正在同步设备列表…',
    }
  }
  return {
    panelTitle: 'Devices',
    subtitle: 'Manage local remote access, harness-control pairing, online peers, and standby cloud sandboxes.',
    refresh: 'Refresh',
    localNode: 'This Device',
    allowRemoteAccess: 'Allow remote access to this device',
    allowRemoteAccessHint: 'When enabled, trusted devices on your account can connect to workspaces and sessions here.',
    controlPlaneTitle: 'Control Plane & Device Pairing',
    controlPlaneUrlPlaceholder: 'Control plane URL, e.g. https://control.example.com',
    pairingCodePlaceholder: 'One-time pairing code (e.g. AB3D-9K2M)',
    pairButton: 'Pair Device',
    generateCodeButton: 'Generate Code',
    devicesHeading: 'Mesh Devices',
    noPeers: 'No peer devices yet. Pair another host or provision a cloud sandbox.',
    connect: 'Connect',
    wakeAndConnect: 'Wake & Connect',
    disconnect: 'Disconnect',
    addWorkspace: 'Add Remote Workspace',
    rename: 'Rename',
    save: 'Save',
    cancel: 'Cancel',
    statusOnline: 'Online',
    statusOffline: 'Offline',
    statusSuspended: 'Suspended',
    statusWaking: 'Waking…',
    connectedBadge: 'Connected',
    kindDesktop: 'Desktop',
    kindByoServer: 'BYO Server',
    kindCloudSandbox: 'Cloud Sandbox',
    kindAgentSandbox: 'Agent Sandbox',
    wakingToast: 'Cloud sandbox is waking up…',
    pairedToast: 'Paired successfully; refreshing devices…',
  }
}

const DEVICES_PANEL_CSS = `
.harness-dp-root {
  display: flex;
  flex-direction: column;
  gap: 16px;
  padding: 20px 24px;
  max-width: 920px;
  margin: 0 auto;
  box-sizing: border-box;
  font-family: var(--dsw-font-family, inherit);
  color: var(--dsw-alias-label-primary, #0f1115);
}
.harness-dp-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}
.harness-dp-title { margin: 0; font-size: 20px; font-weight: 600; }
.harness-dp-subtitle { margin: 4px 0 0; font-size: 13px; color: var(--dsw-alias-label-tertiary, #6b7280); }
.harness-dp-card {
  border-radius: 12px;
  border: 0.5px solid var(--dsw-alias-border-l2, rgba(0, 0, 0, 0.1));
  background: var(--dsw-alias-bg-layer-2, #ffffff);
  padding: 16px 18px;
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.harness-dp-card-title { margin: 0; font-size: 14px; font-weight: 600; }
.harness-dp-row { display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap; }
.harness-dp-inline { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.harness-dp-meta { font-size: 12px; color: var(--dsw-alias-label-tertiary, #6b7280); font-family: ui-monospace, monospace; }
.harness-dp-input {
  flex: 1;
  min-width: 180px;
  height: 32px;
  padding: 0 10px;
  border-radius: 8px;
  border: 0.5px solid var(--dsw-alias-border-l3, rgba(0, 0, 0, 0.16));
  background: var(--dsw-alias-bg-layer-1, #ffffff);
  color: inherit;
  font-size: 13px;
}
.harness-dp-btn {
  height: 30px;
  padding: 0 12px;
  border-radius: 8px;
  border: 0.5px solid var(--dsw-alias-border-l3, rgba(0, 0, 0, 0.14));
  background: var(--dsw-alias-button-elevated-fill, #ffffff);
  color: inherit;
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
}
.harness-dp-btn:disabled { opacity: 0.45; cursor: not-allowed; }
.harness-dp-btn-primary {
  background: var(--dsw-alias-state-business-primary, #4176e6);
  border-color: var(--dsw-alias-state-business-primary, #4176e6);
  color: #ffffff;
}
.harness-dp-btn-danger {
  border-color: color-mix(in srgb, var(--dsw-alias-state-error-primary, #dc2626) 35%, transparent);
  color: var(--dsw-alias-state-error-primary, #dc2626);
}
.harness-dp-device-list { display: flex; flex-direction: column; gap: 10px; }
.harness-dp-device-item {
  border-radius: 10px;
  border: 0.5px solid var(--dsw-alias-border-l2, rgba(0, 0, 0, 0.08));
  background: var(--dsw-alias-bg-layer-1, #fafafa);
  padding: 12px 14px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}
.harness-dp-badge {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 20px;
  padding: 0 8px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 500;
}
.harness-dp-badge-online { background: rgba(16, 185, 129, 0.12); color: #059669; }
.harness-dp-badge-offline { background: rgba(107, 114, 128, 0.12); color: #6b7280; }
.harness-dp-badge-suspended { background: rgba(245, 158, 11, 0.14); color: #b45309; }
.harness-dp-badge-waking { background: rgba(59, 130, 246, 0.14); color: #2563eb; }
.harness-dp-badge-kind { background: rgba(99, 102, 241, 0.1); color: #4f46e5; }
.harness-dp-banner {
  padding: 8px 12px;
  border-radius: 8px;
  font-size: 12.5px;
  background: rgba(65, 118, 230, 0.08);
  color: var(--dsw-alias-state-business-primary, #4176e6);
}
`

function kindLabel(kind: string, t: DevicesPanelText): string {
  switch (kind) {
    case 'cloud_sandbox': return t.kindCloudSandbox
    case 'agent_sandbox': return t.kindAgentSandbox
    case 'byo_server': return t.kindByoServer
    default: return t.kindDesktop
  }
}

function presenceLabel(presence: PanelDeviceItem['presence'], t: DevicesPanelText): string {
  switch (presence) {
    case 'online': return t.statusOnline
    case 'suspended': return t.statusSuspended
    case 'waking': return t.statusWaking
    default: return t.statusOffline
  }
}

export class HarnessDevicesPanelView {
  private readonly container: HTMLElement
  private readonly api: DevicesPanelApi
  private styleEl: HTMLElement | null = null
  private createdStyle = false
  private snapshot: PanelDirectorySnapshot | null = null
  private busy = false
  private notice = ''
  private generatedCode = ''
  private renamingTerminalId: string | null = null
  private destroyed = false

  constructor(container: HTMLElement, api: DevicesPanelApi) {
    this.container = container
    this.api = api
    this.ensureStyle()
  }

  private ensureStyle(): void {
    if (typeof document === 'undefined' || !document.head) return
    let existing = document.getElementById(HARNESS_DEVICES_PANEL_STYLE_ID)
    if (!existing) {
      existing = document.createElement('style')
      existing.id = HARNESS_DEVICES_PANEL_STYLE_ID
      existing.textContent = DEVICES_PANEL_CSS
      document.head.appendChild(existing)
      this.createdStyle = true
    }
    this.styleEl = existing
  }

  async mount(): Promise<void> {
    await this.reload(false)
  }

  async reload(forceRefresh = true): Promise<void> {
    if (this.destroyed) return
    this.busy = true
    this.render()
    try {
      this.snapshot = forceRefresh
        ? await this.api.refreshDirectory()
        : await this.api.getDirectory()
    } catch (err) {
      this.notice = err instanceof Error ? err.message : String(err)
    } finally {
      this.busy = false
      if (!this.destroyed) this.render()
    }
  }

  destroy(): void {
    this.destroyed = true
    this.container.innerHTML = ''
    if (this.createdStyle && this.styleEl?.parentElement) {
      this.styleEl.remove()
    }
    this.styleEl = null
  }

  render(): void {
    if (this.destroyed) return
    const doc = this.container.ownerDocument ?? globalThis.document
    const t = resolveDevicesPanelText(this.api.getLocale())
    const snap = this.snapshot

    this.container.innerHTML = ''
    const root = doc.createElement('div')
    root.className = 'harness-dp-root'
    root.setAttribute('data-harness-devices-panel', 'true')
    this.container.appendChild(root)

    // Header
    const header = doc.createElement('div')
    header.className = 'harness-dp-header'
    const headerLeft = doc.createElement('div')
    const h2 = doc.createElement('h2')
    h2.className = 'harness-dp-title'
    h2.textContent = t.panelTitle
    const sub = doc.createElement('p')
    sub.className = 'harness-dp-subtitle'
    sub.textContent = t.subtitle
    headerLeft.appendChild(h2)
    headerLeft.appendChild(sub)

    const refreshBtn = doc.createElement('button')
    refreshBtn.type = 'button'
    refreshBtn.className = 'harness-dp-btn'
    refreshBtn.setAttribute('data-harness-dp-refresh', 'true')
    refreshBtn.disabled = this.busy
    refreshBtn.textContent = t.refresh
    refreshBtn.addEventListener('click', () => {
      void this.reload(true)
    })
    header.appendChild(headerLeft)
    header.appendChild(refreshBtn)
    root.appendChild(header)

    if (this.notice) {
      const banner = doc.createElement('div')
      banner.className = 'harness-dp-banner'
      banner.setAttribute('data-harness-dp-notice', 'true')
      banner.textContent = this.notice
      root.appendChild(banner)
    }

    // Card 1: Local Node & Remote Access Switch
    const localCard = doc.createElement('section')
    localCard.className = 'harness-dp-card'
    localCard.setAttribute('data-harness-dp-local-card', 'true')
    const localTitle = doc.createElement('h3')
    localTitle.className = 'harness-dp-card-title'
    localTitle.textContent = t.localNode
    localCard.appendChild(localTitle)

    const localTop = doc.createElement('div')
    localTop.className = 'harness-dp-row'
    const localInfo = doc.createElement('div')
    const localNameEl = doc.createElement('strong')
    localNameEl.setAttribute('data-harness-dp-local-name', 'true')
    localNameEl.textContent = snap?.localDisplayName || '(unregistered)'
    const localMetaEl = doc.createElement('div')
    localMetaEl.className = 'harness-dp-meta'
    localMetaEl.textContent = snap
      ? `ID: ${snap.localTerminalId} · Mesh: ${snap.localDeviceNetId}`
      : ''
    localInfo.appendChild(localNameEl)
    localInfo.appendChild(localMetaEl)

    const toggleLabel = doc.createElement('label')
    toggleLabel.className = 'harness-dp-inline'
    const toggleInput = doc.createElement('input')
    toggleInput.type = 'checkbox'
    toggleInput.checked = snap?.allowRemoteAccess ?? false
    toggleInput.setAttribute('data-harness-dp-allow-remote-toggle', 'true')
    toggleInput.addEventListener('change', () => {
      const next = toggleInput.checked
      void this.api.setLocalRemoteAccess(next)
        .then(() => this.reload(true))
        .catch((err) => {
          this.notice = err instanceof Error ? err.message : String(err)
          this.render()
        })
    })
    const toggleSpan = doc.createElement('span')
    toggleSpan.textContent = t.allowRemoteAccess
    toggleLabel.appendChild(toggleInput)
    toggleLabel.appendChild(toggleSpan)
    localTop.appendChild(localInfo)
    localTop.appendChild(toggleLabel)
    localCard.appendChild(localTop)

    const hintEl = doc.createElement('div')
    hintEl.className = 'harness-dp-meta'
    hintEl.textContent = t.allowRemoteAccessHint
    localCard.appendChild(hintEl)
    root.appendChild(localCard)

    // Card 2: Control Plane & Pairing
    const cpCard = doc.createElement('section')
    cpCard.className = 'harness-dp-card'
    cpCard.setAttribute('data-harness-dp-pairing-card', 'true')
    const cpTitle = doc.createElement('h3')
    cpTitle.className = 'harness-dp-card-title'
    cpTitle.textContent = t.controlPlaneTitle
    cpCard.appendChild(cpTitle)

    const pairRow = doc.createElement('div')
    pairRow.className = 'harness-dp-inline'
    const urlInput = doc.createElement('input')
    urlInput.type = 'text'
    urlInput.className = 'harness-dp-input'
    urlInput.setAttribute('data-harness-dp-control-url', 'true')
    urlInput.placeholder = t.controlPlaneUrlPlaceholder
    urlInput.value = snap?.controlPlaneUrl ?? ''

    const codeInput = doc.createElement('input')
    codeInput.type = 'text'
    codeInput.className = 'harness-dp-input'
    codeInput.setAttribute('data-harness-dp-pair-code', 'true')
    codeInput.placeholder = t.pairingCodePlaceholder

    const pairBtn = doc.createElement('button')
    pairBtn.type = 'button'
    pairBtn.className = 'harness-dp-btn harness-dp-btn-primary'
    pairBtn.setAttribute('data-harness-dp-pair-btn', 'true')
    pairBtn.textContent = t.pairButton
    pairBtn.addEventListener('click', () => {
      if (!this.api.pairWithCode) return
      const controlPlaneUrl = urlInput.value.trim()
      const code = codeInput.value.trim()
      if (!controlPlaneUrl || !code) return
      void this.api.pairWithCode({ controlPlaneUrl, code })
        .then(() => {
          this.notice = t.pairedToast
          codeInput.value = ''
          return this.reload(true)
        })
        .catch((err) => {
          this.notice = err instanceof Error ? err.message : String(err)
          this.render()
        })
    })

    pairRow.appendChild(urlInput)
    pairRow.appendChild(codeInput)
    pairRow.appendChild(pairBtn)

    if (this.api.startPairing) {
      const genBtn = doc.createElement('button')
      genBtn.type = 'button'
      genBtn.className = 'harness-dp-btn'
      genBtn.setAttribute('data-harness-dp-generate-code', 'true')
      genBtn.textContent = t.generateCodeButton
      genBtn.addEventListener('click', () => {
        void this.api.startPairing?.()
          .then((res) => {
            this.generatedCode = res.code
            this.notice = `Pairing code: ${res.code}`
            this.render()
          })
          .catch((err) => {
            this.notice = err instanceof Error ? err.message : String(err)
            this.render()
          })
      })
      pairRow.appendChild(genBtn)
    }

    cpCard.appendChild(pairRow)
    if (this.generatedCode) {
      const codeBadge = doc.createElement('div')
      codeBadge.className = 'harness-dp-meta'
      codeBadge.setAttribute('data-harness-dp-generated-code', 'true')
      codeBadge.textContent = `Pairing Code: ${this.generatedCode}`
      cpCard.appendChild(codeBadge)
    }
    root.appendChild(cpCard)

    // Card 3: Mesh Devices List (online / offline / suspended / waking)
    const listCard = doc.createElement('section')
    listCard.className = 'harness-dp-card'
    const listTitle = doc.createElement('h3')
    listTitle.className = 'harness-dp-card-title'
    listTitle.textContent = t.devicesHeading
    listCard.appendChild(listTitle)

    const listWrap = doc.createElement('div')
    listWrap.className = 'harness-dp-device-list'
    listWrap.setAttribute('data-harness-dp-device-list', 'true')
    const peers = (snap?.devices ?? []).filter((d) => !d.isLocal)

    if (peers.length === 0) {
      const empty = doc.createElement('div')
      empty.className = 'harness-dp-meta'
      empty.textContent = t.noPeers
      listWrap.appendChild(empty)
    } else {
      for (const dev of peers) {
        const row = doc.createElement('div')
        row.className = 'harness-dp-device-item'
        row.setAttribute('data-harness-dp-device', dev.deviceNetId)
        row.setAttribute('data-harness-dp-presence', dev.presence)
        row.setAttribute('data-harness-dp-kind', dev.kind)

        const infoCol = doc.createElement('div')
        const topLine = doc.createElement('div')
        topLine.className = 'harness-dp-inline'

        const nameEl = doc.createElement('strong')
        nameEl.setAttribute('data-harness-dp-device-name', 'true')
        nameEl.textContent = dev.displayName
        topLine.appendChild(nameEl)

        const kindBadge = doc.createElement('span')
        kindBadge.className = 'harness-dp-badge harness-dp-badge-kind'
        kindBadge.textContent = kindLabel(dev.kind, t)
        topLine.appendChild(kindBadge)

        const presenceBadge = doc.createElement('span')
        presenceBadge.className = `harness-dp-badge harness-dp-badge-${dev.presence}`
        presenceBadge.setAttribute('data-harness-dp-presence-badge', dev.presence)
        presenceBadge.textContent = presenceLabel(dev.presence, t)
        topLine.appendChild(presenceBadge)

        if (dev.connection === 'connected') {
          const connBadge = doc.createElement('span')
          connBadge.className = 'harness-dp-badge harness-dp-badge-online'
          connBadge.textContent = dev.rttMs ? `${t.connectedBadge} (${dev.rttMs}ms)` : t.connectedBadge
          topLine.appendChild(connBadge)
        }

        infoCol.appendChild(topLine)
        const meta = doc.createElement('div')
        meta.className = 'harness-dp-meta'
        meta.textContent = `${dev.hostname} · ${dev.terminalId}`
        infoCol.appendChild(meta)

        if (this.renamingTerminalId === dev.terminalId) {
          const renameRow = doc.createElement('div')
          renameRow.className = 'harness-dp-inline'
          const renameInput = doc.createElement('input')
          renameInput.type = 'text'
          renameInput.className = 'harness-dp-input'
          renameInput.value = dev.displayName
          renameInput.setAttribute('data-harness-dp-rename-input', dev.terminalId)
          const saveBtn = doc.createElement('button')
          saveBtn.type = 'button'
          saveBtn.className = 'harness-dp-btn harness-dp-btn-primary'
          saveBtn.textContent = t.save
          saveBtn.addEventListener('click', () => {
            const nextName = renameInput.value.trim()
            if (!nextName) return
            void this.api.renameDevice(dev.terminalId, nextName)
              .then(() => {
                this.renamingTerminalId = null
                return this.reload(true)
              })
              .catch((err) => {
                this.notice = err instanceof Error ? err.message : String(err)
                this.render()
              })
          })
          const cancelRenameBtn = doc.createElement('button')
          cancelRenameBtn.type = 'button'
          cancelRenameBtn.className = 'harness-dp-btn'
          cancelRenameBtn.textContent = t.cancel
          cancelRenameBtn.addEventListener('click', () => {
            this.renamingTerminalId = null
            this.render()
          })
          renameRow.appendChild(renameInput)
          renameRow.appendChild(saveBtn)
          renameRow.appendChild(cancelRenameBtn)
          infoCol.appendChild(renameRow)
        }

        const actionsCol = doc.createElement('div')
        actionsCol.className = 'harness-dp-inline'

        const renameBtn = doc.createElement('button')
        renameBtn.type = 'button'
        renameBtn.className = 'harness-dp-btn'
        renameBtn.setAttribute('data-harness-dp-rename', dev.terminalId)
        renameBtn.textContent = t.rename
        renameBtn.addEventListener('click', () => {
          this.renamingTerminalId = dev.terminalId
          this.render()
        })
        actionsCol.appendChild(renameBtn)

        if (dev.connection === 'connected') {
          const addWsBtn = doc.createElement('button')
          addWsBtn.type = 'button'
          addWsBtn.className = 'harness-dp-btn harness-dp-btn-primary'
          addWsBtn.setAttribute('data-harness-dp-add-workspace', dev.deviceNetId)
          addWsBtn.textContent = t.addWorkspace
          addWsBtn.addEventListener('click', () => {
            if (this.api.openRemoteWorkspacePicker) {
              this.api.openRemoteWorkspacePicker(dev.deviceNetId)
            } else if (typeof window !== 'undefined' && typeof window.dispatchEvent === 'function') {
              const EventCtor = typeof CustomEvent === 'function' ? CustomEvent : Event
              window.dispatchEvent(new EventCtor(HARNESS_REMOTE_FOLDER_PICKER_OPEN_EVENT, {
                detail: { deviceNetId: dev.deviceNetId },
              } as CustomEventInit))
            }
          })
          actionsCol.appendChild(addWsBtn)

          const discBtn = doc.createElement('button')
          discBtn.type = 'button'
          discBtn.className = 'harness-dp-btn harness-dp-btn-danger'
          discBtn.setAttribute('data-harness-dp-disconnect', dev.deviceNetId)
          discBtn.textContent = t.disconnect
          discBtn.addEventListener('click', () => {
            void this.api.disconnectDevice(dev.deviceNetId)
              .then(() => this.reload(true))
              .catch((err) => {
                this.notice = err instanceof Error ? err.message : String(err)
                this.render()
              })
          })
          actionsCol.appendChild(discBtn)
        } else {
          const canConnect = dev.presence === 'online' || dev.presence === 'suspended'
          const connBtn = doc.createElement('button')
          connBtn.type = 'button'
          connBtn.className = 'harness-dp-btn harness-dp-btn-primary'
          connBtn.setAttribute('data-harness-dp-connect', dev.deviceNetId)
          connBtn.disabled = !canConnect
          connBtn.textContent = dev.presence === 'suspended' ? t.wakeAndConnect : t.connect
          connBtn.addEventListener('click', () => {
            void this.api.connectDevice(dev.deviceNetId)
              .then((res) => {
                if (res.waking) this.notice = t.wakingToast
                return this.reload(true)
              })
              .catch((err) => {
                this.notice = err instanceof Error ? err.message : String(err)
                this.render()
              })
          })
          actionsCol.appendChild(connBtn)
        }

        row.appendChild(infoCol)
        row.appendChild(actionsCol)
        listWrap.appendChild(row)
      }
    }

    listCard.appendChild(listWrap)
    root.appendChild(listCard)
  }
}
