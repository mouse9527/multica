// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700), approval cards, numbered cards and choices the agent records (M-714), a compact bar that opens on open cards (M-732).
//
// Above the chat's input, in the same column as it (RouterChatDock): how many
// decisions the chat's agent is waiting on and, open by default while any
// card is open, each card with its options. A card shows its number, title
// and options; why, what it does not cover, its scope and HEAD show when the
// owner opens that card. In a chat on the book's rules (`book_rules`,
// owner_todo_all) each open card shows its own number, the one
// `multica todo list` shows and that is never given to another card, so a
// "3B" the owner types names one card for both; the agent records that typed
// choice on any card, approvals included, with no confirmation above the
// input (M-732). Choosing an option on the bar takes a second click, which
// repeats what the choice applies to (the HEAD of an approval included) and
// what it does not cover; the decision then goes to the agent as the owner's
// message. Decided items fold into one line each ("3 号 · 已选 A，等 Mika 处理"),
// marked when the agent recorded the choice from the owner's words. On an
// archived chat the cards are shown but offer no choice, as the server
// refuses one. In a chat on the book's rules the bar shows even with nothing
// open, folded to one line, since replies no longer end with a list of open
// items; a pilot chat with owner_todo_all off keeps the pilot's bar: hidden
// while empty, no numbers. Nothing for chats without the book, or while
// `owner_todo_v1` is off.

import { useState, type ReactNode } from "react";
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
import { Button } from "@multica/ui/components/ui/button";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@multica/ui/components/ui/collapsible";
import { ChevronRight, ListTodo } from "@multica/ui/icons";
import { cn } from "@multica/ui/lib/utils";
import { CollapsibleSlot } from "../chat/components/collapsible-slot";
import { useT } from "../i18n";
import { AppLink } from "../navigation";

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

function TodoBook({ chatId, agentName }: { chatId: string; agentName: string | null }) {
  const wsId = useWorkspaceId();
  const { data } = useOwnerTodoBook(wsId, chatId, { enabled: true });
  const parts = data?.enabled ? splitOwnerTodos(data.todos) : null;
  const rules = data?.book_rules === true;
  const visible = !!parts && (rules || parts.open.length + parts.decided.length > 0);
  return (
    <CollapsibleSlot slotKey="owner-todo" visible={visible}>
      {parts && visible ? (
        <TodoPanel
          chatId={chatId}
          parts={parts}
          chatActive={data?.chat_active !== false}
          numbered={rules}
          agentName={agentName}
        />
      ) : null}
    </CollapsibleSlot>
  );
}

type Parts = ReturnType<typeof splitOwnerTodos>;

/**
 * Open while any card is open, folded to one line otherwise. Folding or
 * opening it by hand holds until the set of open cards changes: a new card
 * opens the bar again.
 */
function useBarOpen(parts: Parts): [boolean, (open: boolean) => void] {
  const openIds = parts.open.map((t) => t.id).join(",");
  const [chosen, setChosen] = useState<{ openIds: string; open: boolean } | null>(null);
  const open = chosen && chosen.openIds === openIds ? chosen.open : parts.open.length > 0;
  return [open, (next) => setChosen({ openIds, open: next })];
}

