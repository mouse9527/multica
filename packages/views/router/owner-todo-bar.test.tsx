// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700), approval cards, numbered cards and recorded choices (M-714), the compact bar that opens on open cards (M-732), whole and row cards decided with one press and undone in place, the bar gone with nothing to decide (M-741), open cards numbered by their place (M-746), issue keys that open their issue (M-764), shown as the chat shows them (M-772), the owner's own words with a choice (M-795), the first card always whole in a Super Agent chat on the web (M-1093).
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, screen, within } from "@testing-library/react";
import { ApiError } from "@multica/core/api";
import type { OwnerTodo, OwnerTodoBook, OwnerTodoDecision } from "@multica/core/router";
import { renderWithI18n } from "../test/i18n";
import en from "../locales/en/router.json";
import { OwnerTodoBar } from "./owner-todo-bar";
import { DockFullProvider } from "./router-chat-dock-snap";

type DecideInput = { todoId: string; optionKey: string; revision: number; note?: string };

const state = vi.hoisted(() => ({
  flag: true,
  superAgent: true,
  book: undefined as OwnerTodoBook | undefined,
  reads: [] as string[],
  decide: vi.fn<(input: DecideInput) => Promise<OwnerTodoDecision>>(),
  deciding: false,
  undo: vi.fn<(input: { todoId: string; decidedAt: string }) => Promise<OwnerTodo>>(),
  info: vi.fn(),
  warning: vi.fn(),
  error: vi.fn(),
  issues: {} as Record<string, { id: string; identifier: string; slug: string }>,
  chips: {} as Record<string, string>,
  pushed: [] as string[],
}));

vi.mock("@multica/core/hooks", () => ({ useWorkspaceId: () => "ws-1" }));
vi.mock("@multica/core/config", () => ({
  useFeatureEnabled: (key: string) => key === "owner_todo_v1" && state.flag,
}));
vi.mock("@multica/core/paths", () => ({
  issueRouteRef: (issue: { id: string; identifier: string | null }) => issue.identifier || issue.id,
  useWorkspacePaths: () => ({ issueDetail: (ref: string) => `/acme/issues/${ref}` }),
  paths: { workspace: (slug: string) => ({ issueDetail: (ref: string) => `/${slug}/issues/${ref}` }) },
  useWorkspaceSlug: () => "acme",
}));
// Navigates in place, as AppLink does on a plain press: after the caller's onClick.
vi.mock("../navigation", () => ({
  AppLink: ({
    children,
    href,
    onClick,
    newTabTitle: _newTabTitle,
    ...rest
  }: React.AnchorHTMLAttributes<HTMLAnchorElement> & { href: string; newTabTitle?: string }) => (
    <a
      {...rest}
      href={href}
      onClick={(e) => {
        onClick?.(e);
        e.preventDefault();
        state.pushed.push(href);
      }}
    >
      {children}
    </a>
  ),
}));
// The chat's issue mention (IssueMentionCard, its hover card and link) is real;
// only the chip's look and its issue read are stubbed: the chip shows the key,
// and the issue it reads (id → key) gives the link its key-shaped address.
vi.mock("../issues/components/issue-chip", () => ({
  useChipIssue: (issueId: string) => (state.chips[issueId] ? { id: issueId, identifier: state.chips[issueId] } : undefined),
  IssueChip: ({ issueId, fallbackLabel }: { issueId: string; fallbackLabel?: string }) => (
    <span data-testid="issue-chip" data-issue-id={issueId}>
      {fallbackLabel}
    </span>
  ),
}));
vi.mock("../chat/components/collapsible-slot", () => ({
  CollapsibleSlot: ({ visible, children }: { visible: boolean; children: React.ReactNode }) =>
    visible ? <div data-testid="slot">{children}</div> : null,
}));
vi.mock("./router-chat-marker", () => ({
  useRouterChatSummary: (chatId: string) =>
    state.superAgent ? { chat_session_id: chatId, scopes: [], paused_reasons: [] } : null,
}));
vi.mock("sonner", () => ({ toast: { info: state.info, warning: state.warning, error: state.error, success: vi.fn() } }));
vi.mock("@multica/core/router", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@multica/core/router")>();
  return {
    OWNER_TODO_FLAG: "owner_todo_v1",
    OWNER_TODO_OTHER_KEY: actual.OWNER_TODO_OTHER_KEY,
    OWNER_TODO_NOTE_MAX: actual.OWNER_TODO_NOTE_MAX,
    splitOwnerTodos: actual.splitOwnerTodos,
    ownerTodoNumbers: actual.ownerTodoNumbers,
    compareOwnerTodosByWriting: actual.compareOwnerTodosByWriting,
    ownerTodoUndoDeadline: actual.ownerTodoUndoDeadline,
    recommendedOptionKey: actual.recommendedOptionKey,
    useOwnerTodoBook: (_ws: string, chatId: string) => {
      state.reads.push(chatId);
      return { data: state.book };
    },
    useDecideOwnerTodo: () => ({ mutateAsync: state.decide, isPending: state.deciding }),
    useUndoOwnerTodo: () => ({ mutateAsync: state.undo, isPending: false }),
    useOwnerTodoIssueRef: (key: string) => state.issues[key] ?? null,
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
    owner_note: null,
    acked_at: null,
    withdrawn_reason: null,
    created_at: "",
    updated_at: "",
    undo_left_ms: 0,
    undo_until: 0,
    ...over,
  };
}

const DECIDED_AT = "2026-12-10T06:50:43.123456Z";

/**
 * A card the owner chose B on, with ms left to undo it when it arrived, just
 * now unless over sets its own deadline (undo_until).
 */
function justDecided(ms: number, over: Partial<OwnerTodo> = {}): OwnerTodo {
  return todo({
    status: "decided",
    chosen_key: "B",
    decided_via: "owner",
    decided_at: DECIDED_AT,
    undo_left_ms: ms,
    undo_until: Date.now() + ms,
    ...over,
  });
}

const n = (text: string, value: number) => text.replace("{{n}}", String(value));
const undoLabel = (s: number) => en.owner_todo.undo.replace("{{s}}", String(s));

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

