// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700), approval cards, numbered cards and choices the agent records (M-714), a compact bar that opens on open cards (M-732), body-size cards decided with one press and undone within a few seconds (M-741), open cards numbered by their place (M-746), issue keys that open their issue (M-764), shown as the chat shows them (M-772), the owner's own words with a choice (M-795), every card whole while the region is full screen (M-938), the first card always whole in a Super Agent chat on the web (M-1093).
//
// Above the chat's input, in the same column as it (RouterChatDock): how many
// decisions the chat's agent is waiting on and, open by default while any
// card is open, each card with its options, at the size of the chat's text.
// With one open card the card shows whole: why the owner decides it, the
// recommendation, each option as a full-width button with its consequence
// (the recommended one marked), and one small line for the issue, scope,
// HEAD and what an approval does not cover. With more, each card is one row,
// its title and its options, and pressing the title opens that card whole
// (one at a time). In a Super Agent chat in a browser (M-1093) the first one
// (number 1) is never a row: it always shows whole, with nothing to fold it,
// whichever other card is open. Once it is decided or withdrawn the next one
// is first; an undo brings the order back. The desktop app, and a chat that
// has the book without being a Super Agent's, keep a row for every card.
// While the region above the input is full screen (RouterChatDock), the bar
// opens and every open card shows whole: there is room for all of them.
// Every option button is at least 44px tall.
//
// One press decides, approvals included: no confirmation. The card then
// shows in place what was chosen and an undo button counting down the
// seconds the server leaves to take it back (`undo_left_ms`); the choice
// reaches the agent only once that window ends. A choice the agent recorded
// from the owner's typed words has no undo: the agent's turn already read
// the message. Decided items then fold into one line each ("已选 A，等 Mika
// 处理 · <title>"), marked when the agent recorded the choice.
//
// The bar shows only while a card is open or a choice can still be undone:
// with nothing left to decide it is gone, decided cards and all, and it comes
// back when a card arrives. Each card's undo counts down from when that card
// arrived (`undo_until`), so patching one card never stretches another's.
//
// In a chat on the book's rules (`book_rules`, owner_todo_all) each open
// card shows its place among the open cards, 1, 2, 3 (M-746), the number
// `multica todo list` shows too, so the owner can type "2B". It is counted
// from the cached book (ownerTodoPlaces), the same way the report a send
// makes counts it; it moves as cards close or arrive, and the server reads a
// typed choice against the numbers the owner saw. Only a server that says so
// (`place_numbers`) reads them that way: with an earlier one (before the
// deploy, or after a rollback) the bar keeps each card's stored number, the
// one that server reads a typed choice against (ownerTodoNumbers). Cards
// show in the order they were written; decided ones have no number. A pilot
// chat with owner_todo_all off shows no numbers. On an archived chat
// the cards are shown but offer no choice, as the server refuses one.
// Nothing for chats without the book, or while `owner_todo_v1` is off.
//
// Every issue key in a card's text (title, why, recommendation, options,
// scope, the choice shown while it can be undone, the owner's recorded words)
// opens its issue, in the one workspace of the owner's that has it
// (IssueKeyText); pressing one neither folds the card nor chooses an option.
// A key of the chat's own workspace, and the card's own issue, are shown as
// a chat message shows them: the issue chip with its preview card on hover.
//
// Under every card's options the owner can write a few words with the choice
// ("补充说明（可选）"), and after the options there is one more, "其他，我自己写",
// for an answer of their own, which needs words (M-795). What they wrote goes
// with the choice they press, is shown with it while it can be undone and
// while the agent handles it, and goes back with an undo. They go as written,
// spaces and line breaks included. The words belong to the card's revision:
// an undo shows them again to edit, while a card the agent changed starts
// with an empty field, so words written for an earlier revision never go
// with a choice on the new one.

