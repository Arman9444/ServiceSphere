import { describe, expect, it, vi } from "vitest";
import { ApiError, buildQuery, createApiClient, readCookie } from "./client";

type Call = { url: string; init: RequestInit };

function json(status: number, body: unknown, headers: Record<string, string> = {}) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json", ...headers } });
}

/** A fetch double that records calls and answers from a queue of handlers. */
function mockFetch(handlers: ((c: Call) => Response | Promise<Response>)[]) {
  const calls: Call[] = [];
  const fn = vi.fn(async (input: RequestInfo | URL, init: RequestInit = {}) => {
    const call = { url: String(input), init };
    calls.push(call);
    const h = handlers.shift();
    if (!h) throw new Error(`unexpected fetch ${call.url}`);
    return h(call);
  });
  return { fn: fn as unknown as typeof fetch, calls };
}

const header = (c: Call, name: string) => new Headers(c.init.headers).get(name);

describe("api client — CSRF", () => {
  it("sends X-CSRF-Token from the ss_csrf cookie on non-GET requests", async () => {
    const { fn, calls } = mockFetch([() => json(200, { data: { ok: true } })]);
    const api = createApiClient({ fetch: fn, getCookie: (n) => (n === "ss_csrf" ? "tok-123" : undefined) });
    const res = await api.post<{ ok: boolean }>("/bookings/1/cancel", { reason: "x" });
    expect(res.data.ok).toBe(true);
    expect(calls[0].url).toBe("/api/v1/bookings/1/cancel");
    expect(calls[0].init.method).toBe("POST");
    expect(header(calls[0], "X-CSRF-Token")).toBe("tok-123");
    expect(header(calls[0], "Content-Type")).toBe("application/json");
    expect(calls[0].init.body).toBe(JSON.stringify({ reason: "x" }));
  });

  it("does not send the CSRF header on GET", async () => {
    const { fn, calls } = mockFetch([() => json(200, { data: [], meta: { total: 0 } })]);
    const api = createApiClient({ fetch: fn, getCookie: () => "tok" });
    const res = await api.get("/bookings", { status: ["pending", "accepted"], q: "", page: 2 });
    expect(header(calls[0], "X-CSRF-Token")).toBeNull();
    expect(calls[0].url).toBe("/api/v1/bookings?status=pending%2Caccepted&page=2");
    expect(res.meta?.total).toBe(0);
  });

  it("fetches a CSRF cookie first when none exists", async () => {
    let cookie: string | undefined;
    const { fn, calls } = mockFetch([
      () => {
        cookie = "fresh";
        return json(200, { data: {} });
      },
      () => json(201, { data: { id: "b1" } }),
    ]);
    const api = createApiClient({ fetch: fn, getCookie: () => cookie });
    await api.post("/auth/login", { email: "a@b.c", password: "x" });
    expect(calls[0].url).toBe("/api/v1/auth/csrf");
    expect(header(calls[1], "X-CSRF-Token")).toBe("fresh");
  });

  it("adds Idempotency-Key when asked", async () => {
    const { fn, calls } = mockFetch([() => json(201, { data: { id: "b1" } })]);
    const api = createApiClient({ fetch: fn, getCookie: () => "t" });
    await api.post("/bookings", { service_id: "s" }, { idempotencyKey: "key-1" });
    expect(header(calls[0], "Idempotency-Key")).toBe("key-1");
  });
});

