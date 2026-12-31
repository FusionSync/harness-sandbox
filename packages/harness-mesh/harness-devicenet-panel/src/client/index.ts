/**
 * harness-devicenet-panel/client — DSH native slot plugin (`sidebar.panellist` & `main`).
 */

import {
  ConnectionRpcProtocol,
  resolveContextLogger,
  type MeshContextLike,
} from '../../../harness-shared/src/client'
import {
  HARNESS_DEVICES_ICON_SVG,
  HARNESS_DEVICES_PANEL_ID,
  HARNESS_DEVICES_PANEL_STYLE_ID,
  HARNESS_REMOTE_FOLDER_PICKER_OPEN_EVENT,
  HarnessDevicesPanelView,
  resolveDevicesPanelText,
  type DevicesPanelApi,
  type DevicesPanelText,
  type PanelDeviceItem,
  type PanelDirectorySnapshot,
} from './panel-view'

type DeviceNetClientRpcSchema = {
  host: {}
  client: {
    listDevices(): PanelDirectorySnapshot
    refreshDevices(): PanelDirectorySnapshot
    connect(deviceNetId: string): { deviceNetId: string; state: string; waking?: boolean; retryAfterMs?: number }
    disconnect(deviceNetId: string): { deviceNetId: string; state: string }
    setLocalRemoteAccess(enabled: boolean): { enabled: boolean }
    renameDevice(terminalId: string, displayName: string): { terminalId: string; displayName: string }
  }
}

type AccountClientRpcSchema = {
  host: {}
  client: {
    pairWithCode(params: { controlPlaneUrl: string; code: string }): unknown
    startPairing(params?: { ttlSeconds?: number }): { code: string; expiresAt: string }
  }
}

const DeviceNetPanelRpc = new ConnectionRpcProtocol<DeviceNetClientRpcSchema>('/harness-devicenet')
const AccountPanelRpc = new ConnectionRpcProtocol<AccountClientRpcSchema>('/harness-account')

export {
  HARNESS_DEVICES_ICON_SVG,
  HARNESS_DEVICES_PANEL_ID,
  HARNESS_DEVICES_PANEL_STYLE_ID,
  HARNESS_REMOTE_FOLDER_PICKER_OPEN_EVENT,
  HarnessDevicesPanelView,
  resolveDevicesPanelText,
  type DevicesPanelApi,
  type DevicesPanelText,
  type PanelDeviceItem,
  type PanelDirectorySnapshot,
}

export const name = HARNESS_DEVICES_PANEL_ID
export const inject = ['slots', 'connection']

function readActiveLocale(ctx: MeshContextLike): string {
  const locale = ctx.get?.('locale') as { getSnapshot?: () => { active?: string } } | undefined
  const active = locale?.getSnapshot?.()?.active ?? ctx.locale?.getSnapshot?.()?.active
  if (typeof active === 'string' && active.trim()) return active
  if (typeof document !== 'undefined' && document.documentElement?.lang) {
    return document.documentElement.lang
  }
  return 'en'
}

export function createDevicesPanelApi(ctx: MeshContextLike): DevicesPanelApi {
  const dnRpc = () => DeviceNetPanelRpc.client(ctx)
  const accRpc = () => AccountPanelRpc.client(ctx)
  const picker = () => ctx.get?.('harnessRemoteFolderPicker') as { open?(deviceNetId: string): void } | undefined

  return {
    getDirectory: () => dnRpc().invoke('listDevices'),
    refreshDirectory: () => dnRpc().invoke('refreshDevices'),
    setLocalRemoteAccess: (enabled) => dnRpc().invoke('setLocalRemoteAccess', enabled),
    connectDevice: (deviceNetId) => dnRpc().invoke('connect', deviceNetId),
    disconnectDevice: (deviceNetId) => dnRpc().invoke('disconnect', deviceNetId),
    renameDevice: (terminalId, displayName) => dnRpc().invoke('renameDevice', terminalId, displayName),
    pairWithCode: (params) => accRpc().invoke('pairWithCode', params),
    startPairing: () => accRpc().invoke('startPairing', { ttlSeconds: 300 }),
    openRemoteWorkspacePicker: (deviceNetId) => {
      const svc = picker()
      if (svc?.open) {
        svc.open(deviceNetId)
        return
      }
      if (typeof window !== 'undefined' && typeof window.dispatchEvent === 'function') {
        const EventCtor = typeof CustomEvent === 'function' ? CustomEvent : Event
        window.dispatchEvent(new EventCtor(HARNESS_REMOTE_FOLDER_PICKER_OPEN_EVENT, {
          detail: { deviceNetId },
        } as CustomEventInit))
      }
    },
    getLocale: () => readActiveLocale(ctx),
  }
}

export function mountDevicesPanel(container: HTMLElement, api: DevicesPanelApi): () => void {
  const view = new HarnessDevicesPanelView(container, api)
  void view.mount()
  return () => view.destroy()
}

export function apply(ctx: MeshContextLike, customApi?: DevicesPanelApi) {
  const logger = resolveContextLogger(ctx)
  const slots = ctx.slots ?? (ctx.get?.('slots') as MeshContextLike['slots'])
  if (!slots || typeof slots.register !== 'function') {
    logger.warn('harness-devicenet-panel: ctx.slots is unavailable')
    return () => {}
  }

  const api = customApi ?? createDevicesPanelApi(ctx)
  const disposers: Array<() => void> = []

  const registerMain = () =>
    slots.register(
      {
        name: 'main',
        key: HARNESS_DEVICES_PANEL_ID,
        title: () => resolveDevicesPanelText(readActiveLocale(ctx)).panelTitle,
      },
      {
        mount: (container: HTMLElement) => mountDevicesPanel(container, api),
      },
    )

  const registerSidebar = () =>
    slots.register(
      {
        name: 'sidebar.panellist',
        id: HARNESS_DEVICES_PANEL_ID,
        order: 12,
        label: () => resolveDevicesPanelText(readActiveLocale(ctx)).panelTitle,
        iconSvg: HARNESS_DEVICES_ICON_SVG,
      },
      {
        mount: (container: HTMLElement) => {
          container.innerHTML = HARNESS_DEVICES_ICON_SVG
          return () => {
            container.innerHTML = ''
          }
        },
      },
    )

  if (typeof slots.inject === 'function') {
    disposers.push(slots.inject('main', registerMain))
    disposers.push(slots.inject('sidebar.panellist', registerSidebar))
  } else {
    disposers.push(registerMain())
    disposers.push(registerSidebar())
  }

  logger.info('harness-devicenet-panel: native DOM Devices panel slots registered')

  return () => {
    for (const dispose of disposers.splice(0)) {
      try {
        dispose()
      } catch {
        // ignore
      }
    }
  }
}
