/**
 * Pure native DOM remote folder picker modal (bilingual zh-CN / en, zero UI frameworks).
 */

export const REMOTE_FOLDER_PICKER_STYLE_ID = 'harness-remote-folder-picker-style'
export const REMOTE_FOLDER_PICKER_MODAL_ID = 'harness-remote-folder-picker-modal'
export const REMOTE_FOLDER_PICKER_OPEN_EVENT = 'harness-remote-folder-picker:open'

export interface RemoteFolderPickerDevice {
  readonly deviceNetId: string
  readonly terminalId?: string
  readonly displayName: string
  readonly hostname?: string
}

export interface RemoteDirectoryEntryLike {
  readonly name: string
  readonly path: string
  readonly isDirectory: boolean
  readonly hidden?: boolean
}

export interface RemoteDirectoryListLike {
  readonly path: string
  readonly parentPath: string | null
  readonly homePath: string
  readonly entries: readonly RemoteDirectoryEntryLike[]
}

export interface RemoteDirectoryMkdirLike {
  readonly path: string
  readonly name: string
}

export interface RemoteWorkspaceCreatedLike {
  readonly workspaceId: string
  readonly rawWorkspaceId?: string
  readonly deviceNetId: string
  readonly path: string
  readonly name: string
}

export interface RemoteFolderPickerApi {
  getConnectedDevices(): readonly RemoteFolderPickerDevice[]
  listDirectory(deviceNetId: string, path?: string, includeHidden?: boolean): Promise<RemoteDirectoryListLike>
  mkdirDirectory(deviceNetId: string, parentPath: string, name: string): Promise<RemoteDirectoryMkdirLike>
  createWorkspaceAndMaybeStartSession(options: {
    deviceNetId: string
    path: string
    startSession: boolean
  }): Promise<RemoteWorkspaceCreatedLike>
  getLocale(): string
}

export interface RemoteFolderPickerText {
  title: string
  close: string
  deviceLabel: string
  deviceConnected: string
  noDevicesTitle: string
  noDevicesHint: string
  up: string
  home: string
  pathPlaceholder: string
  go: string
  newFolder: string
  newFolderPlaceholder: string
  create: string
  cancel: string
  showHidden: string
  loading: string
  emptyDir: string
  retry: string
  selectedFolder: string
  startSessionAfterAdd: string
  selectThisFolder: string
  adding: string
  creatingFolder: string
  oldPeerUnsupported: string
  invalidFolderName: string
  genericError: string
}

export function resolveRemoteFolderPickerText(lang?: string): RemoteFolderPickerText {
  const normalized = (lang ?? '').trim().toLowerCase()
  if (normalized.startsWith('zh')) {
    return {
      title: '添加远程工作区',
      close: '关闭',
      deviceLabel: '目标远程设备',
      deviceConnected: '已连接',
      noDevicesTitle: '暂无已连接的远程设备',
      noDevicesHint: '请先在「设备互联」面板中连接一台在线且允许远程访问的设备。',
      up: '上一级',
      home: '主目录',
      pathPlaceholder: '输入远端绝对路径后回车跳转',
      go: '跳转',
      newFolder: '新建文件夹',
      newFolderPlaceholder: '输入新文件夹名称',
      create: '创建',
      cancel: '取消',
      showHidden: '显示隐藏目录',
      loading: '正在读取远端目录…',
      emptyDir: '此目录下暂无子文件夹，可直接选择当前目录作为远程工作区。',
      retry: '重试',
      selectedFolder: '将添加的远端目录',
      startSessionAfterAdd: '添加后立即新建远程会话',
      selectThisFolder: '选择此文件夹',
      adding: '正在添加…',
      creatingFolder: '创建中…',
      oldPeerUnsupported: '对端客户端版本较旧，暂不支持远程浏览目录，请升级对端。',
      invalidFolderName: '文件夹名称不能为空，且不能包含 /、\\ 或 ..',
      genericError: '操作失败，请检查远端连接后重试。',
    }
  }
  return {
    title: 'Add Remote Workspace',
    close: 'Close',
    deviceLabel: 'Remote device',
    deviceConnected: 'Connected',
    noDevicesTitle: 'No connected remote devices',
    noDevicesHint: 'Connect to an online device with remote access enabled in the Devices panel first.',
    up: 'Up',
    home: 'Home',
    pathPlaceholder: 'Enter remote path and press Enter',
    go: 'Go',
    newFolder: 'New folder',
    newFolderPlaceholder: 'Enter new folder name',
    create: 'Create',
    cancel: 'Cancel',
    showHidden: 'Show hidden folders',
    loading: 'Loading remote folders…',
    emptyDir: 'No subfolders here. You can select this folder directly as a remote workspace.',
    retry: 'Retry',
    selectedFolder: 'Folder to add',
    startSessionAfterAdd: 'Start a new session after adding',
    selectThisFolder: 'Select this folder',
    adding: 'Adding…',
    creatingFolder: 'Creating…',
    oldPeerUnsupported: 'The remote peer does not support directory browsing. Please upgrade the remote client.',
    invalidFolderName: 'Folder name cannot be empty or contain /, \\, or ..',
    genericError: 'Operation failed. Please check the remote connection and try again.',
  }
}

