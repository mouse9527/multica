// @vitest-environment node
import { afterEach, describe, expect, it, vi } from "vitest";
import { createQueryClient, defaultQueryRetry } from "./query-client";

describe("createQueryClient on the server", () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  // A server render builds a fresh client per request. A pending cache GC
  // timer is created inside the request's async context, so it keeps the
  // whole render reachable until it fires (#8113).
  it("leaves no cache GC timer behind a query fetched during a render", async () => {
    vi.useFakeTimers();
    const client = createQueryClient();

    await client.prefetchQuery({ queryKey: ["ssr"], queryFn: () => "value" });
    await vi.advanceTimersByTimeAsync(0);

    expect(client.getQueryData(["ssr"])).toBe("value");
    expect(vi.getTimerCount()).toBe(0);
  });
});

describe("defaultQueryRetry", () => {
  it("retries a failed read once", () => {
    const error = { status: 500 };
    expect(defaultQueryRetry(0, error)).toBe(true);
    expect(defaultQueryRetry(1, error)).toBe(false);
    expect(defaultQueryRetry(0, new TypeError("fetch failed"))).toBe(true);
  });

  it("never retries a rate-limited read", () => {
    expect(defaultQueryRetry(0, { status: 429, retryAfterMs: 30_000 })).toBe(false);
  });
});
