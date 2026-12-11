// Added by the mouse9527/multica fork: issue keys on the owner's to-do bar open their issue (M-764), shown as the chat shows them (M-772).
//
// A card's title, why, recommendation and options name issues by key. Each
// key is found by the comment autolink's rules (preprocessIssueIdentifiers:
// not in code, links, HTML, URLs, file names or paths), reusing its shared
// helpers, and opens its issue when exactly one of the owner's workspaces has
// it. A key that resolves to nothing, or to more than one issue, stays text.
//
// The one difference from the comment autolink: a key's prefix follows the
// server's rule for issue prefixes, 1-10 uppercase letters or digits, so a
// workspace whose prefix starts with a digit (2B-406) is linked too. A token
// shaped like a key that no workspace's prefix matches (1-2) costs no read
// and stays text.
//
// A key whose issue lives in the chat's own workspace is shown the way a chat
// message shows it (IssueMentionCard): the issue chip (status, key, title),
// its preview card on hover, Shift+Click and Preview opening the chat's peek.
// The chip and its card read the current workspace, so a key from another of
// the owner's workspaces keeps a plain link into that workspace.
//
// Keys sit inside the card's buttons (a row's title opens the card, an option
// decides it), so a key's press stops there: it opens the issue and neither
// folds the card nor chooses the option. The preview card is part of the same
// React tree, so a press inside it stops there too.

import { Fragment, type SyntheticEvent } from "react";
import { issueRouteRef, paths, useWorkspaceSlug } from "@multica/core/paths";
import { useOwnerTodoIssueRef } from "@multica/core/router";
import {
  detectLinks,
  findCodeRanges,
  findHtmlTagRanges,
  findMarkdownLinkRanges,
  isInsideCode,
  rangesOverlap,
} from "@multica/ui/markdown/linkify";
import { IssueMentionCard } from "../issues/components/issue-mention-card";
import { AppLink } from "../navigation";

/** A run of text, or an issue key in it. */
export type IssueKeyPart = string | { key: string };

// A standalone key: the server's prefix rule (^[A-Z0-9]{1,10}$), a dash, a number.
const KEY = /(?<![A-Za-z0-9_-])([A-Z0-9]{1,10}-\d+)(?![A-Za-z0-9_-])/g;

/** text split into runs of text and the issue keys in it. */
export function splitIssueKeys(text: string): IssueKeyPart[] {
  if (!/[A-Z0-9]-\d/.test(text)) return text ? [text] : [];
  const codeRanges = findCodeRanges(text);
  const linkRanges = findMarkdownLinkRanges(text);
  const htmlRanges = findHtmlTagRanges(text, codeRanges);
  const detectedLinks = detectLinks(text);
  const parts: IssueKeyPart[] = [];
  const re = new RegExp(KEY);
  let last = 0;
  let m: RegExpExecArray | null;
  while ((m = re.exec(text)) !== null) {
    const key = m[1] ?? "";
    const start = m.index;
    const end = start + key.length;
    const range = { start, end };
    // The same contexts preprocessIssueIdentifiers skips.
    if (isInsideCode(start, codeRanges)) continue;
    if (linkRanges.some((r) => rangesOverlap(range, r))) continue;
    if (htmlRanges.some((r) => rangesOverlap(range, r))) continue;
    if (detectedLinks.some((l) => rangesOverlap(range, l))) continue;
    const after = text[end];
    if (after === "." && /[A-Za-z0-9]/.test(text[end + 1] ?? "")) continue;
    if (after === "/" || text[start - 1] === "/" || text[start - 1] === ".") continue;
    if (start > last) parts.push(text.slice(last, start));
    parts.push({ key });
    last = end;
  }
  if (last === 0) return text ? [text] : [];
  if (last < text.length) parts.push(text.slice(last));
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

/**
 * An issue of the chat's workspace as a chat message shows it: the issue chip
 * with its preview card. identifier, the key the bar already has, names it
 * and addresses its link until the chip's own read of the issue returns, so
 * a press before then opens the key's address, not the id's.
 */
export function OwnerTodoIssueMention({ issueId, identifier }: { issueId: string; identifier: string }) {
  return (
    <span className="inline align-middle" onClick={stop} onAuxClick={stop} data-owner-todo-issue={identifier}>
      <IssueMentionCard issueId={issueId} fallbackLabel={identifier} identifier={identifier} />
    </span>
  );
}

function IssueKey({ identifier }: { identifier: string }) {
  const issue = useOwnerTodoIssueRef(identifier);
  const slug = useWorkspaceSlug();
  if (!issue) return <>{identifier}</>;
  if (issue.slug === slug) return <OwnerTodoIssueMention issueId={issue.id} identifier={issue.identifier} />;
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
