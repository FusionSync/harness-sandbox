import type { RequestExecutor } from '../client.js';
import type {
  AuthTokenResponse,
  ChangePasswordRequest,
  LoginRequest,
  OkResponse,
  RequestOptions,
  SetupRequest,
  SetupStatus,
  User,
} from '../types.js';

export class AuthResource {
  constructor(private readonly client: RequestExecutor) {}

  /** GET /v1/auth/setup-status */
  setupStatus(options?: RequestOptions): Promise<SetupStatus> {
    return this.client.request<SetupStatus>('/v1/auth/setup-status', {
      auth: false,
      options,
    });
  }

  /** POST /v1/auth/setup */
  setup(input: SetupRequest, options?: RequestOptions): Promise<AuthTokenResponse> {
    return this.client.request<AuthTokenResponse>('/v1/auth/setup', {
      method: 'POST',
      body: input,
      auth: false,
      options,
    });
  }

  /** POST /v1/auth/login */
  login(input: LoginRequest, options?: RequestOptions): Promise<AuthTokenResponse> {
    return this.client.request<AuthTokenResponse>('/v1/auth/login', {
      method: 'POST',
      body: input,
      auth: false,
      options,
    });
  }

  /** GET /v1/auth/me */
  me(options?: RequestOptions): Promise<User> {
    return this.client.request<User>('/v1/auth/me', { options });
  }

  /** PUT /v1/auth/password */
  changePassword(input: ChangePasswordRequest, options?: RequestOptions): Promise<OkResponse> {
    return this.client.request<OkResponse>('/v1/auth/password', {
      method: 'PUT',
      body: input,
      options,
    });
  }
}
