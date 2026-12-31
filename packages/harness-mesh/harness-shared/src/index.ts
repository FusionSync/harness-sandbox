/**
 * harness-shared — Host & universal entry point.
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

export * from './cordis'
export * from './secrets'
export * from './rpc'
export * from './lineage'
export * from './device-identity'
export { whenSignedIn } from './lifecycle'
export {
  createHttpControlPlaneAdapter,
  type HttpControlPlaneAdapterOptions,
} from './control-plane'
