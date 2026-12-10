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
// A merge or deploy approval is never recorded from typed words, nor a card
// the agent changed after writing it, which the owner may have read at an
// older version: while the draft in the chat's input is a plain choice naming
// one ("1A"), the bar shows that card's version, HEAD and chosen option above
// itself, open or folded, and only the owner's confirmation there decides it,
// at the version shown.
// If the card changes meanwhile the panel shows the new version as a new
// control and says so, so a click begun on the old version never confirms the
// new one; a confirmation the server refuses as stale leaves the current card
// shown. A draft the owner edited after confirming, or one with an attachment,
// is kept.

import { useState, type ReactNode } from "react";
import { toast } from "sonner";
import { ApiError } from "@multica/core/api";
import { useChatStore } from "@multica/core/chat";
import { useFeatureEnabled } from "@multica/core/config";
import { useWorkspaceId } from "@multica/core/hooks";
import { issueRouteRef, useWorkspacePaths } from "@multica/core/paths";
import {
  OWNER_TODO_FLAG,
  ownerTodoTypedConfirms,
  splitOwnerTodos,
  useDecideOwnerTodo,
  useOwnerTodoBook,
  type OwnerTodo,
  type OwnerTodoOption,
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
    <div className="flex flex-col gap-2 px-4 pb-2" data-owner-todo-open={parts.open.length}>
      {chatActive && numbered ? <TypedConfirms chatId={chatId} /> : null}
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
          <div className="flex max-h-96 flex-col gap-2 overflow-y-auto border-t p-2">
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
  return (
    <section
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

/**
 * The cards the chat's draft chooses that the owner confirms themselves
 * (approvals, and cards changed since they were written): typing one records
 * nothing and the draft is not sent. Once the
 * last of them is confirmed, the draft is cleared, but only when it chooses
 * nothing else, the owner has not edited it since confirming, and it holds
 * no attachment.
 */
function TypedConfirms({ chatId }: { chatId: string }) {
  const { t } = useT("router");
  const wsId = useWorkspaceId();
  const { data } = useOwnerTodoBook(wsId, chatId, { enabled: true });
  const draft = useChatStore((s) => s.inputDrafts[chatId] ?? "");
  const { confirms, others } = ownerTodoTypedConfirms(data, draft);
  // The version of each card the panel first showed, so a newer one is
  // pointed out; forgotten once the panel closes.
  const [firstShown, setFirstShown] = useState<Record<string, number>>({});
  const unseen = confirms.filter((a) => firstShown[a.todo.id] === undefined);
  if (unseen.length > 0) {
    setFirstShown((prev) => ({ ...prev, ...Object.fromEntries(unseen.map((a) => [a.todo.id, a.todo.revision])) }));
  } else if (confirms.length === 0 && Object.keys(firstShown).length > 0) {
    setFirstShown({});
  }
  if (confirms.length === 0) return null;
  const clearable = !others && confirms.length === 1;
  const onDecided = (draftAtConfirm: string) => {
    if (!clearable) return;
    const store = useChatStore.getState();
    // clearInputDraft drops the chat's attachments too: never clear while
    // any are there, such as a file picked while the confirmation was on its
    // way, whose upload registers before the text changes.
    if ((store.inputDraftAttachments[chatId]?.length ?? 0) > 0) return;
    if ((store.inputDrafts[chatId] ?? "") === draftAtConfirm) store.clearInputDraft(chatId);
  };
  return (
    <section
      aria-label={t(($) => $.owner_todo.typed_title)}
      className="flex flex-col gap-2 rounded-lg border border-brand/40 bg-background p-2 text-caption text-muted-foreground"
      data-owner-todo-typed-confirms
    >
      <p className="font-medium text-foreground">{t(($) => $.owner_todo.typed_title)}</p>
      {confirms.map(({ todo, key }) => (
        // Keyed by version: a new version is a new control, so an
        // interaction begun on the old one (a press not yet released) never
        // lands on it, and the new version takes its own confirmation.
        <TypedConfirm
          key={`${todo.id}:${todo.revision}`}
          chatId={chatId}
          todo={todo}
          optionKey={key}
          changed={firstShown[todo.id] !== undefined && firstShown[todo.id] !== todo.revision}
          onDecided={onDecided}
        />
      ))}
    </section>
  );
}

function TypedConfirm({
  chatId,
  todo,
  optionKey,
  changed,
  onDecided,
}: {
  chatId: string;
  todo: OwnerTodo;
  optionKey: string;
  changed: boolean;
  onDecided: (draftAtConfirm: string) => void;
}) {
  const { t } = useT("router");
  const { decideOn, pending } = useDecideFeedback(chatId);
  // The card as this control shows it: what it shows is what it confirms.
  const [shown] = useState(todo);
  const option: OwnerTodoOption | undefined = shown.options.find((o) => o.key === optionKey);
  if (!option) return null;
  const confirm = () => {
    if (todo.revision !== shown.revision) return;
    const draftAtConfirm = useChatStore.getState().inputDrafts[chatId] ?? "";
    void decideOn(shown, option.key).then((ok) => {
      if (ok) onDecided(draftAtConfirm);
    });
  };
  return (
    <div
      role="group"
      aria-label={shown.title}
      aria-live="polite"
      className="flex flex-col gap-1 rounded-md bg-muted/60 p-2"
      data-owner-todo-typed={shown.id}
      data-owner-todo-revision={shown.revision}
    >
      {changed ? (
        <p role="note" className="font-medium text-foreground">
          {t(($) => $.owner_todo.typed_changed)}
        </p>
      ) : null}
      {shown.kind === "decision" ? (
        <p role="note">{t(($) => $.owner_todo.typed_revised)}</p>
      ) : null}
      <div className="flex min-w-0 items-baseline gap-1.5">
        {shown.number > 0 ? (
          <span className="shrink-0 font-medium text-foreground tabular-nums">{shown.number}.</span>
        ) : null}
        <KindLabel todo={shown} />
        <IssueLink todo={shown} />
        <span className="min-w-0 break-words font-medium text-foreground">{shown.title}</span>
      </div>
      <Detail label={t(($) => $.owner_todo.revision)} text={String(shown.revision)} />
      <Detail label={t(($) => $.owner_todo.head)} text={shown.head ?? ""} />
      <Detail label={t(($) => $.owner_todo.scope)} text={shown.scope} />
      <p className="font-medium text-foreground">
        {t(($) => $.owner_todo.confirm_title, { key: option.key, label: option.label })}
      </p>
      {option.consequence ? <p className="whitespace-pre-wrap break-words">{option.consequence}</p> : null}
      <Detail label={t(($) => $.owner_todo.not_covered)} text={shown.not_covered} />
      <div className="flex gap-1.5">
        <Button type="button" size="xs" disabled={pending} aria-busy={pending} onClick={confirm}>
          {pending ? t(($) => $.owner_todo.deciding) : t(($) => $.owner_todo.confirm)}
        </Button>
      </div>
    </div>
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
            <Button
              type="button"
              size="xs"
              disabled={pending}
              aria-busy={pending}
              onClick={confirm}
            >
              {pending ? t(($) => $.owner_todo.deciding) : t(($) => $.owner_todo.confirm)}
            </Button>
            <Button
              type="button"
              size="xs"
              variant="outline"
              disabled={pending}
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
