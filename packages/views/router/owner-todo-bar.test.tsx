// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700), approval cards, numbered cards and recorded choices (M-714), the compact bar that opens on open cards (M-732).
import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, screen, within } from "@testing-library/react";
import { ApiError } from "@multica/core/api";
import type { OwnerTodo, OwnerTodoBook, OwnerTodoDecision } from "@multica/core/router";
import { renderWithI18n } from "../test/i18n";
import en from "../locales/en/router.json";
import { OwnerTodoBar } from "./owner-todo-bar";

type DecideInput = { todoId: string; optionKey: string; revision: number };

const state = vi.hoisted(() => ({
  flag: true,
  book: undefined as OwnerTodoBook | undefined,
  reads: [] as string[],
  decide: vi.fn<(input: DecideInput) => Promise<OwnerTodoDecision>>(),
  deciding: false,
  info: vi.fn(),
  warning: vi.fn(),
  error: vi.fn(),
}));

vi.mock("@multica/core/hooks", () => ({ useWorkspaceId: () => "ws-1" }));
vi.mock("@multica/core/config", () => ({
  useFeatureEnabled: (key: string) => key === "owner_todo_v1" && state.flag,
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
vi.mock("../chat/components/collapsible-slot", () => ({
  CollapsibleSlot: ({ visible, children }: { visible: boolean; children: React.ReactNode }) =>
    visible ? <div data-testid="slot">{children}</div> : null,
}));
vi.mock("sonner", () => ({ toast: { info: state.info, warning: state.warning, error: state.error, success: vi.fn() } }));
vi.mock("@multica/core/router", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@multica/core/router")>();
  return {
    OWNER_TODO_FLAG: "owner_todo_v1",
    splitOwnerTodos: actual.splitOwnerTodos,
    useOwnerTodoBook: (_ws: string, chatId: string) => {
      state.reads.push(chatId);
      return { data: state.book };
    },
    useDecideOwnerTodo: () => ({ mutateAsync: state.decide, isPending: state.deciding }),
  };
});

function todo(over: Partial<OwnerTodo> = {}): OwnerTodo {
  return {
    id: "t1",
    chat_session_id: "chat-1",
    title: "Merge the release PR?",
    why: "The release waits on it",
    options: [
      { key: "A", label: "Merge now", consequence: "Ships today" },
      { key: "B", label: "Wait", consequence: "Ships next week" },
    ],
    recommendation: "A: the checks are green",
    not_covered: "Deploying",
    scope: "HEAD abc123",
    issue_id: "issue-700",
    issue_identifier: "M-700",
    number: 1,
    kind: "decision",
    head: null,
    revision: 3,
    status: "open",
    chosen_key: null,
    decided_at: null,
    decided_via: null,
    owner_words: null,
    acked_at: null,
    withdrawn_reason: null,
    created_at: "",
    updated_at: "",
    ...over,
  };
}

const n = (text: string, value: number) => text.replace("{{n}}", String(value));

beforeEach(() => {
  state.flag = true;
  state.book = {
    enabled: true,
    book_rules: true,
    chat_active: true,
    todos: [
      todo(),
      todo({ id: "t2", title: "Rename the flag?", status: "decided", chosen_key: "B", issue_id: null, issue_identifier: null }),
      todo({ id: "t3", title: "Old question", status: "acked", chosen_key: "A", issue_id: null, issue_identifier: null }),
    ],
  };
  state.reads = [];
  state.decide.mockReset();
  state.deciding = false;
  state.info.mockReset();
  state.warning.mockReset();
  state.error.mockReset();
});

/** Opens or folds the bar by hand. */
function toggleBar() {
  fireEvent.click(screen.getByRole("button", { name: en.owner_todo.toggle }));
}

/** The one line of the decided card waiting for the agent. */
function decidedRow() {
  const row = document.querySelector('[data-owner-todo-status="decided"]');
  if (!row) throw new Error("no decided row");
  return row as HTMLElement;
}

/** Opens one card's details: why, consequences, recommendation, what it does not cover, scope, HEAD. */
function openDetails(title: string) {
  fireEvent.click(screen.getByRole("button", { name: en.owner_todo.details.replace("{{title}}", title) }));
}

describe("owner to-do bar", () => {
  it("renders nothing and reads nothing while owner_todo_v1 is off", () => {
    state.flag = false;
    const { container } = renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(container).toBeEmptyDOMElement();
    expect(state.reads).toEqual([]);
  });

  it("renders nothing for a chat without the book", () => {
    state.book = { enabled: false, book_rules: false, chat_active: true, todos: [] };
    const { container } = renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(container).toBeEmptyDOMElement();
    expect(state.reads).toContain("chat-1");
  });

  // Replies no longer end with a list of open items, so the bar is where the
  // owner sees that nothing waits on them.
  it("shows the bar with nothing open or waiting, and says so when opened", () => {
    state.book = { enabled: true, book_rules: true, chat_active: true, todos: [todo({ status: "acked", chosen_key: "A" })] };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(screen.getByRole("button", { name: en.owner_todo.toggle })).toHaveTextContent(n(en.owner_todo.summary, 0));
    // Nothing open: folded to its one line.
    expect(screen.queryByText(en.owner_todo.none)).not.toBeInTheDocument();
    toggleBar();
    expect(screen.getByText(en.owner_todo.none)).toBeInTheDocument();
  });

  // The number is the card's own, as `multica todo list` shows it, not its
  // place in the bar: cards closed before it keep theirs.
  it("numbers each open card with its own number", () => {
    state.book = {
      enabled: true,
      book_rules: true,
      chat_active: true,
      todos: [
        todo({ number: 4 }),
        todo({ id: "t4", title: "Deploy M-700?", number: 7 }),
        todo({ id: "t2", status: "decided", chosen_key: "B", number: 2 }),
      ],
    };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(within(screen.getByRole("region", { name: "Merge the release PR?" })).getByText("4.")).toBeInTheDocument();
    expect(within(screen.getByRole("region", { name: "Deploy M-700?" })).getByText("7.")).toBeInTheDocument();
    expect(screen.queryByText("1.")).not.toBeInTheDocument();
  });

  // A pilot chat with owner_todo_all off keeps the bar of the pilot.
  it("keeps the pilot's bar off the book's rules: hidden while empty, no numbers", () => {
    state.book = { enabled: true, book_rules: false, chat_active: true, todos: [todo({ status: "acked", chosen_key: "A" })] };
    const { container, unmount } = renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(container).toBeEmptyDOMElement();
    unmount();
    state.book = { enabled: true, book_rules: false, chat_active: true, todos: [todo({ number: 4 })] };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(within(screen.getByRole("region", { name: "Merge the release PR?" })).queryByText("4.")).not.toBeInTheDocument();
  });

  it("labels an approval card, shows its HEAD in the details and repeats it in the confirmation", () => {
    state.book = {
      enabled: true,
      book_rules: true,
      chat_active: true,
      todos: [todo({ kind: "merge", head: "0123456789abcdef" })],
    };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    const card = screen.getByRole("region", { name: "Merge the release PR?" });
    expect(within(card).getByText(en.owner_todo.kind_merge)).toBeInTheDocument();
    expect(within(card).queryByText("0123456789abcdef")).not.toBeInTheDocument();
    openDetails("Merge the release PR?");
    expect(within(card).getByText("0123456789abcdef")).toBeInTheDocument();
    fireEvent.click(within(card).getByRole("button", { name: /A: Merge now/ }));
    expect(within(screen.getByRole("group")).getByText("0123456789abcdef")).toBeInTheDocument();
  });

  it("marks a choice the agent recorded from the owner's words", () => {
    state.book = {
      enabled: true,
      book_rules: true,
      chat_active: true,
      todos: [todo({ status: "decided", chosen_key: "B", decided_via: "agent", owner_words: "选 B" })],
    };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    toggleBar();
    expect(decidedRow()).toHaveTextContent(en.owner_todo.recorded.replace("{{words}}", "选 B"));
  });

  it("counts open items and decisions waiting for the agent", () => {
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(screen.getByRole("button", { name: en.owner_todo.toggle })).toHaveTextContent(
      `${n(en.owner_todo.summary, 1)} · ${n(en.owner_todo.decided_summary, 1)}`,
    );
  });

  it("shows each open card as its number, title and options, the rest on opening the card", () => {
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    const card = screen.getByRole("region", { name: "Merge the release PR?" });
    expect(within(card).getByText("1.")).toBeInTheDocument();
    expect(within(card).getByRole("button", { name: "A: Merge now" })).toBeInTheDocument();
    expect(within(card).getByRole("button", { name: "B: Wait" })).toBeInTheDocument();
    for (const hidden of ["The release waits on it", "Ships today", "A: the checks are green", "Deploying", "HEAD abc123"]) {
      expect(within(card).queryByText(hidden)).not.toBeInTheDocument();
    }
    expect(within(card).queryByRole("link", { name: "M-700" })).not.toBeInTheDocument();
    openDetails("Merge the release PR?");
    expect(within(card).getByRole("link", { name: "M-700" })).toHaveAttribute("href", "/acme/issues/M-700");
    expect(within(card).getByText("The release waits on it")).toBeInTheDocument();
    expect(within(card).getByText("Ships today")).toBeInTheDocument();
    expect(within(card).getByText("Ships next week")).toBeInTheDocument();
    expect(within(card).getByText("A: the checks are green")).toBeInTheDocument();
    expect(within(card).getByText("Deploying")).toBeInTheDocument();
    expect(within(card).getByText("HEAD abc123")).toBeInTheDocument();
    openDetails("Merge the release PR?");
    expect(within(card).queryByText("The release waits on it")).not.toBeInTheDocument();
  });

  it("folds a decided card into one line: its number, the option chosen and whom it waits on", () => {
    state.book = {
      ...state.book!,
      todos: [todo(), todo({ id: "t2", number: 3, title: "Rename the flag?", status: "decided", chosen_key: "B" })],
    };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" agentName="Mika" />);
    expect(decidedRow()).toHaveTextContent(
      `No. 3 · ${en.owner_todo.decided_state.replace("{{key}}", "B").replace("{{agent}}", "Mika")} · Rename the flag?`,
    );
    expect(screen.queryByRole("region", { name: "Rename the flag?" })).not.toBeInTheDocument();
  });

  it("names the agent generically when the chat's agent is unknown, and the title off the book's rules", () => {
    state.book = {
      ...state.book!,
      book_rules: false,
      todos: [todo({ id: "t2", number: 3, title: "Rename the flag?", status: "decided", chosen_key: "B" })],
    };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    toggleBar();
    expect(decidedRow()).toHaveTextContent(
      `Rename the flag? · ${en.owner_todo.decided_state.replace("{{key}}", "B").replace("{{agent}}", en.owner_todo.the_agent)}`,
    );
  });

  it("opens by default while a card is open, keeps a fold by hand, and opens again on a new card", () => {
    const { rerender } = renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(screen.getByRole("region", { name: "Merge the release PR?" })).toBeInTheDocument();
    toggleBar();
    expect(screen.queryByRole("region", { name: "Merge the release PR?" })).not.toBeInTheDocument();
    state.book = { ...state.book!, todos: [...state.book!.todos] };
    rerender(<OwnerTodoBar sessionId="chat-1" />);
    expect(screen.queryByRole("region", { name: "Merge the release PR?" })).not.toBeInTheDocument();
    state.book = { ...state.book!, todos: [...state.book!.todos, todo({ id: "t9", number: 9, title: "Deploy M-700?" })] };
    rerender(<OwnerTodoBar sessionId="chat-1" />);
    expect(screen.getByRole("region", { name: "Deploy M-700?" })).toBeInTheDocument();
  });

  it("keeps acknowledged items behind the history toggle", () => {
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    // Acknowledged items stay behind the history toggle.
    expect(screen.queryByText(/Old question/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: n(en.owner_todo.history, 1) }));
    expect(screen.getByText(/Old question → A: Merge now/)).toHaveTextContent(en.owner_todo.acked);
  });

  it("asks for a confirmation before deciding, and sends the revision it showed", async () => {
    state.decide.mockResolvedValue({ todo: todo({ status: "decided", chosen_key: "B" }), wake: "sent" });
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    fireEvent.click(screen.getByRole("button", { name: /B: Wait/ }));
    expect(state.decide).not.toHaveBeenCalled();
    const confirm = screen.getByRole("group");
    expect(within(confirm).getByText(en.owner_todo.confirm_title.replace("{{key}}", "B").replace("{{label}}", "Wait"))).toBeInTheDocument();
    expect(within(confirm).getByText("HEAD abc123")).toBeInTheDocument();
    expect(within(confirm).getByText("Deploying")).toBeInTheDocument();
    await act(async () => {
      fireEvent.click(within(confirm).getByRole("button", { name: en.owner_todo.confirm }));
    });
    expect(state.decide).toHaveBeenCalledWith({ todoId: "t1", optionKey: "B", revision: 3 });
    expect(state.error).not.toHaveBeenCalled();
    expect(state.info).not.toHaveBeenCalled();
  });

  it("goes back to the options on cancel", () => {
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    fireEvent.click(screen.getByRole("button", { name: /A: Merge now/ }));
    fireEvent.click(screen.getByRole("button", { name: en.owner_todo.cancel }));
    expect(screen.queryByRole("group")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: /A: Merge now/ })).toBeInTheDocument();
    expect(state.decide).not.toHaveBeenCalled();
  });

  it("says the card changed when the choice is refused", async () => {
    state.decide.mockRejectedValue(new ApiError("the to-do changed since you read it; read it again", 409, "Conflict"));
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    fireEvent.click(screen.getByRole("button", { name: /A: Merge now/ }));
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: en.owner_todo.confirm }));
    });
    expect(state.error).toHaveBeenCalledWith(en.owner_todo.toast_stale);
    expect(screen.queryByRole("group")).not.toBeInTheDocument();
  });

  it("says the agent reads the choice later when its message could not start a turn", async () => {
    state.decide.mockResolvedValue({ todo: todo({ status: "decided", chosen_key: "A" }), wake: "failed" });
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    fireEvent.click(screen.getByRole("button", { name: /A: Merge now/ }));
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: en.owner_todo.confirm }));
    });
    expect(state.info).toHaveBeenCalledWith(en.owner_todo.toast_wake_failed);
  });

  it("warns that no turn will read the choice when the agent could not be woken at all", async () => {
    state.decide.mockResolvedValue({ todo: todo({ status: "decided", chosen_key: "A" }), wake: "skipped" });
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    fireEvent.click(screen.getByRole("button", { name: /A: Merge now/ }));
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: en.owner_todo.confirm }));
    });
    expect(state.warning).toHaveBeenCalledWith(en.owner_todo.toast_wake_skipped);
    expect(state.info).not.toHaveBeenCalled();
  });

  it("shows an archived chat's open cards without any choice to press", () => {
    state.book = { ...state.book!, chat_active: false };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(screen.getByRole("note")).toHaveTextContent(en.owner_todo.archived);
    const card = screen.getByRole("region", { name: "Merge the release PR?" });
    expect(within(card).getByText("A: Merge now")).toBeInTheDocument();
    expect(within(card).queryByRole("button", { name: /Merge now/ })).not.toBeInTheDocument();
    openDetails("Merge the release PR?");
    expect(within(card).getByText("Ships today")).toBeInTheDocument();
    expect(decidedRow()).toHaveTextContent("Rename the flag?");
  });

  it("drops a pending confirmation when the chat is archived meanwhile", () => {
    const { rerender } = renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    fireEvent.click(screen.getByRole("button", { name: /A: Merge now/ }));
    expect(screen.getByRole("button", { name: en.owner_todo.confirm })).toBeInTheDocument();
    state.book = { ...state.book!, chat_active: false };
    rerender(<OwnerTodoBar sessionId="chat-1" />);
    expect(screen.queryByRole("button", { name: en.owner_todo.confirm })).not.toBeInTheDocument();
    expect(screen.queryByRole("group")).not.toBeInTheDocument();
    expect(state.decide).not.toHaveBeenCalled();
  });
});