beforeEach(() => {
  state.flag = true;
  state.superAgent = true;
  state.book = {
    enabled: true,
    book_rules: true,
    place_numbers: true,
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
  state.undo.mockReset();
  state.info.mockReset();
  state.warning.mockReset();
  state.error.mockReset();
  state.issues = {};
  state.chips = { "issue-700": "M-700" };
  state.pushed = [];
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

/** Opens or folds one of several cards. */
function toggleCard(title: string) {
  fireEvent.click(screen.getByRole("button", { name: en.owner_todo.details.replace("{{title}}", title) }));
}

function card(title: string) {
  return screen.getByRole("region", { name: title });
}

const twoOpen = (): OwnerTodoBook => ({
  enabled: true,
  book_rules: true,
  place_numbers: true,
  chat_active: true,
  todos: [todo(), todo({ id: "t4", number: 2, title: "Deploy M-700?", recommendation: "推荐 B：先等复审" })],
});

const threeOpen = (): OwnerTodoBook => ({
  ...twoOpen(),
  todos: [
    todo({ created_at: "2026-12-10T08:00:01Z" }),
    todo({ id: "t4", number: 2, title: "Deploy M-700?", recommendation: "推荐 B：先等复审", created_at: "2026-12-10T08:00:02Z" }),
    todo({ id: "t5", number: 3, title: "Rename the flag?", created_at: "2026-12-10T08:00:03Z" }),
  ],
});

/** The title button that opens or folds a card, null on a card with nothing to fold it. */
function foldButton(title: string) {
  return screen.queryByRole("button", { name: en.owner_todo.details.replace("{{title}}", title) });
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

  // Nothing to decide: no bar, not even a decision waiting for the agent
  // holds it up; a new card brings it back.
  it("hides the bar with nothing open or settling, and shows it again on a new card", () => {
    state.book = {
      enabled: true,
      book_rules: true,
      place_numbers: true,
      chat_active: true,
      todos: [todo({ id: "t2", status: "decided", chosen_key: "B" }), todo({ id: "t3", status: "acked", chosen_key: "A" })],
    };
    const { container, rerender } = renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(container).toBeEmptyDOMElement();
    state.book = { ...state.book!, todos: [...state.book!.todos, todo({ id: "t9", number: 9, title: "Deploy M-700?" })] };
    rerender(<OwnerTodoBar sessionId="chat-1" />);
    expect(card("Deploy M-700?")).toBeInTheDocument();
    expect(decidedRow()).toBeInTheDocument();
  });

  it("goes away once the last choice's undo window ends", () => {
    vi.useFakeTimers();
    state.book = { enabled: true, book_rules: true, place_numbers: true, chat_active: true, todos: [justDecided(2_000)] };
    const { container } = renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(screen.getByRole("button", { name: undoLabel(2) })).toBeInTheDocument();
    act(() => {
      vi.advanceTimersByTime(1_000);
    });
    expect(screen.getByRole("button", { name: undoLabel(1) })).toBeInTheDocument();
    act(() => {
      vi.advanceTimersByTime(1_500);
    });
    expect(container).toBeEmptyDOMElement();
  });

  // M-746: an open card's number is its place among the open cards, as the
  // server sends it and `multica todo list` shows it; cards show in the order
  // they were written, and a decided card has no number.
  it("numbers each open card by its place, in the order the cards were written", () => {
    state.book = {
      enabled: true,
      book_rules: true,
      place_numbers: true,
      chat_active: true,
      todos: [
        todo({ id: "t4", title: "Deploy M-700?", number: 2, created_at: "2026-12-10T08:00:02.123Z" }),
        todo({ number: 1, created_at: "2026-12-10T08:00:02.12Z" }),
        todo({ id: "t2", title: "Rename the flag?", status: "decided", chosen_key: "B", number: 3, created_at: "2026-12-10T08:00:01Z" }),
      ],
    };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(within(card("Merge the release PR?")).getByText("1.")).toBeInTheDocument();
    expect(within(card("Deploy M-700?")).getByText("2.")).toBeInTheDocument();
    expect(card("Merge the release PR?").compareDocumentPosition(card("Deploy M-700?")) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.queryByText("3.")).not.toBeInTheDocument();
    expect(decidedRow()).not.toHaveTextContent("3");
  });

  // M-746 review R2: a choice or an undo replaces one cached card, so the
  // others keep the server's numbers from before until the book is read
  // again. The bar counts the places from the cache itself: no repeated
  // number after an undo, no gap after a choice.
  it("numbers the open cards from the cache, not from stale server numbers", () => {
    const at = (s: number) => `2026-12-10T08:00:0${s}Z`;
    state.book = {
      enabled: true,
      book_rules: true,
      place_numbers: true,
      chat_active: true,
      // Undone just now: the undone card and the other both came back as 1.
      todos: [
        todo({ id: "t4", title: "Deploy M-700?", number: 1, created_at: at(2) }),
        todo({ number: 1, created_at: at(1) }),
      ],
    };
    const { unmount } = renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(within(card("Merge the release PR?")).getByText("1.")).toBeInTheDocument();
    expect(within(card("Deploy M-700?")).getByText("2.")).toBeInTheDocument();
    unmount();
    // Decided just now: the other card still says 2 until the book is read.
    state.book = {
      ...state.book,
      todos: [
        todo({ status: "decided", chosen_key: "A", number: 0, created_at: at(1) }),
        todo({ id: "t4", title: "Deploy M-700?", number: 2, created_at: at(2) }),
        todo({ id: "t5", title: "Rename the flag?", number: 3, created_at: at(3) }),
      ],
    };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(within(card("Deploy M-700?")).getByText("1.")).toBeInTheDocument();
    expect(within(card("Rename the flag?")).getByText("2.")).toBeInTheDocument();
    expect(screen.queryByText("3.")).not.toBeInTheDocument();
  });

  // M-746 review R3: a server from before ordinal numbers (not deployed yet,
  // or rolled back) reads "2B" against each card's stored number and does not
  // say `place_numbers`. The bar then keeps the stored numbers, gaps and all,
  // so what the owner types names the card that server finds.
  it("keeps each card's stored number when the server does not number cards by place", () => {
    state.book = {
      enabled: true,
      book_rules: true,
      chat_active: true,
      // Card 1 closed earlier: the old server still numbers the others 2 and 3.
      todos: [
        todo({ status: "acked", chosen_key: "A", number: 1, created_at: "2026-12-10T08:00:01Z" }),
        todo({ id: "t4", title: "Deploy M-700?", number: 2, created_at: "2026-12-10T08:00:02Z" }),
        todo({ id: "t5", title: "Rename the flag?", number: 3, created_at: "2026-12-10T08:00:03Z" }),
      ],
    };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(within(card("Deploy M-700?")).getByText("2.")).toBeInTheDocument();
    expect(within(card("Rename the flag?")).getByText("3.")).toBeInTheDocument();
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
    expect(within(card("Merge the release PR?")).queryByText("4.")).not.toBeInTheDocument();
  });

  it("shows a lone card whole: why, the recommendation, each option's consequence, the rest in one small line", () => {
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    const lone = card("Merge the release PR?");
    expect(lone).toHaveAttribute("data-owner-todo-layout", "whole");
    for (const shown of ["The release waits on it", "A: the checks are green", "Ships today", "Ships next week"]) {
      expect(within(lone).getByText(shown)).toBeInTheDocument();
    }
    // Each option is one button, its consequence inside it; the recommended
    // one is marked.
    const merge = within(lone).getByRole("button", { name: /A: Merge now/ });
    expect(merge).toHaveTextContent("Ships today");
    expect(within(merge).getByText(en.owner_todo.recommended_badge)).toBeInTheDocument();
    expect(within(within(lone).getByRole("button", { name: /B: Wait/ })).queryByText(en.owner_todo.recommended_badge)).toBeNull();
    // Issue, scope and what it does not cover share one small line.
    // The card's own issue is the chat's issue chip, with its preview card.
    const footer = lone.querySelector("[data-owner-todo-footer]") as HTMLElement;
    const issue = within(footer).getByRole("link", { name: "M-700" });
    expect(issue).toHaveAttribute("href", "/acme/issues/M-700");
    expect(within(issue).getByTestId("issue-chip")).toHaveAttribute("data-issue-id", "issue-700");
    expect(issue.closest('[data-trigger="hover-card"]')).not.toBeNull();
    expect(footer).toHaveTextContent("HEAD abc123");
    expect(footer).toHaveTextContent("Deploying");
  });

  it("labels an approval card and shows its HEAD on the small line", () => {
    state.book = { enabled: true, book_rules: true, place_numbers: true, chat_active: true, todos: [todo({ kind: "merge", head: "0123456789abcdef" })] };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    const approval = card("Merge the release PR?");
    expect(within(approval).getByText(en.owner_todo.kind_merge)).toBeInTheDocument();
    expect(approval.querySelector("[data-owner-todo-footer]")).toHaveTextContent("0123456789abcdef");
  });

  // M-1093: with several cards the first one shows as a lone card does, with
  // nothing to fold it; the others are rows, one of them open at a time.
  it("always shows the first of several cards whole, the others one row each, one of those open at a time", () => {
    state.book = threeOpen();
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    const merge = card("Merge the release PR?");
    const deploy = card("Deploy M-700?");
    const rename = card("Rename the flag?");
    expect(merge).toHaveAttribute("data-owner-todo-layout", "whole");
    expect(within(merge).getByText("1.")).toBeInTheDocument();
    for (const shown of ["The release waits on it", "A: the checks are green", "Ships today", "Ships next week"]) {
      expect(within(merge).getByText(shown)).toBeInTheDocument();
    }
    expect(within(merge).getByRole("textbox", { name: en.owner_todo.note_label })).toBeInTheDocument();
    expect(merge.querySelector("[data-owner-todo-footer]")).toHaveTextContent("Deploying");
    expect(foldButton("Merge the release PR?")).toBeNull();

    expect(deploy).toHaveAttribute("data-owner-todo-layout", "row");
    expect(rename).toHaveAttribute("data-owner-todo-layout", "row");
    expect(within(deploy).getByRole("button", { name: /A: Merge now/ })).toBeInTheDocument();
    expect(within(deploy).queryByText("Ships today")).not.toBeInTheDocument();
    expect(within(deploy).queryByText("The release waits on it")).not.toBeInTheDocument();
    // The recommendation marks its option in a row too.
    expect(within(within(deploy).getByRole("button", { name: /B: Wait/ })).getByText(en.owner_todo.recommended_badge)).toBeInTheDocument();

    toggleCard("Deploy M-700?");
    expect(deploy).toHaveAttribute("data-owner-todo-layout", "whole");
    expect(within(deploy).getByText("The release waits on it")).toBeInTheDocument();
    expect(within(deploy).getByRole("button", { name: /A: Merge now/ })).toHaveTextContent("Ships today");
    expect(merge).toHaveAttribute("data-owner-todo-layout", "whole");

    toggleCard("Rename the flag?");
    expect(rename).toHaveAttribute("data-owner-todo-layout", "whole");
    expect(deploy).toHaveAttribute("data-owner-todo-layout", "row");
    expect(merge).toHaveAttribute("data-owner-todo-layout", "whole");
  });

  it("opens the next card once the first is decided, and goes back on an undo", () => {
    state.book = threeOpen();
    const { rerender } = renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    const [first, ...rest] = threeOpen().todos;
    state.book = { ...threeOpen(), todos: [justDecided(10_000, { created_at: first!.created_at }), ...rest] };
    rerender(<OwnerTodoBar sessionId="chat-1" />);
    expect(card("Merge the release PR?")).toHaveAttribute("data-owner-todo-settling");
    expect(card("Deploy M-700?")).toHaveAttribute("data-owner-todo-layout", "whole");
    expect(within(card("Deploy M-700?")).getByText("1.")).toBeInTheDocument();
    expect(foldButton("Deploy M-700?")).toBeNull();
    expect(card("Rename the flag?")).toHaveAttribute("data-owner-todo-layout", "row");

    state.book = threeOpen();
    rerender(<OwnerTodoBar sessionId="chat-1" />);
    expect(card("Merge the release PR?")).toHaveAttribute("data-owner-todo-layout", "whole");
    expect(within(card("Merge the release PR?")).getByText("1.")).toBeInTheDocument();
    expect(card("Deploy M-700?")).toHaveAttribute("data-owner-todo-layout", "row");
    expect(card("Rename the flag?")).toHaveAttribute("data-owner-todo-layout", "row");
  });

  it("opens the next card once the first is withdrawn", () => {
    state.book = threeOpen();
    const { rerender } = renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    state.book = { ...threeOpen(), todos: threeOpen().todos.map((t, i) => (i === 0 ? { ...t, status: "withdrawn" as const } : t)) };
    rerender(<OwnerTodoBar sessionId="chat-1" />);
    expect(card("Deploy M-700?")).toHaveAttribute("data-owner-todo-layout", "whole");
    expect(card("Rename the flag?")).toHaveAttribute("data-owner-todo-layout", "row");
  });

  // Review R1: the owner decided this for Super Agent chats in a browser. The
  // desktop app and a chat that only has the book keep a row for every card,
  // one open at a time, and nothing scrolls on a choice.
  it.each([
    ["in the desktop app", () => { vi.stubGlobal("desktopAPI", {}); }],
    ["in a chat that is not a Super Agent's", () => { state.superAgent = false; }],
  ])("keeps every one of several cards a row %s", async (_where, arrange) => {
    arrange();
    const scrolled = vi.spyOn(Element.prototype, "scrollIntoView").mockImplementation(() => {});
    try {
      state.book = threeOpen();
      state.decide.mockResolvedValue({ todo: justDecided(10_000), wake: "scheduled" });
      const { unmount } = renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
      const titles = ["Merge the release PR?", "Deploy M-700?", "Rename the flag?"];
      const layouts = () => titles.map((title) => card(title).getAttribute("data-owner-todo-layout"));
      expect(layouts()).toEqual(["row", "row", "row"]);
      toggleCard("Merge the release PR?");
      expect(layouts()).toEqual(["whole", "row", "row"]);
      toggleCard("Deploy M-700?");
      expect(layouts()).toEqual(["row", "whole", "row"]);
      toggleCard("Deploy M-700?");
      expect(layouts()).toEqual(["row", "row", "row"]);
      unmount();

      const { rerender } = renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
      await act(async () => {
        fireEvent.click(within(card("Merge the release PR?")).getByRole("button", { name: /B: Wait/ }));
      });
      const [first, ...rest] = threeOpen().todos;
      state.book = { ...threeOpen(), todos: [justDecided(10_000, { created_at: first!.created_at }), ...rest] };
      rerender(<OwnerTodoBar sessionId="chat-1" />);
      expect(card("Merge the release PR?")).toHaveAttribute("data-owner-todo-settling");
      expect(layouts().slice(1)).toEqual(["row", "row"]);
      expect(scrolled).not.toHaveBeenCalled();

      // The last open card still shows whole.
      state.book = { ...threeOpen(), todos: rest.slice(1) };
      rerender(<OwnerTodoBar sessionId="chat-1" />);
      expect(card("Rename the flag?")).toHaveAttribute("data-owner-todo-layout", "whole");
    } finally {
      scrolled.mockRestore();
    }
  });

  // The first card shrinks to what was chosen while the next opens below: the
  // undo button itself stays in view (a long note can make the card taller
  // than the region), for a choice made here, not for one made elsewhere.
  it("keeps the undo of a choice made here in view", async () => {
    const scrolled = vi.spyOn(Element.prototype, "scrollIntoView").mockImplementation(() => {});
    try {
      state.book = threeOpen();
      state.decide.mockResolvedValue({ todo: justDecided(10_000), wake: "scheduled" });
      const { rerender } = renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
      await act(async () => {
        fireEvent.click(within(card("Merge the release PR?")).getByRole("button", { name: /B: Wait/ }));
      });
      const [first, second, third] = threeOpen().todos;
      const settled = justDecided(10_000, { created_at: first!.created_at, owner_note: "ping me first\n".repeat(40) });
      state.book = { ...threeOpen(), todos: [settled, second!, third!] };
      rerender(<OwnerTodoBar sessionId="chat-1" />);
      expect(scrolled).toHaveBeenCalledOnce();
      expect(scrolled.mock.contexts[0]).toBe(within(card("Merge the release PR?")).getByRole("button", { name: undoLabel(10) }));
      expect(scrolled).toHaveBeenCalledWith({ block: "nearest" });

      state.book = { ...threeOpen(), todos: [settled, justDecided(10_000, { id: "t4", title: "Deploy M-700?", created_at: second!.created_at }), third!] };
      rerender(<OwnerTodoBar sessionId="chat-1" />);
      expect(card("Deploy M-700?")).toHaveAttribute("data-owner-todo-settling");
      expect(scrolled).toHaveBeenCalledOnce();
    } finally {
      scrolled.mockRestore();
    }
  });

  // M-938: full screen has room for every card whole.
  it("opens the bar with every open card whole while the region is full screen", () => {
    state.book = twoOpen();
    const inRegion = (full: boolean) => (
      <DockFullProvider value={full}>
        <OwnerTodoBar sessionId="chat-1" />
      </DockFullProvider>
    );
    const { rerender } = renderWithI18n(inRegion(false));
    // The row a finger drags the region by (RouterChatDock, M-1094).
    expect(document.querySelectorAll("[data-owner-todo-summary]")).toHaveLength(1);
    expect(screen.getByRole("button", { name: en.owner_todo.toggle })).toHaveAttribute("data-owner-todo-summary");
    toggleBar();
    expect(screen.queryByRole("region", { name: "Merge the release PR?" })).not.toBeInTheDocument();

    rerender(inRegion(true));
    for (const title of ["Merge the release PR?", "Deploy M-700?"]) {
      expect(card(title)).toHaveAttribute("data-owner-todo-layout", "whole");
      expect(within(card(title)).getByRole("button", { name: /A: Merge now/ })).toHaveTextContent("Ships today");
    }
    expect(within(card("Merge the release PR?")).getByText("The release waits on it")).toBeInTheDocument();

    // Back from full screen, the cards after the first are rows again.
    rerender(inRegion(false));
    expect(card("Merge the release PR?")).toHaveAttribute("data-owner-todo-layout", "whole");
    expect(card("Deploy M-700?")).toHaveAttribute("data-owner-todo-layout", "row");
  });

  it("decides with one press, approvals included, at the revision it showed", async () => {
    state.book = { ...state.book!, todos: [todo({ kind: "merge", head: "0123456789abcdef" })] };
    state.decide.mockResolvedValue({ todo: justDecided(10_000), wake: "scheduled" });
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /B: Wait/ }));
    });
    expect(state.decide).toHaveBeenCalledWith({ todoId: "t1", optionKey: "B", revision: 3 });
    expect(screen.queryByRole("group")).not.toBeInTheDocument();
    expect(state.error).not.toHaveBeenCalled();
    expect(state.info).not.toHaveBeenCalled();
    expect(state.warning).not.toHaveBeenCalled();
  });

  it("decides on a row with one press too", async () => {
    state.book = twoOpen();
    state.decide.mockResolvedValue({ todo: justDecided(10_000, { id: "t4" }), wake: "scheduled" });
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    await act(async () => {
      fireEvent.click(within(card("Deploy M-700?")).getByRole("button", { name: /A: Merge now/ }));
    });
    expect(state.decide).toHaveBeenCalledWith({ todoId: "t4", optionKey: "A", revision: 3 });
  });

  it("shows a choice in place with an undo counting the seconds left, and undoes that choice", async () => {
    // It arrived 3 seconds ago with 10 left.
    state.book = {
      ...state.book!,
      todos: [todo({ id: "t0", number: 1, title: "First" }), justDecided(10_000, { number: 2, undo_until: Date.now() + 7_000 })],
    };
    state.undo.mockResolvedValue(todo());
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    const chosen = card("Merge the release PR?");
    expect(chosen).toHaveAttribute("data-owner-todo-settling");
    expect(within(chosen).getByRole("status")).toHaveTextContent(
      en.owner_todo.undo_state.replace("{{key}}", "B").replace("{{label}}", "Wait"),
    );
    // Not yet a decision waiting for the agent.
    expect(document.querySelector('[data-owner-todo-status="decided"]')).toBeNull();
    await act(async () => {
      fireEvent.click(within(chosen).getByRole("button", { name: undoLabel(7) }));
    });
    expect(state.undo).toHaveBeenCalledWith({ todoId: "t1", decidedAt: DECIDED_AT });
    expect(state.error).not.toHaveBeenCalled();
  });

  // Each card counts down from when it arrived: a card patched in later (a
  // second choice, an undo) leaves the others' deadlines as they were.
  it("counts each card's undo down from its own deadline", () => {
    state.book = {
      ...state.book!,
      todos: [
        justDecided(10_000, { id: "t0", number: 1, title: "First", undo_until: Date.now() + 3_000 }),
        justDecided(10_000, { number: 2 }),
      ],
    };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(within(card("First")).getByRole("button", { name: undoLabel(3) })).toBeInTheDocument();
    expect(within(card("Merge the release PR?")).getByRole("button", { name: undoLabel(10) })).toBeInTheDocument();
  });

  it("keeps the bar open on a lone choice that can still be undone", () => {
    state.book = { ...state.book!, todos: [justDecided(10_000)] };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(within(card("Merge the release PR?")).getByRole("button", { name: undoLabel(10) })).toBeInTheDocument();
  });

  it("folds a choice into a decided line once its undo window passed", () => {
    state.book = {
      ...state.book!,
      todos: [todo({ id: "t0", number: 1, title: "First" }), justDecided(10_000, { number: 2, undo_until: Date.now() - 1_000 })],
    };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" agentName="Mika" />);
    expect(screen.queryByRole("button", { name: /Undo/ })).not.toBeInTheDocument();
    expect(decidedRow()).toHaveTextContent(en.owner_todo.decided_state.replace("{{key}}", "B").replace("{{agent}}", "Mika"));
  });

  it("says it is too late when the undo is refused", async () => {
    state.book = { ...state.book!, todos: [justDecided(10_000)] };
    state.undo.mockRejectedValue(new ApiError("the choice can no longer be undone", 409, "Conflict"));
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: undoLabel(10) }));
    });
    expect(state.error).toHaveBeenCalledWith(en.owner_todo.toast_undo_closed);
  });

  it("offers no undo for a choice the agent recorded from the owner's words", () => {
    state.book = {
      enabled: true,
      book_rules: true,
      place_numbers: true,
      chat_active: true,
      todos: [
        todo({ id: "t0", number: 1, title: "First" }),
        todo({ number: 2, status: "decided", chosen_key: "B", decided_via: "agent", decided_at: DECIDED_AT, owner_words: "选 B" }),
      ],
    };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(screen.queryByRole("button", { name: /Undo/ })).not.toBeInTheDocument();
    expect(decidedRow()).toHaveTextContent(en.owner_todo.recorded.replace("{{words}}", "选 B"));
  });

  it("counts open items and decisions waiting for the agent", () => {
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(screen.getByRole("button", { name: en.owner_todo.toggle })).toHaveTextContent(
      `${n(en.owner_todo.summary, 1)} · ${n(en.owner_todo.decided_summary, 1)}`,
    );
  });

  it("folds a decided card into one line: its title, the option chosen and whom it waits on, no number", () => {
    state.book = {
      ...state.book!,
      todos: [todo(), todo({ id: "t2", number: 3, title: "Rename the flag?", status: "decided", chosen_key: "B" })],
    };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" agentName="Mika" />);
    expect(decidedRow()).toHaveTextContent(
      `Rename the flag? · ${en.owner_todo.decided_state.replace("{{key}}", "B").replace("{{agent}}", "Mika")}`,
    );
    expect(screen.queryByRole("region", { name: "Rename the flag?" })).not.toBeInTheDocument();
  });

  it("names the agent generically when the chat's agent is unknown, and the title off the book's rules", () => {
    state.book = {
      ...state.book!,
      book_rules: false,
      todos: [todo(), todo({ id: "t2", number: 3, title: "Rename the flag?", status: "decided", chosen_key: "B" })],
    };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(decidedRow()).toHaveTextContent(
      `Rename the flag? · ${en.owner_todo.decided_state.replace("{{key}}", "B").replace("{{agent}}", en.owner_todo.the_agent)}`,
    );
  });

  it("opens by default while a card is open, keeps a fold by hand, and opens again on a new card", () => {
    const { rerender } = renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(card("Merge the release PR?")).toBeInTheDocument();
    toggleBar();
    expect(screen.queryByRole("region", { name: "Merge the release PR?" })).not.toBeInTheDocument();
    state.book = { ...state.book!, todos: [...state.book!.todos] };
    rerender(<OwnerTodoBar sessionId="chat-1" />);
    expect(screen.queryByRole("region", { name: "Merge the release PR?" })).not.toBeInTheDocument();
    state.book = { ...state.book!, todos: [...state.book!.todos, todo({ id: "t9", number: 9, title: "Deploy M-700?" })] };
    rerender(<OwnerTodoBar sessionId="chat-1" />);
    expect(card("Deploy M-700?")).toBeInTheDocument();
  });

  it("keeps acknowledged items behind the history toggle", () => {
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(screen.queryByText(/Old question/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: n(en.owner_todo.history, 1) }));
    expect(screen.getByText(/Old question → A: Merge now/)).toHaveTextContent(en.owner_todo.acked);
  });

  it("says the card changed when the choice is refused", async () => {
    state.decide.mockRejectedValue(new ApiError("the to-do changed since you read it; read it again", 409, "Conflict"));
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /A: Merge now/ }));
    });
    expect(state.error).toHaveBeenCalledWith(en.owner_todo.toast_stale);
  });

  it("says the agent reads the choice later when its message could not start a turn", async () => {
    state.decide.mockResolvedValue({ todo: todo({ status: "decided", chosen_key: "A" }), wake: "failed" });
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /A: Merge now/ }));
    });
    expect(state.info).toHaveBeenCalledWith(en.owner_todo.toast_wake_failed);
  });

  it("warns that no turn will read the choice when the agent could not be woken at all", async () => {
    state.decide.mockResolvedValue({ todo: todo({ status: "decided", chosen_key: "A" }), wake: "skipped" });
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /A: Merge now/ }));
    });
    expect(state.warning).toHaveBeenCalledWith(en.owner_todo.toast_wake_skipped);
    expect(state.info).not.toHaveBeenCalled();
  });

  it("shows an archived chat's open cards without any choice to press", () => {
    state.book = { ...state.book!, chat_active: false };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(screen.getByRole("note")).toHaveTextContent(en.owner_todo.archived);
    const lone = card("Merge the release PR?");
    expect(within(lone).getByText("A: Merge now")).toBeInTheDocument();
    expect(within(lone).getByText("Ships today")).toBeInTheDocument();
    expect(within(lone).queryByRole("button", { name: /Merge now/ })).not.toBeInTheDocument();
    expect(decidedRow()).toHaveTextContent("Rename the flag?");
  });

  it("shows several cards of an archived chat the same way, with no choice to press", () => {
    state.book = { ...twoOpen(), chat_active: false };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(card("Merge the release PR?")).toHaveAttribute("data-owner-todo-layout", "whole");
    expect(card("Deploy M-700?")).toHaveAttribute("data-owner-todo-layout", "row");
    expect(screen.queryByRole("button", { name: /Merge now/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("textbox")).not.toBeInTheDocument();
  });

  it("stops offering choices when the chat is archived meanwhile", () => {
    const { rerender } = renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(screen.getByRole("button", { name: /A: Merge now/ })).toBeInTheDocument();
    state.book = { ...state.book!, chat_active: false };
    rerender(<OwnerTodoBar sessionId="chat-1" />);
    expect(screen.queryByRole("button", { name: /A: Merge now/ })).not.toBeInTheDocument();
    expect(state.decide).not.toHaveBeenCalled();
  });
});

