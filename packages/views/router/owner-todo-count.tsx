// Added by the mouse9527/multica fork: open owner to-do cards keep a chat's badge lit (M-733).

import { chatOpenOwnerTodos } from "@multica/core/chat/owner-todo-badge";
import { cn } from "@multica/ui/lib/utils";
import { useOwnerTodoBadgeLabel, type LabelledSession } from "./owner-todo-badge";

/**
 * The open to-do card count of a chat, for the compact chat surfaces (the
 * floating window's session list, the bottom chat bar and its history). It
 * stands apart from the running spinner and the unread dot, so a chat whose
 * agent is at work still shows how many cards wait for the owner. Renders
 * nothing without open cards. `decorative` hides it from assistive tech where
 * the surrounding control already names the count.
 */
export function OwnerTodoCount({
  session,
  decorative = false,
  className,
}: {
  session: LabelledSession;
  decorative?: boolean;
  className?: string;
}) {
  const labelOf = useOwnerTodoBadgeLabel();
  const open = chatOpenOwnerTodos(session);
  if (open === 0) return null;
  const label = labelOf(session) ?? undefined;
  return (
    <span
      data-slot="owner-todo-count"
      aria-label={decorative ? undefined : label}
      aria-hidden={decorative || undefined}
      title={label}
      className={cn(
        // The chat list's unread count badge, one size smaller.
        "inline-flex h-4 min-w-4 shrink-0 items-center justify-center rounded-full bg-[oklch(0.62_0.14_18)] px-1 text-micro font-semibold leading-none text-white tabular-nums",
        className,
      )}
    >
      {open > 99 ? "99+" : open}
    </span>
  );
}
