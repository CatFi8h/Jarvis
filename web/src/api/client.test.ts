import { afterEach, describe, expect, it, vi } from "vitest";
import * as platform from "@/lib/platform";
import { authMiddleware, csrfToken, toApiError } from "./client";

type OnRequest = NonNullable<typeof authMiddleware.onRequest>;
const run = (req: Request) =>
  (authMiddleware.onRequest as OnRequest)({ request: req } as Parameters<OnRequest>[0]) as Request;

afterEach(() => {
  vi.restoreAllMocks();
  document.cookie = "jarvis_csrf=; max-age=0";
});

describe("auth headers", () => {
  it("adds the tma header inside Telegram (no CSRF needed)", () => {
    vi.spyOn(platform, "inTelegram").mockReturnValue(true);
    vi.spyOn(platform, "initData").mockReturnValue("auth_date=1&hash=abc");
    const req = run(new Request("http://x/api/v1/watches", { method: "POST" }));
    expect(req.headers.get("Authorization")).toBe("tma auth_date=1&hash=abc");
    expect(req.headers.get("X-CSRF-Token")).toBeNull();
  });

  it("sends X-CSRF-Token from the cookie on browser mutations only", () => {
    vi.spyOn(platform, "inTelegram").mockReturnValue(false);
    document.cookie = "jarvis_csrf=tok123";
    expect(run(new Request("http://x/api/v1/watches", { method: "POST" })).headers.get("X-CSRF-Token")).toBe(
      "tok123",
    );
    expect(run(new Request("http://x/api/v1/watches")).headers.get("X-CSRF-Token")).toBeNull();
    expect(run(new Request("http://x/api/v1/watches")).headers.get("Authorization")).toBeNull();
  });
});

describe("errors", () => {
  it("maps both error shapes", () => {
    const e = toApiError(409, { error: { code: "quota_exceeded", message: "limit 5" } });
    expect([e.status, e.code, e.message]).toEqual([409, "quota_exceeded", "limit 5"]);
    expect(toApiError(500, { error: "boom" }).message).toBe("boom");
    expect(toApiError(502, undefined).message).toBe("HTTP 502");
  });

  it("reads the csrf cookie among others", () => {
    expect(csrfToken("a=1; jarvis_csrf=x%3Dy; b=2")).toBe("x=y");
    expect(csrfToken("a=1")).toBe("");
  });
});
