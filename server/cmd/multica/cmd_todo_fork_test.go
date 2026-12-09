// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700).

package main

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func todoFlagsCmd(t *testing.T, args ...string) *cobra.Command {
	t.Helper()
	cmd := &cobra.Command{Use: "x"}
	cmd.Flags().StringArray("option", nil, "")
	cmd.Flags().StringArray("consequence", nil, "")
	if err := cmd.Flags().Parse(args); err != nil {
		t.Fatal(err)
	}
	return cmd
}

// --option KEY=LABEL and --consequence KEY=TEXT pair up in the order the
// options were given; a label may contain "=".
func TestTodoOptionsPairsFlags(t *testing.T) {
	got, err := todoOptions(todoFlagsCmd(t,
		"--option", "A=Merge now", "--option", "B=Wait: x=y",
		"--consequence", "B=ships next week", "--consequence", "A=ships today"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0]["key"] != "A" || got[0]["consequence"] != "ships today" ||
		got[1]["label"] != "Wait: x=y" || got[1]["consequence"] != "ships next week" {
		t.Fatalf("options = %v", got)
	}
}

func TestTodoOptionsRejectsMalformedFlags(t *testing.T) {
	for name, args := range map[string][]string{
		"no label":          {"--option", "A="},
		"no key":            {"--option", "=Merge"},
		"duplicate key":     {"--option", "A=x", "--option", "A=y"},
		"unknown key":       {"--option", "A=x", "--consequence", "B=y"},
		"consequence alone": {"--consequence", "A=y"},
	} {
		if _, err := todoOptions(todoFlagsCmd(t, args...)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// The guide carries the book section the turn note points at.
func TestRouterGuideExplainsTheOwnerTodoBook(t *testing.T) {
	guide := runRouterGuide(t)
	start := strings.Index(guide, "## Owner 待办账本")
	if start < 0 {
		t.Fatal("`multica router guide` lacks the owner to-do section")
	}
	section := guide[start:]
	for _, want := range []string{"multica todo add", "multica todo update", "--revision", "multica todo list", "multica todo ack", "multica todo withdraw", "只有 Owner 能点选", "chat 迭代"} {
		if !strings.Contains(section, want) {
			t.Errorf("owner to-do section lacks %q", want)
		}
	}
}
