import { afterEach, describe, expect, it, vi } from "vitest";
import { updateChannel } from "../admin";
import { ApiClientError, apiRequest, setUnauthorizedHandler } from "../client";

describe("apiRequest 401 session isolation", () => {
  afterEach(() => {
    setUnauthorizedHandler(null);
    vi.restoreAllMocks();
  });

  it("does not invoke unauthorizedHandler when suppressUnauthorized is true", async () => {
    const onUnauthorized = vi.fn();
    setUnauthorizedHandler(onUnauthorized);

    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(
        JSON.stringify({ error: { code: "unauthorized", message: "invalid password" } }),
        { status: 401, headers: { "Content-Type": "application/json" } },
      ),
    );

    await expect(
      apiRequest("/admin/v1/auth/login", {
        method: "POST",
        body: { username: "admin", password: "wrong" },
        suppressUnauthorized: true,
      }),
    ).rejects.toBeInstanceOf(ApiClientError);

    expect(onUnauthorized).not.toHaveBeenCalled();
  });

  it("invokes unauthorizedHandler on guarded /admin/v1/* 401 responses", async () => {
    const onUnauthorized = vi.fn();
    setUnauthorizedHandler(onUnauthorized);

    vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(
        JSON.stringify({ error: { code: "unauthorized", message: "expired session" } }),
        { status: 401, headers: { "Content-Type": "application/json" } },
      ),
    );

    await expect(apiRequest("/admin/v1/tenants")).rejects.toMatchObject({
      status: 401,
      code: "unauthorized",
    });

    expect(onUnauthorized).toHaveBeenCalledTimes(1);
  });

  it("omits blank api_key when patching a Channel so encrypted key is preserved", async () => {
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      new Response(JSON.stringify({ data: { id: "ch-1", name: "primary" } }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
    );

    await updateChannel("ch-1", { name: "primary", api_key: "   " });

    expect(fetchSpy).toHaveBeenCalledTimes(1);
    const body = JSON.parse(String(fetchSpy.mock.calls[0]?.[1]?.body));
    expect(body).toEqual({ name: "primary" });
    expect("api_key" in body).toBe(false);
  });
});