function TodoPanel({
  chatId,
  parts,
  chatActive,
  numbered,
  agentName,
}: {
  chatId: string;
  parts: Parts;
  chatActive: boolean;
  numbered: boolean;
  agentName: string | null;
}) {
  const { t } = useT("router");
  const [open, setOpen] = useBarOpen(parts);
  const numberOf = (todo: OwnerTodo) => (numbered && todo.number > 0 ? todo.number : null);
  return (
    <Collapsible
      open={open}
      onOpenChange={setOpen}
      className="rounded-lg border border-surface-border bg-surface text-caption text-muted-foreground"
      data-owner-todo-open={parts.open.length}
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
        <div className="flex flex-col gap-1.5 border-t border-surface-border p-1.5">
          {parts.open.length + parts.decided.length === 0 ? <p className="px-1">{t(($) => $.owner_todo.none)}</p> : null}
          {!chatActive && parts.open.length > 0 ? (
            <p role="note" className="px-1">
              {t(($) => $.owner_todo.archived)}
            </p>
          ) : null}
          {parts.open.map((todo) =>
            chatActive ? (
              <TodoCard key={`${todo.id}:${todo.revision}`} chatId={chatId} todo={todo} number={numberOf(todo)} />
            ) : (
              <ReadOnlyCard key={todo.id} todo={todo} number={numberOf(todo)} />
            ),
          )}
          {parts.decided.length > 0 ? (
            <ul className="flex flex-col gap-0.5">
              {parts.decided.map((todo) => (
                <DecidedRow key={todo.id} todo={todo} number={numberOf(todo)} agentName={agentName} />
              ))}
            </ul>
          ) : null}
          {parts.closed.length > 0 ? <History todos={parts.closed} /> : null}
        </div>
      </CollapsibleContent>
    </Collapsible>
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

/**
 * A card: its number, title and what goes below. The title opens the card's
 * details (why, the options' consequences, recommendation, what it does not
 * cover, scope, HEAD, issue), folded by default to keep the bar short. An
 * approval keeps its label beside the title, since a typed choice records it
 * as it stands.
 */
function CardShell({
  todo,
  number,
  children,
}: {
  todo: OwnerTodo;
  number: number | null;
  children: ReactNode;
}) {
  const { t } = useT("router");
  const [details, setDetails] = useState(false);
  return (
    <section
      aria-label={todo.title}
      className="flex flex-col gap-1 rounded-md border border-surface-border bg-background px-2 py-1.5"
      data-owner-todo={todo.id}
    >
      <button
        type="button"
        aria-expanded={details}
        aria-label={t(($) => $.owner_todo.details, { title: todo.title })}
        onClick={() => setDetails((v) => !v)}
        className="flex min-w-0 items-baseline gap-1.5 rounded-sm text-left outline-none hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring"
      >
        <ChevronRight
          aria-hidden
          className={cn("size-3 shrink-0 self-center transition-transform duration-200", details && "rotate-90")}
        />
        {number !== null ? (
          <span className="shrink-0 font-medium text-foreground tabular-nums" data-owner-todo-number={number}>
            {number}.
          </span>
        ) : null}
        <KindLabel todo={todo} />
        <span className="min-w-0 break-words font-medium text-foreground">{todo.title}</span>
      </button>
      {details ? (
        <div className="flex flex-col gap-1 pl-4.5" data-owner-todo-details>
          {todo.issue_id && todo.issue_identifier ? (
            <p>
              <IssueLink todo={todo} />
            </p>
          ) : null}
          <Detail label={t(($) => $.owner_todo.why)} text={todo.why} />
          {todo.options.some((o) => o.consequence) ? (
            <ul className="flex flex-col gap-0.5">
              {todo.options.map((o) =>
                o.consequence ? (
                  <li key={o.key} className="whitespace-pre-wrap break-words">
                    <span className="font-medium text-foreground">{o.key}</span>
                    <span aria-hidden>: </span>
                    {o.consequence}
                  </li>
                ) : null,
              )}
            </ul>
          ) : null}
          <Detail label={t(($) => $.owner_todo.recommendation)} text={todo.recommendation} />
          <Detail label={t(($) => $.owner_todo.not_covered)} text={todo.not_covered} />
          <Detail label={t(($) => $.owner_todo.scope)} text={todo.scope} />
          <Detail label={t(($) => $.owner_todo.head)} text={todo.head ?? ""} />
        </div>
      ) : null}
      {children}
    </section>
  );
}

const OPTION_CLASS =
  "min-w-0 max-w-full rounded-md border border-surface-border px-2 py-0.5 text-left break-words";

/**
 * Decides a card at the revision it was shown with, and tells the owner how
 * it went. Resolves to whether the choice was saved; a refusal because the
 * card changed or was decided meanwhile says so, and the book is read again.
 */
function useDecideFeedback(chatId: string) {
  const { t } = useT("router");
  const wsId = useWorkspaceId();
  const decide = useDecideOwnerTodo(wsId, chatId);
  const decideOn = (todo: OwnerTodo, optionKey: string): Promise<boolean> =>
    decide.mutateAsync({ todoId: todo.id, optionKey, revision: todo.revision }).then(
      (res) => {
        if (res.wake === "failed") {
          toast.info(t(($) => $.owner_todo.toast_wake_failed));
        } else if (res.wake === "skipped") {
          // The agent is archived or the owner may no longer run it, so no
          // turn will come by itself to read the choice.
          toast.warning(t(($) => $.owner_todo.toast_wake_skipped));
        }
        return true;
      },
      (e: unknown) => {
        if (e instanceof ApiError && (e.status === 409 || e.status === 404)) {
          toast.error(t(($) => $.owner_todo.toast_stale));
        } else {
          toast.error(t(($) => $.owner_todo.toast_failed, { error: e instanceof Error ? e.message : String(e) }));
        }
        return false;
      },
    );
  return { decideOn, pending: decide.isPending };
}

/** An open card of an archived chat: what was asked, with nothing to press. */
function ReadOnlyCard({ todo, number }: { todo: OwnerTodo; number: number | null }) {
  return (
    <CardShell todo={todo} number={number}>
      <ul className="flex flex-wrap gap-1">
        {todo.options.map((o) => (
          <li key={o.key} className={cn(OPTION_CLASS, "border-dashed")}>
            <span className="font-medium text-foreground">
              {o.key}: {o.label}
            </span>
          </li>
        ))}
      </ul>
    </CardShell>
  );
}

function TodoCard({ chatId, todo, number }: { chatId: string; todo: OwnerTodo; number: number | null }) {
  const { t } = useT("router");
  const [picked, setPicked] = useState<string | null>(null);
  const option = todo.options.find((o) => o.key === picked) ?? null;
  const { decideOn, pending } = useDecideFeedback(chatId);

  const confirm = () => {
    if (!option) return;
    void decideOn(todo, option.key).then((ok) => {
      if (!ok) setPicked(null);
    });
  };

  return (
    <CardShell todo={todo} number={number}>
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
            <Button type="button" size="xs" disabled={pending} aria-busy={pending} onClick={confirm}>
              {pending ? t(($) => $.owner_todo.deciding) : t(($) => $.owner_todo.confirm)}
            </Button>
            <Button type="button" size="xs" variant="outline" disabled={pending} onClick={() => setPicked(null)}>
              {t(($) => $.owner_todo.cancel)}
            </Button>
          </div>
        </div>
      ) : (
        <ul className="flex flex-wrap gap-1">
          {todo.options.map((o) => (
            <li key={o.key} className="min-w-0 max-w-full">
              <button
                type="button"
                onClick={() => setPicked(o.key)}
                className={cn(
                  OPTION_CLASS,
                  "outline-none hover:bg-accent focus-visible:ring-1 focus-visible:ring-ring",
                )}
              >
                <span className="font-medium text-foreground">
                  {o.key}: {o.label}
                </span>
              </button>
            </li>
          ))}
        </ul>
      )}
    </CardShell>
  );
}

