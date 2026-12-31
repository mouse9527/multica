// Added by the mouse9527/multica fork: a continued chat never copies a credential.

package chatiterate

import (
	"strings"
	"testing"

	"github.com/multica-ai/multica/server/internal/testutil"
	"github.com/multica-ai/multica/server/internal/util"
)

// Split so that secret scanners do not read a real credential here.
const maskedToken = "ghp_" + "abcdefghijklmnopqrstuvwxyz0123456789AB"

func TestIterateMasksCredentialsInItsCopies(t *testing.T) {
	e := newEnv(t)
	const token = maskedToken
	const plain = "run `token := r.Header.Get(\"X-Token\")`, then TOKEN=$(gh auth token)"
	title := "deploy " + token
	old := e.chat(testutil.Cols{"title": title})
	e.superAgent(old)
	e.message(old, "user", "deploy with "+token)
	// The cut at maxMessageBytes falls into this credential: what is left of
	// it would no longer be recognized.
	e.message(old, "user", strings.Repeat("x", maxMessageBytes-12)+" "+token)
	e.message(old, "assistant", plain+"\n\n## 需要你处理\n- Approve "+token)

	res, err := e.iterate(old)
	if err != nil {
		t.Fatalf("iterate: %v", err)
	}
	newID := util.UUIDToString(res.New.ID)
	var stored string
	e.fx.QueryRow(t, `SELECT string_agg(content, E'\n') FROM chat_message WHERE chat_session_id = $1`, newID).Scan(&stored)
	_, handoff := e.handoffOf(newID)
	var newTitle, oldTitle, notice string
	e.fx.QueryRow(t, `SELECT title FROM chat_session WHERE id = $1`, newID).Scan(&newTitle)
	e.fx.QueryRow(t, `SELECT title FROM chat_session WHERE id = $1`, old).Scan(&oldTitle)
	e.fx.QueryRow(t, `SELECT content FROM chat_message WHERE chat_session_id = $1 AND message_kind = $2`, old, KindNotice).Scan(&notice)
	if oldTitle != title {
		t.Errorf("the old chat's title changed: %q", oldTitle)
	}
	for name, text := range map[string]string{
		"stored messages": stored, "carryover": res.Carryover.Content, "handoff": res.Handoff, "stored handoff": handoff,
		"new title": newTitle, "notice in the old chat": notice,
	} {
		if strings.Contains(text, token[:8]) {
			t.Errorf("%s holds a credential or a part of it:\n%s", name, text)
		}
		if !strings.Contains(text, "[REDACTED GITHUB TOKEN]") {
			t.Errorf("%s has no mask:\n%s", name, text)
		}
	}
	if !strings.Contains(res.Carryover.Content, plain) {
		t.Errorf("ordinary text changed in the carryover:\n%s", res.Carryover.Content)
	}
	if n := e.fx.Count(t, `SELECT count(*) FROM chat_message WHERE chat_session_id = $1 AND strpos(content, $2::text) > 0`, old, token); n != 3 {
		t.Errorf("%d original messages kept as written, want 3", n)
	}
}
