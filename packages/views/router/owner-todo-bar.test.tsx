// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700), approval cards, numbered cards, recorded choices and typed approvals the owner confirms (M-714).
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
  drafts: {} as Record<string, string>,
  attachments: {} as Record<string, unknown[]>,
  clearDraft: vi.fn(),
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
vi.mock("@multica/core/chat", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@multica/core/chat")>();
  const store = () => ({
    inputDrafts: state.drafts,
    inputDraftAttachments: state.attachments,
    clearInputDraft: state.clearDraft,
  });
  const useChatStore = Object.assign((select: (s: ReturnType<typeof store>) => unknown) => select(store()), {
    getState: store,
  });
  return { ...actual, useChatStore };
});
vi.mock("@multica/core/router", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@multica/core/router")>();
  return {
    OWNER_TODO_FLAG: "owner_todo_v1",
    splitOwnerTodos: actual.splitOwnerTodos,
    ownerTodoTypedConfirms: actual.ownerTodoTypedConfirms,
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
  state.drafts = {};
  state.attachments = {};
  state.clearDraft.mockReset();
});

function openBar() {
  fireEvent.click(screen.getByRole("button", { name: en.owner_todo.toggle }));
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
    openBar();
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
    openBar();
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
    openBar();
    expect(within(screen.getByRole("region", { name: "Merge the release PR?" })).queryByText("4.")).not.toBeInTheDocument();
  });

  it("labels an approval card and repeats its HEAD in the confirmation", () => {
    state.book = {
      enabled: true,
      book_rules: true,
      chat_active: true,
      todos: [todo({ kind: "merge", head: "0123456789abcdef" })],
    };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    openBar();
    const card = screen.getByRole("region", { name: "Merge the release PR?" });
    expect(within(card).getByText(en.owner_todo.kind_merge)).toBeInTheDocument();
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
    openBar();
    expect(screen.getByText(/Merge the release PR\? → B: Wait/)).toHaveTextContent(
      en.owner_todo.recorded.replace("{{words}}", "选 B"),
    );
  });

  it("counts open items and decisions waiting for the agent", () => {
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(screen.getByRole("button", { name: en.owner_todo.toggle })).toHaveTextContent(
      `${n(en.owner_todo.summary, 1)} · ${n(en.owner_todo.decided_summary, 1)}`,
    );
  });

  it("shows each open card in full and folds decided ones into a line", () => {
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    openBar();
    const card = screen.getByRole("region", { name: "Merge the release PR?" });
    expect(within(card).getByRole("link", { name: "M-700" })).toHaveAttribute("href", "/acme/issues/M-700");
    expect(within(card).getByText("The release waits on it")).toBeInTheDocument();
    expect(within(card).getByRole("button", { name: /A: Merge now/ })).toHaveTextContent("Ships today");
    expect(within(card).getByRole("button", { name: /B: Wait/ })).toHaveTextContent("Ships next week");
    expect(within(card).getByText("A: the checks are green")).toBeInTheDocument();
    expect(within(card).getByText("Deploying")).toBeInTheDocument();
    expect(within(card).getByText("HEAD abc123")).toBeInTheDocument();
    expect(screen.getByText(/Rename the flag\? → B: Wait/)).toHaveTextContent(en.owner_todo.waiting);
    // Acknowledged items stay behind the history toggle.
    expect(screen.queryByText(/Old question/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: n(en.owner_todo.history, 1) }));
    expect(screen.getByText(/Old question → A: Merge now/)).toHaveTextContent(en.owner_todo.acked);
  });

  it("asks for a confirmation before deciding, and sends the revision it showed", async () => {
    state.decide.mockResolvedValue({ todo: todo({ status: "decided", chosen_key: "B" }), wake: "sent" });
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    openBar();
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
    openBar();
    fireEvent.click(screen.getByRole("button", { name: /A: Merge now/ }));
    fireEvent.click(screen.getByRole("button", { name: en.owner_todo.cancel }));
    expect(screen.queryByRole("group")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: /A: Merge now/ })).toBeInTheDocument();
    expect(state.decide).not.toHaveBeenCalled();
  });

  it("says the card changed when the choice is refused", async () => {
    state.decide.mockRejectedValue(new ApiError("the to-do changed since you read it; read it again", 409, "Conflict"));
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    openBar();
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
    openBar();
    fireEvent.click(screen.getByRole("button", { name: /A: Merge now/ }));
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: en.owner_todo.confirm }));
    });
    expect(state.info).toHaveBeenCalledWith(en.owner_todo.toast_wake_failed);
  });

  it("warns that no turn will read the choice when the agent could not be woken at all", async () => {
    state.decide.mockResolvedValue({ todo: todo({ status: "decided", chosen_key: "A" }), wake: "skipped" });
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    openBar();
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
    openBar();
    expect(screen.getByRole("note")).toHaveTextContent(en.owner_todo.archived);
    const card = screen.getByRole("region", { name: "Merge the release PR?" });
    expect(within(card).getByText("A: Merge now")).toBeInTheDocument();
    expect(within(card).getByText("Ships today")).toBeInTheDocument();
    expect(within(card).queryByRole("button")).not.toBeInTheDocument();
    expect(screen.getByText(/Rename the flag\? → B: Wait/)).toBeInTheDocument();
  });

  it("drops a pending confirmation when the chat is archived meanwhile", () => {
    const { rerender } = renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    openBar();
    fireEvent.click(screen.getByRole("button", { name: /A: Merge now/ }));
    expect(screen.getByRole("button", { name: en.owner_todo.confirm })).toBeInTheDocument();
    state.book = { ...state.book!, chat_active: false };
    rerender(<OwnerTodoBar sessionId="chat-1" />);
    expect(screen.queryByRole("button", { name: en.owner_todo.confirm })).not.toBeInTheDocument();
    expect(screen.queryByRole("group")).not.toBeInTheDocument();
    expect(state.decide).not.toHaveBeenCalled();
  });
});

