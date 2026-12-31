import { HarnessAPIError } from './errors.js';
import { AuthResource } from './resources/auth.js';
import { ConnectionsResource } from './resources/connections.js';
import { InstancesResource } from './resources/instances.js';
import { NodesResource } from './resources/nodes.js';
import { PoliciesResource } from './resources/policies.js';
import { RelaysResource } from './resources/relays.js';
import { UsersResource } from './resources/users.js';
import type {
  FetchLike,
  HarnessControlClientOptions,
  HealthStatus,
  RequestOptions,
  TokenProvider,
} from './types.js';

export interface InternalRequestInit {
  method?: string;
  query?: Record<string, string | number | boolean | Date | undefined | null>;
  body?: unknown;
  auth?: boolean;
  options?: RequestOptions;
}

export interface RequestExecutor {
  readonly baseUrl: string;
  request<T>(path: string, init?: InternalRequestInit): Promise<T>;
}

const DEFAULT_TIMEOUT_MS = 30_000;
const DEFAULT_ACCEPT_LANGUAGE = 'en-US';

function formatQueryValue(value: string | number | boolean | Date): string {
  if (value instanceof Date) {
    return value.toISOString();
  }
  return String(value);
}

export function buildQueryString(
  query?: Record<string, string | number | boolean | Date | undefined | null>,
): string {
  if (!query) {
    return '';
  }
  const params = new URLSearchParams();
  for (const [key, raw] of Object.entries(query)) {
    if (raw === undefined || raw === null) {
      continue;
    }
    const formatted = formatQueryValue(raw).trim();
    if (formatted !== '') {
      params.set(key, formatted);
    }
  }
  const serialized = params.toString();
  return serialized ? `?${serialized}` : '';
}

function mergeSignals(timeoutMs: number | undefined, userSignal?: AbortSignal): {
  signal: AbortSignal | undefined;
  cleanup: () => void;
} {
  if (!timeoutMs && !userSignal) {
    return { signal: undefined, cleanup: () => {} };
  }
  const controller = new AbortController();
  let timer: ReturnType<typeof setTimeout> | undefined;

  const onUserAbort = () => {
    controller.abort(userSignal?.reason);
  };

  if (userSignal) {
    if (userSignal.aborted) {
      controller.abort(userSignal.reason);
      return { signal: controller.signal, cleanup: () => {} };
    }
    userSignal.addEventListener('abort', onUserAbort, { once: true });
  }

  if (timeoutMs && timeoutMs > 0) {
    timer = setTimeout(() => {
      controller.abort(new Error(`Request timed out after ${timeoutMs}ms`));
    }, timeoutMs);
  }

  return {
    signal: controller.signal,
    cleanup: () => {
      if (timer) {
        clearTimeout(timer);
      }
      if (userSignal) {
        userSignal.removeEventListener('abort', onUserAbort);
      }
    },
  };
}

/**
 * Strongly typed HTTP client for the harness-control v2 REST API.
 * Uses native Node.js 20+ fetch with zero runtime dependencies.
 */
export class HarnessControlClient implements RequestExecutor {
  readonly baseUrl: string;
  private tokenValue?: string;
  private readonly getTokenFn?: TokenProvider;
  private acceptLanguageValue?: string;
  private readonly timeoutMs: number;
  private readonly fetchImpl: FetchLike;
  private readonly defaultHeaders: Record<string, string>;

  readonly auth: AuthResource;
  readonly users: UsersResource;
  readonly nodes: NodesResource;
  readonly relays: RelaysResource;
  readonly connections: ConnectionsResource;
  readonly instances: InstancesResource;
  readonly policies: PoliciesResource;