describe("api client — refresh on 401", () => {
  it("refreshes once and retries the original request", async () => {
    const { fn, calls } = mockFetch([
      () => json(401, { error: { code: "token_expired", message: "expired" } }),
      () => json(200, { data: {} }), // POST /auth/refresh
      () => json(200, { data: { user: { id: "u1" } } }),
    ]);
    const api = createApiClient({ fetch: fn, getCookie: () => "t" });
    const res = await api.get<{ user: { id: string } }>("/auth/me");
    expect(res.data.user.id).toBe("u1");
    expect(calls.map((c) => `${c.init.method ?? "GET"} ${c.url}`)).toEqual(["GET /api/v1/auth/me", "POST /api/v1/auth/refresh", "GET /api/v1/auth/me"]);
    expect(header(calls[1], "X-CSRF-Token")).toBe("t");
  });

  it("shares one refresh between concurrent 401s", async () => {
    let refreshes = 0;
    const fn = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith("/auth/refresh")) {
        refreshes++;
        await new Promise((r) => setTimeout(r, 5));
        return json(200, { data: {} });
      }
      // first hit of each path is 401, the retry succeeds
      const seen = fn.mock.calls.filter((c) => String(c[0]) === url).length;
      return seen === 1 ? json(401, { error: { code: "token_invalid", message: "x" } }) : json(200, { data: url });
    });
    const api = createApiClient({ fetch: fn as unknown as typeof fetch, getCookie: () => "t" });
    const [a, b] = await Promise.all([api.get<string>("/a"), api.get<string>("/b")]);
    expect(a.data).toBe("/api/v1/a");
    expect(b.data).toBe("/api/v1/b");
    expect(refreshes).toBe(1);
  });

  it("reports session expiry and throws when refresh fails", async () => {
    const expired = vi.fn();
    const { fn } = mockFetch([
      () => json(401, { error: { code: "unauthorized", message: "Sign in" } }),
      () => json(401, { error: { code: "token_invalid", message: "bad refresh" } }),
    ]);
    const api = createApiClient({ fetch: fn, getCookie: () => "t", onSessionExpired: expired });
    await expect(api.get("/me/profile")).rejects.toMatchObject({ status: 401, code: "unauthorized" });
    expect(expired).toHaveBeenCalledTimes(1);
  });

  it("never tries to refresh for the login endpoint itself", async () => {
    const { fn, calls } = mockFetch([() => json(401, { error: { code: "invalid_credentials", message: "Wrong email or password" } })]);
    const api = createApiClient({ fetch: fn, getCookie: () => "t" });
    await expect(api.post("/auth/login", {})).rejects.toMatchObject({ code: "invalid_credentials" });
    expect(calls).toHaveLength(1);
  });
});

describe("api client — error mapping", () => {
  it("maps the error envelope including field errors and request id", async () => {
    const { fn } = mockFetch([
      () => json(422, { error: { code: "validation_failed", message: "Some fields are invalid.", fields: { email: "is required" }, request_id: "req-9" } }),
    ]);
    const api = createApiClient({ fetch: fn, getCookie: () => "t" });
    const err = (await api.post("/auth/register", {}).catch((e) => e)) as ApiError;
    expect(err).toBeInstanceOf(ApiError);
    expect(err.status).toBe(422);
    expect(err.code).toBe("validation_failed");
    expect(err.fields).toEqual({ email: "is required" });
    expect(err.requestId).toBe("req-9");
    expect(err.notImplemented).toBe(false);
  });

  it("treats a plain-text router 404 as a not-yet-implemented endpoint", async () => {
    const { fn } = mockFetch([() => new Response("404 page not found\n", { status: 404, headers: { "Content-Type": "text/plain" } })]);
    const api = createApiClient({ fetch: fn, getCookie: () => "t" });
    const err = (await api.get("/me/dashboard").catch((e) => e)) as ApiError;
    expect(err.code).toBe("not_implemented");
    expect(err.notImplemented).toBe(true);
  });

  it("keeps a JSON 404 as a real not-found", async () => {
    const { fn } = mockFetch([() => json(404, { error: { code: "not_found", message: "booking not found" } })]);
    const api = createApiClient({ fetch: fn, getCookie: () => "t" });
    const err = (await api.get("/bookings/x").catch((e) => e)) as ApiError;
    expect(err.code).toBe("not_found");
    expect(err.notImplemented).toBe(false);
  });

  it("returns undefined data for 204 responses", async () => {
    const { fn } = mockFetch([() => new Response(null, { status: 204 })]);
    const api = createApiClient({ fetch: fn, getCookie: () => "t" });
    const res = await api.put("/me/favorites/services/1");
    expect(res.data).toBeUndefined();
  });
});

describe("helpers", () => {
  it("reads cookies by name", () => {
    expect(readCookie("ss_csrf", "a=1; ss_csrf=abc%3D; b=2")).toBe("abc=");
    expect(readCookie("missing", "a=1")).toBeUndefined();
  });
  it("builds query strings and skips empty values", () => {
    expect(buildQuery({ a: 1, b: "", c: undefined, d: null, e: [] })).toBe("?a=1");
    expect(buildQuery({})).toBe("");
  });
});
