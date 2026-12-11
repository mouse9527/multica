// Added by the mouse9527/multica fork: issue trees left out of a Super Agent subscription, and requests between Super Agents to drop one (M-802).

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"

	"github.com/spf13/cobra"

	"github.com/multica-ai/multica/server/internal/cli"
)

var routerExcludeCmd = &cobra.Command{
	Use:   "exclude",
	Short: "Leave an issue and its sub-issues out of a Super Agent subscription's scope, list or undo that",
	Long: "An excluded issue tree is out of one subscription's scope: its events no longer reach that Super Agent's batches. " +
		"Other Super Agents are not affected, and the same agent's wider subscription, if it has one, receives the tree instead.\n\n" +
		"Use it to settle an overlap: when a batch says an issue is also in another agent's Super Agent, decide which side keeps it. " +
		"To drop it on your side, exclude it from your own subscription; for the other side to drop it, ask it with `exclude request`, " +
		"and it excludes the tree from its own subscription or declines (see \"多个 Super Agent 的范围重叠\" in `multica router guide`).",
	Example: `  # Leave M-30 and its sub-issues out of this chat's Super Agent
  $ multica router exclude add --chat current --issue M-30 --reason "M-30 is followed by the ops Super Agent"

  # The same on one subscription
  $ multica router exclude add <subscription-id> --issue M-30 --reason "..."

  # Ask the other Super Agent to drop M-30, and, when asked, decline
  $ multica router exclude request <their-subscription-id> --chat current --issue M-30 --reason "this chat follows M-30"
  $ multica router exclude decline --chat current --issue M-30 --from <their-subscription-id>

  # What is excluded, and taking a tree back in
  $ multica router exclude list --chat current
  $ multica router exclude remove --chat current --issue M-30`,
}

var routerExcludeAddCmd = &cobra.Command{
	Use:   "add [<subscription-id> | --chat <current|chat-id>] --issue <key>",
	Short: "Exclude an issue tree from a subscription, or with --chat from each subscription of that Super Agent that covers it",
	Args:  cobra.MaximumNArgs(1),
	RunE:  runRouterExcludeAdd,
}

var routerExcludeListCmd = &cobra.Command{
	Use:   "list [<subscription-id> | --chat <current|chat-id>]",
	Short: "List the issue trees excluded from a subscription, or from every subscription of a Super Agent",
	Args:  cobra.MaximumNArgs(1),
	RunE:  runRouterExcludeList,
}

var routerExcludeRequestCmd = &cobra.Command{
	Use:   "request <their-subscription-id> (--from <your-subscription-id> | --chat <current|chat-id>) --issue <key>",
	Short: "Ask another agent's Super Agent to drop an issue tree both of you receive; its batches show the request",
	Args:  cobra.ExactArgs(1),
	RunE:  runRouterExcludeRequest,
}

var routerExcludeDeclineCmd = &cobra.Command{
	Use:   "decline [<subscription-id> | --chat <current|chat-id>] --issue <key> [--from <their-subscription-id>]",
	Short: "Keep an issue tree another Super Agent asked this one to drop; the decline is delivered to its chat",
	Args:  cobra.MaximumNArgs(1),
	RunE:  runRouterExcludeDecline,
}

var routerExcludeRemoveCmd = &cobra.Command{
	Use:   "remove [<subscription-id> | --chat <current|chat-id>] --issue <key>",
	Short: "Take an excluded issue tree back into a subscription's scope",
	Args:  cobra.MaximumNArgs(1),
	RunE:  runRouterExcludeRemove,
}

func init() {
	routerCmd.AddCommand(routerExcludeCmd)
	routerExcludeCmd.AddCommand(routerExcludeAddCmd, routerExcludeListCmd, routerExcludeRemoveCmd,
		routerExcludeRequestCmd, routerExcludeDeclineCmd)
	for _, c := range []*cobra.Command{routerExcludeAddCmd, routerExcludeListCmd, routerExcludeRemoveCmd,
		routerExcludeRequestCmd, routerExcludeDeclineCmd} {
		c.Flags().String("chat", "", "Act on the subscriptions of the Super Agent bound to this chat: current (inside a chat run) or a chat session UUID")
		c.Flags().String("output", "table", "Output format: table or json")
	}
	routerExcludeAddCmd.Flags().String("issue", "", "Root of the tree to exclude (key or UUID)")
	routerExcludeAddCmd.Flags().String("reason", "", "Why, in one sentence (stored with the exclusion)")
	routerExcludeRemoveCmd.Flags().String("issue", "", "Root of the excluded tree (key or UUID)")
	routerExcludeListCmd.Flags().Bool("full-id", false, "Show full UUIDs in table output")
	routerExcludeRequestCmd.Flags().String("issue", "", "Root of the shared tree (key or UUID)")
	routerExcludeRequestCmd.Flags().String("reason", "", "Why the other side should drop it, in one sentence")
	routerExcludeRequestCmd.Flags().String("from", "", "Your own subscription that keeps the tree (or use --chat)")
	routerExcludeDeclineCmd.Flags().String("issue", "", "Root of the tree you were asked to drop (key, or the UUID the batch gave)")
	routerExcludeDeclineCmd.Flags().String("from", "", "The asking subscription (default: every request on that tree)")
}