import { createContext, useContext, useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { toast } from "sonner";
import { ApiError } from "@multica/core/api";
import { useFeatureEnabled } from "@multica/core/config";
import { useWorkspaceId } from "@multica/core/hooks";
import {
  compareOwnerTodosByWriting,
  OWNER_TODO_FLAG,
  OWNER_TODO_NOTE_MAX,
  OWNER_TODO_OTHER_KEY,
  ownerTodoNumbers,
  ownerTodoUndoDeadline,
  recommendedOptionKey,
  splitOwnerTodos,
  useDecideOwnerTodo,
  useOwnerTodoBook,
  useUndoOwnerTodo,
  type OwnerTodo,
} from "@multica/core/router";
import { Button } from "@multica/ui/components/ui/button";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@multica/ui/components/ui/collapsible";
import { Textarea } from "@multica/ui/components/ui/textarea";
import { ChevronRight, ListTodo } from "@multica/ui/icons";
import { isDesktopApp } from "@multica/ui/hooks/use-mobile";
import { cn } from "@multica/ui/lib/utils";
import { CollapsibleSlot } from "../chat/components/collapsible-slot";
import { useT } from "../i18n";
import { IssueKeyText, OwnerTodoIssueMention } from "./owner-todo-issue-text";
import { useDockFull } from "./router-chat-dock-snap";
import { useRouterChatSummary } from "./router-chat-marker";

/**
 * The bar for the open chat. While `owner_todo_v1` is off it touches no query
 * or workspace context, so the chat page behaves as before. agentName names
 * who a decided card waits on.
 */
export function OwnerTodoBar({
  sessionId,
  agentName,
}: {
  sessionId: string | null | undefined;
  agentName?: string | null;
}) {
  const enabled = useFeatureEnabled(OWNER_TODO_FLAG, false);
  if (!enabled || !sessionId) return null;
  return <TodoBook key={sessionId} chatId={sessionId} agentName={agentName ?? null} />;
}

const NO_TODOS: OwnerTodo[] = [];

function TodoBook({ chatId, agentName }: { chatId: string; agentName: string | null }) {
  const wsId = useWorkspaceId();
  const { data } = useOwnerTodoBook(wsId, chatId, { enabled: true });
  // Decided by the owner for Super Agent chats in a browser only (M-1093).
  const superAgent = useRouterChatSummary(chatId) !== null;
  const parts = splitOwnerTodos(data?.enabled ? data.todos : NO_TODOS);
  const now = useClockUntil(Math.max(0, ...parts.decided.map(ownerTodoUndoDeadline)));
  // A card can be undone until its own deadline, shown no longer than the
  // server left: a clock read before the card arrived never stretches it.
  const undoLeft = (todo: OwnerTodo) => Math.min(todo.undo_left_ms, ownerTodoUndoDeadline(todo) - now);
  const settling = parts.decided.filter((todo) => undoLeft(todo) > 0);
  const visible = parts.open.length + settling.length > 0;
  return (
    <CollapsibleSlot slotKey="owner-todo" visible={visible}>
      {visible ? (
        <TodoPanel
          chatId={chatId}
          parts={parts}
          settling={settling}
          undoLeft={undoLeft}
          chatActive={data?.chat_active !== false}
          numbered={data?.book_rules === true}
          placeNumbers={data?.place_numbers === true}
          firstWhole={superAgent && !isDesktopApp()}
          agentName={agentName}
        />
      ) : null}
    </CollapsibleSlot>
  );
}

type Parts = ReturnType<typeof splitOwnerTodos>;

/**
 * Open while any card is open or can still be undone, folded to one line
 * otherwise. Folding or opening it by hand holds until that set of cards
 * changes: a new card opens the bar again.
 */
function useBarOpen(active: OwnerTodo[]): [boolean, (open: boolean) => void] {
  const activeIds = active.map((t) => t.id).join(",");
  const [chosen, setChosen] = useState<{ ids: string; open: boolean } | null>(null);
  const open = chosen && chosen.ids === activeIds ? chosen.open : active.length > 0;
  return [open, (next) => setChosen({ ids: activeIds, open: next })];
}

/**
 * This client's clock, ticking while it is before until, so an undo
 * countdown moves and ends. The first tick comes at once, as the clock read
 * at mount may be old by the time a choice is made.
 */
function useClockUntil(until: number): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (until <= Date.now()) return;
    let timer: ReturnType<typeof setTimeout>;
    const tick = () => {
      const t = Date.now();
      setNow(t);
      if (t < until) timer = setTimeout(tick, 250);
    };
    timer = setTimeout(tick, 0);
    return () => clearTimeout(timer);
  }, [until]);
  return now;
}

/**
 * What the owner is writing on a card, and how many times "other" was pressed
 * since without it (each press moves the cursor to the field again).
 */
type NoteDraft = { text: string; missing: number };

/** Drafts are kept per card revision (draftKey). */
type NoteDrafts = {
  draft: (todo: OwnerTodo) => NoteDraft;
  setText: (todo: OwnerTodo, text: string) => void;
  setMissing: (todo: OwnerTodo) => void;
};

const draftKey = (todo: OwnerTodo) => `${todo.id}:${todo.revision}`;

const EMPTY_DRAFT: NoteDraft = { text: "", missing: 0 };

const NoteDraftsContext = createContext<NoteDrafts>({ draft: () => EMPTY_DRAFT, setText: () => {}, setMissing: () => {} });

