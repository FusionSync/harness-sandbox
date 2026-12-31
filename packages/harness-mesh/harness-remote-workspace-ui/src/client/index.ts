/**
 * harness-remote-workspace-ui/client — Pure native DOM remote workspace UI plugin.
 */

import {
  getContextService,
  resolveContextLogger,
  whenSignedIn,
  type MeshContextLike,
} from '../../../harness-shared/src/client'
import {
  REMOTE_FOLDER_PICKER_MODAL_ID,
  REMOTE_FOLDER_PICKER_OPEN_EVENT,
  REMOTE_FOLDER_PICKER_STYLE_ID,
  RemoteFolderPickerController,
  formatRemoteFolderError,
  isUnsupportedRemoteFolderError,
  resolveRemoteFolderPickerText,
  type RemoteDirectoryListLike,
  type RemoteDirectoryMkdirLike,
  type RemoteFolderPickerDevice,
  type RemoteFolderPickerOpenOptions,
  type RemoteWorkspaceCreatedLike,
} from './remote-folder-picker'
import {
  REMOTE_FOLDER_ICON_SVG,
  REMOTE_SIDEBAR_STYLE_ID,
  decorateRemoteSidebar,
  installRemoteSidebarDecorator,
  resolveRemoteBadgeText,
} from './sidebar-tags'

export const REMOTE_WORKSPACE_UI_BRIDGE_KEY = '__harnessRemoteWorkspaceUiBridge'
export const REMOTE_WORKSPACE_UI_BRIDGE_EVENT = 'harness-remote-workspace-ui:bridge-change'

export interface RemoteWorkspaceUiBridge {
  isRemoteAddAvailable(): boolean
  subscribe(listener: () => void): () => void
  openRemoteFolderPicker(options?: RemoteFolderPickerOpenOptions): void
  getLocale(): string
}

export interface RemoteFolderPickerService {
  open(deviceNetIdOrOptions?: string | RemoteFolderPickerOpenOptions): void
  close(): void
  isAvailable(): boolean
  listDirectory(deviceNetId: string, path?: string, includeHidden?: boolean): Promise<RemoteDirectoryListLike>
  mkdirDirectory(deviceNetId: string, parentPath: string, name: string): Promise<RemoteDirectoryMkdirLike>
  createWorkspace(deviceNetId: string, path: string): Promise<RemoteWorkspaceCreatedLike>
}

interface RemoteSessionClientLike {
  getConnectedDevices(): readonly RemoteFolderPickerDevice[]
  hasConnectedRemoteDevices(): boolean
  getDeviceLabel(deviceNetId: string): string | undefined
  getWorkspacePath(workspaceId: string): string | undefined
  subscribeRemoteWorkspaces(listener: () => void): () => void
  createRemoteWorkspace(deviceNetId: string, path: string): Promise<RemoteWorkspaceCreatedLike>
  startSessionInRemoteWorkspace(workspaceId: string): Promise<unknown>
}

interface RemoteFilesClientLike {
  listDirectory(deviceNetId: string, path?: string, includeHidden?: boolean): Promise<RemoteDirectoryListLike>
  mkdirDirectory(deviceNetId: string, parentPath: string, name: string): Promise<RemoteDirectoryMkdirLike>
}

export const name = 'harness-remote-workspace-ui'
export const provide = 'harnessRemoteFolderPicker'

export {
  REMOTE_FOLDER_ICON_SVG,
  REMOTE_FOLDER_PICKER_MODAL_ID,
  REMOTE_FOLDER_PICKER_OPEN_EVENT,
  REMOTE_FOLDER_PICKER_STYLE_ID,
  REMOTE_SIDEBAR_STYLE_ID,
  RemoteFolderPickerController,
  decorateRemoteSidebar,
  formatRemoteFolderError,
  installRemoteSidebarDecorator,
  isUnsupportedRemoteFolderError,
  resolveRemoteBadgeText,
  resolveRemoteFolderPickerText,
}
export type {
  RemoteDirectoryListLike,
  RemoteDirectoryMkdirLike,
  RemoteFolderPickerDevice,
  RemoteFolderPickerOpenOptions,
  RemoteWorkspaceCreatedLike,
}

export function getRemoteWorkspaceUiBridge(): RemoteWorkspaceUiBridge | undefined {
  return (globalThis as Record<string, unknown>)[REMOTE_WORKSPACE_UI_BRIDGE_KEY] as RemoteWorkspaceUiBridge | undefined
}

