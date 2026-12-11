// @vitest-environment node
// Added by the mouse9527/multica fork: Router page settings (M-105), the
// chat list's Router marker (M-108), and issue coverage and overlaps (M-194).
// Modified for the mouse9527/multica fork: the chat list's working indicator (M-363, M-366),
// and per-field settings writes (M-692), and issue trees excluded from a subscription (M-802).
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiClient, setApiInstance } from "../api";
import {
  addRouterScopes,
  excludeRouterIssue,
  groupRouters,
  listRouterExclusions,
  removeRouterExclusion,
  RouterExcludeNotInScopeError,
  RouterScopeOverlapError,
  RouterScopeTakenError,
  unboundSubscriptions,
  latestDispatch,
  listRouterChats,
  listRouterChatsScopeIssues,
  listRouterChatsWorking,
  listRouterDispatches,
  listRouterIssueCovering,
  listRouterSubscriptions,
  reconciledThrough,
  releaseRouter,
  routerStatus,
  setRouterPaused,
  updateRouterSettings,
  type RouterDispatch,
  type RouterSubscription,
} from ".";
import { RouterChatWorkingSchema, RouterChatsWorkingSchema } from "./schemas";

function sub(over: Partial<RouterSubscription> = {}): RouterSubscription {
  return {
    id: "s1",
    workspace_id: "ws",
    agent_id: "a1",
    owner_user_id: "u1",
    scope_type: "issue_tree",
    scope_id: "i1",
    anchor_issue_id: "i1",
    anchor_chat_session_id: "c1",
    event_types: [],
    enabled: true,
    paused_reason: null,
    debounce_seconds: 60,
    max_wait_seconds: 600,
    max_runs_per_hour: 6,
    reconciled_through: "2026-11-16T10:00:00Z",
    created_by_type: "member",
    created_by_id: "u1",
    created_at: "2026-11-16T09:00:00Z",
    event_count: 0,
    capture_miss: 0,
    ...over,
  };
}

const BOARD = {
  id: "board-1",
  workspace_id: "ws",
  number: 9,
  identifier: "M-9",
  title: "Router board",
  description: null,
  status: "backlog",
  priority: "none",
  assignee_type: null,
  assignee_id: null,
  creator_type: "member",
  creator_id: "u1",
  parent_issue_id: null,
  project_id: "proj",
  position: 0,
  stage: null,
  start_date: null,
  due_date: null,
  metadata: {},
  properties: {},
  created_at: "2026-11-16T00:00:00Z",
  updated_at: "2026-11-16T00:00:00Z",
};

const SETTINGS = { event_types: ["issue_created"], debounce_seconds: 60, max_wait_seconds: 600, max_runs_per_hour: 6 };

type Route = (url: string, init: RequestInit) => Response;
let calls: { method: string; url: string; body: unknown }[] = [];

function serve(route: Route) {
  calls = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      calls.push({ method, url, body: init.body ? JSON.parse(String(init.body)) : undefined });
      return route(url, init);
    }),
  );
}

beforeEach(() => setApiInstance(new ApiClient("https://api.example.test")));
afterEach(() => vi.unstubAllGlobals());

