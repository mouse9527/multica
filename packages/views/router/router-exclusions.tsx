// Added by the mouse9527/multica fork: issue trees left out of a Super Agent's scopes (M-802).

import { useState } from "react";
import { useQueries } from "@tanstack/react-query";
import { toast } from "sonner";
import { useWorkspaceId } from "@multica/core/hooks";
import {
  RouterExcludeNotInScopeError,
  routerExclusionsOptions,
  useExcludeRouterIssue,
  useRemoveRouterExclusion,
  type RouterExclusion,
  type RouterSubscription,
} from "@multica/core/router";
import { Button } from "@multica/ui/components/ui/button";
import { Input } from "@multica/ui/components/ui/input";
import { X } from "@multica/ui/icons";
import { useT } from "../i18n";

function errorText(e: unknown): string {
  return e instanceof Error && e.message ? e.message : String(e);
}

/**
 * The issue trees left out of this Super Agent's scopes. An issue key typed
 * here is excluded, with its sub-issues, from each of the chat's
 * subscriptions that covers it; its events stop reaching this chat. Other
 * Super Agents are not affected.
 */
export function RouterExclusions({ subs, disabled }: { subs: RouterSubscription[]; disabled?: boolean }) {
  const { t } = useT("router");
  const wsId = useWorkspaceId();
  const results = useQueries({ queries: subs.map((s) => routerExclusionsOptions(wsId, s.id)) });
  const exclusions = results.flatMap((r) => r.data ?? []);
  const exclude = useExcludeRouterIssue();
  const remove = useRemoveRouterExclusion();
  const [issue, setIssue] = useState("");
  const busy = disabled || exclude.isPending || remove.isPending;

  const submit = () => {
    const key = issue.trim();
    if (!key) return;
    exclude.mutateAsync({ subscriptionIds: subs.map((s) => s.id), issue: key }).then(
      () => {
        setIssue("");
        toast.success(t(($) => $.toast.excluded, { issue: key }));
      },
      (e: unknown) =>
        toast.error(
          e instanceof RouterExcludeNotInScopeError
            ? t(($) => $.toast.exclude_not_in_scope, { issue: key })
            : t(($) => $.toast.exclude_failed, { issue: key, error: errorText(e) }),
        ),
    );
  };

  const takeBack = (x: RouterExclusion) => {
    const name = x.identifier || t(($) => $.scopes.unknown);
    remove.mutateAsync({ subscriptionId: x.subscription_id, issueId: x.issue_id }).then(
      () => toast.success(t(($) => $.toast.included, { issue: name })),
      (e: unknown) => toast.error(t(($) => $.toast.failed, { error: errorText(e) })),
    );
  };

  return (
    <section className="space-y-2" data-testid="router-exclusions">
      <h3 className="text-body font-medium">{t(($) => $.exclusions.title)}</h3>
      {exclusions.length === 0 ? (
        <p className="text-caption text-muted-foreground">{t(($) => $.exclusions.empty)}</p>
      ) : (
        <ul className="space-y-1">
          {exclusions.map((x) => {
            const name = x.identifier || t(($) => $.scopes.unknown);
            return (
              <li
                key={`${x.subscription_id}:${x.issue_id}`}
                className="flex items-center gap-2 rounded-md border px-2 py-1.5 text-body"
              >
                <span className="min-w-0 flex-1 truncate">
                  <span className="text-muted-foreground">{name}</span> {x.title}
                  {x.reason && <span className="text-caption text-muted-foreground"> · {x.reason}</span>}
                </span>
                <Button
                  variant="ghost"
                  size="icon-xs"
                  aria-label={t(($) => $.exclusions.remove, { issue: name })}
                  disabled={busy}
                  onClick={() => takeBack(x)}
                >
                  <X />
                </Button>
              </li>
            );
          })}
        </ul>
      )}
      <form
        className="flex gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          submit();
        }}
      >
        <Input
          value={issue}
          onChange={(e) => setIssue(e.target.value)}
          placeholder={t(($) => $.exclusions.placeholder)}
          aria-label={t(($) => $.exclusions.placeholder)}
          disabled={busy}
          className="flex-1"
        />
        <Button type="submit" variant="outline" disabled={busy || !issue.trim()}>
          {t(($) => $.exclusions.add)}
        </Button>
      </form>
    </section>
  );
}
