// Added by the mouse9527/multica fork: credentials never reach the owner's to-do book, a notice or an exclusion.

package agentrouter

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/multica-ai/multica/server/internal/util"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/dbid"
)

// Split so that secret scanners do not read a real credential here.
const (
	maskedToken = "ghp_" + "abcdefghijklmnopqrstuvwxyz0123456789AB"
	plainText   = "run `token := r.Header.Get(\"X-Token\")`, then TOKEN=$(gh auth token)"
)

// storedRows returns the rows sql selects as one text, whatever their columns.
func (e *env) storedRows(sql string, args ...any) string {
	e.t.Helper()
	var text string
	e.fx.QueryRow(e.t, `SELECT COALESCE(string_agg(to_jsonb(x)::text, E'\n'), '') FROM (`+sql+`) x`, args...).Scan(&text)
	return text
}

func wantMasked(t *testing.T, where, text string) {
	t.Helper()
	if strings.Contains(text, maskedToken) {
		t.Errorf("%s holds the credential: %s", where, text)
	}
	if !strings.Contains(text, "[REDACTED") {
		t.Errorf("%s has no mask: %s", where, text)
	}
}

func TestOwnerTodoMasksCredentials(t *testing.T) {
	e := newEnv(t)
	chat := e.todoChat(e.agentA)
	leaky := func(s string) *string { return strp(s + " " + maskedToken) }
	in := OwnerTodoInput{
		Title: leaky("Rotate"), Why: leaky("why"), Recommendation: leaky("A"), NotCovered: leaky("not"), Scope: leaky("scope"),
		Options: []OwnerTodoOption{
			{Key: "A", Label: "Use " + maskedToken, Consequence: "stores " + maskedToken},
			{Key: "B", Label: "Wait", Consequence: plainText},
		},
	}
	check := func(where string, todo OwnerTodo) {
		t.Helper()
		returned, err := json.Marshal(todo)
		if err != nil {
			t.Fatal(err)
		}
		wantMasked(t, where+" returned", string(returned))
		wantMasked(t, where+" stored", e.storedRows(`SELECT * FROM router_owner_todo WHERE id = $1::uuid`, todo.ID))
		for name, text := range map[string]string{
			"title": todo.Title, "why": todo.Why, "recommendation": todo.Recommendation, "not covered": todo.NotCovered,
			"scope": todo.Scope, "label": todo.Options[0].Label, "consequence": todo.Options[0].Consequence,
		} {
			wantMasked(t, where+" "+name, text)
		}
		if todo.Options[0].Key != "A" || todo.Options[1].Key != "B" || todo.Options[1].Consequence != plainText {
			t.Errorf("%s changed ordinary text: %+v", where, todo.Options)
		}
	}
	todo, err := e.store.AddOwnerTodo(e.ctx, chat, "", in)
	if err != nil {
		t.Fatal(err)
	}
	check("added card", todo)
	if !strings.Contains(*in.Title, maskedToken) || !strings.Contains(in.Options[0].Label, maskedToken) {
		t.Error("the caller's input was changed")
	}

	plain := sampleTodo("Merge?")
	plain.Why = strp(plainText)
	ordinary, err := e.store.AddOwnerTodo(e.ctx, chat, "", plain)
	if err != nil {
		t.Fatal(err)
	}
	if ordinary.Title != "Merge?" || ordinary.Why != plainText {
		t.Errorf("ordinary card changed: %+v", ordinary)
	}

	updated, err := e.store.UpdateOwnerTodo(e.ctx, chat, ordinary.ID, 0, in)
	if err != nil {
		t.Fatal(err)
	}
	check("updated card", updated)
	if _, err := e.store.WithdrawOwnerTodo(e.ctx, chat, ordinary.ID, "moot: "+maskedToken); err != nil {
		t.Fatal(err)
	}
	wantMasked(t, "withdrawn reason", e.storedRows(`SELECT withdrawn_reason FROM router_owner_todo WHERE id = $1::uuid`, ordinary.ID))
}

func TestOwnerNoticeMasksCredentials(t *testing.T) {
	e, d, _ := newDispatchEnv(t)
	send := func(title, body string) Notice {
		t.Helper()
		n, _, err := d.Notices.Send(e.ctx, NoticeInput{
			WorkspaceID: e.ws, RecipientUserID: e.user, Title: title, Body: body, SenderType: "agent", SenderID: e.agentA,
		})
		if err != nil || n.ChannelStates["inbox"].State != DeliverySent {
			t.Fatalf("send = %+v (%v)", n, err)
		}
		return n
	}
	n := send("Rotate "+maskedToken, "It leaked: "+maskedToken)
	wantMasked(t, "notice title", n.Title)
	wantMasked(t, "notice body", n.Body)
	wantMasked(t, "stored notice", e.storedRows(`SELECT * FROM owner_notice WHERE id = $1::uuid`, n.ID))
	wantMasked(t, "inbox item", e.storedRows(`SELECT * FROM inbox_item WHERE workspace_id = $1::uuid`, e.ws))

	if n := send("Decide", plainText); n.Title != "Decide" || n.Body != plainText {
		t.Errorf("ordinary notice changed: %+v", n)
	}
}

func TestExclusionReasonMasksCredentials(t *testing.T) {
	e := newEnv(t)
	root := e.issue("masking root")
	sub := e.subscribe(e.agentA, ScopeIssueTree, root)
	if _, _, err := e.store.AddExclusion(e.ctx, sub, AddExclusionParams{
		IssueID: root, Identifier: e.identifier(root), Reason: "leaked " + maskedToken, Change: testChange,
	}); err != nil {
		t.Fatal(err)
	}
	wantMasked(t, "stored exclusion", e.storedRows(`SELECT * FROM router_subscription_exclusion WHERE subscription_id = $1::uuid`, sub.ID))
}

// The hold keeps a copy of an inbox item, which may quote an issue's title.
func TestHoldShadowMasksCredentials(t *testing.T) {
	e := newEnv(t)
	t.Cleanup(func() { e.fx.Exec(t, `DELETE FROM router_hold WHERE workspace_id = $1`, e.ws) })
	issue := e.issue("masking hold")
	sub := e.subscribe(e.agentA, ScopeIssueTree, issue)
	record := func(title, body string) string {
		t.Helper()
		id := dbid.NewV7()
		if err := NewHoldShadow(e.store).recordShadow(e.ctx, holdSub{scopeSub: scopeSub{ID: sub.ID, AgentID: e.agentA}, OwnerUserID: e.user}, db.CreateInboxItemParams{
			ID: id, WorkspaceID: util.MustParseUUID(e.ws), RecipientType: "member", RecipientID: util.MustParseUUID(e.user),
			Type: "mentioned", Severity: "info", IssueID: util.MustParseUUID(issue), Title: title,
			Body: pgtype.Text{String: body, Valid: true},
		}, nil, 0); err != nil {
			t.Fatal(err)
		}
		return util.UUIDToString(id)
	}
	const sql = `SELECT title, item->>'title' AS item_title, item->>'body' AS body FROM router_hold WHERE inbox_item_id = $1::uuid`
	wantMasked(t, "held title", e.storedRows(sql, record("Rotate "+maskedToken, "plain")))
	wantMasked(t, "held body", e.storedRows(sql, record("plain", "leaked "+maskedToken)))
	var body string
	e.fx.QueryRow(t, `SELECT item->>'body' FROM router_hold WHERE inbox_item_id = $1::uuid`, record("plain", plainText)).Scan(&body)
	if body != plainText {
		t.Errorf("ordinary text changed: %q", body)
	}
}
