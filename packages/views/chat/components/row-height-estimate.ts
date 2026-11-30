// mouse9527/multica fork (M-360): the height Virtuoso assumes for a chat row it
// has not measured yet.
//
// Without `defaultItemHeight`, Virtuoso first renders the first loaded message
// on its own and takes its height as the size of every row it has not
// measured. When that message is long — an iterated chat's carryover, a long
// report at the start of the newest page — every other row is estimated
// thousands of pixels tall. Scrolling up measures them one by one; each
// measurement shrinks the list above the reader by about that much, and as
// soon as it shrinks by more than the reader is from the bottom, the browser
// clamps them straight back to the newest message.
//
// A fixed, deliberately small estimate keeps that from happening: rows above
// the reader mostly turn out taller than estimated, which grows the list above
// them (Virtuoso compensates that while the reader scrolls up) instead of
// shrinking it out from under them, and a row shorter than the estimate is off
// by tens of pixels, not thousands. Rows are still measured; only the guess
// for unmeasured ones changes.
export const CHAT_ROW_ESTIMATED_HEIGHT_PX = 80;