// M-764: every issue key on a card opens its issue, in whichever of the
// owner's workspaces has it; pressing one neither folds the card nor chooses.
// M-772: a key of the chat's own workspace (acme) is the chat's issue chip
// with its preview card; a key of another workspace (build) stays a link.
describe("issue keys on the bar", () => {
  const keyed = (over: Partial<OwnerTodo> = {}) =>
    todo({
      title: "Apply on B-406?",
      why: "B-397 and B-403 were sent back",
      recommendation: "A: see M-700",
      options: [
        { key: "A", label: "Apply B-406", consequence: "Undo on M-701" },
        { key: "B", label: "Leave M-702", consequence: "Cancel B-395" },
      ],
      scope: "B-406 only",
      ...over,
    });

  beforeEach(() => {
    for (const [key, slug] of [
      ["B-406", "build"],
      ["B-397", "build"],
      ["B-403", "build"],
      ["B-395", "build"],
      ["M-700", "acme"],
      ["M-701", "acme"],
      ["M-702", "acme"],
    ] as const) {
      state.issues[key] = { id: `id-${key}`, identifier: key, slug };
      if (slug === "acme") state.chips[`id-${key}`] = key;
    }
  });

  /** Each key shown as an issue: its key, where it leads, and whether it is the chat's chip (with a preview card) or a plain link. */
  const keyLinks = (root: HTMLElement) =>
    Array.from(root.querySelectorAll<HTMLElement>("[data-owner-todo-issue]")).map((el) => {
      const a = el instanceof HTMLAnchorElement ? el : el.querySelector("a");
      const chip = el.querySelector('[data-testid="issue-chip"]') !== null && a?.closest('[data-trigger="hover-card"]') != null;
      return [el.getAttribute("data-owner-todo-issue"), a?.getAttribute("href") ?? null, chip ? "chip" : "link"];
    });

  it("shows each key of a whole card as its issue: the chat's chip in this workspace, a link into another", () => {
    state.book = { ...state.book!, todos: [keyed()] };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    const lone = card("Apply on B-406?");
    expect(keyLinks(lone)).toEqual([
      ["B-406", "/build/issues/B-406", "link"],
      ["B-397", "/build/issues/B-397", "link"],
      ["B-403", "/build/issues/B-403", "link"],
      ["M-700", "/acme/issues/M-700", "chip"],
      ["B-406", "/build/issues/B-406", "link"],
      ["M-701", "/acme/issues/M-701", "chip"],
      ["M-702", "/acme/issues/M-702", "chip"],
      ["B-395", "/build/issues/B-395", "link"],
      // The small line: the card's own issue, then the scope.
      ["M-700", "/acme/issues/M-700", "chip"],
      ["B-406", "/build/issues/B-406", "link"],
    ]);
  });

  it("opens the issue without choosing the option the key sits in", () => {
    state.book = { ...state.book!, todos: [keyed()] };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    const apply = screen.getByRole("button", { name: /A: Apply B-406/ });
    fireEvent.click(within(apply).getByRole("link", { name: "B-406" }));
    fireEvent.click(within(apply).getByTestId("issue-chip"));
    const leave = screen.getByRole("button", { name: /B: Leave M-702/ });
    fireEvent.click(within(leave).getByTestId("issue-chip"));
    fireEvent.click(within(leave).getByRole("link", { name: "B-395" }));
    expect(state.pushed).toEqual([
      "/build/issues/B-406",
      "/acme/issues/M-701",
      "/acme/issues/M-702",
      "/build/issues/B-395",
    ]);
    expect(state.decide).not.toHaveBeenCalled();
  });

  it("shows the keys of a folded row, and pressing one neither opens nor folds the card", () => {
    const title = "Apply B-406 on M-701?";
    state.book = { ...twoOpen(), todos: [todo(), keyed({ id: "t4", title })] };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    const row = card(title);
    expect(row).toHaveAttribute("data-owner-todo-layout", "row");
    const heading = screen.getByRole("button", { name: en.owner_todo.details.replace("{{title}}", title) });
    expect(keyLinks(heading)).toEqual([
      ["B-406", "/build/issues/B-406", "link"],
      ["M-701", "/acme/issues/M-701", "chip"],
    ]);
    fireEvent.click(within(heading).getByRole("link", { name: "B-406" }));
    fireEvent.click(within(heading).getByTestId("issue-chip"));
    expect(state.pushed).toEqual(["/build/issues/B-406", "/acme/issues/M-701"]);
    expect(row).toHaveAttribute("data-owner-todo-layout", "row");
    // The options on the row: open the issue, choose nothing.
    fireEvent.click(within(screen.getByRole("button", { name: /A: Apply B-406/ })).getByRole("link", { name: "B-406" }));
    fireEvent.click(within(screen.getByRole("button", { name: /B: Leave M-702/ })).getByTestId("issue-chip"));
    expect(state.decide).not.toHaveBeenCalled();

    toggleCard(title);
    expect(row).toHaveAttribute("data-owner-todo-layout", "whole");
    fireEvent.click(within(heading).getByTestId("issue-chip"));
    fireEvent.click(within(heading).getByRole("link", { name: "B-406" }));
    expect(row).toHaveAttribute("data-owner-todo-layout", "whole");
    expect(within(row).getByRole("link", { name: "B-397" })).toHaveAttribute("href", "/build/issues/B-397");
  });

  it("shows the keys of a decided line and of the history", () => {
    state.book = {
      ...state.book!,
      todos: [
        todo(),
        keyed({ id: "t2", title: "Apply M-701?", status: "decided", chosen_key: "B" }),
        keyed({ id: "t3", title: "Old B-395 question", status: "acked", chosen_key: "B" }),
      ],
    };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(keyLinks(decidedRow())).toEqual([["M-701", "/acme/issues/M-701", "chip"]]);
    fireEvent.click(screen.getByRole("button", { name: n(en.owner_todo.history, 1) }));
    const closed = document.querySelector('[data-owner-todo-status="acked"]') as HTMLElement;
    expect(closed).toHaveTextContent("Old B-395 question → B: Leave M-702");
    expect(keyLinks(closed)).toEqual([
      // The card's own issue leads the line.
      ["M-700", "/acme/issues/M-700", "chip"],
      ["B-395", "/build/issues/B-395", "link"],
      ["M-702", "/acme/issues/M-702", "chip"],
    ]);
  });

  // M-772 review R1: the chip's own read of the issue may not have returned
  // on first open; a press then still opens the key's address, not the id's.
  it("addresses each chip by the key the bar knows before the chip has read its issue", () => {
    state.chips = {};
    state.book = { ...state.book!, todos: [keyed()] };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    const lone = card("Apply on B-406?");
    expect(keyLinks(lone).filter(([, , kind]) => kind === "chip")).toEqual([
      ["M-700", "/acme/issues/M-700", "chip"],
      ["M-701", "/acme/issues/M-701", "chip"],
      ["M-702", "/acme/issues/M-702", "chip"],
      ["M-700", "/acme/issues/M-700", "chip"],
    ]);
    fireEvent.click(within(lone.querySelector("[data-owner-todo-footer]") as HTMLElement).getByTestId("issue-chip"));
    fireEvent.click(within(screen.getByRole("button", { name: /A: Apply B-406/ })).getByTestId("issue-chip"));
    expect(state.pushed).toEqual(["/acme/issues/M-700", "/acme/issues/M-701"]);
    expect(state.decide).not.toHaveBeenCalled();
  });

  it("leaves a key no workspace of the owner's has as plain text", () => {
    state.issues = {};
    state.book = { ...state.book!, todos: [keyed()] };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    const lone = card("Apply on B-406?");
    // Only the card's own issue, which the card names by id, is shown as one.
    expect(keyLinks(lone)).toEqual([["M-700", "/acme/issues/M-700", "chip"]]);
    expect(lone).toHaveTextContent("Apply on B-406?");
    expect(lone).toHaveTextContent("B-397 and B-403 were sent back");
  });

  // M-764 review R1: the choice shown while it can be undone, and the owner's
  // recorded words, link their keys like the rest of the card.
  it("links the keys of a choice that can still be undone, and of the owner's recorded words", () => {
    state.book = {
      ...state.book!,
      todos: [
        keyed({ status: "decided", chosen_key: "A", decided_via: "owner", decided_at: DECIDED_AT, undo_left_ms: 10_000, undo_until: Date.now() + 10_000 }),
        keyed({ id: "t2", title: "Rename?", status: "decided", chosen_key: "B", decided_via: "agent", owner_words: "B，见 B-397" }),
      ],
    };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    const settling = screen.getByRole("status");
    expect(settling).toHaveTextContent("Apply B-406");
    expect(within(settling).getByRole("link", { name: "B-406" })).toHaveAttribute("href", "/build/issues/B-406");
    const recorded = document.querySelector("[data-owner-todo-recorded]") as HTMLElement;
    expect(within(recorded).getByRole("link", { name: "B-397" })).toHaveAttribute("href", "/build/issues/B-397");
  });

  // M-764 review R1: the server allows a prefix to start with a digit.
  it("links a key whose prefix starts with a digit", () => {
    state.issues["2B-406"] = { id: "id-2B-406", identifier: "2B-406", slug: "two" };
    state.book = { ...state.book!, todos: [keyed({ title: "Apply on 2B-406?" })] };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(within(card("Apply on 2B-406?")).getByRole("link", { name: "2B-406" })).toHaveAttribute("href", "/two/issues/2B-406");
  });
});

