// Added by the mouse9527/multica fork: the batch rules of a chat with the owner's to-do book (M-714).

package agentrouter

// A chat batch of a chat with the owner's to-do book carries the book's rules
// where other chat batches carry routerOwnerDecisions and routerReplyFormat,
// and its quiet rule is judged by cards and decisions instead of by the open
// items a reply lists. The turn note carries the same rules
// (turnOwnerDecisionsBook, turnReplyFormatBook), so a slim batch leaves them
// out as it does the others. Anchor runs have no chat, hence no book.

const ownerTodoGuidePointer = "See \"Owner 待办账本\" in `multica router guide`.\n"

// chatBatchReplyRuleBook is chatBatchReplyRule for a chat with the book.
func chatBatchReplyRuleBook(quiet bool) string {
	if !quiet {
		return chatBatchReplyRule(false)
	}
	return "A reply here notifies the owner unless its first line is exactly `" + QuietReplyMarker + "`. " +
		"When this batch leads you to add, change or withdraw no card in the to-do book and brings no new decision of the owner's to act on, " +
		"start the reply with that line and add at most one short line on what happened; it stays in this chat without notifying them. " +
		"When you add or change a card, or act on a new decision, never use that line: reply plainly, and the owner is notified. " +
		"Do not end the reply with a list of open items: the to-do bar shows them. " +
		"See \"没事可报的批次\" in `multica router guide`.\n"
}

// chatBatchBoundaryBook is chatBatchBoundary for a chat with the book.
func chatBatchBoundaryBook(slim bool) string {
	if slim {
		return chatBatchBoundary(true)
	}
	return routerBoundaryCore + routerSubscribedMeans + routerWakeupSplit +
		turnOwnerDecisionsBook + turnReplyFormatBook + ownerTodoGuidePointer
}