describe("router reads", () => {
  it("sends the workspace id and parses subscriptions with defaults", async () => {
    serve(() => Response.json({ subscriptions: [{ id: "s", agent_id: "a", scope_type: "project", scope_id: "p" }] }));
    const subs = await listRouterSubscriptions("ws-1");
    expect(subs).toEqual([
      expect.objectContaining({ id: "s", anchor_chat_session_id: null, enabled: true, event_types: [], capture_miss: 0 }),
    ]);
    const init = vi.mocked(fetch).mock.calls[0]?.[1] as RequestInit;
    expect(init.headers).toMatchObject({ "X-Workspace-ID": "ws-1" });
  });

  it.each([
    ["a null body", null],
    ["a wrong shape", { subscriptions: "nope" }],
  ])("reads %s as no subscriptions", async (_name, body) => {
    serve(() => Response.json(body));
    await expect(listRouterSubscriptions("ws")).resolves.toEqual([]);
  });

  it("reads one subscription's newest dispatch", async () => {
    serve(() => Response.json({ dispatches: [] }));
    await listRouterDispatches("ws", { subscriptionId: "s1", limit: 1 });
    expect(new URL(vi.mocked(fetch).mock.calls[0]?.[0] as string).search).toBe("?limit=1&subscription_id=s1");
  });

  it("reads the chat list's Router summaries with defaults", async () => {
    serve(() =>
      Response.json({
        chats: [{ chat_session_id: "c1", scopes: [{ subscription_id: "s1", scope_type: "project", scope_id: "p" }] }],
      }),
    );
    await expect(listRouterChats("ws-1")).resolves.toEqual([
      {
        chat_session_id: "c1",
        paused_reasons: [],
        scopes: [
          { subscription_id: "s1", scope_type: "project", scope_id: "p", name: "", identifier: "", visible: false, paused_reason: null },
        ],
      },
    ]);
    expect(vi.mocked(fetch).mock.calls[0]?.[0]).toBe("https://api.example.test/api/router/chats");
  });

  it.each([
    ["a null body", null],
    ["a wrong shape", { chats: [{ scopes: "nope" }] }],
  ])("reads %s as no Router chats", async (_name, body) => {
    serve(() => Response.json(body));
    await expect(listRouterChats("ws")).resolves.toEqual([]);
  });

  it("reads a malformed dispatch list as empty", async () => {
    serve(() => Response.json({ dispatches: [{ id: 1 }] }));
    await expect(listRouterDispatches("ws")).resolves.toEqual([]);
  });
});

describe("grouping and status", () => {
  it("groups by own chat and drops unbound subscriptions and other members' chats", () => {
    const routers = groupRouters(
      [
        sub({ id: "a", anchor_chat_session_id: "c1" }),
        sub({ id: "b", anchor_chat_session_id: null }),
        sub({ id: "c", anchor_chat_session_id: "c2" }),
        sub({ id: "d", anchor_chat_session_id: "c1" }),
      ],
      new Set(["c1"]),
    );
    expect(routers).toEqual([{ chat_session_id: "c1", agent_id: "a1", subscriptions: [expect.objectContaining({ id: "a" }), expect.objectContaining({ id: "d" })] }]);
  });

  it("reports every distinct pause reason", () => {
    expect(routerStatus([sub()])).toEqual({ kind: "running" });
    expect(
      routerStatus([
        sub({ enabled: false, paused_reason: "manual" }),
        sub({ paused_reason: "rate" }),
        sub({ enabled: false, paused_reason: null }),
      ]),
    ).toEqual({ kind: "paused", reasons: ["manual", "rate"] });
  });

  it("picks the newest dispatch of the Router's subscriptions", () => {
    const d = (id: string, subscription_id: string, created_at: string) =>
      ({ id, subscription_id, created_at }) as RouterDispatch;
    expect(
      latestDispatch([d("x", "s1", "2026-11-16T01:00:00Z"), d("y", "other", "2026-11-16T03:00:00Z"), d("z", "s1", "2026-11-16T02:00:00Z")], [sub()]),
    ).toMatchObject({ id: "z" });
    expect(latestDispatch([], [sub()])).toBeNull();
  });

  it("verifies capture only up to the oldest reconcile bound", () => {
    expect(reconciledThrough([sub({ reconciled_through: "2026-11-16T02:00:00Z" }), sub({ reconciled_through: "2026-11-16T01:00:00Z" })])).toBe(
      "2026-11-16T01:00:00Z",
    );
    expect(reconciledThrough([sub(), sub({ reconciled_through: null })])).toBeNull();
  });
});

