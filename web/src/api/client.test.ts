import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { checkAuth, login, logout } from "./client";

const fetchMock = vi.fn<typeof fetch>();

beforeEach(() => {
  vi.stubGlobal("fetch", fetchMock);
});

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

function respond(status: number, body: string | null = null) {
  fetchMock.mockResolvedValueOnce(new Response(body, { status }));
}

function failNetwork() {
  fetchMock.mockRejectedValueOnce(new TypeError("Failed to fetch"));
}

describe("checkAuth", () => {
  test("is true when the session is valid", async () => {
    respond(200, '{"loggedIn":true}');
    await expect(checkAuth()).resolves.toBe(true);
    expect(fetchMock).toHaveBeenCalledWith("/api/check-auth", {
      credentials: "same-origin",
    });
  });

  test("is false when not logged in", async () => {
    respond(401, '{"error":"not logged in"}');
    await expect(checkAuth()).resolves.toBe(false);
  });

  test("throws on a rate limit or other unexpected status", async () => {
    respond(429);
    await expect(checkAuth()).rejects.toThrow("429");
  });

  test("throws on a network error", async () => {
    failNetwork();
    await expect(checkAuth()).rejects.toThrow("Failed to fetch");
  });
});

describe("login", () => {
  test("is ok when the password is right", async () => {
    respond(204);
    await expect(login("pw")).resolves.toBe("ok");
    expect(fetchMock).toHaveBeenCalledWith("/api/login", {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body: '{"password":"pw"}',
    });
  });

  test("is wrong when the password is wrong", async () => {
    respond(401, '{"error":"wrong password"}');
    await expect(login("pw")).resolves.toBe("wrong");
  });

  test("is limited after too many attempts", async () => {
    respond(429, '{"error":"too many attempts, try again later"}');
    await expect(login("pw")).resolves.toBe("limited");
  });

  test.each([400, 403, 413, 500, 503])(
    "is unexpected when the server answers %i",
    async (status) => {
      respond(status, '{"error":"something"}');
      await expect(login("pw")).resolves.toBe("unexpected");
    },
  );

  test("throws on a network error", async () => {
    failNetwork();
    await expect(login("pw")).rejects.toThrow("Failed to fetch");
  });
});

describe("logout", () => {
  test("resolves when the server ends the session", async () => {
    respond(204);
    await expect(logout()).resolves.toBeUndefined();
    expect(fetchMock).toHaveBeenCalledWith("/api/logout", {
      method: "POST",
      credentials: "same-origin",
    });
  });

  test("throws on an unexpected status", async () => {
    respond(401);
    await expect(logout()).rejects.toThrow("401");
  });

  test("throws on a network error", async () => {
    failNetwork();
    await expect(logout()).rejects.toThrow("Failed to fetch");
  });
});
