// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700).

package main

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/multica-ai/multica/server/internal/cli"
)

// The to-do commands act on the book of the chat the calling run is in; they
// fail outside a chat run. The owner decides in the chat's to-do bar, not
// here.

var todoCmd = &cobra.Command{
	Use:   "todo",
	Short: "The owner's to-do book of this chat: decisions you ask of the owner, and their choices",
}

var todoListCmd = &cobra.Command{
	Use:   "list",
	Short: "List this chat's open to-dos and the owner's decisions not yet acknowledged",
	Args:  exactArgs(0),
	RunE:  runTodoList,
}

var todoGetCmd = &cobra.Command{
	Use:   "get <id>",
	Short: "Show one to-do of this chat",
	Args:  exactArgs(1),
	RunE:  runTodoGet,
}

var todoAddCmd = &cobra.Command{
	Use:   "add",
	Short: "Ask the owner for a decision: add a to-do to this chat's book",
	Args:  exactArgs(0),
	RunE:  runTodoAdd,
}

var todoUpdateCmd = &cobra.Command{
	Use:   "update <id>",
	Short: "Change an open to-do (a choice on the card the owner saw before is then refused)",
	Args:  exactArgs(1),
	RunE:  runTodoUpdate,
}

var todoWithdrawCmd = &cobra.Command{
	Use:   "withdraw <id>",
	Short: "Close an open to-do without a decision",
	Args:  exactArgs(1),
	RunE:  runTodoWithdraw,
}

var todoAckCmd = &cobra.Command{
	Use:   "ack <id>",
	Short: "Acknowledge the owner's decision on a to-do once you acted on it",
	Args:  exactArgs(1),
	RunE:  runTodoAck,
}

func init() {
	// Upstream's root help lists grouped commands only
	// (TestRootHelpListsEveryCommand).
	todoCmd.GroupID = groupCore
	rootCmd.AddCommand(todoCmd)
	todoCmd.AddCommand(todoListCmd, todoGetCmd, todoAddCmd, todoUpdateCmd, todoWithdrawCmd, todoAckCmd)

	todoListCmd.Flags().Bool("all", false, "Also list the latest acknowledged and withdrawn to-dos")
	todoListCmd.Flags().String("output", "table", "Output format: table or json")
	todoGetCmd.Flags().String("output", "json", "Output format: table or json")

	for _, c := range []*cobra.Command{todoAddCmd, todoUpdateCmd} {
		c.Flags().String("title", "", "What the owner decides, in one line")
		c.Flags().String("why", "", "Why the owner decides it (inline)")
		c.Flags().String("why-file", "", "Read why from a file")
		c.Flags().Bool("why-stdin", false, "Read why from stdin")
		c.Flags().StringArray("option", nil, "An option as KEY=LABEL, e.g. \"A=Merge now\" (repeatable, in order)")
		c.Flags().StringArray("consequence", nil, "An option's consequence as KEY=TEXT (repeatable)")
		c.Flags().String("recommend", "", "Your recommendation, in one sentence")
		c.Flags().String("not-covered", "", "What the approval does not cover")
		c.Flags().String("scope", "", "What the decision applies to: version, HEAD, environment")
		c.Flags().String("issue", "", "The issue it is about (key or UUID)")
		c.Flags().String("output", "json", "Output format: table or json")
	}
	todoUpdateCmd.Flags().Int("revision", 0, "Revision you read (from list or get); refuse the change if it moved")
	todoWithdrawCmd.Flags().String("reason", "", "Why it no longer needs a decision")
	todoWithdrawCmd.Flags().String("output", "json", "Output format: table or json")
	todoAckCmd.Flags().String("output", "json", "Output format: table or json")
}

var todoHeaders = []string{"ID", "STATUS", "REV", "TITLE", "OPTIONS", "CHOSEN", "ISSUE"}

func todoRows(todos []map[string]any) [][]string {
	rows := make([][]string, 0, len(todos))
	for _, t := range todos {
		var keys []string
		if options, ok := t["options"].([]any); ok {
			for _, o := range options {
				if m, ok := o.(map[string]any); ok {
					keys = append(keys, strVal(m, "key"))
				}
			}
		}
		rows = append(rows, []string{
			strVal(t, "id"), strVal(t, "status"), fmt.Sprint(t["revision"]), strVal(t, "title"),
			strings.Join(keys, "/"), strVal(t, "chosen_key"), strVal(t, "issue_identifier"),
		})
	}
	return rows
}

func printTodo(cmd *cobra.Command, todo map[string]any) error {
	if output, _ := cmd.Flags().GetString("output"); output == "table" {
		cli.PrintTable(os.Stdout, todoHeaders, todoRows([]map[string]any{todo}))
		return nil
	}
	return cli.PrintJSON(os.Stdout, todo)
}

func todoPath(id string) string {
	return "/api/router/todos/" + url.PathEscape(strings.TrimSpace(id))
}

func runTodoList(cmd *cobra.Command, _ []string) error {
	client, err := newAPIClient(cmd)
	if err != nil {
		return err
	}
	ctx, cancel := cli.APIContext(context.Background())
	defer cancel()
	path := "/api/router/todos"
	if all, _ := cmd.Flags().GetBool("all"); all {
		path += "?all=true"
	}
	var result struct {
		Todos []map[string]any `json:"todos"`
	}
	if err := client.GetJSON(ctx, path, &result); err != nil {
		return fmt.Errorf("list to-dos: %w", err)
	}
	if output, _ := cmd.Flags().GetString("output"); output == "json" {
		return cli.PrintJSON(os.Stdout, result.Todos)
	}
	cli.PrintTable(os.Stdout, todoHeaders, todoRows(result.Todos))
	return nil
}