describe("addRouterScopes", () => {
  it("binds each scope to the chat and gives a project scope its own board issue", async () => {
    serve((url, init) => {
      if (url.endsWith("/api/issues")) return Response.json(BOARD, { status: 201 });
      if (url.endsWith("/api/router/subscriptions") && init.method === "POST") return Response.json({ id: "new", agent_id: "a1", scope_type: "x", scope_id: "y" }, { status: 201 });
      return new Response(null, { status: 500 });
    });
    const result = await addRouterScopes("ws", {
      chatSessionId: "chat-1",
      agentId: "a1",
      scopes: [
        { scope_type: "issue_tree", scope_id: "root" },
        { scope_type: "project", scope_id: "proj" },
      ],
      settings: SETTINGS,
      board: { title: "Router board", description: "d" },
      existing: [],
    });
    expect(result.failed).toEqual([]);
    expect(result.created).toHaveLength(2);
    expect(result.boards.map((b) => b.id)).toEqual(["board-1"]);
    const posts = calls.filter((c) => c.method === "POST");
    expect(posts.map((c) => new URL(c.url).pathname)).toEqual([
      "/api/router/subscriptions",
      "/api/issues",
      "/api/router/subscriptions",
    ]);
    expect(posts[0]?.body).toMatchObject({ scope_type: "issue_tree", scope_id: "root", anchor_chat_session_id: "chat-1", agent_id: "a1" });
    expect(posts[0]?.body).not.toHaveProperty("anchor_issue_id");
    expect(posts[1]?.body).toMatchObject({ project_id: "proj", title: "Router board" });
    expect(posts[2]?.body).toMatchObject({ scope_type: "project", anchor_issue_id: "board-1", anchor_chat_session_id: "chat-1", ...SETTINGS });
  });

  it("deletes the board issue again when its subscription is refused", async () => {
    serve((url, init) => {
      if (url.endsWith("/api/issues")) return Response.json(BOARD, { status: 201 });
      if (url.endsWith("/api/issues/board-1") && init.method === "DELETE") return new Response(null, { status: 204 });
      return Response.json({ error: "subscription already exists" }, { status: 409 });
    });
    const result = await addRouterScopes("ws", {
      chatSessionId: "chat-1",
      agentId: "a1",
      scopes: [{ scope_type: "project", scope_id: "proj" }],
      settings: SETTINGS,
      board: { title: "b", description: "d" },
      existing: [],
    });
    expect(result.created).toEqual([]);
    expect(result.boards).toEqual([]);
    expect(result.failed).toHaveLength(1);
    expect(calls.some((c) => c.method === "DELETE" && c.url.endsWith("/api/issues/board-1"))).toBe(true);
  });
});

describe("re-adding a scope the agent already has", () => {
  const input = (existing: RouterSubscription[]) => ({
    chatSessionId: "chat-2",
    agentId: "a1",
    scopes: [{ scope_type: "project" as const, scope_id: "proj" }],
    settings: SETTINGS,
    board: { title: "b", description: "d" },
    existing,
  });

  it("takes over a subscription kept when a Router was released: binds it, then resumes it", async () => {
    serve((url) => (url.includes("/subscriptions/") ? Response.json({ id: "kept", agent_id: "a1", scope_type: "project", scope_id: "proj", enabled: false, paused_reason: "manual" }) : new Response(null, { status: 500 })));
    const kept = sub({ id: "kept", scope_type: "project", scope_id: "proj", anchor_issue_id: "board-old", anchor_chat_session_id: null, enabled: false, paused_reason: "manual" });
    const result = await addRouterScopes("ws", input([kept, sub({ id: "other-agent", agent_id: "a2", scope_type: "project", scope_id: "proj" })]));
    expect(result.failed).toEqual([]);
    expect(result.boards).toEqual([]);
    expect(calls.map((c) => `${c.method} ${new URL(c.url).pathname}`)).toEqual([
      "PATCH /api/router/subscriptions/kept",
      "POST /api/router/subscriptions/kept/resume",
    ]);
    expect(calls[0]?.body).toEqual({ ...SETTINGS, anchor_chat_session_id: "chat-2" });
  });

  it("refuses a scope the agent covers in another chat's Router, writing nothing", async () => {
    serve(() => new Response(null, { status: 500 }));
    const result = await addRouterScopes("ws", input([sub({ scope_type: "project", scope_id: "proj", anchor_chat_session_id: "chat-1" })]));
    expect(result.failed).toHaveLength(1);
    expect(result.failed[0]?.error).toBeInstanceOf(RouterScopeTakenError);
    expect(calls).toEqual([]);
  });

  it("lists the member's unbound subscriptions, ownerless ones by their agent's owner", () => {
    const owners = new Map([["a1", "u1"], ["a2", "u2"]]);
    const found = unboundSubscriptions(
      [
        sub({ id: "mine", anchor_chat_session_id: null }),
        sub({ id: "bound" }),
        sub({ id: "theirs", anchor_chat_session_id: null, owner_user_id: "u2" }),
        sub({ id: "agent-of-mine", anchor_chat_session_id: null, owner_user_id: null }),
        sub({ id: "agent-of-theirs", agent_id: "a2", anchor_chat_session_id: null, owner_user_id: null }),
      ],
      "u1",
      owners,
    );
    expect(found.map((s) => s.id)).toEqual(["mine", "agent-of-mine"]);
  });
});

