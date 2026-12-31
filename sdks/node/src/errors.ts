/**
 * Typed error raised when harness-control returns a non-2xx HTTP response.
 */
export class HarnessAPIError extends Error {
  readonly status: number;
  readonly code: string;
  readonly details: unknown;

  constructor(status: number, code: string, message: string, details?: unknown) {
    super(message);
    this.name = 'HarnessAPIError';
    this.status = status;
    this.code = code;
    this.details = details;
    Object.setPrototypeOf(this, new.target.prototype);
  }
}

export function isHarnessAPIError(err: unknown): err is HarnessAPIError {
  return err instanceof HarnessAPIError;
}
