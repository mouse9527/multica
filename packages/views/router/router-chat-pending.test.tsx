// Added by the mouse9527/multica fork: a Super Agent chat's pending events (M-659).
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, screen } from "@testing-library/react";
import type { RouterChatPending, RouterChatPendingEvent, RouterChatPendingSendResult } from "@multica/core/router";
import { renderWithI18n } from "../test/i18n";
import en from "../locales/en/router.json";
import { RouterChatPendingBar } from "./router-chat-pending";

const state = vi.hoisted(() => ({
  flag: true,
  superAgent: true,
  pending: undefined as RouterChatPending | undefined,
  reads: [] as string[],
  send: vi.fn<() => Promise<RouterChatPendingSendResult>>(),
  sending: false,
  info: vi.fn(),
  error: vi.fn(),
}));

vi.mock("@multica/core/hooks", () => ({ useWorkspaceId: () => "ws-1" }));
vi.mock("@multica/core/config", () => ({
  useFeatureEnabled: (key: string) => key === "router_chat" && state.flag,
}));
vi.mock("@multica/core/paths", () => ({
  issueRouteRef: (issue: { id: string; identifier: string | null }) => issue.identifier || issue.id,
  useWorkspacePaths: () => ({ issueDetail: (ref: string) => `/acme/issues/${ref}` }),
}));
vi.mock("../navigation", () => ({
  AppLink: ({ children, href, className }: { children: React.ReactNode; href: string; className?: string }) => (
    <a href={href} className={className}>
      {children}
    </a>
  ),
}));
vi.mock("../issues/utils/status-label", () => ({
  useStatusLabel: () => (key: string) => (key === "in_review" ? "In Review" : key),
}));
vi.mock("../chat/components/collapsible-slot", () => ({
  CollapsibleSlot: ({ visible, children }: { visible: boolean; children: React.ReactNode }) =>
    visible ? <div data-testid="slot">{children}</div> : null,
}));
// The owner's to-do bar (M-700) renders beside the pending bar; it has its own tests.
vi.mock("./owner-todo-bar", () => ({ OwnerTodoBar: () => null }));
vi.mock("./router-chat-marker", () => ({
  useRouterChatSummary: (chatId: string) =>
    state.superAgent ? { chat_session_id: chatId, scopes: [], paused_reasons: [] } : null,
}));
vi.mock("sonner", () => ({ toast: { info: state.info, error: state.error, success: vi.fn() } }));
vi.mock("@multica/core/router", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@multica/core/router")>();
  return {
    ROUTER_CHAT_FLAG: "router_chat",
    routerPendingSecondsLeft: actual.routerPendingSecondsLeft,
    useRouterChatPending: (_ws: string, chatId: string) => {
      state.reads.push(chatId);
      return { data: state.pending };
    },
    useSendRouterChatPending: () => ({ mutateAsync: state.send, isPending: state.sending }),
  };
});

const NOW = Date.parse("2026-12-08T08:00:00Z");

function event(over: Partial<RouterChatPendingEvent> = {}): RouterChatPendingEvent {
  return {
    id: "e1",
    subscription_id: "s1",
    kind: "status_changed",
    issue_id: "issue-644",
    issue_identifier: "M-644",
    issue_title: "Sync upstream",
    actor_type: "agent",
    actor_id: "a1",
    actor_name: "Dev",
    from_status: "in_progress",
    to_status: "in_review",
    to_assignee_type: "",
    to_assignee_id: "",
    to_assignee_name: "",
    occurred_at: new Date(NOW - 5_000).toISOString(),
    ...over,
  };
}

function pending(over: Partial<RouterChatPending> = {}): RouterChatPending {
  return {
    chat_session_id: "chat-1",
    count: 3,
    events: [
      event(),
      event({ id: "e2", kind: "assignee_changed", to_assignee_type: "agent", to_assignee_id: "a2", to_assignee_name: "Review" }),
      event({ id: "e3", kind: "comment_created", actor_type: "member", actor_name: "Owner" }),
    ],
    due_at: new Date(NOW + 10_000).toISOString(),
    estimated_at: new Date(NOW + 25_000).toISOString(),
    blocked: false,
    dispatch_interval_seconds: 15,
    ...over,
  };
}