describe("updateRouterSettings", () => {
  it("writes only the changed field, to the subscriptions that differ (M-692)", async () => {
    serve(() => Response.json({ id: "s", agent_id: "a", scope_type: "x", scope_id: "y" }));
    await updateRouterSettings(
      "ws",
      [
        sub({ id: "s1", debounce_seconds: 60, max_wait_seconds: 600, event_types: ["issue_created"] }),
        sub({ id: "s2", debounce_seconds: 30, max_wait_seconds: 900, max_runs_per_hour: 10 }),
        sub({ id: "s3", debounce_seconds: 10 }),
      ],
      { debounce_seconds: 10 },
    );
    expect(calls.map((c) => [`${c.method} ${new URL(c.url).pathname}`, c.body])).toEqual([
      ["PATCH /api/router/subscriptions/s1", { debounce_seconds: 10 }],
      ["PATCH /api/router/subscriptions/s2", { debounce_seconds: 10 }],
    ]);
  });

  it("compares event types regardless of order", async () => {
    serve(() => Response.json({ id: "s", agent_id: "a", scope_type: "x", scope_id: "y" }));
    await updateRouterSettings(
      "ws",
      [sub({ id: "same", event_types: ["comment_created", "issue_created"] }), sub({ id: "other", event_types: ["task_failed"] })],
      { event_types: ["issue_created", "comment_created"] },
    );
    expect(calls.map((c) => [new URL(c.url).pathname, c.body])).toEqual([
      ["/api/router/subscriptions/other", { event_types: ["issue_created", "comment_created"] }],
    ]);
  });
});

describe("pause and release", () => {
  const ok = () => serve((url) => (url.includes("/subscriptions/") ? Response.json({ id: "s", agent_id: "a", scope_type: "x", scope_id: "y" }) : new Response(null, { status: 204 })));

  it("pauses running subscriptions and resumes every paused one", async () => {
    ok();
    await setRouterPaused("ws", [sub({ id: "run" }), sub({ id: "off", enabled: false, paused_reason: "manual" })], true);
    expect(calls.map((c) => `${c.method} ${new URL(c.url).pathname}`)).toEqual(["POST /api/router/subscriptions/run/pause"]);
    ok();
    await setRouterPaused(
      "ws",
      [sub({ id: "run" }), sub({ id: "off", enabled: false, paused_reason: "manual" }), sub({ id: "rate", paused_reason: "rate" })],
      false,
    );
    expect(calls.map((c) => new URL(c.url).pathname)).toEqual([
      "/api/router/subscriptions/off/resume",
      "/api/router/subscriptions/rate/resume",
    ]);
  });

  it("keeps subscriptions by pausing them before unbinding", async () => {
    ok();
    await releaseRouter("ws", [sub({ id: "s1" }), sub({ id: "s2", enabled: false, paused_reason: "manual" })], "keep_paused");
    expect(calls.map((c) => `${c.method} ${new URL(c.url).pathname}`)).toEqual([
      "POST /api/router/subscriptions/s1/pause",
      "PATCH /api/router/subscriptions/s1",
      "PATCH /api/router/subscriptions/s2",
    ]);
    expect(calls[1]?.body).toEqual({ anchor_chat_session_id: "none" });
  });

  it("deletes every subscription", async () => {
    ok();
    await releaseRouter("ws", [sub({ id: "s1" }), sub({ id: "s2" })], "delete");
    expect(calls.map((c) => `${c.method} ${new URL(c.url).pathname}`)).toEqual([
      "DELETE /api/router/subscriptions/s1",
      "DELETE /api/router/subscriptions/s2",
    ]);
  });
});

