// Added by the mouse9527/multica fork: a Super Agent chat's working panel (M-356).
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, screen } from "@testing-library/react";
import type { RouterChatSummary, RouterWorkingIssue } from "@multica/core/router";
import { renderWithI18n } from "../test/i18n";
import en from "../locales/en/router.json";
import { formatRunElapsed, RouterChatWorkingButton } from "./router-chat-working";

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

  it("lists each issue with its column, agents and a locally counted elapsed time", () => {
    state.issues = [issue()];
    renderWithI18n(<RouterChatWorkingButton summary={summary} />);
    const trigger = screen.getByRole("button", { name: en.working.button.replace("{{n}}", "1") });
    fireEvent.click(trigger);

    const link = screen.getByRole("link");
    expect(link).toHaveAttribute("href", "/acme/issues/M-7");
    expect(link).toHaveTextContent("M-7");
    expect(link).toHaveTextContent("Ship the panel");
    expect(link).toHaveTextContent("In Progress");
    expect(screen.getByText("Builder · 1m 5s")).toBeInTheDocument();
    expect(screen.getByText("Reviewer · 1h 2m")).toBeInTheDocument();

    // The clock moves on without any request.
    act(() => {
      vi.advanceTimersByTime(10_000);
    });
    expect(screen.getByText("Builder · 1m 15s")).toBeInTheDocument();
  });
});
