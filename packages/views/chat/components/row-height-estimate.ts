// mouse9527/multica fork (M-360): the height Virtuoso assumes for a chat row it
// has not measured yet.
//
// Without `defaultItemHeight`, Virtuoso takes the FIRST row it measures as the
// size of every row it has not measured. The chat opens at the newest message,
// so that is the last row, measured once on its first frame — and a row can be
// far taller on that frame than it settles at (a long answer renders in full
// before its transcript arrives and folds it), or simply be several screens
// long. Every older row is then estimated at that height. Scrolling up measures
// them one by one, each measurement shrinks the list above the reader by about
// that much, and as soon as it shrinks by more than the reader is from the
// bottom the browser clamps them straight back to the newest message.
//
// A fixed, deliberately small estimate keeps that from happening: rows above
// the reader can only turn out taller than estimated, which grows the list
// above them instead of shrinking it out from under them (Virtuoso compensates
// growth while the reader scrolls up, `hold-reading-position.ts` when they have
// stopped). Rows are still measured; only the guess for unmeasured ones changes.
export const CHAT_ROW_ESTIMATED_HEIGHT_PX = 80;