// M-795: under every card's options the owner can write a note with the
// choice, or press "other" to send an answer of their own, which needs words.
describe("the owner's own words with a choice", () => {
  const noteField = (within_: HTMLElement) => within(within_).getByRole("textbox", { name: en.owner_todo.note_label });
  const other = (within_: HTMLElement) => within(within_).getByRole("button", { name: en.owner_todo.other_option });

  it("sends the note written under a whole card with the option pressed", async () => {
    state.decide.mockResolvedValue({ todo: justDecided(10_000), wake: "scheduled" });
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    const lone = card("Merge the release PR?");
    // As written: the indent and the closing line break go too.
    fireEvent.change(noteField(lone), { target: { value: "    B, but ping me first\n" } });
    await act(async () => {
      fireEvent.click(within(lone).getByRole("button", { name: /B: Wait/ }));
    });
    expect(state.decide).toHaveBeenCalledWith({ todoId: "t1", optionKey: "B", revision: 3, note: "    B, but ping me first\n" });
  });

  // Review R1: words written for one revision never go with a choice on the
  // next; an undo at the same revision brings them back to edit.
  it("keeps the words to the card's revision", async () => {
    state.decide.mockResolvedValue({ todo: justDecided(10_000), wake: "scheduled" });
    const { rerender } = renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    fireEvent.change(noteField(card("Merge the release PR?")), { target: { value: "approve the old HEAD only" } });
    // The agent changes the card: revision 4.
    state.book = { ...state.book!, todos: [todo({ revision: 4 }), ...state.book!.todos.slice(1)] };
    rerender(<OwnerTodoBar sessionId="chat-1" />);
    expect(noteField(card("Merge the release PR?"))).toHaveValue("");
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /A: Merge now/ }));
    });
    expect(state.decide).toHaveBeenCalledWith({ todoId: "t1", optionKey: "A", revision: 4 });

    // Written on revision 4, chosen, then undone: the card is open at
    // revision 4 again and the words are back.
    fireEvent.change(noteField(card("Merge the release PR?")), { target: { value: "ping me first" } });
    state.book = { ...state.book!, todos: [justDecided(10_000, { revision: 4 }), ...state.book!.todos.slice(1)] };
    rerender(<OwnerTodoBar sessionId="chat-1" />);
    state.book = { ...state.book!, todos: [todo({ revision: 4 }), ...state.book!.todos.slice(1)] };
    rerender(<OwnerTodoBar sessionId="chat-1" />);
    expect(noteField(card("Merge the release PR?"))).toHaveValue("ping me first");
  });

  it("sends no note when nothing, or only spaces, was written", async () => {
    state.decide.mockResolvedValue({ todo: justDecided(10_000), wake: "scheduled" });
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    fireEvent.change(noteField(card("Merge the release PR?")), { target: { value: "   " } });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: /A: Merge now/ }));
    });
    expect(state.decide).toHaveBeenCalledWith({ todoId: "t1", optionKey: "A", revision: 3 });
  });

  it("offers other after the options, and sends nothing for it until an answer is written", async () => {
    state.decide.mockResolvedValue({ todo: justDecided(10_000, { chosen_key: "_owner_own_answer", owner_note: "Ship to staging only" }), wake: "scheduled" });
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    const lone = card("Merge the release PR?");
    const buttons = within(lone).getAllByRole("button").filter((b) => b.hasAttribute("data-owner-todo-option"));
    expect(buttons.map((b) => b.getAttribute("data-owner-todo-option"))).toEqual(["A", "B", "_owner_own_answer"]);

    await act(async () => {
      fireEvent.click(other(lone));
    });
    expect(state.decide).not.toHaveBeenCalled();
    expect(within(lone).getByRole("alert")).toHaveTextContent(en.owner_todo.other_needs_words);
    expect(noteField(lone)).toHaveAttribute("aria-invalid", "true");
    expect(noteField(lone)).toHaveFocus();

    fireEvent.change(noteField(lone), { target: { value: "Ship to staging only" } });
    expect(within(lone).queryByRole("alert")).not.toBeInTheDocument();
    await act(async () => {
      fireEvent.click(other(lone));
    });
    expect(state.decide).toHaveBeenCalledWith({ todoId: "t1", optionKey: "_owner_own_answer", revision: 3, note: "Ship to staging only" });
  });

  it("gives every row its own note, kept when the row opens whole", async () => {
    state.book = twoOpen();
    state.decide.mockResolvedValue({ todo: justDecided(10_000, { id: "t4" }), wake: "scheduled" });
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    fireEvent.change(noteField(card("Deploy M-700?")), { target: { value: "after the backup" } });
    expect(noteField(card("Merge the release PR?"))).toHaveValue("");
    toggleCard("Deploy M-700?");
    expect(noteField(card("Deploy M-700?"))).toHaveValue("after the backup");
    await act(async () => {
      fireEvent.click(within(card("Deploy M-700?")).getByRole("button", { name: /A: Merge now/ }));
    });
    expect(state.decide).toHaveBeenCalledWith({ todoId: "t4", optionKey: "A", revision: 3, note: "after the backup" });
  });

  // M-1093: the card before it closes while the owner is typing on a row, so
  // the row becomes the whole first card; an undo makes it a row again.
  it("keeps the words, the focus and the caret when a row becomes the first card and back", () => {
    state.book = threeOpen();
    const { rerender } = renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    const onRow = noteField(card("Deploy M-700?")) as HTMLTextAreaElement;
    act(() => onRow.focus());
    fireEvent.change(onRow, { target: { value: "after the backup" } });
    onRow.setSelectionRange(5, 5);

    const [first, ...rest] = threeOpen().todos;
    state.book = { ...threeOpen(), todos: [justDecided(10_000, { created_at: first!.created_at }), ...rest] };
    rerender(<OwnerTodoBar sessionId="chat-1" />);
    expect(card("Deploy M-700?")).toHaveAttribute("data-owner-todo-layout", "whole");
    const onWhole = noteField(card("Deploy M-700?")) as HTMLTextAreaElement;
    expect(onWhole).toHaveValue("after the backup");
    expect(onWhole).toHaveFocus();
    expect(onWhole.selectionStart).toBe(5);

    state.book = threeOpen();
    rerender(<OwnerTodoBar sessionId="chat-1" />);
    expect(card("Deploy M-700?")).toHaveAttribute("data-owner-todo-layout", "row");
    expect(noteField(card("Deploy M-700?"))).toHaveValue("after the backup");
    expect(noteField(card("Deploy M-700?"))).toHaveFocus();
  });

  it("does not take the focus back for a card that was decided and undone", () => {
    state.book = threeOpen();
    const { rerender } = renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    act(() => noteField(card("Merge the release PR?")).focus());
    const [first, ...rest] = threeOpen().todos;
    state.book = { ...threeOpen(), todos: [justDecided(10_000, { created_at: first!.created_at }), ...rest] };
    rerender(<OwnerTodoBar sessionId="chat-1" />);
    state.book = threeOpen();
    rerender(<OwnerTodoBar sessionId="chat-1" />);
    expect(noteField(card("Merge the release PR?"))).not.toHaveFocus();
  });

  it("shows the note with a choice that can still be undone, and an own answer as the choice", () => {
    state.book = {
      ...state.book!,
      todos: [
        justDecided(10_000, { id: "t1", title: "Noted", owner_note: "ping me first" }),
        justDecided(10_000, { id: "t5", title: "Own", chosen_key: "_owner_own_answer", owner_note: "Ship to staging only" }),
      ],
    };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(within(card("Noted")).getByRole("status")).toHaveTextContent(
      `${en.owner_todo.undo_state.replace("{{key}}", "B").replace("{{label}}", "Wait")} · ${en.owner_todo.note_state.replace("{{note}}", "ping me first")}`,
    );
    const own = within(card("Own")).getByRole("status");
    expect(own).toHaveTextContent(en.owner_todo.own_state.replace("{{answer}}", "Ship to staging only"));
    expect(own).not.toHaveTextContent("_owner_own_answer");
  });

  it("shows the owner's words on a decided card waiting for the agent", () => {
    state.book = {
      ...state.book!,
      todos: [todo({ id: "t2", title: "Own", status: "decided", chosen_key: "_owner_own_answer", owner_note: "Ship to staging only", decided_at: DECIDED_AT })],
    };
    const { rerender } = renderWithI18n(<OwnerTodoBar sessionId="chat-1" agentName="Mika" />);
    // Nothing open and nothing to undo: the bar is gone, as before.
    expect(document.querySelector('[data-owner-todo-status="decided"]')).toBeNull();
    state.book = {
      ...state.book!,
      todos: [
        todo({ id: "t0", title: "First" }),
        todo({ id: "t2", title: "Own", status: "decided", chosen_key: "_owner_own_answer", owner_note: "Ship to staging only", decided_at: DECIDED_AT }),
        todo({ id: "t3", title: "Noted", status: "decided", chosen_key: "A", owner_note: "ping me first", decided_at: DECIDED_AT }),
      ],
    };
    rerender(<OwnerTodoBar sessionId="chat-1" agentName="Mika" />);
    const rows = [...document.querySelectorAll('[data-owner-todo-status="decided"]')] as HTMLElement[];
    expect(rows[0]).toHaveTextContent(`Own · ${en.owner_todo.decided_state_own.replace("{{answer}}", "Ship to staging only").replace("{{agent}}", "Mika")}`);
    expect(rows[1]).toHaveTextContent(en.owner_todo.note_state.replace("{{note}}", "ping me first"));
  });

  it("offers neither a note nor other on an archived chat", () => {
    state.book = { ...state.book!, chat_active: false };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    const lone = card("Merge the release PR?");
    expect(within(lone).queryByRole("textbox")).not.toBeInTheDocument();
    expect(within(lone).queryByRole("button", { name: en.owner_todo.other_option })).not.toBeInTheDocument();
  });
});
