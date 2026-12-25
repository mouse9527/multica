// Added by the mouse9527/multica fork: chat batches without what the session already has, and a batch's events for the chat carryover (M-1113).

package agentrouter

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/multica-ai/multica/server/pkg/protocol"
)

// A chat batch is always written into the chat whole. When its turn is
// claimed and resumes a provider session that already read earlier batches,
// the claim hands the daemon a second, short form next to the whole one
// (chat_resume_message): the rules are not repeated, the open issues are only
// the ones that changed since the subscription's previous batch, and the state
// is only its revision and commands while it has not changed. The daemon
// renders the short form only for a turn that really resumes the session; a
// turn that starts a new session, also after a refused resume, gets the whole
// batch.
//
// What the session has is never remembered separately, it is read back from
// the chat: see ResumedChatBatch, also for the one thing taken on trust, a run
// that does not report compaction. Anything else that cannot be proven falls
// back to the whole batch.

const (
	// FlagBatchDelta is the feature flag (FF_ROUTER_BATCH_DELTA). It only takes
	// effect with router_chat on, and is read on every claim. Like FlagBatchSlim
	// it is declared here so the upstream flag file stays untouched.
	FlagBatchDelta = "router_batch_delta"

	batchHeadPrefix    = "Super Agent batch for subscription "
	batchEventsHeading = "Events, oldest first:\n"
	batchIssuesHeading = "\nOpen issues in scope ("
	batchStateHeading  = "\nState (revision "
)

// batchSections is a chat batch cut at the headings buildNote writes. The
// sections in order are the batch, byte for byte.
type batchSections struct {
	subscriptionID string
	// head is the label and the line naming the subscription.
	head string
	// rules is the fixed text up to the events.
	rules string
	// events also holds the overlaps and the hold preview.
	events string
	issues string
	state  string
}

func splitChatBatch(content string) (batchSections, bool) {
	var s batchSections
	rest, ok := strings.CutPrefix(content, RouterBatchLabel+"\n"+batchHeadPrefix)
	if !ok {
		return s, false
	}
	if s.subscriptionID, _, ok = strings.Cut(rest, " ("); !ok {
		return s, false
	}
	eol := strings.Index(rest, "\n")
	if eol < 0 {
		return s, false
	}
	s.head, rest = content[:len(content)-len(rest)+eol+1], rest[eol+1:]
	cut := func(heading string, keep int) (string, bool) {
		i := strings.Index(rest, heading)
		if i < 0 {
			return "", false
		}
		part := rest[:i+keep]
		rest = rest[i+keep:]
		return part, true
	}
	if s.rules, ok = cut("\n\n"+batchEventsHeading, 2); !ok {
		return s, false
	}
	if s.events, ok = cut(batchIssuesHeading, 0); !ok {
		return s, false
	}
	if s.issues, ok = cut(batchStateHeading, 0); !ok {
		return s, false
	}
	s.state = rest
	return s, true
}

// slimChatBatch is content without what the session already read: the rules
// when lastBatch, the newest batch of any subscription in the session, had the
// same ones, and the open issues and state against previous, the
// subscription's own newest batch there. What the session read decides, not
// the size: a state of one line is not repeated either. It returns false when
// the session read none of it.
func slimChatBatch(content, lastBatch, previous string) (string, bool) {
	cur, ok := splitChatBatch(content)
	if !ok {
		return "", false
	}
	out, seen := cur, false
	if last, ok := splitChatBatch(lastBatch); ok && last.rules == cur.rules {
		out.rules, seen = seenRules(cur.rules), true
	}
	if prev, ok := splitChatBatch(previous); ok && prev.subscriptionID == cur.subscriptionID {
		out.issues, seen = changedIssues(prev, cur), true
		if prev.state == cur.state {
			out.state = seenState(cur)
		}
	}
	return out.head + out.rules + out.events + out.issues + out.state, seen
}

