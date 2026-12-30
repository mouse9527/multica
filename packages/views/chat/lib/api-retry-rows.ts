// Added by the mouse9527/multica fork (M-898): model API retry rows stay
// visible while a chat task streams (M-316).
//
// The reader can fold upstream's thinking stream while it runs. A retry
// ("Model API returned HTTP 504 ... retrying") is the progress they wait on, so
// while the task streams the fork renders retry rows below the stream in the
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