// A merge or deploy approval is never recorded from typed words: while the
// draft is a plain choice naming one, the bar shows that card's version, HEAD
// and option above itself, and only the owner's confirmation decides it.
describe("typed choices the owner confirms", () => {
  const LONG_WHY = "Why this needs you. ".repeat(80);
  const merge = (over: Partial<OwnerTodo> = {}) =>
    todo({ kind: "merge", head: "0123456789abcdef", revision: 4, why: LONG_WHY, ...over });
  const panel = () => screen.getByRole("region", { name: en.owner_todo.typed_title });
  const shown = (key: string, label: string) =>
    en.owner_todo.confirm_title.replace("{{key}}", key).replace("{{label}}", label);

  beforeEach(() => {
    state.book = { enabled: true, book_rules: true, chat_active: true, todos: [merge(), todo({ id: "t5", number: 5, title: "Rename the flag?", revision: 1 })] };
  });

  it("shows the version, HEAD and option of an approval typed with the bar folded, and decides nothing by itself", () => {
    state.drafts = { "chat-1": "1A" };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    const box = within(panel());
    expect(box.getByText(en.owner_todo.kind_merge)).toBeInTheDocument();
    expect(box.getByRole("link", { name: "M-700" })).toBeInTheDocument();
    expect(box.getByText("4")).toBeInTheDocument();
    expect(box.getByText("0123456789abcdef")).toBeInTheDocument();
    expect(box.getByText(shown("A", "Merge now"))).toBeInTheDocument();
    expect(box.getByText("Ships today")).toBeInTheDocument();
    expect(box.getByText("HEAD abc123")).toBeInTheDocument();
    expect(state.decide).not.toHaveBeenCalled();
    expect(state.clearDraft).not.toHaveBeenCalled();
  });

  // R5: a long card fills the open bar while its HEAD sits below the fold.
  // Typing its choice still needs a confirmation that shows the HEAD.
  it("still asks for the confirmation when the bar is open on a long card whose HEAD is out of view", () => {
    const { rerender } = renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    openBar();
    expect(screen.getByRole("region", { name: "Merge the release PR?" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: en.owner_todo.typed_title })).not.toBeInTheDocument();
    state.drafts = { "chat-1": "好的，1A 吧" };
    rerender(<OwnerTodoBar sessionId="chat-1" />);
    expect(within(panel()).getByText("0123456789abcdef")).toBeInTheDocument();
    expect(state.decide).not.toHaveBeenCalled();
  });

  it("decides the approval at the version shown once confirmed, and clears the draft", async () => {
    state.decide.mockResolvedValue({ todo: merge({ status: "decided", chosen_key: "A" }), wake: "sent" });
    state.drafts = { "chat-1": "1A" };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    await act(async () => {
      fireEvent.click(within(panel()).getByRole("button", { name: en.owner_todo.confirm }));
    });
    expect(state.decide).toHaveBeenCalledWith({ todoId: "t1", optionKey: "A", revision: 4 });
    expect(state.clearDraft).toHaveBeenCalledWith("chat-1");
    expect(state.error).not.toHaveBeenCalled();
  });

  // R5 regression: the card's version changes while the owner has the
  // confirmation in front of them; it shows the new HEAD, says the card
  // changed, and confirming decides the version now shown.
  it("shows a long card's new version and HEAD when it changes under the confirmation", async () => {
    state.decide.mockResolvedValue({ todo: merge({ status: "decided", chosen_key: "A", revision: 5 }), wake: "sent" });
    state.drafts = { "chat-1": "1A" };
    const { rerender } = renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(within(panel()).queryByText(en.owner_todo.typed_changed)).not.toBeInTheDocument();
    state.book = { ...state.book!, todos: [merge({ revision: 5, head: "fedcba9876543210" }), ...state.book!.todos.slice(1)] };
    rerender(<OwnerTodoBar sessionId="chat-1" />);
    const box = within(panel());
    expect(box.getByRole("note")).toHaveTextContent(en.owner_todo.typed_changed);
    expect(box.getByText("fedcba9876543210")).toBeInTheDocument();
    expect(box.queryByText("0123456789abcdef")).not.toBeInTheDocument();
    expect(box.getByText("5")).toBeInTheDocument();
    await act(async () => {
      fireEvent.click(box.getByRole("button", { name: en.owner_todo.confirm }));
    });
    expect(state.decide).toHaveBeenCalledWith({ todoId: "t1", optionKey: "A", revision: 5 });
  });

  // R6: a press begun on version 4 and released after version 5 arrived must
  // not confirm version 5; version 5 takes its own confirmation.
  it("drops a click begun on the old version when the card changes before it lands", async () => {
    state.decide.mockResolvedValue({ todo: merge({ status: "decided", chosen_key: "A", revision: 5 }), wake: "sent" });
    state.drafts = { "chat-1": "1A" };
    const { rerender } = renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    const old = within(panel()).getByRole("button", { name: en.owner_todo.confirm });
    fireEvent.pointerDown(old);
    fireEvent.mouseDown(old);
    state.book = { ...state.book!, todos: [merge({ revision: 5, head: "fedcba9876543210" }), ...state.book!.todos.slice(1)] };
    rerender(<OwnerTodoBar sessionId="chat-1" />);
    expect(old).not.toBeInTheDocument();
    await act(async () => {
      fireEvent.mouseUp(old);
      fireEvent.click(old);
    });
    expect(state.decide).not.toHaveBeenCalled();
    const fresh = within(panel()).getByRole("button", { name: en.owner_todo.confirm });
    expect(fresh).not.toBe(old);
    expect(within(panel()).getByText("fedcba9876543210")).toBeInTheDocument();
    await act(async () => {
      fireEvent.click(fresh);
    });
    expect(state.decide).toHaveBeenCalledTimes(1);
    expect(state.decide).toHaveBeenCalledWith({ todoId: "t1", optionKey: "A", revision: 5 });
  });

  // R6: the owner confirms "1A" and starts a new message before the request
  // returns; the new draft stays.
  it("keeps a draft written while the confirmation was on its way", async () => {
    let settle: (d: OwnerTodoDecision) => void = () => {};
    state.decide.mockImplementation(() => new Promise<OwnerTodoDecision>((resolve) => (settle = resolve)));
    state.drafts = { "chat-1": "1A" };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    fireEvent.click(within(panel()).getByRole("button", { name: en.owner_todo.confirm }));
    expect(state.decide).toHaveBeenCalledWith({ todoId: "t1", optionKey: "A", revision: 4 });
    state.drafts = { "chat-1": "Also check the release notes" };
    await act(async () => {
      settle({ todo: merge({ status: "decided", chosen_key: "A" }), wake: "sent" });
    });
    expect(state.clearDraft).not.toHaveBeenCalled();
  });

  // R7: a file picked while the confirmation was on its way registers its
  // upload before the text changes; clearing the draft would drop it.
  it("keeps the draft when an upload was added while the confirmation was on its way", async () => {
    let settle: (d: OwnerTodoDecision) => void = () => {};
    state.decide.mockImplementation(() => new Promise<OwnerTodoDecision>((resolve) => (settle = resolve)));
    state.drafts = { "chat-1": "1A" };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    fireEvent.click(within(panel()).getByRole("button", { name: en.owner_todo.confirm }));
    state.attachments = { "chat-1": [{ id: "upload-1", status: "uploading" }] };
    await act(async () => {
      settle({ todo: merge({ status: "decided", chosen_key: "A" }), wake: "sent" });
    });
    expect(state.drafts["chat-1"]).toBe("1A");
    expect(state.clearDraft).not.toHaveBeenCalled();
  });

  it("says the card changed when the server refuses the confirmed version, and keeps the draft", async () => {
    state.decide.mockRejectedValue(new ApiError("the to-do changed since you read it; read it again", 409, "Conflict"));
    state.drafts = { "chat-1": "1A" };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    await act(async () => {
      fireEvent.click(within(panel()).getByRole("button", { name: en.owner_todo.confirm }));
    });
    expect(state.error).toHaveBeenCalledWith(en.owner_todo.toast_stale);
    expect(state.clearDraft).not.toHaveBeenCalled();
  });

  it("keeps a draft that also chooses on an ordinary card once the approval is confirmed", async () => {
    state.decide.mockResolvedValue({ todo: merge({ status: "decided", chosen_key: "A" }), wake: "sent" });
    state.drafts = { "chat-1": "1A 5B" };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    await act(async () => {
      fireEvent.click(within(panel()).getByRole("button", { name: en.owner_todo.confirm }));
    });
    expect(state.decide).toHaveBeenCalledWith({ todoId: "t1", optionKey: "A", revision: 4 });
    expect(state.clearDraft).not.toHaveBeenCalled();
  });

  // R8: an ordinary card changed while the bar was folded. The owner read
  // the older version; "5B" on the new one is theirs to confirm on the
  // version shown, not recorded from the message.
  it("asks to confirm a typed choice on an ordinary card that changed while the bar was folded", async () => {
    state.decide.mockResolvedValue({ todo: todo({ id: "t5", number: 5, status: "decided", chosen_key: "B", revision: 2 }), wake: "sent" });
    state.book = {
      ...state.book!,
      todos: [
        todo({
          id: "t5",
          number: 5,
          title: "Rename the flag?",
          revision: 2,
          options: [
            { key: "A", label: "Rename now", consequence: "Breaks old links" },
            { key: "B", label: "Send the notice", consequence: "Goes out today" },
          ],
        }),
      ],
    };
    state.drafts = { "chat-1": "5B" };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    const box = within(panel());
    expect(box.getByText(en.owner_todo.typed_revised)).toBeInTheDocument();
    expect(box.getByText("2")).toBeInTheDocument();
    expect(box.getByText(shown("B", "Send the notice"))).toBeInTheDocument();
    expect(box.getByText("Goes out today")).toBeInTheDocument();
    expect(box.queryByText(en.owner_todo.kind_merge)).not.toBeInTheDocument();
    expect(state.decide).not.toHaveBeenCalled();
    await act(async () => {
      fireEvent.click(box.getByRole("button", { name: en.owner_todo.confirm }));
    });
    expect(state.decide).toHaveBeenCalledWith({ todoId: "t5", optionKey: "B", revision: 2 });
    expect(state.clearDraft).toHaveBeenCalledWith("chat-1");
  });

  it("shows nothing for an ordinary card, words around the choice, or an archived chat", () => {
    state.drafts = { "chat-1": "5B" };
    const first = renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(screen.queryByRole("region", { name: en.owner_todo.typed_title })).not.toBeInTheDocument();
    first.unmount();
    state.drafts = { "chat-1": "别执行 1A" };
    const second = renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(screen.queryByRole("region", { name: en.owner_todo.typed_title })).not.toBeInTheDocument();
    second.unmount();
    state.drafts = { "chat-1": "1A" };
    state.book = { ...state.book!, chat_active: false };
    renderWithI18n(<OwnerTodoBar sessionId="chat-1" />);
    expect(screen.queryByRole("region", { name: en.owner_todo.typed_title })).not.toBeInTheDocument();
  });
});