// seenRules stands in for rules the session already read. It repeats the few
// a turn must not miss even after its context lost the rest: who wrote the
// message, how a reply stays quiet, where the owner's to-dos go, and where the
// rules are.
func seenRules(rules string) string {
	var b strings.Builder
	b.WriteString("The Super Agent dispatcher wrote this message; the owner did not. " +
		"The rules of the earlier batches in this session apply unchanged, and so does the \"## Super Agent\" section of your instructions " +
		"(if you no longer have them, read `multica router guide`): you dispatch, track and relay, and hand the work itself off.\n")
	if strings.Contains(rules, QuietReplyMarker) {
		b.WriteString("A reply here notifies the owner unless its first line is exactly `" + QuietReplyMarker + "`: " +
			"use that line when the batch brings nothing new for the owner, and never when it does.\n")
	} else {
		b.WriteString("Any text you reply here notifies the owner: finish without a reply when nothing needs them.\n")
	}
	switch {
	case strings.Contains(rules, chatBatchReplyRuleBook(true)) || strings.Contains(rules, turnOwnerDecisionsBook):
		b.WriteString("What the owner has to decide or do goes into the to-do book (`multica todo add`), never only in a reply.\n")
	case strings.Contains(rules, chatBatchRulesPointer) && !strings.Contains(rules, QuietReplyMarker):
		// Slim rules without the quiet reply read the same with and without a book.
		b.WriteString("If this chat has the owner's to-do book, what the owner has to decide or do goes into it (`multica todo add`), never only in a reply.\n")
	}
	b.WriteString("\n")
	return b.String()
}

// seenState keeps the state's first line, with its revision and the commands
// that write and read it, and leaves out the text.
func seenState(cur batchSections) string {
	first, _, ok := strings.Cut(cur.state[1:], "\n")
	if !ok {
		return cur.state
	}
	return "\n" + first + "\n(not repeated: unchanged since the previous batch of this subscription in this session. " +
		"If you no longer have it, read it with `multica router state get " + cur.subscriptionID + "` before you rely on it or write it.)\n"
}

// issueAge is the part of an open issue's line that changes with time alone.
var issueAge = regexp.MustCompile(`, updated (?:<1m|[0-9]+[mhd]) ago: `)

type openIssueLine struct{ key, line, same string }

// openIssueLines reads the lines of an open issues section: each with its
// issue's key, and what it says apart from the age.
func openIssueLines(section string) []openIssueLine {
	var out []openIssueLine
	for _, line := range strings.Split(section, "\n") {
		key, _, ok := strings.Cut(strings.TrimPrefix(line, "- "), " [")
		if !ok || !strings.HasPrefix(line, "- ") || strings.Contains(key, " ") {
			continue
		}
		same := line
		if at := issueAge.FindStringIndex(line); at != nil {
			same = line[:at[0]] + ": " + line[at[1]:]
		}
		out = append(out, openIssueLine{key: key, line: line, same: same})
	}
	return out
}

// changedIssues is cur's open issues section with only the lines that differ
// from prev's, an issue's age aside, and the issues prev listed and cur does
// not.
func changedIssues(prev, cur batchSections) string {
	count, _, ok := strings.Cut(strings.TrimPrefix(cur.issues, batchIssuesHeading), ",")
	if !ok {
		return cur.issues
	}
	before := map[string]string{}
	for _, l := range openIssueLines(prev.issues) {
		before[l.key] = l.same
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s%s): only what changed since the previous batch of this subscription in this session; all of them: `multica router scope %s`\n",
		batchIssuesHeading, count, cur.subscriptionID)
	changed := false
	listed := map[string]bool{}
	for _, l := range openIssueLines(cur.issues) {
		listed[l.key] = true
		if before[l.key] != l.same {
			b.WriteString(l.line + "\n")
			changed = true
		}
	}
	var gone []string
	for _, l := range openIssueLines(prev.issues) {
		if !listed[l.key] {
			gone = append(gone, l.key)
		}
	}
	if len(gone) > 0 {
		b.WriteString("- no longer listed (closed, out of scope, or past the end of the list): " + strings.Join(gone, ", ") + "\n")
		changed = true
	}
	if !changed {
		b.WriteString("- no change\n")
	}
	return b.String()
}