export function isUnsupportedRemoteFolderError(error: unknown): boolean {
  if (!error) return false
  const code = typeof (error as { code?: unknown })?.code === 'string'
    ? (error as { code: string }).code
    : ''
  if (
    code === 'remote-files/unsupported-operation'
    || code === 'unsupported-operation'
    || code === 'method-not-found'
    || code === 'not-implemented'
  ) {
    return true
  }
  const msg = error instanceof Error ? error.message : String(error)
  return /unsupported|method not found|not implemented|\b404\b|\b501\b/i.test(msg)
}

export function formatRemoteFolderError(error: unknown, lang?: string): { unsupported: boolean; message: string } {
  const t = resolveRemoteFolderPickerText(lang)
  if (isUnsupportedRemoteFolderError(error)) {
    return { unsupported: true, message: t.oldPeerUnsupported }
  }
  const raw = error instanceof Error ? error.message : (typeof error === 'string' ? error : '')
  return { unsupported: false, message: raw.trim() || t.genericError }
}

const REMOTE_FOLDER_PICKER_CSS = `
#${REMOTE_FOLDER_PICKER_MODAL_ID} {
  position: fixed;
  inset: 0;
  z-index: 9998;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 20px;
  background: var(--dsw-alias-bg-mask-1, rgba(15, 17, 21, 0.34));
  backdrop-filter: blur(4px);
  box-sizing: border-box;
  font-family: var(--dsw-font-family, inherit);
}
.harness-rfp-dialog {
  width: min(560px, 100%);
  max-height: min(620px, calc(100vh - 40px));
  display: flex;
  flex-direction: column;
  border-radius: 16px;
  border: 0.5px solid var(--dsw-alias-border-l3, rgba(0, 0, 0, 0.12));
  background: var(--dsw-alias-bg-layer-2, #ffffff);
  color: var(--dsw-alias-label-primary, #0f1115);
  box-shadow: 0 24px 64px -12px rgba(15, 23, 42, 0.22);
  overflow: hidden;
}
.harness-rfp-header, .harness-rfp-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 14px 20px;
}
.harness-rfp-header { border-bottom: 0.5px solid var(--dsw-alias-border-l2, rgba(0, 0, 0, 0.08)); }
.harness-rfp-footer { border-top: 0.5px solid var(--dsw-alias-border-l2, rgba(0, 0, 0, 0.08)); }
.harness-rfp-body { display: flex; flex-direction: column; gap: 10px; padding: 14px 20px; min-height: 0; flex: 1; }
.harness-rfp-row { display: flex; align-items: center; gap: 8px; }
.harness-rfp-list {
  flex: 1;
  min-height: 180px;
  max-height: 280px;
  overflow-y: auto;
  border: 0.5px solid var(--dsw-alias-border-l2, rgba(0, 0, 0, 0.1));
  border-radius: 10px;
  padding: 6px;
}
.harness-rfp-btn {
  height: 30px;
  padding: 0 11px;
  border-radius: 8px;
  border: 0.5px solid var(--dsw-alias-border-l3, rgba(0, 0, 0, 0.14));
  background: var(--dsw-alias-button-elevated-fill, #ffffff);
  color: var(--dsw-alias-label-primary, #0f1115);
  font-size: 12px;
  cursor: pointer;
}
.harness-rfp-btn-primary {
  background: var(--dsw-alias-state-business-primary, #4176e6);
  border-color: var(--dsw-alias-state-business-primary, #4176e6);
  color: #ffffff;
}
.harness-rfp-input, .harness-rfp-select {
  flex: 1;
  min-width: 0;
  height: 30px;
  padding: 0 10px;
  border-radius: 8px;
  border: 0.5px solid var(--dsw-alias-border-l3, rgba(0, 0, 0, 0.14));
  background: var(--dsw-alias-bg-layer-1, #ffffff);
  color: var(--dsw-alias-label-primary, #0f1115);
  font-size: 12.5px;
}
.harness-rfp-entry {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 8px;
  height: 32px;
  padding: 0 10px;
  border: none;
  border-radius: 7px;
  background: transparent;
  color: inherit;
  text-align: left;
  cursor: pointer;
}
.harness-rfp-entry:hover { background: var(--dsw-alias-interactive-bg-hover, rgba(38, 49, 72, 0.06)); }
`

