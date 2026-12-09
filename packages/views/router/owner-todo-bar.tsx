// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700), approval cards, numbered cards and choices the agent records (M-714).
//
// Above the chat's input: how many decisions the chat's agent is waiting on,
// and on demand each card with its options. In a chat on the book's rules
// (`book_rules`, owner_todo_all) each open card shows its own number, the one
// `multica todo list` shows and that is never given to another card, so a
// "3B" the owner types names one card for both. Choosing an option takes a second
// confirmation, which repeats what the choice applies to (the HEAD of an
// approval included) and what it does not cover; the decision then goes to
// the agent as the owner's message. Decided items fold into one line each,
// marked when the agent recorded the choice from the owner's words. On an
// archived chat the cards are shown but offer no choice, as the server
// refuses one. In a chat on the book's rules the bar shows even with nothing
// open, since replies no longer end with a list of open items; a pilot chat
// with owner_todo_all off keeps the pilot's bar: hidden while empty, no
// numbers. Nothing for chats without the book, or while `owner_todo_v1` is off.
// While an open card is on screen (bar open, card in view, page visible) the
// bar notes its revision as looked at (ownerTodoSightings), which is what a
// typed choice is checked against: the chat input reports a card as
// confirmed only when the owner had looked at its revision before writing.

import { useEffect, useRef, useState, type ReactNode, type RefObject } from "react";
import { toast } from "sonner";
import { ApiError } from "@multica/core/api";
import { useFeatureEnabled } from "@multica/core/config";
import { useWorkspaceId } from "@multica/core/hooks";
import { issueRouteRef, useWorkspacePaths } from "@multica/core/paths";
import {
  OWNER_TODO_FLAG,
  splitOwnerTodos,
  useDecideOwnerTodo,
  useOwnerTodoBook,
  type OwnerTodo,
} from "@multica/core/router";
import { ownerTodoSightingKey, ownerTodoSightings } from "@multica/core/router/owner-todo-view";
import { Button } from "@multica/ui/components/ui/button";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@multica/ui/components/ui/collapsible";
import { ChevronRight, ListTodo } from "@multica/ui/icons";
import { cn } from "@multica/ui/lib/utils";
import { CollapsibleSlot } from "../chat/components/collapsible-slot";
import { useT } from "../i18n";
import { AppLink } from "../navigation";

/**
 * The bar for the open chat. While `owner_todo_v1` is off it touches no query
 * or workspace context, so the chat page behaves as before.
 */
export function OwnerTodoBar({ sessionId }: { sessionId: string | null | undefined }) {
  const enabled = useFeatureEnabled(OWNER_TODO_FLAG, false);
  if (!enabled || !sessionId) return null;
  return <TodoBook key={sessionId} chatId={sessionId} />;
}

function TodoBook({ chatId }: { chatId: string }) {
  const wsId = useWorkspaceId();
  const { data } = useOwnerTodoBook(wsId, chatId, { enabled: true });
  const parts = data?.enabled ? splitOwnerTodos(data.todos) : null;
  const rules = data?.book_rules === true;
  const visible = !!parts && (rules || parts.open.length + parts.decided.length > 0);
  return (
    <CollapsibleSlot slotKey="owner-todo" visible={visible}>
      {parts && visible ? (
        <TodoPanel chatId={chatId} parts={parts} chatActive={data?.chat_active !== false} numbered={rules} />
      ) : null}
    </CollapsibleSlot>
  );
}

type Parts = ReturnType<typeof splitOwnerTodos>;