/**
 * The words the owner is writing on each card revision, kept by the panel: a
 * card that moves between a row and a whole card, or comes back open at the
 * same revision after an undo, keeps them; a new revision starts empty.
 */
function useNoteDraftsState(): NoteDrafts {
  const [drafts, setDrafts] = useState<Record<string, NoteDraft>>({});
  return {
    draft: (todo) => drafts[draftKey(todo)] ?? EMPTY_DRAFT,
    setText: (todo, text) => setDrafts((d) => ({ ...d, [draftKey(todo)]: { text, missing: 0 } })),
    setMissing: (todo) =>
      setDrafts((d) => {
        const draft = d[draftKey(todo)] ?? EMPTY_DRAFT;
        return { ...d, [draftKey(todo)]: { ...draft, missing: draft.missing + 1 } };
      }),
  };
}

type Caret = { start: number; end: number };

/**
 * What the owner is in the middle of while cards change shape: the caret in
 * the note field they are typing in, handed from a card's row to the same
 * card shown whole (and back) within one commit, and the card they just
 * decided here, so that its undo can be kept in view.
 */
type Held = {
  keepCaret: (key: string, caret: Caret) => void;
  takeCaret: (key: string) => Caret | null;
  dropCaret: () => void;
  choose: (todoId: string) => void;
  takeChosen: (todoId: string) => boolean;
};

function createHeld(): Held {
  let caret: (Caret & { key: string }) | null = null;
  let chosen: string | null = null;
  return {
    keepCaret: (key, at) => {
      caret = { key, ...at };
    },
    takeCaret: (key) => {
      if (caret?.key !== key) return null;
      const at = caret;
      caret = null;
      return at;
    },
    dropCaret: () => {
      caret = null;
    },
    choose: (todoId) => {
      chosen = todoId;
    },
    takeChosen: (todoId) => {
      if (chosen !== todoId) return false;
      chosen = null;
      return true;
    },
  };
}

/** Holds nothing: where every card starts as a row, they behave as before M-1093. */
const NOT_HELD: Held = {
  keepCaret: () => {},
  takeCaret: () => null,
  dropCaret: () => {},
  choose: () => {},
  takeChosen: () => false,
};

const HeldContext = createContext<Held>(NOT_HELD);

function useHeldState(): Held {
  const [held] = useState(createHeld);
  // After the cards' own layout effects: a caret no field took in this
  // commit belongs to a card that is gone, and must not take focus later.
  useLayoutEffect(() => held.dropCaret());
  return held;
}