function dispatchBridgeChangeEvent(): void {
  if (typeof window !== 'undefined' && typeof window.dispatchEvent === 'function') {
    const EventCtor = typeof CustomEvent === 'function' ? CustomEvent : Event
    window.dispatchEvent(new EventCtor(REMOTE_WORKSPACE_UI_BRIDGE_EVENT))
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

export function apply(ctx: MeshContextLike) {
  const logger = resolveContextLogger(ctx)

  return whenSignedIn(ctx, () => {
    const remoteSession = getContextService<RemoteSessionClientLike>(ctx, 'harnessRemoteSession')
    const remoteFiles = getContextService<RemoteFilesClientLike>(ctx, 'harnessRemoteFiles')
    if (!remoteSession || !remoteFiles) {
      logger.warn('harness-remote-workspace-ui: harnessRemoteSession or harnessRemoteFiles unavailable')
      return () => {}
    }

    let active = true
    const bridgeListeners = new Set<() => void>()
    const notifyBridgeListeners = () => {
      for (const listener of [...bridgeListeners]) {
        try {
          listener()
        } catch {
          // ignore
        }
      }
      dispatchBridgeChangeEvent()
    }

    const folderPicker = new RemoteFolderPickerController({
      getConnectedDevices: () => remoteSession.getConnectedDevices(),
      listDirectory: (deviceNetId, targetPath, includeHidden) =>
        remoteFiles.listDirectory(deviceNetId, targetPath, includeHidden),
      mkdirDirectory: (deviceNetId, parentPath, dirName) =>
        remoteFiles.mkdirDirectory(deviceNetId, parentPath, dirName),
      createWorkspaceAndMaybeStartSession: async ({ deviceNetId, path: targetPath, startSession }) => {
        const created = await remoteSession.createRemoteWorkspace(deviceNetId, targetPath)
        if (startSession) {
          await remoteSession.startSessionInRemoteWorkspace(created.workspaceId)
        }
        return created
      },
      getLocale: () => readActiveLocale(ctx),
    })

    const openRemoteFolderPicker = (deviceNetIdOrOptions?: string | RemoteFolderPickerOpenOptions) => {
      if (!active) return
      const options: RemoteFolderPickerOpenOptions = typeof deviceNetIdOrOptions === 'string'
        ? { deviceNetId: deviceNetIdOrOptions }
        : (deviceNetIdOrOptions ?? {})
      folderPicker.open(options)
    }

    const onWindowOpenFolderPicker = (event: Event) => {
      const detail = (event as CustomEvent<RemoteFolderPickerOpenOptions>).detail
      openRemoteFolderPicker(detail)
    }
    if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
      window.addEventListener(REMOTE_FOLDER_PICKER_OPEN_EVENT, onWindowOpenFolderPicker)
    }

    const pickerService: RemoteFolderPickerService = {
      open: (deviceNetIdOrOptions) => openRemoteFolderPicker(deviceNetIdOrOptions),
      close: () => folderPicker.close(),
      isAvailable: () => active,
      listDirectory: (deviceNetId, targetPath, includeHidden) =>
        remoteFiles.listDirectory(deviceNetId, targetPath, includeHidden),
      mkdirDirectory: (deviceNetId, parentPath, dirName) =>
        remoteFiles.mkdirDirectory(deviceNetId, parentPath, dirName),
      createWorkspace: (deviceNetId, targetPath) =>
        remoteSession.createRemoteWorkspace(deviceNetId, targetPath),
    }

    const uiBridge: RemoteWorkspaceUiBridge = {
      isRemoteAddAvailable: () => active && remoteSession.hasConnectedRemoteDevices(),
      subscribe: (listener) => {
        bridgeListeners.add(listener)
        return () => {
          bridgeListeners.delete(listener)
        }
      },
      openRemoteFolderPicker: (options) => openRemoteFolderPicker(options),
      getLocale: () => readActiveLocale(ctx),
    }

    ;(globalThis as Record<string, unknown>)[REMOTE_WORKSPACE_UI_BRIDGE_KEY] = uiBridge
    const unsubRemoteWorkspaces = remoteSession.subscribeRemoteWorkspaces(notifyBridgeListeners)
    const unsubLocale = ctx.on?.('locale/change', notifyBridgeListeners)
    dispatchBridgeChangeEvent()

    const disposers: Array<() => void> = []
    const offProvide = ctx.provide?.('harnessRemoteFolderPicker', pickerService)
    if (typeof offProvide === 'function') disposers.push(offProvide)

    // Register native DSH sidebar add-workspace slot if `ctx.slots` is present
    if (ctx.slots && typeof ctx.slots.register === 'function') {
      const offSlot = ctx.slots.register(
        {
          name: 'sidebar.workspace.add',
          id: 'harness-add-remote-workspace',
          order: 20,
          label: () => resolveRemoteFolderPickerText(readActiveLocale(ctx)).title,
        },
        () => openRemoteFolderPicker(),
      )
      disposers.push(offSlot)
    }

    const disposeSidebarDecorator = installRemoteSidebarDecorator(ctx, {
      getDeviceLabel: (deviceNetId) => remoteSession.getDeviceLabel(deviceNetId),
      getWorkspacePath: (workspaceId) => remoteSession.getWorkspacePath(workspaceId),
      subscribe: (listener) => remoteSession.subscribeRemoteWorkspaces(listener),
    })

    logger.info('harness-remote-workspace-ui: client workspace UI installed')

    return () => {
      active = false
      unsubRemoteWorkspaces()
      unsubLocale?.()
      if ((globalThis as Record<string, unknown>)[REMOTE_WORKSPACE_UI_BRIDGE_KEY] === uiBridge) {
        delete (globalThis as Record<string, unknown>)[REMOTE_WORKSPACE_UI_BRIDGE_KEY]
      }
      notifyBridgeListeners()
      bridgeListeners.clear()
      if (typeof window !== 'undefined' && typeof window.removeEventListener === 'function') {
        window.removeEventListener(REMOTE_FOLDER_PICKER_OPEN_EVENT, onWindowOpenFolderPicker)
      }
      folderPicker.dispose()
      for (const dispose of disposers.splice(0)) {
        try {
          dispose()
        } catch {
          // ignore
        }
      }
      disposeSidebarDecorator()
    }
  })
}
