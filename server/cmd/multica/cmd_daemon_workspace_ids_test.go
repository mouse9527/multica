// This file belongs to the mouse9527/multica fork (not present upstream).
// M-822 / mouse9527/multica#282: --workspace-ids must survive the re-exec of
// `daemon start` into its foreground child.

package main

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestBuildDaemonStartArgsForwardsWorkspaceIDs(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.Flags().String("workspace-ids", "", "")
	if err := cmd.Flags().Set("workspace-ids", "ws-a,ws-b"); err != nil {
		t.Fatalf("set flag: %v", err)
	}

	args := buildDaemonStartArgs(cmd)
	want := []string{"daemon", "start", "--foreground", "--workspace-ids", "ws-a,ws-b"}
	if strings.Join(args, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("buildDaemonStartArgs() = %q, want %q", args, want)
	}
}

func TestDaemonStartAndRestartDeclareWorkspaceIDs(t *testing.T) {
	for _, c := range []*cobra.Command{daemonStartCmd, daemonRestartCmd} {
		if c.Flags().Lookup("workspace-ids") == nil {
			t.Errorf("%q has no --workspace-ids flag", c.CommandPath())
		}
	}
}