describe("overlapping another agent's scope", () => {
  const OVERLAP = {
    subscription_id: "sub-b",
    agent_id: "a2",
    agent_name: "ops",
    scope_type: "project",
    scope_id: "proj",
    scope_name: "home",
    issue_count: 2,
    issues: ["M-1", "M-2"],
  };
  const input = (allowOverlap?: string[]) => ({
    chatSessionId: "chat-1",
    agentId: "a1",
    scopes: [{ scope_type: "issue_tree" as const, scope_id: "root" }],
    settings: SETTINGS,
    board: { title: "b", description: "d" },
    existing: [],
    allowOverlap,
  });

  it("fails the scope with the overlapping Super Agents", async () => {
    serve(() => Response.json({ code: "router_scope_overlap", error: "x", overlaps: [OVERLAP] }, { status: 409 }));
    const result = await addRouterScopes("ws", input());
    expect(result.created).toEqual([]);
    const error = result.failed[0]?.error;
    expect(error).toBeInstanceOf(RouterScopeOverlapError);
    expect((error as RouterScopeOverlapError).overlaps).toEqual([OVERLAP]);
    expect(calls[0]?.body).not.toHaveProperty("allow_overlap");
  });

  it("adds the scope anyway once the member confirmed it", async () => {
    serve(() => Response.json({ id: "new", agent_id: "a1", scope_type: "issue_tree", scope_id: "root" }, { status: 201 }));
    const result = await addRouterScopes("ws", input(["root"]));
    expect(result.failed).toEqual([]);
    expect(calls[0]?.body).toMatchObject({ scope_id: "root", allow_overlap: true });
  });
});

describe("listRouterIssueCovering", () => {
  it("reads the covering subscriptions with defaults for missing fields", async () => {
    serve(() =>
      Response.json({
        issue_id: "i1",
        covering: [{ subscription_id: "s1", agent_name: "Mika", scope_type: "issue_tree", effective: true }],
      }),
    );
    const covering = await listRouterIssueCovering("ws", "i1");
    expect(new URL(calls[0]!.url).pathname).toBe("/api/router/issues/i1/covering");
    expect(covering).toEqual([
      expect.objectContaining({
        subscription_id: "s1",
        agent_name: "Mika",
        effective: true,
        chat_bound: false,
        chat_session_id: null,
        superseded_by: null,
        enabled: true,
        excluded_issue_id: null,
        excluded_issue: null,
        overlap: false,
      }),
    ]);
  });

  it("falls back to no Super Agents on a malformed response", async () => {
    serve(() => Response.json({ covering: "nope" }));
    expect(await listRouterIssueCovering("ws", "i1")).toEqual([]);
  });
});