func routerExclusionsPath(subscriptionID string) string {
	return routerSubscriptionPath(subscriptionID) + "/exclusions"
}

func runRouterExcludeAdd(cmd *cobra.Command, args []string) error {
	issue, _ := cmd.Flags().GetString("issue")
	if issue == "" {
		return fmt.Errorf("--issue is required")
	}
	client, err := newAPIClient(cmd)
	if err != nil {
		return err
	}
	ctx, cancel := cli.APIContext(context.Background())
	defer cancel()
	ref, err := resolveIssueRef(ctx, client, issue)
	if err != nil {
		return fmt.Errorf("resolve issue: %w", err)
	}
	ids, err := routerTargets(ctx, cmd, client, args)
	if err != nil {
		return err
	}
	if chat, _ := cmd.Flags().GetString("chat"); chat != "" {
		if ids, err = routerSubscriptionsCovering(ctx, client, ref.ID, ids); err != nil {
			return err
		}
		if len(ids) == 0 {
			return fmt.Errorf("no subscription of this Super Agent covers %s; there is nothing to exclude", issue)
		}
	}
	reason, _ := cmd.Flags().GetString("reason")
	out := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		var x map[string]any
		if err := client.PostJSON(ctx, routerExclusionsPath(id), map[string]any{"issue": ref.ID, "reason": reason}, &x); err != nil {
			return fmt.Errorf("exclude %s from subscription %s: %w", issue, id, err)
		}
		fmt.Fprintf(os.Stderr, "Excluded %s and its sub-issues from subscription %s\n", issue, id)
		out = append(out, x)
	}
	return printRouterExclusions(cmd, out)
}

// routerSubscriptionsCovering keeps the subscriptions among ids whose scope
// holds the issue and does not exclude it already.
func routerSubscriptionsCovering(ctx context.Context, client *cli.APIClient, issueID string, ids []string) ([]string, error) {
	var result struct {
		Covering []map[string]any `json:"covering"`
	}
	if err := client.GetJSON(ctx, "/api/router/issues/"+url.PathEscape(issueID)+"/covering", &result); err != nil {
		return nil, fmt.Errorf("list covering subscriptions: %w", err)
	}
	var out []string
	for _, c := range result.Covering {
		id := strVal(c, "subscription_id")
		if slices.Contains(ids, id) && strVal(c, "excluded_issue_id") == "" {
			out = append(out, id)
		}
	}
	return out, nil
}

func runRouterExcludeList(cmd *cobra.Command, args []string) error {
	client, err := newAPIClient(cmd)
	if err != nil {
		return err
	}
	ctx, cancel := cli.APIContext(context.Background())
	defer cancel()
	ids, err := routerTargets(ctx, cmd, client, args)
	if err != nil {
		return err
	}
	all := []map[string]any{}
	for _, id := range ids {
		var result struct {
			Exclusions []map[string]any `json:"exclusions"`
		}
		if err := client.GetJSON(ctx, routerExclusionsPath(id), &result); err != nil {
			return fmt.Errorf("list exclusions of subscription %s: %w", id, err)
		}
		all = append(all, result.Exclusions...)
	}
	if output, _ := cmd.Flags().GetString("output"); output != "json" && len(all) == 0 {
		fmt.Fprintln(os.Stderr, "Nothing is excluded.")
	}
	return printRouterExclusions(cmd, all)
}

func runRouterExcludeRemove(cmd *cobra.Command, args []string) error {
	issue, _ := cmd.Flags().GetString("issue")
	if issue == "" {
		return fmt.Errorf("--issue is required")
	}
	client, err := newAPIClient(cmd)
	if err != nil {
		return err
	}
	ctx, cancel := cli.APIContext(context.Background())
	defer cancel()
	// An issue deleted since it was excluded no longer resolves; its UUID
	// still names the exclusion.
	issueID := issue
	if ref, err := resolveIssueRef(ctx, client, issue); err == nil {
		issueID = ref.ID
	}
	ids, err := routerTargets(ctx, cmd, client, args)
	if err != nil {
		return err
	}
	removed := 0
	for _, id := range ids {
		err := client.DeleteJSON(ctx, routerExclusionsPath(id)+"/"+url.PathEscape(issueID))
		var httpErr *cli.HTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound && len(ids) > 1 {
			continue
		}
		if err != nil {
			return fmt.Errorf("take %s back into subscription %s: %w", issue, id, err)
		}
		fmt.Fprintf(os.Stderr, "Took %s back into subscription %s\n", issue, id)
		removed++
	}
	if removed == 0 {
		return fmt.Errorf("no subscription of this Super Agent excludes %s", issue)
	}
	return nil
}