function TodoPanel({
  chatId,
  parts,
  chatActive,
  numbered,
}: {
  chatId: string;
  parts: Parts;
  chatActive: boolean;
  numbered: boolean;
}) {
  const { t } = useT("router");
  const [open, setOpen] = useState(false);
  return (
    <div className="px-4 pb-2" data-owner-todo-open={parts.open.length}>
      <Collapsible
        open={open}
        onOpenChange={setOpen}
        className="rounded-lg border bg-muted/40 text-caption text-muted-foreground"
      >
        <CollapsibleTrigger
          aria-label={t(($) => $.owner_todo.toggle)}
          className="flex w-full min-w-0 items-center gap-1.5 rounded-lg py-1.5 pr-2 pl-2 text-left outline-none hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring"
        >
          <ChevronRight
            aria-hidden
            className={cn("size-3.5 shrink-0 transition-transform duration-200", open && "rotate-90")}
          />
          <ListTodo aria-hidden className="size-3.5 shrink-0 text-brand" />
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
          <div className="flex max-h-96 flex-col gap-2 overflow-y-auto border-t p-2" data-owner-todo-list>
            {parts.open.length + parts.decided.length === 0 ? <p>{t(($) => $.owner_todo.none)}</p> : null}
            {!chatActive && parts.open.length > 0 ? <p role="note">{t(($) => $.owner_todo.archived)}</p> : null}
            {parts.open.map((todo) => {
              const number = numbered && todo.number > 0 ? todo.number : null;
              return chatActive ? (
                <TodoCard key={`${todo.id}:${todo.revision}`} chatId={chatId} todo={todo} number={number} />
              ) : (
                <ReadOnlyCard key={todo.id} todo={todo} number={number} />
              );
            })}
            {parts.decided.length > 0 ? (
              <ul className="flex flex-col gap-0.5">
                {parts.decided.map((todo) => (
                  <ClosedRow key={todo.id} todo={todo} />
                ))}
              </ul>
            ) : null}
            {parts.closed.length > 0 ? <History todos={parts.closed} /> : null}
          </div>
        </CollapsibleContent>
      </Collapsible>
    </div>
  );
}

function IssueLink({ todo }: { todo: OwnerTodo }) {
  const paths = useWorkspacePaths();
  if (!todo.issue_id || !todo.issue_identifier) return null;
  return (
    <AppLink
      href={paths.issueDetail(issueRouteRef({ id: todo.issue_id, identifier: todo.issue_identifier }))}
      className="shrink-0 rounded-sm font-medium text-foreground tabular-nums outline-none hover:underline focus-visible:ring-1 focus-visible:ring-ring"
    >
      {todo.issue_identifier}
    </AppLink>
  );
}

function Detail({ label, text }: { label: string; text: string }) {
  if (!text) return null;
  return (
    <p className="whitespace-pre-wrap break-words">
      <span className="font-medium text-foreground">{label}</span>
      <span aria-hidden>: </span>
      {text}
    </p>
  );
}

function KindLabel({ todo }: { todo: OwnerTodo }) {
  const { t } = useT("router");
  if (todo.kind === "decision") return null;
  return (
    <span className="shrink-0 rounded-sm border px-1 text-foreground" data-owner-todo-kind={todo.kind}>
      {todo.kind === "merge" ? t(($) => $.owner_todo.kind_merge) : t(($) => $.owner_todo.kind_deploy)}
    </span>
  );
}

/** How much of a card must be in view for the owner to be looking at it. */
const IN_VIEW_RATIO = 0.9;

/**
 * Notes the card's revision in ownerTodoSightings while it is on screen: in
 * the open bar's list, at least IN_VIEW_RATIO of it in view (or filling that
 * much of the list when it is taller), and the page visible. Without
 * IntersectionObserver nothing is noted, so no typed choice is recorded.
 */
