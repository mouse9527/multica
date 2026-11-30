// Added by the mouse9527/multica fork: a Super Agent chat's working panel (M-356).
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, screen } from "@testing-library/react";
import type { RouterChatSummary, RouterWorkingIssue } from "@multica/core/router";
import { renderWithI18n } from "../test/i18n";
import en from "../locales/en/router.json";
import { formatRunElapsed, RouterChatWorkingButton, workingAgents } from "./router-chat-working";

const state = vi.hoisted(() => ({
  flag: true,
  issues: [] as RouterWorkingIssue[],
  isLoading: false,
  calls: [] as { chatId: string; projectIds: readonly string[] }[],
}));

vi.mock("@multica/core/hooks", () => ({ useWorkspaceId: () => "ws-1" }));
vi.mock("@multica/core/config", () => ({
  useFeatureEnabled: (key: string) => key === "router_chat_working" && state.flag,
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
vi.mock("../agents/components/agent-avatar-stack", () => ({
  AgentAvatarStack: ({ agentIds }: { agentIds: string[] }) => <span data-testid="agent-stack">{agentIds.join(",")}</span>,
}));
vi.mock("../common/actor-avatar", () => ({
  ActorAvatar: ({ actorId, name }: { actorId: string; name?: string }) => (
    <span data-testid="agent-avatar" data-agent={actorId} aria-label={name} />
  ),
}));
vi.mock("../issues/components/status-icon", () => ({ StatusIcon: () => null }));
vi.mock("../issues/utils/status-label", () => ({
  useStatusLabel: () => (key: string) => (key === "in_progress" ? "In Progress" : key),
}));
vi.mock("@multica/core/issue-statuses/hooks", () => ({
  useIssueStatuses: () => ({ categoryOf: (key: string) => key, iconOf: () => null, colorOf: () => null }),
}));
vi.mock("@multica/core/router", () => ({
  ROUTER_CHAT_WORKING_FLAG: "router_chat_working",
  useRouterChatWorking: (_ws: string, chatId: string, opts: { projectIds: readonly string[] }) => {
    state.calls.push({ chatId, projectIds: opts.projectIds });
    return { issues: state.issues, isLoading: state.isLoading };
  },
}));

const NOW = Date.parse("2026-11-30T08:00:00Z");

const summary: RouterChatSummary = {
  chat_session_id: "chat-1",
  paused_reasons: [],
  scopes: [
    { subscription_id: "s1", scope_type: "project", scope_id: "proj-1", name: "multica", identifier: "", visible: true, paused_reason: null },
    { subscription_id: "s2", scope_type: "issue_tree", scope_id: "root-1", name: "Root", identifier: "M-1", visible: true, paused_reason: null },
  ],
};

function issue(over: Partial<RouterWorkingIssue> = {}): RouterWorkingIssue {
  return {
    issue_id: "issue-7",
    identifier: "M-7",
    title: "Ship the panel",
    status: "in_progress",
    runs: [
      { task_id: "t1", agent_id: "a1", agent_name: "Builder", status: "running", started_at: new Date(NOW - 65_000).toISOString() },
      { task_id: "t2", agent_id: "a2", agent_name: "Reviewer", status: "dispatched", started_at: new Date(NOW - 3_725_000).toISOString() },
    ],
    ...over,
  };
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date", "setInterval", "clearInterval"] });
  vi.setSystemTime(NOW);
  state.flag = true;
  state.issues = [];
  state.isLoading = false;
  state.calls = [];
});

afterEach(() => {
  vi.useRealTimers();
});

describe("formatRunElapsed", () => {
  it("reads seconds, minutes and hours", () => {
    expect(formatRunElapsed(45_000)).toBe("45s");
    expect(formatRunElapsed(65_000)).toBe("1m 5s");
    expect(formatRunElapsed(120_000)).toBe("2m");
    expect(formatRunElapsed(3_725_000)).toBe("1h 2m");
    expect(formatRunElapsed(-5_000)).toBe("0s");
  });
});

describe("Super Agent working panel", () => {
  it("renders nothing while the flag is off", () => {
    state.flag = false;
    const { container } = renderWithI18n(<RouterChatWorkingButton summary={summary} />);
    expect(container).toBeEmptyDOMElement();
    expect(state.calls).toEqual([]);
  });

  it("follows the chat's project scopes", () => {
    renderWithI18n(<RouterChatWorkingButton summary={summary} />);
    expect(state.calls.at(-1)).toEqual({ chatId: "chat-1", projectIds: ["proj-1"] });
  });

  it("says no agent is at work when the list is empty", () => {
    renderWithI18n(<RouterChatWorkingButton summary={summary} />);
    const trigger = screen.getByRole("button", { name: en.working.button_none });
    expect(trigger).toHaveAttribute("data-router-working", "0");
    fireEvent.click(trigger);
    expect(screen.getByText(en.working.empty)).toBeInTheDocument();
  });

  it("names the agents at work on the entry, not only the count", () => {
    state.issues = [
      issue(),
      issue({
        issue_id: "issue-8",
        identifier: "M-8",
        title: "Review it",
        runs: [{ task_id: "t3", agent_id: "a2", agent_name: "Reviewer", status: "running", started_at: new Date(NOW - 5_000).toISOString() }],
      }),
    ];
    renderWithI18n(<RouterChatWorkingButton summary={summary} />);
    const label = en.working.button.replace("{{agents}}", "Builder, Reviewer").replace("{{n}}", "2");
    const trigger = screen.getByRole("button", { name: label });
    expect(trigger).toHaveAttribute("title", label);
    expect(trigger).toHaveAttribute("data-router-working", "2");
    // One head per agent, however many issues it is on.
    expect(screen.getByTestId("agent-stack")).toHaveTextContent("a1,a2");
  });

  it("lists each issue with its column and every agent on it, with a locally counted elapsed time", () => {
    state.issues = [issue()];
    renderWithI18n(<RouterChatWorkingButton summary={summary} />);
    fireEvent.click(screen.getByRole("button", { name: /Builder, Reviewer/ }));

    const link = screen.getByRole("link");
    expect(link).toHaveAttribute("href", "/acme/issues/M-7");
    expect(link).toHaveTextContent("M-7");
    expect(link).toHaveTextContent("Ship the panel");
    expect(link).toHaveTextContent("In Progress");

    const runs = link.querySelectorAll("[data-run-agent]");
    expect(Array.from(runs).map((r) => r.getAttribute("data-run-agent"))).toEqual(["a1", "a2"]);
    expect(runs[0]).toHaveTextContent("Builder");
    expect(runs[0]).toHaveTextContent("1m 5s");
    expect(runs[0]).toHaveAttribute("data-run-status", "running");
    expect(runs[1]).toHaveTextContent("Reviewer");
    expect(runs[1]).toHaveTextContent("1h 2m");
    expect(runs[1]).toHaveAttribute("data-run-status", "dispatched");
    expect(screen.getAllByTestId("agent-avatar").map((a) => a.getAttribute("data-agent"))).toEqual(["a1", "a2"]);
    expect(screen.getByLabelText("Builder")).toBeInTheDocument();

    // The clock moves on without any request.
    act(() => {
      vi.advanceTimersByTime(10_000);
    });
    expect(runs[0]).toHaveTextContent("1m 15s");
  });

  it("follows runs starting and ending on the entry and in the open panel", () => {
    state.issues = [issue({ runs: [issue().runs[0]!] })];
    const view = renderWithI18n(<RouterChatWorkingButton summary={summary} />);
    fireEvent.click(screen.getByRole("button", { name: /Builder/ }));
    expect(screen.getByTestId("agent-stack")).toHaveTextContent("a1");

    // A second agent starts on the issue.
    state.issues = [issue()];
    view.rerender(<RouterChatWorkingButton summary={summary} />);
    expect(screen.getByTestId("agent-stack")).toHaveTextContent("a1,a2");
    expect(screen.getAllByTestId("agent-avatar").map((a) => a.getAttribute("data-agent"))).toEqual(["a1", "a2"]);

    // The first one finishes.
    state.issues = [issue({ runs: [issue().runs[1]!] })];
    view.rerender(<RouterChatWorkingButton summary={summary} />);
    expect(screen.getByTestId("agent-stack")).toHaveTextContent(/^a2$/);
    expect(screen.getAllByTestId("agent-avatar").map((a) => a.getAttribute("data-agent"))).toEqual(["a2"]);

    // The last one finishes.
    state.issues = [];
    view.rerender(<RouterChatWorkingButton summary={summary} />);
    expect(screen.queryByTestId("agent-stack")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: en.working.button_none })).toBeInTheDocument();
  });

  it("names an agent missing from the reply as unknown", () => {
    state.issues = [issue({ runs: [{ ...issue().runs[0]!, agent_name: "" }] })];
    renderWithI18n(<RouterChatWorkingButton summary={summary} />);
    const label = en.working.button.replace("{{agents}}", en.scopes.unknown).replace("{{n}}", "1");
    fireEvent.click(screen.getByRole("button", { name: label }));
    expect(screen.getByRole("link").querySelector("[data-run-agent]")).toHaveTextContent(en.scopes.unknown);
  });
});

describe("workingAgents", () => {
  it("lists each agent once, in list order", () => {
    const list = [
      issue(),
      issue({ issue_id: "issue-8", runs: [{ ...issue().runs[1]!, task_id: "t3" }, { ...issue().runs[0]!, task_id: "t4", agent_id: "a3", agent_name: "Fixer" }] }),
    ];
    expect(workingAgents(list)).toEqual([
      { id: "a1", name: "Builder" },
      { id: "a2", name: "Reviewer" },
      { id: "a3", name: "Fixer" },
    ]);
    expect(workingAgents([])).toEqual([]);
  });
});