function TodoPanel({
  chatId,
  parts,
  settling,
  undoLeft,
  chatActive,
  numbered,
  placeNumbers,
  firstWhole,
  agentName,
}: {
  chatId: string;
  parts: Parts;
  settling: OwnerTodo[];
  undoLeft: (todo: OwnerTodo) => number;
  chatActive: boolean;
  numbered: boolean;
  placeNumbers: boolean;
  /** Of several open cards, show the first whole instead of as a row. */
  firstWhole: boolean;
  agentName: string | null;
}) {
  const { t } = useT("router");
  const waiting = parts.decided.filter((todo) => !settling.includes(todo));
  // In the order the cards were written, a card being decided keeping its
  // spot while it can be undone.
  const active = [...parts.open, ...settling].sort(compareOwnerTodosByWriting);
  const [open, setOpen] = useBarOpen(active);
  const [expanded, setExpanded] = useState<string | null>(null);
  const drafts = useNoteDraftsState();
  const held = useHeldState();
  // Going full screen opens the bar, with every open card whole; folding it
  // by hand there still holds.
  const full = useDockFull();
  const [wasFull, setWasFull] = useState(full);
  if (full !== wasFull) {
    setWasFull(full);
    if (full && !open) setOpen(true);
  }
  const whole = full || parts.open.length === 1;
  // Number 1 on the bar.
  const firstOpen = active.find((todo) => todo.status === "open");
  // Numbered from the cache as it is now, like the report a send makes: a
  // choice or an undo patches one cached card before the book is read again.
  const places = ownerTodoNumbers({ place_numbers: placeNumbers, todos: parts.open });
  const numberOf = (todo: OwnerTodo) => (numbered ? (places.get(todo.id) ?? null) : null);
  return (
    <Collapsible
      open={open}
      onOpenChange={setOpen}
      className="rounded-lg border border-surface-border bg-surface text-body text-muted-foreground"
      data-owner-todo-open={parts.open.length}
      data-owner-todo-full={full || undefined}
    >
      <CollapsibleTrigger
        aria-label={t(($) => $.owner_todo.toggle)}
        // What a finger drags the region by (RouterChatDock, M-1094).
        data-owner-todo-summary
        className="flex min-h-11 w-full min-w-0 items-center gap-2 rounded-lg px-3 py-2 text-left outline-none hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring"
      >
        <ChevronRight aria-hidden className={cn("size-4 shrink-0 transition-transform duration-200", open && "rotate-90")} />
        <ListTodo aria-hidden className="size-4 shrink-0 text-brand" />
        <span className="min-w-0 truncate">
          <span className="font-medium text-foreground">{t(($) => $.owner_todo.summary, { n: parts.open.length })}</span>
          {parts.decided.length > 0 ? (
            <>
              <span aria-hidden> · </span>
              <span>{t(($) => $.owner_todo.decided_summary, { n: parts.decided.length })}</span>
            </>
          ) : null}
        </span>
      </CollapsibleTrigger>
      <CollapsibleContent>
        <HeldContext.Provider value={firstWhole ? held : NOT_HELD}>
          <NoteDraftsContext.Provider value={drafts}>
            <div className="flex flex-col gap-2 border-t border-surface-border p-2">
              {!chatActive && parts.open.length > 0 ? (
                <p role="note" className="px-1">
                  {t(($) => $.owner_todo.archived)}
                </p>
              ) : null}
              {active.map((todo) => {
                const number = numberOf(todo);
                if (todo.status === "decided") {
                  return <SettlingCard key={todo.id} chatId={chatId} todo={todo} number={number} leftMs={undoLeft(todo)} />;
                }
                if (whole || (firstWhole && todo === firstOpen)) {
                  return <WholeCard key={`${todo.id}:${todo.revision}`} chatId={chatId} todo={todo} number={number} readOnly={!chatActive} />;
                }
                return (
                  <RowCard
                    key={`${todo.id}:${todo.revision}`}
                    chatId={chatId}
                    todo={todo}
                    number={number}
                    readOnly={!chatActive}
                    open={expanded === todo.id}
                    onOpenChange={(next) => setExpanded(next ? todo.id : null)}
                  />
                );
              })}
              {waiting.length > 0 ? (
                <ul className="flex flex-col gap-0.5">
                  {waiting.map((todo) => (
                    <DecidedRow key={todo.id} todo={todo} agentName={agentName} />
                  ))}
                </ul>
              ) : null}
              {parts.closed.length > 0 ? <History todos={parts.closed} /> : null}
            </div>
          </NoteDraftsContext.Provider>
        </HeldContext.Provider>
      </CollapsibleContent>
    </Collapsible>
  );
}

/** The card's own issue, as a chat message shows it. */
function IssueLink({ todo }: { todo: OwnerTodo }) {
  if (!todo.issue_id || !todo.issue_identifier) return null;
  return <OwnerTodoIssueMention issueId={todo.issue_id} identifier={todo.issue_identifier} />;
}

function Detail({ label, text }: { label: string; text: string }) {
  if (!text) return null;
  return (
    <p className="whitespace-pre-wrap break-words">
      <span className="font-medium text-foreground">{label}</span>
      <span aria-hidden>: </span>
      <IssueKeyText text={text} />
    </p>
  );
}

function KindLabel({ todo }: { todo: OwnerTodo }) {
  const { t } = useT("router");
  if (todo.kind === "decision") return null;
  return (
    <span className="shrink-0 rounded-sm border px-1 text-caption text-foreground" data-owner-todo-kind={todo.kind}>
      {todo.kind === "merge" ? t(($) => $.owner_todo.kind_merge) : t(($) => $.owner_todo.kind_deploy)}
    </span>
  );
}

/** A card's number, approval label and title. */
function CardHeading({ todo, number }: { todo: OwnerTodo; number: number | null }) {
  return (
    <>
      {number !== null ? (
        <span className="shrink-0 font-medium text-foreground tabular-nums" data-owner-todo-number={number}>
          {number}.
        </span>
      ) : null}
      <KindLabel todo={todo} />
      <span className="min-w-0 break-words font-medium text-foreground">
        <IssueKeyText text={todo.title} />
      </span>
    </>
  );
}

/** The small line under a whole card: the issue, what it applies to, the HEAD, what it does not cover. */
function CardFooter({ todo }: { todo: OwnerTodo }) {
  const { t } = useT("router");
  const items: ReactNode[] = [];
  if (todo.issue_id && todo.issue_identifier) items.push(<IssueLink key="issue" todo={todo} />);
  for (const [key, label, text] of [
    ["scope", t(($) => $.owner_todo.scope), todo.scope],
    ["head", t(($) => $.owner_todo.head), todo.head ?? ""],
    ["not_covered", t(($) => $.owner_todo.not_covered), todo.not_covered],
  ] as const) {
    if (text) {
      items.push(
        <span key={key} className="break-words">
          {label}
          <span aria-hidden>: </span>
          <IssueKeyText text={text} />
        </span>,
      );
    }
  }
  if (items.length === 0) return null;
  return (
    <p className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5 text-caption" data-owner-todo-footer>
      {items.map((item, i) => (
        <span key={i} className="flex min-w-0 items-baseline gap-x-2">
          {i > 0 ? <span aria-hidden>·</span> : null}
          {item}
        </span>
      ))}
    </p>
  );
}