function useOwnerTodoSighting(chatId: string, todo: OwnerTodo): RefObject<HTMLElement | null> {
  const wsId = useWorkspaceId();
  const ref = useRef<HTMLElement | null>(null);
  useEffect(() => {
    const el = ref.current;
    if (!el || typeof IntersectionObserver === "undefined" || typeof document === "undefined") return;
    const key = ownerTodoSightingKey(wsId, chatId, todo.id);
    let inView = false;
    const update = () => {
      if (inView && document.visibilityState === "visible") ownerTodoSightings.show(key, todo.revision, Date.now());
      else ownerTodoSightings.hide(key, Date.now());
    };
    const observer = new IntersectionObserver(
      (entries) => {
        for (const e of entries) {
          const listHeight = e.rootBounds?.height ?? 0;
          inView =
            e.isIntersecting &&
            (e.intersectionRatio >= IN_VIEW_RATIO ||
              (listHeight > 0 && e.intersectionRect.height >= listHeight * IN_VIEW_RATIO));
        }
        update();
      },
      { root: el.closest("[data-owner-todo-list]"), threshold: [0, 0.5, IN_VIEW_RATIO, 1] },
    );
    observer.observe(el);
    document.addEventListener("visibilitychange", update);
    return () => {
      observer.disconnect();
      document.removeEventListener("visibilitychange", update);
      ownerTodoSightings.hide(key, Date.now());
    };
  }, [wsId, chatId, todo.id, todo.revision]);
  return ref;
}

function CardShell({
  todo,
  number,
  cardRef,
  children,
}: {
  todo: OwnerTodo;
  number: number | null;
  cardRef?: RefObject<HTMLElement | null>;
  children: ReactNode;
}) {
  const { t } = useT("router");
  return (
    <section
      ref={cardRef}
      aria-label={todo.title}
      className="flex flex-col gap-1.5 rounded-md border bg-background p-2"
      data-owner-todo={todo.id}
    >
      <div className="flex min-w-0 items-baseline gap-1.5">
        {number !== null ? (
          <span className="shrink-0 font-medium text-foreground tabular-nums" data-owner-todo-number={number}>
            {number}.
          </span>
        ) : null}
        <KindLabel todo={todo} />
        <IssueLink todo={todo} />
        <span className="min-w-0 break-words font-medium text-foreground">{todo.title}</span>
      </div>
      <Detail label={t(($) => $.owner_todo.why)} text={todo.why} />
      {children}
    </section>
  );
}

function CardFacts({ todo }: { todo: OwnerTodo }) {
  const { t } = useT("router");
  return (
    <>
      <Detail label={t(($) => $.owner_todo.recommendation)} text={todo.recommendation} />
      <Detail label={t(($) => $.owner_todo.not_covered)} text={todo.not_covered} />
      <Detail label={t(($) => $.owner_todo.scope)} text={todo.scope} />
      <Detail label={t(($) => $.owner_todo.head)} text={todo.head ?? ""} />
    </>
  );
}

/** An open card of an archived chat: what was asked, with nothing to press. */
function ReadOnlyCard({ todo, number }: { todo: OwnerTodo; number: number | null }) {
  return (
    <CardShell todo={todo} number={number}>
      <ul className="flex flex-col gap-1">
        {todo.options.map((o) => (
          <li key={o.key} className="flex flex-col gap-0.5 rounded-md border border-dashed px-2 py-1">
            <span className="font-medium text-foreground">
              {o.key}: {o.label}
            </span>
            {o.consequence ? <span className="whitespace-pre-wrap break-words">{o.consequence}</span> : null}
          </li>
        ))}
      </ul>
      <CardFacts todo={todo} />
    </CardShell>
  );
}