  constructor(options: HarnessControlClientOptions) {
    const cleanedBase = options.baseUrl?.trim().replace(/\/+$/, '');
    if (!cleanedBase) {
      throw new Error('baseUrl must be a non-empty URL');
    }
    const fetchFn = options.fetch ?? globalThis.fetch;
    if (typeof fetchFn !== 'function') {
      throw new Error('Global fetch is unavailable; pass a custom fetch implementation');
    }

    this.baseUrl = cleanedBase;
    this.tokenValue = options.token?.trim() || undefined;
    this.getTokenFn = options.getToken;
    this.acceptLanguageValue =
      options.acceptLanguage !== undefined ? options.acceptLanguage : DEFAULT_ACCEPT_LANGUAGE;
    this.timeoutMs = options.timeoutMs ?? DEFAULT_TIMEOUT_MS;
    this.fetchImpl = fetchFn;
    this.defaultHeaders = { ...(options.headers ?? {}) };

    this.auth = new AuthResource(this);
    this.users = new UsersResource(this);
    this.nodes = new NodesResource(this);
    this.relays = new RelaysResource(this);
    this.connections = new ConnectionsResource(this);
    this.instances = new InstancesResource(this);
    this.policies = new PoliciesResource(this);
  }

  /** Set or clear the static Bearer JWT attached to authenticated requests. */
  setToken(token?: string | null): void {
    this.tokenValue = token?.trim() || undefined;
  }

  /** Update the default Accept-Language header (e.g., "en-US" or "zh-CN"). */
  setAcceptLanguage(acceptLanguage?: string): void {
    this.acceptLanguageValue = acceptLanguage;
  }

  /** GET /healthz — unauthenticated liveness probe. */
  healthz(options?: RequestOptions): Promise<HealthStatus> {
    return this.request<HealthStatus>('/healthz', { auth: false, options });
  }

  /** GET /readyz — unauthenticated readiness probe. */
  readyz(options?: RequestOptions): Promise<HealthStatus> {
    return this.request<HealthStatus>('/readyz', { auth: false, options });
  }

  async request<T>(path: string, init: InternalRequestInit = {}): Promise<T> {
    const { method = 'GET', query, body, auth = true, options } = init;
    const url = `${this.baseUrl}${path}${buildQueryString(query)}`;

    const headers: Record<string, string> = {
      Accept: 'application/json',
      ...this.defaultHeaders,
    };

    const lang =
      options?.acceptLanguage !== undefined ? options.acceptLanguage : this.acceptLanguageValue;
    if (lang) {
      headers['Accept-Language'] = lang;
    }

    if (body !== undefined) {
      headers['Content-Type'] = 'application/json';
    }

    if (auth) {
      const resolvedToken = await this.resolveToken();
      if (resolvedToken) {
        headers.Authorization = `Bearer ${resolvedToken}`;
      }
    }

    if (options?.headers) {
      Object.assign(headers, options.headers);
    }

    const effectiveTimeout = options?.timeoutMs ?? this.timeoutMs;
    const { signal, cleanup } = mergeSignals(effectiveTimeout, options?.signal);

    try {
      const response = await this.fetchImpl(url, {
        method,
        headers,
        body: body !== undefined ? JSON.stringify(body) : undefined,
        signal,
      });

      const rawText = await response.text();
      let parsed: unknown = undefined;
      if (rawText) {
        try {
          parsed = JSON.parse(rawText);
        } catch {
          parsed = rawText;
        }
      }

      if (!response.ok) {
        const errObj =
          parsed && typeof parsed === 'object' ? (parsed as Record<string, unknown>) : undefined;
        const code =
          typeof errObj?.code === 'string' && errObj.code
            ? errObj.code
            : `http_${response.status}`;
        const message =
          typeof errObj?.message === 'string' && errObj.message
            ? errObj.message
            : typeof parsed === 'string' && parsed.trim()
              ? parsed.trim()
              : response.statusText || 'Request failed';
        throw new HarnessAPIError(response.status, code, message, parsed);
      }

      return parsed as T;
    } finally {
      cleanup();
    }
  }

  private async resolveToken(): Promise<string | undefined> {
    if (this.getTokenFn) {
      const dynamic = await this.getTokenFn();
      if (dynamic?.trim()) {
        return dynamic.trim();
      }
    }
    return this.tokenValue;
  }
}
