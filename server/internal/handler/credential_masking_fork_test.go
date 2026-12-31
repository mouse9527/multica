// Added by the mouse9527/multica fork: bodies the fork writes itself are masked before they are stored or sent.

package handler

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/multica-ai/multica/server/internal/events"
	"github.com/multica-ai/multica/server/internal/evolution"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

const (
	forkMaskMarker = "[REDACTED GITHUB TOKEN]"
	// Split so that secret scanners do not read a real credential here.
	forkMaskToken = "ghp_" + "abcdefghijklmnopqrstuvwxyz0123456789AB"
	forkMaskPlain = "run `token := r.Header.Get(\"X-Token\")`, then TOKEN=$(gh auth token)"
)

// The target's name is the one text in a proposal's issue and comments that
// filing does not check, so it carries the credential here.
func nameTargetAfterCredential(t *testing.T, f proposalFixture) {
	t.Helper()
	dbfx.Exec(t, `UPDATE agent SET name = $2 WHERE id = $1`, f.target, "target "+forkMaskToken)
}

func wantForkMasked(t *testing.T, where, text string) {
	t.Helper()
	if strings.Contains(text, forkMaskToken) || !strings.Contains(text, forkMaskMarker) {
		t.Errorf("%s is not masked:\n%s", where, text)
	}
}

func TestEvolutionProposalMasksCredentials(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f := newProposalFixture(t, evolution.DefaultConfig())
	nameTargetAfterCredential(t, f)
	issueID := fileProposal(t, f, f.proposal())
	var description string
	dbfx.QueryRow(t, `SELECT description FROM issue WHERE id = $1`, issueID).Scan(&description)
	wantForkMasked(t, "proposal description", description)

	changeProposal(t, testUserID, issueID, "apply").Want(http.StatusOK)
	var note string
	dbfx.QueryRow(t, `SELECT string_agg(content, E'\n') FROM comment WHERE issue_id = $1`, issueID).Scan(&note)
	wantForkMasked(t, "apply comment", note)
	if got := agentInstructions(t, f.target); got != proposalTargetApplied {
		t.Errorf("masking the issue changed what was applied: %q", got)
	}
}

func TestEvolutionEffectMasksCredentials(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	f, issueID := appliedProposal(t)
	nameTargetAfterCredential(t, f)
	targetRuns(t, f.target, "12 days", "5 minutes", 10, 0)
	targetRuns(t, f.target, "4 days", "5 minutes", 10, 6)
	tickEvolution(t, nil)

	var comment, title, body string
	dbfx.QueryRow(t, `SELECT content FROM comment WHERE issue_id = $1 AND author_type = 'agent' AND author_id = $2`, issueID, f.evo).Scan(&comment)
	dbfx.QueryRow(t, `SELECT title, body FROM inbox_item WHERE workspace_id = $1 AND type = $2 AND issue_id = $3`,
		testWorkspaceID, evolution.RegressionInboxType, issueID).Scan(&title, &body)
	wantForkMasked(t, "rollback suggestion", comment)
	wantForkMasked(t, "inbox title", title)
	wantForkMasked(t, "inbox body", body)
}

func TestRouterChatWritesMaskCredentials(t *testing.T) {
	if testHandler == nil {
		t.Skip("database not available")
	}
	ctx := context.Background()
	rc := newRouterChat(t, ctx)
	var mu sync.Mutex
	var sent []string
	testHandler.Bus.Subscribe(protocol.EventChatMessage, func(e events.Event) {
		if p, ok := e.Payload.(protocol.ChatMessagePayload); ok && p.ChatSessionID == rc.sessionID {
			mu.Lock()
			sent = append(sent, p.Content)
			mu.Unlock()
		}
	})
	testHandler.Bus.Subscribe(protocol.EventChatReplyNotification, func(e events.Event) {
		if p, ok := e.Payload.(protocol.ChatReplyNotificationPayload); ok && p.ChatSessionID == rc.sessionID {
			mu.Lock()
			sent = append(sent, p.Body)
			mu.Unlock()
		}
	})
	session, agent := parseUUID(rc.sessionID), parseUUID(rc.agentID)
	text := forkMaskPlain + "\nleaked " + forkMaskToken
	notice, err := testHandler.TaskService.PostRouterChatNotice(ctx, session, agent, text)
	if err != nil {
		t.Fatal(err)
	}
	task, err := testHandler.TaskService.EnqueueRouterChatRun(ctx, session, agent, parseUUID(dbfx.Issue(t, "masking anchor")), text)
	if err != nil {
		t.Fatal(err)
	}
	var batch string
	dbfx.QueryRow(t, `SELECT content FROM chat_message WHERE task_id = $1`, uuidToString(task.ID)).Scan(&batch)
	want := forkMaskPlain + "\nleaked " + forkMaskMarker
	if notice.Content != want || batch != want {
		t.Errorf("stored notice %q, stored batch %q; want %q", notice.Content, batch, want)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(sent) < 2 {
		t.Fatalf("%d events carried the notice, want the message and its alert", len(sent))
	}
	for _, s := range sent {
		if strings.Contains(s, forkMaskToken) {
			t.Errorf("an event carried the credential: %q", s)
		}
	}
}