function TodoCard({ chatId, todo, number }: { chatId: string; todo: OwnerTodo; number: number | null }) {
  const { t } = useT("router");
  const wsId = useWorkspaceId();
  const decide = useDecideOwnerTodo(wsId, chatId);
  const [picked, setPicked] = useState<string | null>(null);
  const option = todo.options.find((o) => o.key === picked) ?? null;
  const cardRef = useOwnerTodoSighting(chatId, todo);

  const confirm = () => {
    if (!option) return;
    decide.mutateAsync({ todoId: todo.id, optionKey: option.key, revision: todo.revision }).then(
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
        setPicked(null);
        if (e instanceof ApiError && (e.status === 409 || e.status === 404)) {
          toast.error(t(($) => $.owner_todo.toast_stale));
          return;
        }
        toast.error(t(($) => $.owner_todo.toast_failed, { error: e instanceof Error ? e.message : String(e) }));
      },
    );
  };

  return (
    <CardShell todo={todo} number={number} cardRef={cardRef}>
      {option ? (
        <div className="flex flex-col gap-1.5 rounded-md bg-muted/60 p-2" role="group" aria-live="polite">
          <p className="font-medium text-foreground">
            {t(($) => $.owner_todo.confirm_title, { key: option.key, label: option.label })}
          </p>
          {option.consequence ? <p className="whitespace-pre-wrap break-words">{option.consequence}</p> : null}
          <Detail label={t(($) => $.owner_todo.scope)} text={todo.scope} />
          <Detail label={t(($) => $.owner_todo.head)} text={todo.head ?? ""} />
          <Detail label={t(($) => $.owner_todo.not_covered)} text={todo.not_covered} />
          <div className="flex gap-1.5">
            <Button
              type="button"
              size="xs"
              disabled={decide.isPending}
              aria-busy={decide.isPending}
              onClick={confirm}
            >
              {decide.isPending ? t(($) => $.owner_todo.deciding) : t(($) => $.owner_todo.confirm)}
            </Button>
            <Button
              type="button"
              size="xs"
              variant="outline"
              disabled={decide.isPending}
              onClick={() => setPicked(null)}
            >
              {t(($) => $.owner_todo.cancel)}
            </Button>
          </div>
        </div>
      ) : (
        <>
          <ul className="flex flex-col gap-1">
            {todo.options.map((o) => (
              <li key={o.key}>
                <button
                  type="button"
                  onClick={() => setPicked(o.key)}
                  className="flex w-full flex-col items-start gap-0.5 rounded-md border px-2 py-1 text-left outline-none hover:bg-accent focus-visible:ring-1 focus-visible:ring-ring"
                >
                  <span className="font-medium text-foreground">
                    {o.key}: {o.label}
                  </span>
                  {o.consequence ? <span className="whitespace-pre-wrap break-words">{o.consequence}</span> : null}
                </button>
              </li>
            ))}
          </ul>
          <CardFacts todo={todo} />
        </>
      )}
    </CardShell>
  );
}

/** One line for an item that is no longer open: what was chosen, and where it stands. */
function ClosedRow({ todo }: { todo: OwnerTodo }) {
  const { t } = useT("router");
  const chosen = todo.options.find((o) => o.key === todo.chosen_key);
  const state =
    todo.status === "decided"
      ? t(($) => $.owner_todo.waiting)
      : todo.status === "acked"
        ? t(($) => $.owner_todo.acked)
        : t(($) => $.owner_todo.withdrawn);
  return (
    <li className="flex min-w-0 items-center gap-1 px-1 py-0.5" data-owner-todo-status={todo.status}>
      <IssueLink todo={todo} />
      <span className="min-w-0 truncate">
        {todo.title}
        {todo.chosen_key ? ` → ${todo.chosen_key}${chosen ? `: ${chosen.label}` : ""}` : ""}
        <span aria-hidden> · </span>
        {state}
        {todo.decided_via === "agent" && todo.owner_words ? (
          <span data-owner-todo-recorded>
            <span aria-hidden> · </span>
            {t(($) => $.owner_todo.recorded, { words: todo.owner_words })}
          </span>
        ) : null}
      </span>
    </li>
  );
}

function History({ todos }: { todos: OwnerTodo[] }) {
  const { t } = useT("router");
  const [open, setOpen] = useState(false);
  return (
    <Collapsible open={open} onOpenChange={setOpen}>
      <CollapsibleTrigger className="flex items-center gap-1 rounded-sm px-1 py-0.5 outline-none hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring">
        <ChevronRight
          aria-hidden
          className={cn("size-3 shrink-0 transition-transform duration-200", open && "rotate-90")}
        />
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
