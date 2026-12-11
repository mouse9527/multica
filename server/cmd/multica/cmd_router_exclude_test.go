// Added by the mouse9527/multica fork: issue trees left out of a Super Agent subscription, and requests between Super Agents to drop one (M-802).

package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestRouterExcludeIsRegistered(t *testing.T) {
	for _, sub := range []string{"add", "list", "remove", "request", "decline"} {
		cmd, _, err := rootCmd.Find([]string{"router", "exclude", sub})
		if err != nil || cmd.Name() != sub {
			t.Fatalf("multica router exclude %s: %v", sub, err)
		}
		if cmd.Flags().Lookup("chat") == nil {
			t.Errorf("--chat missing on router exclude %s", sub)
		}
	}
	for _, c := range []string{"add", "remove", "request", "decline"} {
		cmd, _, _ := rootCmd.Find([]string{"router", "exclude", c})
		if cmd.Flags().Lookup("issue") == nil {
			t.Errorf("--issue missing on router exclude %s", c)
		}
	}
}

func TestRouterExcludeRequestNeedsItsOwnSide(t *testing.T) {
	cmd, _, _ := rootCmd.Find([]string{"router", "exclude", "request"})
	if cmd.Flags().Lookup("from") == nil || cmd.Flags().Lookup("reason") == nil {
		t.Fatal("--from or --reason missing on router exclude request")
	}
	if d, _, _ := rootCmd.Find([]string{"router", "exclude", "decline"}); d.Flags().Lookup("from") == nil {
		t.Fatal("--from missing on router exclude decline")
	}
	if err := cmd.Args(cmd, nil); err == nil {
		t.Fatal("router exclude request without the other side's subscription was accepted")
	}
}

func TestRouterExclusionRows(t *testing.T) {
	rows := routerExclusionRows([]map[string]any{
		{"subscription_id": "sub-1", "issue_id": "i-1", "identifier": "M-30", "title": "deploy",
			"created_by_type": "agent", "created_at": "2026-12-11T08:00:00Z", "reason": "ops follows it"},
		{"subscription_id": "sub-1", "issue_id": "i-2", "identifier": "", "title": "",
			"created_by_type": "member", "created_at": "2026-12-11T09:00:00Z", "reason": ""},
	}, true)
	want := [][]string{
		{"sub-1", "M-30", "deploy", "agent", "2026-12-11T08:00:00Z", "ops follows it"},
		{"sub-1", "i-2", "", "member", "2026-12-11T09:00:00Z", ""},
	}
	if fmt.Sprint(rows) != fmt.Sprint(want) {
		t.Fatalf("rows =\n%v\nwant\n%v", rows, want)
	}
}

func TestRouterCoveringRowsMarkOverlapAndExclusion(t *testing.T) {
	rows := routerCoveringRows([]map[string]any{
		{"subscription_id": "sub-a", "agent_name": "Mika", "scope_type": "issue_tree", "scope_name": "M-45",
			"enabled": true, "effective": true, "overlap": true},
		{"subscription_id": "sub-b", "agent_name": "Ops", "scope_type": "project", "scope_name": "home",
			"enabled": true, "effective": false, "excluded_issue_id": "i-30", "excluded_issue": "M-30"},
		{"subscription_id": "sub-c", "agent_name": "Ops", "scope_type": "project", "scope_name": "other",
			"enabled": true, "effective": false, "excluded_issue_id": "i-31"},
	}, true)
	got := []string{rows[0][5], rows[1][5], rows[2][5]}
	want := []string{"yes (overlap)", "no (excluded M-30)", "no (excluded i-31)"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("DELIVERS = %v, want %v", got, want)
	}
}

func TestRouterOverlapHintAfterSubscribingAnyway(t *testing.T) {
	var out bytes.Buffer
	printRouterOverlapHint(&out, map[string]any{"id": "sub-new"})
	if out.Len() != 0 {
		t.Fatalf("hint without overlaps: %q", out.String())
	}
	printRouterOverlapHint(&out, map[string]any{"id": "sub-new", "overlaps": []any{
		map[string]any{"subscription_id": "sub-1", "agent_name": "ops", "scope_type": "project", "scope_name": "home",
			"issue_count": 2, "issues": []any{"M-1", "M-2"}},
	}})
	for _, want := range []string{"ops, subscription sub-1 (project home): 2 issue(s), e.g. M-1, M-2", "multica router exclude add", "multica router guide"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("hint lacks %q:\n%s", want, out.String())
		}
	}
}

// The batch note points at this section by name, and the owner decided that
// the Super Agent settles an overlap itself (M-802).
func TestRouterGuideExplainsOverlaps(t *testing.T) {
	guide := runRouterGuide(t)
	start := strings.Index(guide, "## 多个 Super Agent 的范围重叠")
	if start < 0 {
		t.Fatal("`multica router guide` lacks the section \"多个 Super Agent 的范围重叠\" the batch note names")
	}
	section := guide[start:]
	if end := strings.Index(section[1:], "\n## "); end >= 0 {
		section = section[:end+1]
	}
	for _, want := range []string{
		"不用先问 Owner",
		"范围更贴近",
		"正在跟进",
		"multica router exclude add --chat current --issue <KEY>",
		"multica router exclude request <对方的订阅ID> --chat current --issue <KEY>",
		"multica router exclude decline <你的订阅ID> --issue <KEY> --from <对方的订阅ID>",
		"不要反复请求",
		"在对话里交代一行",
		"multica router exclude remove",
		"同一个智能体的多条订阅之间不算重叠",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("overlap section lacks %q", want)
		}
	}
}
