import { t } from "@/i18n";
import { clearSession } from "@/lib/auth";

export function getToken(): string | null {
  if (typeof window === "undefined") return null;
  return localStorage.getItem("suncrow_token");
}

export interface ApiErrorInit {
  code?: string;
  details?: unknown;
  messageKey?: string;
  requestId?: string;
  retryable?: boolean;
}

// ApiError is what http() throws for a non-2xx response: the message is the
// localized server error (or "METHOD path: status"), and status lets callers
// tell failures apart. Structured mention errors keep their machine-readable
// fields so the composer can highlight the failed mentions.
export class ApiError extends Error {
  status: number;
  code?: string;
  details?: unknown;
  messageKey?: string;
  requestId?: string;
  retryable: boolean;

  constructor(
    message: string,
    status: number,
    codeOrInit?: string | ApiErrorInit,
    details?: unknown,
    init?: Omit<ApiErrorInit, "code" | "details">,
  ) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    if (typeof codeOrInit === "object" && codeOrInit !== null) {
      this.code = codeOrInit.code;
      this.details = codeOrInit.details;
      this.messageKey = codeOrInit.messageKey;
      this.requestId = codeOrInit.requestId;
      this.retryable = codeOrInit.retryable ?? false;
    } else {
      this.code = codeOrInit;
      this.details = details;
      this.messageKey = init?.messageKey;
      this.requestId = init?.requestId;
      this.retryable = init?.retryable ?? false;
    }
  }
}

// ForbiddenError is thrown for a 403: the session is valid but may not do this.
// It is an ApiError with status 403, so existing status checks keep working,
// and its message is ready to show in a toast.
export class ForbiddenError extends ApiError {
  constructor(message: string, codeOrInit?: string | ApiErrorInit) {
    super(message, 403, codeOrInit);
    this.name = "ForbiddenError";
  }
}

function nonEmptyString(value: unknown): string | undefined {
  return typeof value === "string" && value.trim() ? value.trim() : undefined;
}

function errorPayload(payload: unknown): {
  message?: string;
  code?: string;
  messageKey?: string;
  requestId?: string;
  retryable?: boolean;
  details?: unknown;
} {
  if (!payload || typeof payload !== "object") return {};
  const body = payload as Record<string, unknown>;
  const rawError = body.error;
  if (rawError && typeof rawError === "object" && !Array.isArray(rawError)) {
    const nested = rawError as Record<string, unknown>;
    const messageKey = nonEmptyString(nested.message_key);
    return {
      message: nonEmptyString(nested.message) ?? nonEmptyString(nested.error),
      code: nonEmptyString(nested.code) ?? nonEmptyString(body.code),
      messageKey,
      requestId: nonEmptyString(nested.request_id) ?? nonEmptyString(body.request_id),
      retryable: typeof nested.retryable === "boolean" ? nested.retryable : undefined,
      details: nested.details ?? body.details,
    };
  }
  return {
    message: nonEmptyString(rawError) ?? nonEmptyString(body.message),
    code: nonEmptyString(body.code),
    messageKey: nonEmptyString(body.message_key),
    requestId: nonEmptyString(body.request_id),
    retryable: typeof body.retryable === "boolean" ? body.retryable : undefined,
    details: body.details,
  };
}

export async function readApiError(r: Response, fallback: string): Promise<ApiError> {
  let parsed: ReturnType<typeof errorPayload> = {};
  try {
    parsed = errorPayload(await r.json());
  } catch {
    // Non-JSON upstream/proxy errors use the caller's status fallback.
  }
  const requestId = parsed.requestId ?? r.headers?.get("X-Request-ID") ?? undefined;
  const message = (parsed.messageKey ? t(parsed.messageKey) : undefined) ?? parsed.message ?? fallback;
  return new ApiError(message, r.status, {
    code: parsed.code,
    details: parsed.details,
    messageKey: parsed.messageKey,
    requestId,
    retryable: parsed.retryable ?? r.status >= 500,
  });
}

// errorMessage returns the server's {error} text, or fallback for an empty or
// non-JSON error response.
export async function errorMessage(r: Response, fallback: string): Promise<string> {
  return (await readApiError(r, fallback)).message;
}

// apiFetch sends a request to /api<path> with the session token. Every API
// call goes through it, so a 401 and a 403 are handled in one place:
//   - 401: the session is gone. clearSession() sends the browser to /login
//     and the call throws. /auth/login is the exception: its 401 means bad
//     credentials, so the caller gets the server message and the session stays.
//   - 403: throws ForbiddenError with the server's message.
// Any other response is returned for the caller to read.
export async function apiFetch(path: string, init?: RequestInit): Promise<Response> {
  const token = getToken();
  const r = await fetch(`/api${path}`, {
    ...init,
    credentials: "same-origin",
    redirect: "error",
    headers: {
      ...(token ? { Authorization: `Bearer ${token}` } : {}),
      ...(init?.headers as Record<string, string> | undefined),
    },
  });
  if (r.status === 401) {
    // /auth/login answers 401 for bad credentials; every other 401 is an
    // expired session. A wrong current password on change-password is a 403.
    if (path === "/auth/login") {
      throw await readApiError(r, t("Unauthorized"));
    }
    clearSession();
    throw new Error(t("Unauthorized"));
  }
  if (r.status === 403) {
    const error = await readApiError(r, `${init?.method ?? "GET"} ${path}: ${r.status}`);
    if (error.code === "password_change_required" && typeof window !== "undefined") {
      const target = "/profile?required=1";
      if (window.location.pathname !== "/profile") window.location.href = target;
    }
    throw new ForbiddenError(error.message, {
      code: error.code,
      details: error.details,
      messageKey: error.messageKey,
      requestId: error.requestId,
      retryable: error.retryable,
    });
  }
  return r;
}