export interface RemoteFolderPickerOpenOptions {
  readonly deviceNetId?: string
  readonly onWorkspaceCreated?: (
    created: RemoteWorkspaceCreatedLike,
    meta: { startSession: boolean },
  ) => void
}

export class RemoteFolderPickerController {
  private readonly api: RemoteFolderPickerApi
  private modalEl: HTMLElement | null = null
  private styleEl: HTMLElement | null = null
  private createdStyle = false
  private keydownHandler: ((event: KeyboardEvent) => void) | null = null
  private lastDeviceNetId = ''
  private loadSeq = 0

  constructor(api: RemoteFolderPickerApi) {
    this.api = api
  }

  private ensureStyle(): void {
    if (typeof document === 'undefined' || !document.head) return
    let existing = document.getElementById(REMOTE_FOLDER_PICKER_STYLE_ID)
    if (!existing) {
      existing = document.createElement('style')
      existing.id = REMOTE_FOLDER_PICKER_STYLE_ID
      existing.textContent = REMOTE_FOLDER_PICKER_CSS
      document.head.appendChild(existing)
      this.createdStyle = true
    }
    this.styleEl = existing
  }

  close(): void {
    this.loadSeq += 1
    if (this.keydownHandler && typeof window !== 'undefined' && typeof window.removeEventListener === 'function') {
      window.removeEventListener('keydown', this.keydownHandler)
      this.keydownHandler = null
    }
    if (this.modalEl) {
      this.modalEl.remove()
      this.modalEl = null
    }
  }

  dispose(): void {
    this.close()
    if (this.createdStyle && this.styleEl?.parentElement) {
      this.styleEl.remove()
    }
    this.styleEl = null
    this.createdStyle = false
  }

