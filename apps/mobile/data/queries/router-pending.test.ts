// @vitest-environment node
// Added by the mouse9527/multica fork: a Super Agent chat's pending events (M-659).
import { describe, expect, it, vi } from "vitest";
import { QueryClient, QueryObserver } from "@tanstack/react-query";
import type { RouterChatPending } from "@multica/core/router";

import { refreshRouterChatPending, routerPendingKeys } from "./router-pending";

// router-pending loads the native fetch client and the WebSocket hook; the
// refresh under test needs neither.
vi.mock("@/data/api", () => ({ api: {} }));
vi.mock("@/lib/use-ws-subscriptions", () => ({ useWSSubscriptions: () => {} }));

const SESSION = "chat-1";

function pending(count: number): RouterChatPending {
  return {
    chat_session_id: SESSION,
    count,
    events: [],
    due_at: null,
    estimated_at: null,
    blocked: false,
    dispatch_interval_seconds: 15,
  };
}

describe("refreshRouterChatPending", () => {
  it("reads again when told of a change during the first read, and keeps the newer answer", async () => {
    const qc = new QueryClient();
    const key = routerPendingKeys.chat(SESSION);
    // The first read started before the change and answers without it.
    let releaseFirst: (p: RouterChatPending) => void = () => {};
    let reads = 0;
    const observer = new QueryObserver<RouterChatPending>(qc, {
      queryKey: key,
      queryFn: () => {
        reads += 1;
        if (reads === 1) {
          return new Promise<RouterChatPending>((resolve) => {
            releaseFirst = resolve;
          });
        }
        return Promise.resolve(pending(1));
      },
      staleTime: Infinity,
      retry: false,
    });
    const unsub = observer.subscribe(() => {});
    await vi.waitFor(() => expect(reads).toBe(1));

    await refreshRouterChatPending(qc, SESSION);
    await vi.waitFor(() => expect(qc.getQueryData<RouterChatPending>(key)?.count).toBe(1));
    expect(reads).toBe(2);

    releaseFirst(pending(0));
    await vi.waitFor(() => expect(qc.getQueryState(key)?.fetchStatus).toBe("idle"));
    expect(qc.getQueryData<RouterChatPending>(key)?.count).toBe(1);
    unsub();
  });
});
