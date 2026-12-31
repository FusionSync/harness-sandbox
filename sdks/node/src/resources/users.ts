import type { RequestExecutor } from '../client.js';
import type {
  CreateUserRequest,
  ListUsersFilter,
  OkResponse,
  RequestOptions,
  ResetPasswordRequest,
  UpdateUserRequest,
  UpsertExternalUserRequest,
  User,
} from '../types.js';

export class UsersResource {
  constructor(private readonly client: RequestExecutor) {}

  /** GET /v1/users */
  async list(filter?: ListUsersFilter, options?: RequestOptions): Promise<User[]> {
    const res = await this.client.request<{ users?: User[] }>('/v1/users', {
      query: {
        status: filter?.status,
        auth_provider: filter?.authProvider,
        q: filter?.q,
      },
      options,
    });
    return res.users ?? [];
  }

  /** POST /v1/users */
  create(input: CreateUserRequest, options?: RequestOptions): Promise<User> {
    return this.client.request<User>('/v1/users', {
      method: 'POST',
      body: input,
      options,
    });
  }

  /** GET /v1/users/:id */
  get(id: string, options?: RequestOptions): Promise<User> {
    return this.client.request<User>(`/v1/users/${encodeURIComponent(id)}`, { options });
  }

  /** PATCH /v1/users/:id */
  update(id: string, input: UpdateUserRequest, options?: RequestOptions): Promise<User> {
    return this.client.request<User>(`/v1/users/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: input,
      options,
    });
  }

  /** POST /v1/users/:id/reset-password */
  resetPassword(
    id: string,
    input: ResetPasswordRequest | string,
    options?: RequestOptions,
  ): Promise<OkResponse> {
    const body: ResetPasswordRequest =
      typeof input === 'string' ? { newPassword: input } : input;
    return this.client.request<OkResponse>(
      `/v1/users/${encodeURIComponent(id)}/reset-password`,
      {
        method: 'POST',
        body,
        options,
      },
    );
  }

  /** PUT /v1/users/external */
  upsertExternal(input: UpsertExternalUserRequest, options?: RequestOptions): Promise<User> {
    return this.client.request<User>('/v1/users/external', {
      method: 'PUT',
      body: input,
      options,
    });
  }
}
