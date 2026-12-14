// Added by the mouse9527/multica fork (M-898): model API retry rows stay
// visible while a chat task streams (M-316).
//
// Upstream's streaming process fold starts collapsed. A retry ("Model API
// returned HTTP 504 ... retrying") is the progress the user is waiting on, so
// while the task streams the fork renders retry rows below the fold in the
// muted voice; every other step folds as upstream does. Once the task
// settles the retry rows go back into the fold.

import type { ChatTimelineItem } from "@multica/core/chat";
import { isAPIRetryEvent } from "../../common/task-transcript/trace-event-presenter";

/**
 * Split the streaming fold's items into the steps that stay in the fold and
 * the model API retry rows that render outside it, both in their original
 * order.
 */
export function liftAPIRetryRows(fold: ChatTimelineItem[]): {
  fold: ChatTimelineItem[];
  retries: ChatTimelineItem[];
} {
  if (!fold.some(isAPIRetryEvent)) return { fold, retries: [] };
  return {
    fold: fold.filter((item) => !isAPIRetryEvent(item)),
    retries: fold.filter(isAPIRetryEvent),
  };
}

/**
 * The streaming fold header shows the latest step's summary. When that step
 * is a real error it keeps the failure voice, so a collapsed fold does not
 * turn the error the run ended with into muted progress.
 */
export function isFailureStep(item: ChatTimelineItem | undefined): boolean {
  return item?.type === "error" && !isAPIRetryEvent(item);
}