function RecommendedBadge() {
  const { t } = useT("router");
  return (
    <span className="shrink-0 rounded-sm bg-brand/10 px-1.5 text-caption font-medium text-brand" data-owner-todo-recommended>
      {t(($) => $.owner_todo.recommended_badge)}
    </span>
  );
}

/**
 * Decides a card at the revision it was shown with, and tells the owner how
 * it went. A choice that reaches the agent once the undo window ends says
 * nothing: the card shows it in place. A refusal because the card changed or
 * was decided meanwhile says so, and the book is read again.
 */
function useDecideFeedback(chatId: string) {
  const { t } = useT("router");
  const wsId = useWorkspaceId();
  const decide = useDecideOwnerTodo(wsId, chatId);
  const held = useContext(HeldContext);
  const decideOn = (todo: OwnerTodo, optionKey: string, note = "") => {
    // As written; blank words are none.
    const words = note.trim() ? note : "";
    held.choose(todo.id);
    void decide.mutateAsync({ todoId: todo.id, optionKey, revision: todo.revision, ...(words ? { note: words } : {}) }).then(
      (res) => {
        if (res.wake === "failed") {
          toast.info(t(($) => $.owner_todo.toast_wake_failed));
        } else if (res.wake === "skipped") {
          // The agent is archived or the owner may no longer run it, so no
          // turn will come by itself to read the choice.
          toast.warning(t(($) => $.owner_todo.toast_wake_skipped));
        }
      },
      (e: unknown) => {
        if (e instanceof ApiError && (e.status === 409 || e.status === 404)) {
          toast.error(t(($) => $.owner_todo.toast_stale));
        } else {
          toast.error(t(($) => $.owner_todo.toast_failed, { error: e instanceof Error ? e.message : String(e) }));
        }
      },
    );
  };
  return { decideOn, pending: decide.isPending };
}

const OPTION_BUTTON =
  "min-h-11 min-w-0 max-w-full rounded-md border border-surface-border bg-background px-3 py-2 text-left break-words text-foreground outline-none hover:bg-accent focus-visible:ring-1 focus-visible:ring-ring disabled:cursor-default disabled:opacity-60";

/**
 * A card's options. whole: full-width buttons, each with its consequence;
 * otherwise compact buttons that wrap beside the title. One press decides.
 * readOnly (an archived chat) lists them with nothing to press.
 */
function Options({
  chatId,
  todo,
  whole,
  readOnly,
}: {
  chatId: string;
  todo: OwnerTodo;
  whole: boolean;
  readOnly: boolean;
}) {
  const { t } = useT("router");
  const recommended = recommendedOptionKey(todo);
  const { decideOn, pending } = useDecideFeedback(chatId);
  const drafts = useContext(NoteDraftsContext);
  const { text } = drafts.draft(todo);
  // "Other" is the owner's own answer: without words there is nothing to send.
  const chooseOther = () => {
    if (text.trim()) decideOn(todo, OWNER_TODO_OTHER_KEY, text);
    else drafts.setMissing(todo);
  };
  const body = (o: OwnerTodo["options"][number]) => (
    <>
      <span className="flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-0.5 font-medium">
        <span className="min-w-0 break-words">
          {o.key}: <IssueKeyText text={o.label} />
        </span>
        {o.key === recommended ? <RecommendedBadge /> : null}
      </span>
      {whole && o.consequence ? (
        <span className="whitespace-pre-wrap break-words text-muted-foreground">
          <IssueKeyText text={o.consequence} />
        </span>
      ) : null}
    </>
  );
  return (
    <ul className={whole ? "flex flex-col gap-1.5" : "flex flex-wrap gap-1.5"}>
      {todo.options.map((o) => (
        <li key={o.key} className={whole ? "min-w-0" : "min-w-0 max-w-full"}>
          {readOnly ? (
            <div className={cn(OPTION_BUTTON, "flex flex-col gap-0.5 border-dashed hover:bg-background", whole && "w-full")}>
              {body(o)}
            </div>
          ) : (
            <button
              type="button"
              disabled={pending}
              aria-busy={pending || undefined}
              data-owner-todo-option={o.key}
              onClick={() => decideOn(todo, o.key, text)}
              className={cn(
                OPTION_BUTTON,
                "flex flex-col gap-0.5",
                whole && "w-full",
                o.key === recommended && "border-brand/60",
              )}
            >
              {body(o)}
            </button>
          )}
        </li>
      ))}
      {readOnly ? null : (
        <li className={whole ? "min-w-0" : "min-w-0 max-w-full"}>
          <button
            type="button"
            disabled={pending}
            aria-busy={pending || undefined}
            data-owner-todo-option={OWNER_TODO_OTHER_KEY}
            onClick={chooseOther}
            className={cn(OPTION_BUTTON, "flex flex-col gap-0.5 border-dashed font-medium", whole && "w-full")}
          >
            {t(($) => $.owner_todo.other_option)}
          </button>
        </li>
      )}
    </ul>
  );
}

