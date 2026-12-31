/**
 * harness-shared/client — Browser-safe entry point (zero Node built-ins).
 */

export {
  HARNESS_DSH_PROTOCOL_V2,
  MeshEvents,
  MeshServices,
} from './contracts'
export type {
  ChallengeRequest,
  ChallengeResponse,
  ControlPlaneAdapter,
  ControlPlaneCredential,
  ControlPlanePathPrefix,
  CredentialsInjected,
  DeviceEntry,
  DeviceNetPlatformApi,
  Effect,
  HarnessSessionContext,
  IceServer,
  MeshAccountProvider,
  MeshPrincipal,
  RegisterRequest,
  RegisterResponse,
  RelayService,
  RuntimeState,
  SessionBootstrapped,
  SignalRequest,
  SignalResponse,
  TerminalReportHeartbeat,
  TerminalReportRegister,
  TerminalReportRegistered,
} from './contracts'

export {
  NOOP_LOGGER,
  getContextService,
  resolveContextLogger,
  type ConnectionFetchRoute,
  type ConnectionRpcResult,
  type ConnectionRpcResultErr,
  type ConnectionRpcResultOk,
  type Disposer,
  type DshConnectionLike,
  type DshLocaleLike,
  type DshSlotsLike,
  type MeshContextLike,
  type MeshLogger,
} from './cordis'
export {
  ConnectionRpcProtocol,
  type ConnectionRpcClient,
  type ConnectionRpcHost,
  type ConnectionRpcSchema,
} from './rpc'
export { whenSignedIn } from './lifecycle'
export {
  createHttpControlPlaneAdapter,
  type HttpControlPlaneAdapterOptions,
} from './control-plane'