func runRouterExcludeRequest(cmd *cobra.Command, args []string) error {
	issue, _ := cmd.Flags().GetString("issue")
	if issue == "" {
		return fmt.Errorf("--issue is required")
	}
	from, _ := cmd.Flags().GetString("from")
	chat, _ := cmd.Flags().GetString("chat")
	if (from == "") == (chat == "") {
		return fmt.Errorf("pass --from with your own subscription id, or --chat")
	}
	client, err := newAPIClient(cmd)
	if err != nil {
		return err
	}
	ctx, cancel := cli.APIContext(context.Background())
	defer cancel()
	ref, err := resolveIssueRef(ctx, client, issue)
	if err != nil {
		return fmt.Errorf("resolve issue: %w", err)
	}
	target, err := resolveRouterSubscriptionID(ctx, client, args[0])
	if err != nil {
		return err
	}
	if from != "" {
		if from, err = resolveRouterSubscriptionID(ctx, client, from); err != nil {
			return err
		}
	} else {
		// The chat's subscription that receives the issue now.
		ids, err := routerTargets(ctx, cmd, client, nil)
		if err != nil {
			return err
		}
		if ids, err = routerSubscriptionsCovering(ctx, client, ref.ID, ids); err != nil {
			return err
		}
		if len(ids) != 1 {
			return fmt.Errorf("%d subscriptions of this Super Agent cover %s; pass --from with the one that keeps it", len(ids), issue)
		}
		from = ids[0]
	}
	reason, _ := cmd.Flags().GetString("reason")
	var out map[string]any
	if err := client.PostJSON(ctx, routerSubscriptionPath(target)+"/exclusion-requests",
		map[string]any{"issue": ref.ID, "from_subscription_id": from, "reason": reason}, &out); err != nil {
		return fmt.Errorf("ask subscription %s to drop %s: %w", target, issue, err)
	}
	fmt.Fprintf(os.Stderr, "Asked subscription %s to drop %s and its sub-issues; the request goes to its chat\n", target, issue)
	if output, _ := cmd.Flags().GetString("output"); output == "json" {
		return cli.PrintJSON(os.Stdout, out)
	}
	return nil
}

func runRouterExcludeDecline(cmd *cobra.Command, args []string) error {
	issue, _ := cmd.Flags().GetString("issue")
	if issue == "" {
		return fmt.Errorf("--issue is required")
	}
	client, err := newAPIClient(cmd)
	if err != nil {
		return err
	}
	ctx, cancel := cli.APIContext(context.Background())
	defer cancel()
	// A root the reader cannot see is named by the UUID the batch gave; it
	// does not resolve, and the server takes the UUID as is.
	issueID := issue
	if ref, err := resolveIssueRef(ctx, client, issue); err == nil {
		issueID = ref.ID
	}
	from, _ := cmd.Flags().GetString("from")
	if from != "" {
		if from, err = resolveRouterSubscriptionID(ctx, client, from); err != nil {
			return err
		}
	}
	ids, err := routerTargets(ctx, cmd, client, args)
	if err != nil {
		return err
	}
	declined := 0
	for _, id := range ids {
		var out map[string]any
		err := client.PostJSON(ctx, routerSubscriptionPath(id)+"/exclusion-requests/decline",
			map[string]any{"issue": issueID, "from_subscription_id": from}, &out)
		var httpErr *cli.HTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound && len(ids) > 1 {
			continue
		}
		if err != nil {
			return fmt.Errorf("decline the request that subscription %s drop %s: %w", id, issue, err)
		}
		fmt.Fprintf(os.Stderr, "Subscription %s keeps %s; the decline goes to the asking Super Agent's chat\n", id, issue)
		declined++
	}
	if declined == 0 {
		return fmt.Errorf("no request asks this Super Agent to drop %s", issue)
	}
	return nil
}

func printRouterExclusions(cmd *cobra.Command, xs []map[string]any) error {
	if output, _ := cmd.Flags().GetString("output"); output == "json" {
		return cli.PrintJSON(os.Stdout, xs)
	}
	fullID, _ := cmd.Flags().GetBool("full-id")
	cli.PrintTable(os.Stdout, []string{"SUBSCRIPTION", "ISSUE", "TITLE", "BY", "AT", "REASON"}, routerExclusionRows(xs, fullID))
	return nil
}

func routerExclusionRows(xs []map[string]any, fullID bool) [][]string {
	rows := make([][]string, 0, len(xs))
	for _, x := range xs {
		issue := strVal(x, "identifier")
		if issue == "" {
			issue = displayID(strVal(x, "issue_id"), fullID)
		}
		rows = append(rows, []string{
			displayID(strVal(x, "subscription_id"), fullID),
			issue,
			strVal(x, "title"),
			strVal(x, "created_by_type"),
			strVal(x, "created_at"),
			strVal(x, "reason"),
		})
	}
	return rows
}