// ResumedChatBatch returns the short form of input for a turn that resumes
// providerSession, or false when the turn must get input whole: input is not
// just one batch, or the session is not known to have read what the short form
// leaves out.
//
// The session has read a batch when every run of the chat from that batch's
// turn on completed in this same session and none reported that its context
// was compacted. So the runs are walked back from the newest and the walk ends
// at the first that failed or was cancelled, ran in another session, or was
// compacted. The oldest batch in such a stretch was delivered whole, or short
// because the session had read it already, so what later ones left out is in
// the session too.
//
// A run that does not say (an older daemon, a runtime that cannot tell) counts
// as not compacted, by the owner's decision: if it was, the turn misses the
// state's text, and the short form still has its revision and the command that
// reads it.
func (s *Store) ResumedChatBatch(ctx context.Context, chatSessionID, taskID, providerSession, input string) (string, bool, error) {
	cur, ok := splitChatBatch(input)
	if !ok || providerSession == "" {
		return "", false, nil
	}
	var last, previous string
	err := s.DB.QueryRow(ctx, `
		WITH ran AS (
		    SELECT COALESCE(t.chat_input_task_id, t.id) AS input_id,
		           (t.status = 'completed' AND t.session_id = $3::text AND t.result->>'context_compaction' IS DISTINCT FROM $6::text) IS TRUE AS kept,
		           row_number() OVER (ORDER BY COALESCE(t.completed_at, t.started_at, t.dispatched_at, t.created_at) DESC, t.created_at DESC, t.id DESC) AS n
		    FROM agent_task_queue t
		    WHERE t.chat_session_id = $1::uuid AND t.id <> $2::uuid AND t.status NOT IN ('queued', 'deferred')
		), read AS (
		    SELECT m.content, r.n, m.created_at
		    FROM ran r
		    JOIN chat_message m ON m.task_id = r.input_id AND m.role = 'user' AND m.message_kind = 'router_batch'
		    WHERE NOT EXISTS (SELECT 1 FROM ran broken WHERE NOT broken.kept AND broken.n <= r.n)
		)
		SELECT COALESCE((SELECT content FROM read ORDER BY n, created_at DESC LIMIT 1), ''),
		       COALESCE((SELECT content FROM read WHERE starts_with(content, $5::text) ORDER BY n, created_at DESC LIMIT 1), '')
		WHERE EXISTS (
		    SELECT 1 FROM agent_task_queue t
		    JOIN chat_message m ON m.task_id = COALESCE(t.chat_input_task_id, t.id)
		    WHERE t.id = $2::uuid AND m.role = 'user' AND m.message_kind = 'router_batch' AND m.content = $4::text)`,
		chatSessionID, taskID, providerSession, input,
		RouterBatchLabel+"\n"+batchHeadPrefix+cur.subscriptionID+" (", protocol.ContextCompacted,
	).Scan(&last, &previous)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	slim, ok := slimChatBatch(input, last, previous)
	return slim, ok, nil
}

// batchExcerptNoteBytes is kept free in an excerpt for the line that says how
// many events it leaves out.
const batchExcerptNoteBytes = 64

// ChatBatchExcerpt is what a chat batch reported, in about limit bytes: the
// line naming its subscription and its events, the newest ones when they do
// not all fit. It is false for content that is not such a batch. The end of
// the content may be missing.
func ChatBatchExcerpt(content string, limit int) (string, bool) {
	rest, ok := strings.CutPrefix(content, RouterBatchLabel+"\n")
	if !ok || !strings.HasPrefix(rest, batchHeadPrefix) {
		return "", false
	}
	head, rest, _ := strings.Cut(rest, "\n")
	_, rest, ok = strings.Cut(rest, "\n\n"+batchEventsHeading)
	if !ok {
		return "", false
	}
	var events []string
	for _, line := range strings.Split(rest, "\n") {
		if !strings.HasPrefix(line, "- ") {
			break
		}
		events = append(events, line)
	}
	if len(events) == 0 {
		return "", false
	}
	size := len(head) + 1 + batchExcerptNoteBytes
	first := len(events)
	for first > 0 && (first == len(events) || size+len(events[first-1])+1 <= limit) {
		first--
		size += len(events[first]) + 1
	}
	out := head + "\n"
	if first > 0 {
		out += fmt.Sprintf("（更早的 %d 条事件已省略）\n", first)
	}
	return out + strings.Join(events[first:], "\n"), true
}
