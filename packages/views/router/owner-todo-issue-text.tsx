// Added by the mouse9527/multica fork: issue keys on the owner's to-do bar open their issue (M-764).
//
// A card's title, why, recommendation and options name issues by key. Each
// key is found the way comments find them (preprocessIssueIdentifiers: not in
// code, URLs or paths) and opens its issue in whichever of the owner's
// workspaces has it. A key that resolves to nothing stays text.
//
// Keys sit inside the card's buttons (a row's title opens the card, an option
// decides it), so a key's press stops there: it opens the issue and neither
// folds the card nor chooses the option.

import { Fragment, type SyntheticEvent } from "react";
import { issueRouteRef, paths } from "@multica/core/paths";
import { useOwnerTodoIssueRef } from "@multica/core/router";
import { preprocessIssueIdentifiers } from "@multica/ui/markdown/issue-identifiers";
import { AppLink } from "../navigation";

/** A run of text, or an issue key in it. */
export type IssueKeyPart = string | { key: string };

// The link preprocessIssueIdentifiers writes around each key it finds.
const KEY_LINK = /\[([A-Z][A-Z0-9]*-\d+)\]\(mention:\/\/issue\/\1\)/g;

/** text split into runs of text and the issue keys in it. */
export function splitIssueKeys(text: string): IssueKeyPart[] {
  const marked = preprocessIssueIdentifiers(text);
  if (marked === text) return text ? [text] : [];
  const parts: IssueKeyPart[] = [];
  const re = new RegExp(KEY_LINK);
  let last = 0;
  let m: RegExpExecArray | null;
  while ((m = re.exec(marked)) !== null) {
    if (m.index > last) parts.push(marked.slice(last, m.index));
    parts.push({ key: m[1] ?? "" });
    last = m.index + m[0].length;
  }
  if (last < marked.length) parts.push(marked.slice(last));
  return parts;
}

/** text with each issue key in it opening its issue. */
export function IssueKeyText({ text }: { text: string }) {
  return (
    <>
      {splitIssueKeys(text).map((part, i) =>
        typeof part === "string" ? <Fragment key={i}>{part}</Fragment> : <IssueKey key={i} identifier={part.key} />,
      )}
    </>
  );
}

const stop = (e: SyntheticEvent) => e.stopPropagation();

function IssueKey({ identifier }: { identifier: string }) {
  const issue = useOwnerTodoIssueRef(identifier);
  if (!issue) return <>{identifier}</>;
  return (
    <AppLink
      href={paths.workspace(issue.slug).issueDetail(issueRouteRef(issue))}
      onClick={stop}
      onAuxClick={stop}
      className="rounded-sm text-foreground underline decoration-muted-foreground/60 underline-offset-2 outline-none hover:decoration-foreground focus-visible:ring-1 focus-visible:ring-ring"
      data-owner-todo-issue={issue.identifier}
    >
      {identifier}
    </AppLink>
  );
}