/**
 * Under a card's options: what the owner writes with the choice, a note to
 * the option they press or their answer for "other". Pressing "other" with
 * nothing written says so here and moves the cursor here. A card that turns
 * from a row into a whole card while the owner types (the one before it was
 * closed) gets a new field, which takes over the focus and the caret. Nothing
 * on an archived chat, which takes no choice.
 */
function NoteField({ todo, readOnly }: { todo: OwnerTodo; readOnly: boolean }) {
  const { t } = useT("router");
  const drafts = useContext(NoteDraftsContext);
  const { text, missing } = drafts.draft(todo);
  const id = useId();
  const field = useRef<HTMLTextAreaElement>(null);
  const held = useContext(HeldContext);
  const key = draftKey(todo);
  useLayoutEffect(() => {
    const el = field.current;
    if (!el) return;
    const caret = held.takeCaret(key);
    if (caret) {
      el.focus({ preventScroll: true });
      el.setSelectionRange(caret.start, caret.end);
    }
    // The field is still in the document when its layout effects are undone.
    return () => {
      if (document.activeElement === el) held.keepCaret(key, { start: el.selectionStart, end: el.selectionEnd });
    };
  }, [held, key]);
  useEffect(() => {
    if (missing > 0) field.current?.focus();
  }, [missing]);
  if (readOnly) return null;
  return (
    <div className="flex min-w-0 flex-col gap-1" data-owner-todo-note={todo.id}>
      <label htmlFor={id} className="text-caption">
        {t(($) => $.owner_todo.note_label)}
      </label>
      <Textarea
        id={id}
        ref={field}
        value={text}
        maxLength={OWNER_TODO_NOTE_MAX}
        rows={1}
        placeholder={t(($) => $.owner_todo.note_placeholder)}
        aria-invalid={missing > 0 || undefined}
        aria-describedby={missing > 0 ? `${id}-missing` : undefined}
        onChange={(e) => drafts.setText(todo, e.target.value)}
        className="min-h-11 bg-background text-body text-foreground md:text-body"
      />
      {missing > 0 ? (
        <p id={`${id}-missing`} role="alert" className="text-caption text-destructive">
          {t(($) => $.owner_todo.other_needs_words)}
        </p>
      ) : null}
    </div>
  );
}

/**
 * What a card shown whole adds below its title: why, the recommendation,
 * every option with its consequence, then one small line for the issue,
 * scope, HEAD and what it does not cover.
 */
function CardBody({ chatId, todo, readOnly }: { chatId: string; todo: OwnerTodo; readOnly: boolean }) {
  const { t } = useT("router");
  return (
    <>
      <Detail label={t(($) => $.owner_todo.why)} text={todo.why} />
      <Detail label={t(($) => $.owner_todo.recommendation)} text={todo.recommendation} />
      <Options chatId={chatId} todo={todo} whole readOnly={readOnly} />
      <NoteField todo={todo} readOnly={readOnly} />
      <CardFooter todo={todo} />
    </>
  );
}

/** A card shown whole with nothing to fold it: the only open one, the first of several (firstWhole), or every one in full screen. */
function WholeCard({
  chatId,
  todo,
  number,
  readOnly,
}: {
  chatId: string;
  todo: OwnerTodo;
  number: number | null;
  readOnly: boolean;
}) {
  return (
    <section
      aria-label={todo.title}
      className="flex flex-col gap-2 rounded-md border border-surface-border bg-background p-3"
      data-owner-todo={todo.id}
      data-owner-todo-layout="whole"
    >
      <div className="flex min-w-0 items-baseline gap-1.5">
        <CardHeading todo={todo} number={number} />
      </div>
      <CardBody chatId={chatId} todo={todo} readOnly={readOnly} />
    </section>
  );
}