// M-363: the chat list's working indicator.
describe("listRouterChatsWorking / listRouterChatsScopeIssues", () => {
  it("reads every chat's working issues with defaults for missing fields", async () => {
    serve(() =>
      Response.json({
        chats: [
          { chat_session_id: "c1", issues: [{ issue_id: "i1", runs: [{ task_id: "t1" }] }] },
          { chat_session_id: "c2" },
        ],
      }),
    );
    const chats = await listRouterChatsWorking("ws-1");
    expect(new URL(calls[0]!.url).pathname).toBe("/api/router/chats/working");
    expect(chats).toEqual([
      {
        chat_session_id: "c1",
        issues: [
          {
            issue_id: "i1",
            identifier: "",
            title: "",
            status: "",
            runs: [{ task_id: "t1", agent_id: "", agent_name: "", status: "", started_at: "" }],
          },
        ],
      },
      { chat_session_id: "c2", issues: [] },
    ]);
  });

  it.each([
    ["a null body", null],
    ["a wrong shape", { chats: [{ issues: "nope" }] }],
  ])("reads %s as no chat at work", async (_name, body) => {
    serve(() => Response.json(body));
    await expect(listRouterChatsWorking("ws")).resolves.toEqual([]);
  });

  // M-366: the one chat and every chat read a missing list the same way.
  it("reads a missing issue list as empty, for one chat as for every chat", () => {
    expect(RouterChatWorkingSchema.safeParse({}).data).toEqual({ issues: [] });
    expect(RouterChatWorkingSchema.safeParse({ issues: null }).data).toEqual({ issues: [] });
    expect(RouterChatsWorkingSchema.safeParse({ chats: [{ chat_session_id: "c1" }] }).data).toEqual({
      chats: [{ chat_session_id: "c1", issues: [] }],
    });
  });

  it("reads the scope issue ids of all chats, and a malformed answer as none", async () => {
    serve(() => Response.json({ issue_ids: ["i1", "i2"] }));
    await expect(listRouterChatsScopeIssues("ws")).resolves.toEqual(["i1", "i2"]);
    expect(new URL(calls[0]!.url).pathname).toBe("/api/router/chats/scope-issues");
    serve(() => Response.json({ issue_ids: "nope" }));
    await expect(listRouterChatsScopeIssues("ws")).resolves.toEqual([]);
  });
});

// M-802: issue trees excluded from a subscription.
describe("router exclusions", () => {
  it("lists a subscription's exclusions with defaults, and none on a malformed response", async () => {
    serve(() => Response.json({ exclusions: [{ subscription_id: "s1", issue_id: "i9", identifier: "M-9" }] }));
    expect(await listRouterExclusions("ws", "s1")).toEqual([
      {
        subscription_id: "s1",
        issue_id: "i9",
        identifier: "M-9",
        title: "",
        reason: "",
        created_by_type: "",
        created_by_id: null,
        created_at: "",
      },
    ]);
    expect(new URL(calls[0]!.url).pathname).toBe("/api/router/subscriptions/s1/exclusions");
    serve(() => Response.json({ exclusions: "nope" }));
    expect(await listRouterExclusions("ws", "s1")).toEqual([]);
  });

  it("excludes an issue key from each of the chat's subscriptions that still covers it", async () => {
    serve((url, init) => {
      if (url.endsWith("/covering")) {
        return Response.json({
          issue_id: "i9",
          covering: [
            { subscription_id: "s1", effective: true },
            { subscription_id: "s2", effective: false, excluded_issue_id: "i9" },
            { subscription_id: "other-chat", effective: true },
          ],
        });
      }
      return Response.json({ subscription_id: "s1", issue_id: "i9" }, { status: init.method === "POST" ? 201 : 200 });
    });
    const done = await excludeRouterIssue("ws", { subscriptionIds: ["s1", "s2"], issue: " M-9 ", reason: "ops has it" });
    expect(done).toEqual(["s1"]);
    expect(new URL(calls[0]!.url).pathname).toBe("/api/router/issues/M-9/covering");
    expect(calls.slice(1)).toEqual([
      expect.objectContaining({ method: "POST", body: { issue: "i9", reason: "ops has it" } }),
    ]);
    expect(new URL(calls[1]!.url).pathname).toBe("/api/router/subscriptions/s1/exclusions");
  });

  it("refuses an issue none of the chat's subscriptions covers, writing nothing", async () => {
    serve(() => Response.json({ issue_id: "i9", covering: [{ subscription_id: "other-chat", effective: true }] }));
    await expect(excludeRouterIssue("ws", { subscriptionIds: ["s1"], issue: "M-9" })).rejects.toBeInstanceOf(
      RouterExcludeNotInScopeError,
    );
    expect(calls).toHaveLength(1);
  });

  it("takes an excluded tree back by its id", async () => {
    serve(() => new Response(null, { status: 204 }));
    await removeRouterExclusion("ws", { subscriptionId: "s1", issueId: "i9" });
    expect(calls[0]).toMatchObject({ method: "DELETE" });
    expect(new URL(calls[0]!.url).pathname).toBe("/api/router/subscriptions/s1/exclusions/i9");
  });
});