/** A decided card, waiting for the agent: one line, "3 号 · 已选 A，等 Mika 处理". */
function DecidedRow({
  todo,
  number,
  agentName,
}: {
  todo: OwnerTodo;
  number: number | null;
  agentName: string | null;
}) {
  const { t } = useT("router");
  const agent = agentName || t(($) => $.owner_todo.the_agent);
  const state = t(($) => $.owner_todo.decided_state, { key: todo.chosen_key ?? "", agent });
  return (
    <li className="flex min-w-0 items-center gap-1 px-1 py-0.5" data-owner-todo-status={todo.status}>
      <span className="min-w-0 truncate" title={todo.title}>
        {number !== null ? (
          <span className="font-medium text-foreground">{t(($) => $.owner_todo.card_number, { n: number })}</span>
        ) : (
          <span className="font-medium text-foreground">{todo.title}</span>
        )}
        <span aria-hidden> · </span>
        {state}
        {number !== null ? (
          <>
            <span aria-hidden> · </span>
            {todo.title}
          </>
        ) : null}
        <RecordedMark todo={todo} />
      </span>
    </li>
  );
}

function RecordedMark({ todo }: { todo: OwnerTodo }) {
  const { t } = useT("router");
  if (todo.decided_via !== "agent" || !todo.owner_words) return null;
  return (
    <span data-owner-todo-recorded>
      <span aria-hidden> · </span>
      {t(($) => $.owner_todo.recorded, { words: todo.owner_words })}
    </span>
  );
}

/** One line for an item that is no longer open: what was chosen, and where it stands. */
function ClosedRow({ todo }: { todo: OwnerTodo }) {
  const { t } = useT("router");
  const chosen = todo.options.find((o) => o.key === todo.chosen_key);
  const state = todo.status === "acked" ? t(($) => $.owner_todo.acked) : t(($) => $.owner_todo.withdrawn);
  return (
    <li className="flex min-w-0 items-center gap-1 px-1 py-0.5" data-owner-todo-status={todo.status}>
      <IssueLink todo={todo} />
      <span className="min-w-0 truncate">
        {todo.title}
        {todo.chosen_key ? ` → ${todo.chosen_key}${chosen ? `: ${chosen.label}` : ""}` : ""}
        <span aria-hidden> · </span>
        {state}
        <RecordedMark todo={todo} />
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