/**
 * One of several open cards: one row, its title and its options. Pressing
 * the title (the whole row up to the options, at least 44px tall) opens the
 * card whole in place, as WholeCard shows it; the panel owns which one.
 */
function RowCard({
  chatId,
  todo,
  number,
  readOnly,
  open,
  onOpenChange,
}: {
  chatId: string;
  todo: OwnerTodo;
  number: number | null;
  readOnly: boolean;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { t } = useT("router");
  return (
    <section
      aria-label={todo.title}
      className="rounded-md border border-surface-border bg-background px-3 py-1.5"
      data-owner-todo={todo.id}
      data-owner-todo-layout={open ? "whole" : "row"}
    >
      <Collapsible open={open} onOpenChange={onOpenChange}>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
          <CollapsibleTrigger
            aria-label={t(($) => $.owner_todo.details, { title: todo.title })}
            className="flex min-h-11 min-w-0 flex-1 basis-48 items-center gap-1.5 rounded-sm text-left outline-none hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring"
          >
            <ChevronRight
              aria-hidden
              className={cn("size-4 shrink-0 transition-transform duration-200", open && "rotate-90")}
            />
            <CardHeading todo={todo} number={number} />
          </CollapsibleTrigger>
          {open ? null : <Options chatId={chatId} todo={todo} whole={false} readOnly={readOnly} />}
        </div>
        {open ? null : (
          <div className="pt-1 pb-1.5">
            <NoteField todo={todo} readOnly={readOnly} />
          </div>
        )}
        <CollapsibleContent>
          <div className="flex flex-col gap-2 pt-1 pb-1.5">
            <CardBody chatId={chatId} todo={todo} readOnly={readOnly} />
          </div>
        </CollapsibleContent>
      </Collapsible>
    </section>
  );
}

/**
 * Takes back a choice on the card, and says so when it came too late: the
 * choice already reached the agent.
 */
function useUndoFeedback(chatId: string) {
  const { t } = useT("router");
  const wsId = useWorkspaceId();
  const undo = useUndoOwnerTodo(wsId, chatId);
  const undoOn = (todo: OwnerTodo) => {
    void undo.mutateAsync({ todoId: todo.id, decidedAt: todo.decided_at ?? "" }).then(undefined, (e: unknown) => {
      if (e instanceof ApiError && e.status === 409) {
        toast.error(t(($) => $.owner_todo.toast_undo_closed));
      } else if (e instanceof ApiError && e.status === 404) {
        toast.error(t(($) => $.owner_todo.toast_stale));
      } else {
        toast.error(t(($) => $.owner_todo.toast_undo_failed, { error: e instanceof Error ? e.message : String(e) }));
      }
    });
  };
  return { undoOn, pending: undo.isPending };
}

/**
 * A card just decided, in place: what was chosen, and an undo counting down
 * its seconds. Decided here, its undo is scrolled into view: a tall card
 * shrinks to this one above the options just pressed while the next card
 * opens whole below. The button is the target, not the card: a long note can
 * make the card taller than the region, with the button at its end.
 */
function SettlingCard({
  chatId,
  todo,
  number,
  leftMs,
}: {
  chatId: string;
  todo: OwnerTodo;
  number: number | null;
  leftMs: number;
}) {
  const { t } = useT("router");
  const { undoOn, pending } = useUndoFeedback(chatId);
  const choice = useChoiceText(todo);
  const held = useContext(HeldContext);
  const undoButton = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => {
    if (held.takeChosen(todo.id)) undoButton.current?.scrollIntoView({ block: "nearest" });
  }, [held, todo.id]);
  return (
    <section
      aria-label={todo.title}
      className="flex flex-wrap items-center gap-x-3 gap-y-1.5 rounded-md border border-brand/40 bg-background px-3 py-1.5"
      data-owner-todo={todo.id}
      data-owner-todo-settling
    >
      <div className="flex min-h-11 min-w-0 flex-1 basis-48 items-center gap-1.5">
        <CardHeading todo={todo} number={number} />
      </div>
      <span role="status" className="min-w-0 break-words font-medium text-foreground">
        <IssueKeyText text={choice} />
        <OwnerNoteMark todo={todo} />
      </span>
      <Button
        ref={undoButton}
        type="button"
        variant="outline"
        className="min-h-11 tabular-nums"
        disabled={pending}
        aria-busy={pending || undefined}
        onClick={() => undoOn(todo)}
      >
        {t(($) => $.owner_todo.undo, { s: Math.max(1, Math.ceil(leftMs / 1000)) })}
      </Button>
    </section>
  );
}

/**
 * A decided card, waiting for the agent: one line, "<title> · 已选 A，等 Mika
 * 处理". It has no number: only open cards are numbered (M-746).
 */
