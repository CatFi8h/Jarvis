// Typed API client over /api/v1 (types generated from api/openapi.yaml by
// `pnpm gen:api`). Inside Telegram every request carries
// "Authorization: tma <initData>"; in a browser the session cookie is sent
// and mutations add X-CSRF-Token from the jarvis_csrf cookie (double submit).
import createClient, { type Middleware } from "openapi-fetch";
import type { components, paths } from "./schema";
import { initData, inTelegram } from "@/lib/platform";

export type Schemas = components["schemas"];

/** ApiError is a non-2xx answer in the {"error":{"code","message"}} shape. */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
  ) {
    super(message);
    this.name = "ApiError";
  }
}

export function csrfToken(cookies = document.cookie): string {
  for (const part of cookies.split(";")) {
    const [k, ...v] = part.trim().split("=");
    if (k === "jarvis_csrf") return decodeURIComponent(v.join("="));
  }
  return "";
}

const safeMethods = new Set(["GET", "HEAD", "OPTIONS"]);

/** authMiddleware adds the Telegram or CSRF header. */
export const authMiddleware: Middleware = {
  onRequest({ request }) {
    if (inTelegram()) {
      request.headers.set("Authorization", `tma ${initData()}`);
    } else if (!safeMethods.has(request.method)) {
      const t = csrfToken();
      if (t) request.headers.set("X-CSRF-Token", t);
    }
    return request;
  },
};

/** onUnauthorized is called on 401 outside Telegram (the app redirects to /login). */
let onUnauthorized: () => void = () => undefined;
export function setUnauthorizedHandler(fn: () => void): void {
  onUnauthorized = fn;
}

export const client = createClient<paths>({
  baseUrl: `${window.location.origin}/api/v1`,
  credentials: "same-origin",
  // Resolve fetch per call (not at import), so tests can stub it.
  fetch: (req: Request) => globalThis.fetch(req),
});
client.use(authMiddleware);

interface ErrorBody {
  error?: { code?: string; message?: string } | string;
}

/** toApiError maps a failed response body to an ApiError. */
export function toApiError(status: number, body: unknown): ApiError {
  const e = (body as ErrorBody | undefined)?.error;
  if (typeof e === "object") return new ApiError(status, e.code ?? "error", e.message ?? `HTTP ${status}`);
  if (typeof e === "string") return new ApiError(status, "error", e);
  return new ApiError(status, "error", `HTTP ${status}`);
}

/** unwrap turns an openapi-fetch result into data or a thrown ApiError. */
export function unwrap<T>(res: { data?: T; error?: unknown; response: Response }): T {
  if (res.response.ok) return res.data as T;
  if (res.response.status === 401 && !inTelegram()) onUnauthorized();
  throw toApiError(res.response.status, res.error);
}
