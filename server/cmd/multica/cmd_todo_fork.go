// Added by the mouse9527/multica fork: the owner's to-do book in a Super Agent chat (M-700), approval cards and recording the owner's typed choices (M-714), the owner's own words with a choice (M-795).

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
// fail outside a chat run. The owner decides in the chat's to-do bar; when
// they answer a card by typing in the chat instead, the agent records that
// choice for them with `todo record`.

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

var todoRecordCmd = &cobra.Command{
	Use:   "record <id>",
	Short: "Record on its card a plain choice the owner typed in the chat (\"2B\")",
	Long: "Record on its card a choice the owner typed in this chat instead of choosing in the to-do bar.\n\n" +
		"Pass the option and the revision of the card you read; the server reads the owner's messages itself. " +
		"It records only a plain choice: a message that is nothing but the card's number and option (\"2B\", \"2 选 B\", \"1A 2B\"), " +
		"or the option alone (\"选 B\") when the card was the only open one on the owner's bar. " +
		"The number is the card's place among the open cards on the owner's bar while they wrote; NO in `multica todo list` is its place now, " +
		"which moves as cards close or arrive, and the server refuses when the owner's number names another card. The card must still be at the revision " +
		"the owner's bar showed when they sent it, and their latest message since must not say anything else about it. " +
		"This holds for every card, merge and deploy approvals included: the choice is recorded at the card's current revision. " +
		"When it refuses, record nothing and do not act: ask the owner to choose on the card. " +
		"The decision counts as the owner's and shows in the to-do bar as recorded by you.",
	Args: exactArgs(1),
	RunE: runTodoRecord,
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
	todoCmd.AddCommand(todoListCmd, todoGetCmd, todoAddCmd, todoUpdateCmd, todoWithdrawCmd, todoRecordCmd, todoAckCmd)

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
		c.Flags().String("kind", "", "decision (default), or merge / deploy for an approval card, which names --issue and --head")
		c.Flags().String("head", "", "The commit SHA a merge or deploy approval is for")
		c.Flags().String("output", "json", "Output format: table or json")
	}
	todoUpdateCmd.Flags().Int("revision", 0, "Revision you read (from list or get); refuse the change if it moved")
	todoWithdrawCmd.Flags().String("reason", "", "Why it no longer needs a decision")
	todoWithdrawCmd.Flags().String("output", "json", "Output format: table or json")
	todoAckCmd.Flags().String("output", "json", "Output format: table or json")
	todoRecordCmd.Flags().String("option", "", "The option key the owner chose, e.g. B")
	todoRecordCmd.Flags().Int("revision", 0, "Revision of the card you read (from list or get)")
	todoRecordCmd.Flags().String("output", "json", "Output format: table or json")
}

var todoHeaders = []string{"NO", "ID", "STATUS", "REV", "KIND", "TITLE", "OPTIONS", "CHOSEN", "ISSUE", "HEAD", "OWNER NOTE"}

// todoOtherKey is the chosen_key of the owner's own answer instead of an
// option (agentrouter.OwnerTodoOtherKey); the answer is in owner_note.
const todoOtherKey = "_owner_own_answer"

// todoRows renders to-dos as a table. NO is an open card's place among the
// chat's open cards, as the owner's to-do bar shows it now; it moves as cards
// close or arrive, so a "2B" the owner typed is checked by the server against
// the bar they saw (M-746). Cards that are not open have none. OWNER NOTE is
// what the owner wrote with their choice on the to-do bar (M-795): a note to
// the option, or, where CHOSEN is "other", their own answer.
func todoRows(todos []map[string]any) [][]string {
	rows := make([][]string, 0, len(todos))
	for _, t := range todos {
		no := ""
		if n, ok := t["number"].(float64); ok && n > 0 {
			no = fmt.Sprint(int(n))
		}
		chosen := strVal(t, "chosen_key")
		if chosen == todoOtherKey {
			chosen = "other (own answer)"
		}
		if chosen != "" && strVal(t, "decided_via") == "agent" {
			chosen += " (recorded)"
		}
		var keys []string
		if options, ok := t["options"].([]any); ok {
			for _, o := range options {
				if m, ok := o.(map[string]any); ok {
					keys = append(keys, strVal(m, "key"))
				}
			}
		}
		rows = append(rows, []string{
			no, strVal(t, "id"), strVal(t, "status"), fmt.Sprint(t["revision"]), strVal(t, "kind"), strVal(t, "title"),
			strings.Join(keys, "/"), chosen, strVal(t, "issue_identifier"), strVal(t, "head"), oneLineCell(strVal(t, "owner_note")),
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
		"kind": "kind", "head": "head",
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
		return fmt.Errorf("nothing to change: pass --title, --why, --option, --consequence, --recommend, --not-covered, --scope, --issue, --kind or --head")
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

// todoRecordBody checks the flags of `todo record` and builds its request.
func todoRecordBody(cmd *cobra.Command) (map[string]any, error) {
	option, _ := cmd.Flags().GetString("option")
	revision, _ := cmd.Flags().GetInt("revision")
	switch {
	case strings.TrimSpace(option) == "":
		return nil, fmt.Errorf("--option is required: the option key the owner chose")
	case revision <= 0:
		return nil, fmt.Errorf("--revision is required: the revision of the card you read")
	}
	return map[string]any{"option_key": strings.TrimSpace(option), "revision": revision}, nil
}

func runTodoRecord(cmd *cobra.Command, args []string) error {
	body, err := todoRecordBody(cmd)
	if err != nil {
		return err
	}
	client, err := newAPIClient(cmd)
	if err != nil {
		return err
	}
	ctx, cancel := cli.APIContext(context.Background())
	defer cancel()
	var todo map[string]any
	if err := client.PostJSON(ctx, todoPath(args[0])+"/record", body, &todo); err != nil {
		return fmt.Errorf("record the owner's choice: %w", err)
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

// oneLineCell keeps a multi-line value in its table row: line breaks are
// shown as \n and \r, so the table stays aligned. --output json keeps the
// value as written.
func oneLineCell(s string) string {
	return strings.NewReplacer("\r", `\r`, "\n", `\n`).Replace(s)
}