  open(options: RemoteFolderPickerOpenOptions = {}): void {
    if (typeof document === 'undefined' || !document.body) return
    this.close()
    this.ensureStyle()

    const lang = this.api.getLocale()
    const t = resolveRemoteFolderPickerText(lang)
    const devices = this.api.getConnectedDevices()

    let selectedDeviceNetId = ''
    if (options.deviceNetId && devices.some((d) => d.deviceNetId === options.deviceNetId)) {
      selectedDeviceNetId = options.deviceNetId
    } else if (this.lastDeviceNetId && devices.some((d) => d.deviceNetId === this.lastDeviceNetId)) {
      selectedDeviceNetId = this.lastDeviceNetId
    } else if (devices.length > 0) {
      selectedDeviceNetId = devices[0]!.deviceNetId
    }
    if (selectedDeviceNetId) this.lastDeviceNetId = selectedDeviceNetId

    let currentPath = ''
    let parentPath: string | null = null
    let homePath = ''
    let entries: readonly RemoteDirectoryEntryLike[] = []
    let loading = false
    let submitting = false
    let showHidden = false
    let showMkdir = false
    let startSession = true
    let listError: { unsupported: boolean; message: string } | null = null
    let actionError = ''

    const backdrop = document.createElement('div')
    backdrop.id = REMOTE_FOLDER_PICKER_MODAL_ID
    backdrop.setAttribute('role', 'dialog')
    backdrop.setAttribute('aria-modal', 'true')
    backdrop.setAttribute('aria-label', t.title)

    const dialog = document.createElement('div')
    dialog.className = 'harness-rfp-dialog'
    backdrop.appendChild(dialog)

    const header = document.createElement('div')
    header.className = 'harness-rfp-header'
    const titleEl = document.createElement('h3')
    titleEl.textContent = t.title
    const closeBtn = document.createElement('button')
    closeBtn.type = 'button'
    closeBtn.className = 'harness-rfp-btn'
    closeBtn.setAttribute('aria-label', t.close)
    closeBtn.textContent = '×'
    closeBtn.addEventListener('click', () => this.close())
    header.appendChild(titleEl)
    header.appendChild(closeBtn)
    dialog.appendChild(header)

    const body = document.createElement('div')
    body.className = 'harness-rfp-body'
    dialog.appendChild(body)

    const deviceRow = document.createElement('div')
    deviceRow.className = 'harness-rfp-row'
    const deviceLabel = document.createElement('span')
    deviceLabel.textContent = t.deviceLabel
    const deviceSelect = document.createElement('select')
    deviceSelect.className = 'harness-rfp-select'
    deviceSelect.setAttribute('data-harness-rfp-device-select', 'true')
    for (const dev of devices) {
      const opt = document.createElement('option')
      opt.value = dev.deviceNetId
      opt.textContent = `${dev.displayName} · ${t.deviceConnected}`
      if (dev.deviceNetId === selectedDeviceNetId) opt.selected = true
      deviceSelect.appendChild(opt)
    }
    deviceRow.appendChild(deviceLabel)
    deviceRow.appendChild(deviceSelect)
    body.appendChild(deviceRow)

    const navRow = document.createElement('div')
    navRow.className = 'harness-rfp-row'
    const upBtn = document.createElement('button')
    upBtn.type = 'button'
    upBtn.className = 'harness-rfp-btn'
    upBtn.setAttribute('data-harness-rfp-up', 'true')
    upBtn.textContent = `↑ ${t.up}`
    const homeBtn = document.createElement('button')
    homeBtn.type = 'button'
    homeBtn.className = 'harness-rfp-btn'
    homeBtn.setAttribute('data-harness-rfp-home', 'true')
    homeBtn.textContent = t.home
    const pathInput = document.createElement('input')
    pathInput.type = 'text'
    pathInput.className = 'harness-rfp-input'
    pathInput.setAttribute('data-harness-rfp-path-input', 'true')
    pathInput.placeholder = t.pathPlaceholder
    const goBtn = document.createElement('button')
    goBtn.type = 'button'
    goBtn.className = 'harness-rfp-btn'
    goBtn.setAttribute('data-harness-rfp-go', 'true')
    goBtn.textContent = t.go
    navRow.appendChild(upBtn)
    navRow.appendChild(homeBtn)
    navRow.appendChild(pathInput)
    navRow.appendChild(goBtn)
    body.appendChild(navRow)

    const subbar = document.createElement('div')
    subbar.className = 'harness-rfp-row'
    const mkdirToggleBtn = document.createElement('button')
    mkdirToggleBtn.type = 'button'
    mkdirToggleBtn.className = 'harness-rfp-btn'
    mkdirToggleBtn.setAttribute('data-harness-rfp-mkdir-toggle', 'true')
    mkdirToggleBtn.textContent = `+ ${t.newFolder}`
    const hiddenLabel = document.createElement('label')
    const hiddenCheckbox = document.createElement('input')
    hiddenCheckbox.type = 'checkbox'
    hiddenCheckbox.checked = showHidden
    hiddenLabel.appendChild(hiddenCheckbox)
    const hiddenText = document.createElement('span')
    hiddenText.textContent = ` ${t.showHidden}`
    hiddenLabel.appendChild(hiddenText)
    subbar.appendChild(mkdirToggleBtn)
    subbar.appendChild(hiddenLabel)
    body.appendChild(subbar)

    const mkdirRow = document.createElement('div')
    mkdirRow.className = 'harness-rfp-row'
    mkdirRow.style.display = 'none'
    const mkdirInput = document.createElement('input')
    mkdirInput.type = 'text'
    mkdirInput.className = 'harness-rfp-input'
    mkdirInput.placeholder = t.newFolderPlaceholder
    const mkdirSubmitBtn = document.createElement('button')
    mkdirSubmitBtn.type = 'button'
    mkdirSubmitBtn.className = 'harness-rfp-btn harness-rfp-btn-primary'
    mkdirSubmitBtn.textContent = t.create
    mkdirRow.appendChild(mkdirInput)
    mkdirRow.appendChild(mkdirSubmitBtn)
    body.appendChild(mkdirRow)

    const actionErrorEl = document.createElement('div')
    actionErrorEl.style.display = 'none'
    actionErrorEl.setAttribute('data-harness-rfp-action-error', 'true')
    body.appendChild(actionErrorEl)

    const listWrap = document.createElement('div')
    listWrap.className = 'harness-rfp-list'
    listWrap.setAttribute('data-harness-rfp-list', 'true')
    body.appendChild(listWrap)

    const selectedPathEl = document.createElement('div')
    selectedPathEl.setAttribute('data-harness-rfp-selected-path', 'true')
    body.appendChild(selectedPathEl)

    const footer = document.createElement('div')
    footer.className = 'harness-rfp-footer'
    const startLabel = document.createElement('label')
    const startCheckbox = document.createElement('input')
    startCheckbox.type = 'checkbox'
    startCheckbox.checked = startSession
    startLabel.appendChild(startCheckbox)
    const startSpan = document.createElement('span')
    startSpan.textContent = ` ${t.startSessionAfterAdd}`
    startLabel.appendChild(startSpan)

    const actions = document.createElement('div')
    actions.className = 'harness-rfp-row'
    const cancelBtn = document.createElement('button')
    cancelBtn.type = 'button'
    cancelBtn.className = 'harness-rfp-btn'
    cancelBtn.textContent = t.cancel
    cancelBtn.addEventListener('click', () => this.close())
    const confirmBtn = document.createElement('button')
    confirmBtn.type = 'button'
    confirmBtn.className = 'harness-rfp-btn harness-rfp-btn-primary'
    confirmBtn.setAttribute('data-harness-rfp-confirm', 'true')
    confirmBtn.textContent = t.selectThisFolder
    actions.appendChild(cancelBtn)
    actions.appendChild(confirmBtn)
    footer.appendChild(startLabel)
    footer.appendChild(actions)
    dialog.appendChild(footer)

    const render = () => {
      upBtn.disabled = loading || !parentPath
      homeBtn.disabled = loading || !homePath
      goBtn.disabled = loading || !selectedDeviceNetId
      mkdirToggleBtn.disabled = loading || !selectedDeviceNetId || !currentPath
      confirmBtn.disabled = loading || submitting || !selectedDeviceNetId || !currentPath
      confirmBtn.textContent = submitting ? t.adding : t.selectThisFolder
      mkdirRow.style.display = showMkdir ? 'flex' : 'none'
      selectedPathEl.textContent = currentPath ? `${t.selectedFolder}: ${currentPath}` : ''
      actionErrorEl.style.display = actionError ? 'block' : 'none'
      actionErrorEl.textContent = actionError

      listWrap.innerHTML = ''
      if (devices.length === 0) {
        const empty = document.createElement('div')
        empty.textContent = `${t.noDevicesTitle} — ${t.noDevicesHint}`
        listWrap.appendChild(empty)
        return
      }
      if (loading) {
        const state = document.createElement('div')
        state.textContent = t.loading
        listWrap.appendChild(state)
        return
      }
      if (listError) {
        const err = document.createElement('div')
        err.textContent = listError.message
        listWrap.appendChild(err)
        return
      }
      const visible = entries.filter((e) => showHidden || !e.name.startsWith('.'))
      if (visible.length === 0) {
        const empty = document.createElement('div')
        empty.textContent = t.emptyDir
        listWrap.appendChild(empty)
        return
      }
      for (const entry of visible) {
        const btn = document.createElement('button')
        btn.type = 'button'
        btn.className = 'harness-rfp-entry'
        btn.setAttribute('data-harness-rfp-entry-path', entry.path)
        btn.textContent = `📁 ${entry.name}`
        btn.addEventListener('click', () => {
          void loadDirectory(entry.path)
        })
        listWrap.appendChild(btn)
      }
    }

    const loadDirectory = async (targetPath?: string) => {
      if (!selectedDeviceNetId) {
        render()
        return
      }
      const seq = ++this.loadSeq
      loading = true
      listError = null
      actionError = ''
      render()
      try {
        const res = await this.api.listDirectory(selectedDeviceNetId, targetPath, showHidden)
        if (seq !== this.loadSeq) return
        currentPath = res.path
        parentPath = res.parentPath
        homePath = res.homePath || res.path
        entries = res.entries
        pathInput.value = res.path
      } catch (err) {
        if (seq !== this.loadSeq) return
        listError = formatRemoteFolderError(err, lang)
      } finally {
        if (seq === this.loadSeq) {
          loading = false
          render()
        }
      }
    }

    deviceSelect.addEventListener('change', () => {
      selectedDeviceNetId = deviceSelect.value
      this.lastDeviceNetId = selectedDeviceNetId
      currentPath = ''
      parentPath = null
      entries = []
      void loadDirectory()
    })
    upBtn.addEventListener('click', () => {
      if (parentPath) void loadDirectory(parentPath)
    })
    homeBtn.addEventListener('click', () => {
      if (homePath) void loadDirectory(homePath)
    })
    goBtn.addEventListener('click', () => {
      const next = pathInput.value.trim()
      if (next) void loadDirectory(next)
    })
    hiddenCheckbox.addEventListener('change', () => {
      showHidden = hiddenCheckbox.checked
      void loadDirectory(currentPath || undefined)
    })
    mkdirToggleBtn.addEventListener('click', () => {
      showMkdir = !showMkdir
      render()
    })
    mkdirSubmitBtn.addEventListener('click', () => {
      const folderName = mkdirInput.value.trim()
      if (!folderName || /[/\\\0]/.test(folderName) || folderName === '.' || folderName === '..') {
        actionError = t.invalidFolderName
        render()
        return
      }
      void this.api.mkdirDirectory(selectedDeviceNetId, currentPath, folderName)
        .then((created) => {
          mkdirInput.value = ''
          showMkdir = false
          return loadDirectory(created.path)
        })
        .catch((err) => {
          actionError = formatRemoteFolderError(err, lang).message
          render()
        })
    })
    startCheckbox.addEventListener('change', () => {
      startSession = startCheckbox.checked
    })
    confirmBtn.addEventListener('click', () => {
      if (!selectedDeviceNetId || !currentPath || submitting) return
      submitting = true
      actionError = ''
      render()
      void this.api.createWorkspaceAndMaybeStartSession({
        deviceNetId: selectedDeviceNetId,
        path: currentPath,
        startSession,
      })
        .then((created) => {
          options.onWorkspaceCreated?.(created, { startSession })
          this.close()
        })
        .catch((err) => {
          submitting = false
          actionError = formatRemoteFolderError(err, lang).message
          render()
        })
    })

    if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
      this.keydownHandler = (ev: KeyboardEvent) => {
        if (ev.key === 'Escape') this.close()
      }
      window.addEventListener('keydown', this.keydownHandler)
    }

    document.body.appendChild(backdrop)
    this.modalEl = backdrop
    render()
    if (selectedDeviceNetId) {
      void loadDirectory()
    }
  }
}