function DecidedRow({ todo, agentName }: { todo: OwnerTodo; agentName: string | null }) {
  const { t } = useT("router");
  const agent = agentName || t(($) => $.owner_todo.the_agent);
  const state =
    todo.chosen_key === OWNER_TODO_OTHER_KEY
      ? t(($) => $.owner_todo.decided_state_own, { answer: todo.owner_note ?? "", agent })
      : t(($) => $.owner_todo.decided_state, { key: todo.chosen_key ?? "", agent });
  return (
    <li className="flex min-w-0 items-center gap-1 px-1 py-1" data-owner-todo-status={todo.status}>
      <span className="min-w-0 truncate" title={todo.title}>
        <span className="font-medium text-foreground">
          <IssueKeyText text={todo.title} />
        </span>
        <span aria-hidden> · </span>
        {state}
        <RecordedMark todo={todo} />
        <OwnerNoteMark todo={todo} />
      </span>
    </li>
  );
}

/** What the owner chose on a card, as its settling line says it: the option, or their own answer. */
function useChoiceText(todo: OwnerTodo): string {
  const { t } = useT("router");
  if (todo.chosen_key === OWNER_TODO_OTHER_KEY) return t(($) => $.owner_todo.own_state, { answer: todo.owner_note ?? "" });
  const label = todo.options.find((o) => o.key === todo.chosen_key)?.label ?? "";
  return t(($) => $.owner_todo.undo_state, { key: todo.chosen_key ?? "", label });
}

/**
 * The note the owner wrote with an option. Their own answer ("other") is the
 * choice itself and is shown as such where the choice is.
 */
function OwnerNoteMark({ todo }: { todo: OwnerTodo }) {
  const { t } = useT("router");
  if (!todo.owner_note || todo.chosen_key === OWNER_TODO_OTHER_KEY) return null;
  return (
    <span data-owner-todo-owner-note>
      <span aria-hidden> · </span>
      <IssueKeyText text={t(($) => $.owner_todo.note_state, { note: todo.owner_note })} />
    </span>
  );
}

function RecordedMark({ todo }: { todo: OwnerTodo }) {
  const { t } = useT("router");
  if (todo.decided_via !== "agent" || !todo.owner_words) return null;
  return (
    <span data-owner-todo-recorded>
      <span aria-hidden> · </span>
      <IssueKeyText text={t(($) => $.owner_todo.recorded, { words: todo.owner_words })} />
    </span>
  );
}

/** One line for an item that is no longer open: what was chosen, and where it stands. */
function ClosedRow({ todo }: { todo: OwnerTodo }) {
  const { t } = useT("router");
  const chosen = todo.options.find((o) => o.key === todo.chosen_key);
  const own = todo.chosen_key === OWNER_TODO_OTHER_KEY;
  const state = todo.status === "acked" ? t(($) => $.owner_todo.acked) : t(($) => $.owner_todo.withdrawn);
  return (
    <li className="flex min-w-0 items-center gap-1 px-1 py-1" data-owner-todo-status={todo.status}>
      <span className="min-w-0 truncate">
        {/* In the line's text, so the chip shares the line's ellipsis instead of crowding it. */}
        <IssueLink todo={todo} />
        <IssueKeyText text={todo.title} />
        {own ? (
          <>
            {" → "}
            <IssueKeyText text={t(($) => $.owner_todo.own_state, { answer: todo.owner_note ?? "" })} />
          </>
        ) : todo.chosen_key ? (
          <>
            {` → ${todo.chosen_key}`}
            {chosen ? (
              <>
                {": "}
                <IssueKeyText text={chosen.label} />
              </>
            ) : null}
          </>
        ) : null}
        <span aria-hidden> · </span>
        {state}
        <RecordedMark todo={todo} />
        <OwnerNoteMark todo={todo} />
      </span>
    </li>
  );
}

function History({ todos }: { todos: OwnerTodo[] }) {
  const { t } = useT("router");
  const [open, setOpen] = useState(false);
  return (
    <Collapsible open={open} onOpenChange={setOpen}>
      <CollapsibleTrigger className="flex min-h-11 items-center gap-1.5 rounded-sm px-1 outline-none hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring">
        <ChevronRight aria-hidden className={cn("size-4 shrink-0 transition-transform duration-200", open && "rotate-90")} />
        {t(($) => $.owner_todo.history, { n: todos.length })}
      </CollapsibleTrigger>
      <CollapsibleContent>
        <ul className="flex flex-col gap-0.5">
          {todos.map((todo) => (
            <ClosedRow key={todo.id} todo={todo} />
          ))}
        </ul>
      </CollapsibleContent>
    </Collapsible>
  );
}