func runTodoGet(cmd *cobra.Command, args []string) error {
	client, err := newAPIClient(cmd)
	if err != nil {
		return err
	}
	ctx, cancel := cli.APIContext(context.Background())
	defer cancel()
	var todo map[string]any
	if err := client.GetJSON(ctx, todoPath(args[0]), &todo); err != nil {
		return fmt.Errorf("get to-do: %w", err)
	}
	return printTodo(cmd, todo)
}

// todoOptions pairs --option KEY=LABEL with --consequence KEY=TEXT, in the
// order the options were given.
func todoOptions(cmd *cobra.Command) ([]map[string]string, error) {
	options, _ := cmd.Flags().GetStringArray("option")
	consequences, _ := cmd.Flags().GetStringArray("consequence")
	out := make([]map[string]string, 0, len(options))
	index := map[string]int{}
	for _, o := range options {
		key, label, ok := strings.Cut(o, "=")
		key, label = strings.TrimSpace(key), strings.TrimSpace(label)
		if !ok || key == "" || label == "" {
			return nil, fmt.Errorf("--option %q: want KEY=LABEL, e.g. \"A=Merge now\"", o)
		}
		if _, dup := index[key]; dup {
			return nil, fmt.Errorf("--option %s is given twice", key)
		}
		index[key] = len(out)
		out = append(out, map[string]string{"key": key, "label": label, "consequence": ""})
	}
	for _, c := range consequences {
		key, text, ok := strings.Cut(c, "=")
		key = strings.TrimSpace(key)
		i, known := index[key]
		if !ok || !known {
			return nil, fmt.Errorf("--consequence %q: want KEY=TEXT for a key given with --option", c)
		}
		out[i]["consequence"] = strings.TrimSpace(text)
	}
	return out, nil
}

// todoBody collects the flags that were set into the request body.
func todoBody(ctx context.Context, cmd *cobra.Command, client *cli.APIClient) (map[string]any, error) {
	body := map[string]any{}
	for flag, field := range map[string]string{
		"title": "title", "recommend": "recommendation", "not-covered": "not_covered", "scope": "scope",
	} {
		if cmd.Flags().Changed(flag) {
			v, _ := cmd.Flags().GetString(flag)
			body[field] = v
		}
	}
	why, set, err := resolveTextFlag(cmd, "why")
	if err != nil {
		return nil, err
	}
	if set {
		body["why"] = why
	}
	if cmd.Flags().Changed("option") || cmd.Flags().Changed("consequence") {
		options, err := todoOptions(cmd)
		if err != nil {
			return nil, err
		}
		body["options"] = options
	}
	if cmd.Flags().Changed("issue") {
		issue, _ := cmd.Flags().GetString("issue")
		issue = strings.TrimSpace(issue)
		if issue != "" {
			ref, err := resolveIssueRef(ctx, client, issue)
			if err != nil {
				return nil, fmt.Errorf("resolve --issue: %w", err)
			}
			issue = ref.ID
		}
		body["issue"] = issue
	}
	return body, nil
}

func runTodoAdd(cmd *cobra.Command, _ []string) error {
	if title, _ := cmd.Flags().GetString("title"); strings.TrimSpace(title) == "" {
		return fmt.Errorf("--title is required")
	}
	if options, _ := cmd.Flags().GetStringArray("option"); len(options) == 0 {
		return fmt.Errorf("at least one --option KEY=LABEL is required")
	}
	client, err := newAPIClient(cmd)
	if err != nil {
		return err
	}
	ctx, cancel := cli.APIContext(context.Background())
	defer cancel()
	body, err := todoBody(ctx, cmd, client)
	if err != nil {
		return err
	}
	var todo map[string]any
	if err := client.PostJSON(ctx, "/api/router/todos", body, &todo); err != nil {
		return fmt.Errorf("add to-do: %w", err)
	}
	return printTodo(cmd, todo)
}

func runTodoUpdate(cmd *cobra.Command, args []string) error {
	client, err := newAPIClient(cmd)
	if err != nil {
		return err
	}
	ctx, cancel := cli.APIContext(context.Background())
	defer cancel()
	body, err := todoBody(ctx, cmd, client)
	if err != nil {
		return err
	}
	if len(body) == 0 {
		return fmt.Errorf("nothing to change: pass --title, --why, --option, --consequence, --recommend, --not-covered, --scope or --issue")
	}
	if rev, _ := cmd.Flags().GetInt("revision"); rev > 0 {
		body["revision"] = rev
	}
	var todo map[string]any
	if err := client.PatchJSON(ctx, todoPath(args[0]), body, &todo); err != nil {
		return fmt.Errorf("update to-do: %w", err)
	}
	return printTodo(cmd, todo)
}

func runTodoWithdraw(cmd *cobra.Command, args []string) error {
	client, err := newAPIClient(cmd)
	if err != nil {
		return err
	}
	ctx, cancel := cli.APIContext(context.Background())
	defer cancel()
	reason, _ := cmd.Flags().GetString("reason")
	var todo map[string]any
	if err := client.PostJSON(ctx, todoPath(args[0])+"/withdraw", map[string]any{"reason": reason}, &todo); err != nil {
		return fmt.Errorf("withdraw to-do: %w", err)
	}
	return printTodo(cmd, todo)
}

func runTodoAck(cmd *cobra.Command, args []string) error {
	client, err := newAPIClient(cmd)
	if err != nil {
		return err
	}
	ctx, cancel := cli.APIContext(context.Background())
	defer cancel()
	var todo map[string]any
	if err := client.PostJSON(ctx, todoPath(args[0])+"/ack", map[string]any{}, &todo); err != nil {
		return fmt.Errorf("acknowledge to-do: %w", err)
	}
	return printTodo(cmd, todo)
}