function summaryText(n: number, when: string): string {
  return `${en.pending.summary.replace("{{n}}", String(n))} · ${when}`;
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date", "setInterval", "clearInterval"] });
  vi.setSystemTime(NOW);
  state.flag = true;
  state.superAgent = true;
  state.pending = pending();
  state.reads = [];
  state.send.mockReset();
  state.sending = false;
  state.info.mockReset();
  state.error.mockReset();
});

afterEach(() => {
  vi.useRealTimers();
});

describe("Super Agent chat pending bar", () => {
  it("renders nothing and reads nothing while router_chat is off", () => {
    state.flag = false;
    const { container } = renderWithI18n(<RouterChatPendingBar sessionId="chat-1" />);
    expect(container).toBeEmptyDOMElement();
    expect(state.reads).toEqual([]);
  });

  it("renders nothing in a chat that is not a Super Agent chat", () => {
    state.superAgent = false;
    const { container } = renderWithI18n(<RouterChatPendingBar sessionId="chat-1" />);
    expect(container).toBeEmptyDOMElement();
    expect(state.reads).toEqual([]);
  });

  it("renders nothing while nothing is pending", () => {
    state.pending = pending({ count: 0, events: [], due_at: null, estimated_at: null });
    const { container } = renderWithI18n(<RouterChatPendingBar sessionId="chat-1" />);
    expect(container).toBeEmptyDOMElement();
    expect(state.reads).toContain("chat-1");
  });

  it("says how many events wait and counts down to the estimated send", () => {
    renderWithI18n(<RouterChatPendingBar sessionId="chat-1" />);
    const eta = (s: number) => en.pending.eta.replace("{{seconds}}", String(s));
    expect(screen.getByText(en.pending.summary.replace("{{n}}", "3"))).toBeInTheDocument();
    expect(screen.getByText(eta(25))).toBeInTheDocument();
    act(() => {
      vi.advanceTimersByTime(5_000);
    });
    expect(screen.getByText(eta(20))).toBeInTheDocument();
    act(() => {
      vi.advanceTimersByTime(30_000);
    });
    expect(screen.getByText(en.pending.soon)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: en.pending.toggle })).toHaveTextContent(summaryText(3, en.pending.soon));
  });

  it("says the batch waits for the previous turn while blocked", () => {
    state.pending = pending({ blocked: true });
    renderWithI18n(<RouterChatPendingBar sessionId="chat-1" />);
    expect(screen.getByText(en.pending.blocked)).toBeInTheDocument();
  });

  it("lists each event's issue, who and what on expanding", () => {
    state.pending = pending({ count: 5 });
    renderWithI18n(<RouterChatPendingBar sessionId="chat-1" />);
    fireEvent.click(screen.getByRole("button", { name: en.pending.toggle }));
    const links = screen.getAllByRole("link", { name: "M-644" });
    expect(links[0]).toHaveAttribute("href", "/acme/issues/M-644");
    expect(screen.getByText(`· Dev · ${en.pending.action.status_changed.replace("{{status}}", "In Review")}`)).toBeInTheDocument();
    expect(screen.getByText(`· Dev · ${en.pending.action.assignee_changed.replace("{{name}}", "Review")}`)).toBeInTheDocument();
    expect(screen.getByText(`· Owner · ${en.pending.action.comment_created}`)).toBeInTheDocument();
    expect(screen.getByText(en.pending.more.replace("{{n}}", "2"))).toBeInTheDocument();
  });

  it("sends now and says so when the previous batch still holds it back", async () => {
    state.send.mockResolvedValue({ dispatched: 0, pending: pending({ blocked: true }) });
    renderWithI18n(<RouterChatPendingBar sessionId="chat-1" />);
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: en.pending.send_now }));
    });
    expect(state.send).toHaveBeenCalledTimes(1);
    expect(state.info).toHaveBeenCalledWith(en.pending.toast_blocked);
  });

  it("sends now quietly when the batch went out", async () => {
    state.send.mockResolvedValue({ dispatched: 1, pending: pending({ count: 0, events: [], due_at: null, estimated_at: null }) });
    renderWithI18n(<RouterChatPendingBar sessionId="chat-1" />);
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: en.pending.send_now }));
    });
    expect(state.send).toHaveBeenCalledTimes(1);
    expect(state.info).not.toHaveBeenCalled();
    expect(state.error).not.toHaveBeenCalled();
  });

  it("disables the button while sending", () => {
    state.sending = true;
    renderWithI18n(<RouterChatPendingBar sessionId="chat-1" />);
    expect(screen.getByRole("button", { name: en.pending.sending })).toBeDisabled();
  });
});
