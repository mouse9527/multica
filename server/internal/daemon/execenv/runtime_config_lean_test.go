// This file belongs to the mouse9527/multica fork (not present upstream): M-259 (upstream sync M-277).

package execenv

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const (
	leanTestAgentID      = "0a1b2c3d-0000-4000-8000-000000000001"
	leanTestOtherAgentID = "0a1b2c3d-0000-4000-8000-000000000002"
)

func leanTestRepos(n int) []RepoContextForEnv {
	repos := make([]RepoContextForEnv, n)
	for i := range repos {
		repos[i] = RepoContextForEnv{URL: fmt.Sprintf("https://github.com/org/repo-%d", i+1)}
	}
	return repos
}

func leanTestRepoResource(url string) ProjectResourceForEnv {
	ref, _ := json.Marshal(map[string]string{"url": url})
	return ProjectResourceForEnv{ID: "res-1", ResourceType: "github_repo", ResourceRef: ref}
}

// leanTestIssueContext is a typical issue run in a workspace like this fork's:
// a project workflow, a project with one bound repo, workspace context and the
// platform skill.
func leanTestIssueContext() TaskContextForEnv {
	return TaskContextForEnv{
		IssueID:            "11111111-2222-3333-4444-555555555555",
		AgentID:            leanTestAgentID,
		AgentName:          "Dev",
		AgentInstructions:  "You are the developer agent.",
		WorkspaceContext:   "## Decisions\n\nThe decision section of the issue body wins over earlier plans.\n\n## Decision card\n\nAsk the owner with options A and B.",
		Repos:              []RepoContextForEnv{{URL: "https://github.com/org/app"}},
		ProjectID:          "proj-1",
		ProjectTitle:       "app",
		ProjectDescription: "Project rules live here.",
		ProjectResources:   []ProjectResourceForEnv{leanTestRepoResource("https://github.com/org/app")},
		AgentSkills:        []SkillContextForEnv{platformSkillFixture()},
		HasProjectWorkflow: true,
	}
}

// leanTestContexts covers every task kind and every branch that changes the
// set of headings.
func leanTestContexts() map[string]TaskContextForEnv {
	issue := leanTestIssueContext()

	builtinStatuses := issue
	builtinStatuses.HasProjectWorkflow = false
	builtinStatuses.IssueStatuses = []IssueStatusForEnv{{Key: "qa", Name: "QA", Category: "started"}}

	leader := issue
	leader.IsSquadLeader = true
	leader.HasProjectWorkflow = false

	requesting := issue
	requesting.RequestingUserName = "Owner"
	requesting.RequestingUserProfileDescription = "Prefers short answers."

	noProject := issue
	noProject.ProjectID, noProject.ProjectTitle, noProject.ProjectDescription, noProject.ProjectResources = "", "", "", nil
	noProject.Repos = leanTestRepos(15)

	pinned := issue
	pinned.Repos = []RepoContextForEnv{{URL: "https://github.com/org/app", Ref: "release/v2"}}

	statusMap := issue
	statusMap.ProjectWorkflowStatusMap = true

	statusMapLeader := statusMap
	statusMapLeader.IsSquadLeader = true

	docs := issue
	docs.DocsEnabled = true

	questions := docs
	questions.AgentQuestionsEnabled = true

	replyActions := issue
	replyActions.ReplyActionsEnabled = true

	projectMain := TaskContextForEnv{ChatSessionID: "chat-1", IsProjectMainChat: true, AgentID: leanTestAgentID, AgentName: "Dev", ProjectID: "proj-1", ProjectTitle: "app"}

	return map[string]TaskContextForEnv{
		"issue-project-workflow":  issue,
		"issue-builtin-statuses":  builtinStatuses,
		"issue-squad-leader":      leader,
		"issue-requesting-user":   requesting,
		"issue-no-project":        noProject,
		"issue-pinned-repo":       pinned,
		"issue-status-map":        statusMap,
		"issue-status-map-leader": statusMapLeader,
		"issue-docs":              docs,
		"issue-questions":         questions,
		"issue-reply-actions":     replyActions,
		"doc-comment":             {DocID: "doc-1", DocsEnabled: true, AgentID: leanTestAgentID, AgentName: "Dev", Repos: leanTestRepos(2), AgentSkills: []SkillContextForEnv{platformSkillFixture()}},
		"chat-web":                {ChatSessionID: "chat-1", AgentID: leanTestAgentID, AgentName: "Dev", Repos: leanTestRepos(2), AgentSkills: []SkillContextForEnv{platformSkillFixture()}},
		"chat-slack":              {ChatSessionID: "chat-1", ChatChannelType: ChannelTypeSlack, AgentID: leanTestAgentID, AgentName: "Dev"},
		"chat-project-main":       projectMain,
		"quick-create":            {QuickCreatePrompt: "make an issue", AgentID: leanTestAgentID, AgentName: "Dev", Repos: leanTestRepos(2), ProjectID: "proj-1", ProjectTitle: "app"},
		"autopilot":               {AutopilotRunID: "run-1", AutopilotID: "ap-1", AgentID: leanTestAgentID, AgentName: "Dev", Repos: leanTestRepos(2)},
	}
}

// briefHeadings returns the brief's markdown heading lines (levels 1–3) in
// order.
func briefHeadings(brief string) []string {
	var out []string
	for _, line := range strings.Split(brief, "\n") {
		if strings.HasPrefix(line, "# ") || strings.HasPrefix(line, "## ") || strings.HasPrefix(line, "### ") {
			out = append(out, line)
		}
	}
	return out
}

func assertSameHeadings(t *testing.T, slim, lean string) {
	t.Helper()
	want, got := briefHeadings(slim), briefHeadings(lean)
	if strings.Join(want, "\n") != strings.Join(got, "\n") {
		t.Fatalf("lean brief headings drifted from upstream; port the upstream change into runtime_config_lean.go.\nupstream:\n%s\n\nlean:\n%s",
			strings.Join(want, "\n"), strings.Join(got, "\n"))
	}
}

// TestLeanBriefHeadingsMatchUpstream is the drift guard: an upstream sync that
// adds, renames, drops or reorders a section fails here until the lean brief
// follows.
func TestLeanBriefHeadingsMatchUpstream(t *testing.T) {
	t.Parallel()
	for name, ctx := range leanTestContexts() {
		name, ctx := name, ctx
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, provider := range []string{"claude", "codex", "traecli", "antigravity"} {
				assertSameHeadings(t, buildMetaSkillContentSlim(provider, ctx), buildMetaSkillContentLean(provider, ctx))
			}
		})
	}
}

// Not parallel: it switches the package-level runtimeGOOS.
func TestLeanBriefHeadingsMatchUpstreamOnWindows(t *testing.T) {
	saved := runtimeGOOS
	t.Cleanup(func() { runtimeGOOS = saved })
	runtimeGOOS = "windows"
	for name, ctx := range leanTestContexts() {
		slim, lean := buildMetaSkillContentSlim("claude", ctx), buildMetaSkillContentLean("claude", ctx)
		t.Run(name, func(t *testing.T) { assertSameHeadings(t, slim, lean) })
	}
	lean := buildMetaSkillContentLean("claude", leanTestIssueContext())
	for _, want := range []string{"PowerShell", "`--content-file <path>`", "`$OutputEncoding`", "`$LASTEXITCODE`", "never `/tmp` or shared paths"} {
		if !strings.Contains(lean, want) {
			t.Errorf("windows lean brief lacks %q", want)
		}
	}
}

// TestLeanBriefKeepsHardRules pins the rules the shorter text must not lose.
// Each entry names the rule so a failure says what went missing.
func TestLeanBriefKeepsHardRules(t *testing.T) {
	t.Parallel()
	brief := buildMetaSkillContentLean("claude", leanTestIssueContext())
	rules := []struct{ rule, phrase string }{
		{"a settled run is terminal", "Multica marks the task terminal once your run's work has settled"},
		{"final comment is lost after exit", "the final comment you meant to post never sends"},
		{"no background-and-yield", "Never background-and-yield"},
		{"no standing by", "never end a turn \"standing by\""},
		{"no CI watch", "`gh pr checks --watch`"},
		{"no run watch", "`gh run watch`"},
		{"no sleep polls", "sleep/retry polls"},
		{"merge gate is not acceptance", "A repo's merge gate is NOT your acceptance criteria"},
		{"the one CI exception", "collect it as ONE foreground blocking call (`gh pr checks <pr> --watch`) inside this same turn"},
		{"never kill multica by name", "Never terminate `multica` or `multica.exe` by executable name"},
		{"daemon PID check", "`multica daemon status --output json`"},
		{"comment is the only delivery", "**Final results MUST be delivered via `multica issue comment add`.**"},
		{"logs are invisible", "The user does NOT see your terminal output or run logs"},
		{"final result only", "Post only your final result, before this turn exits"},
		{"file-first comments", "then post it with `--content-file <path>`"},
		{"no inline content", "Never use inline `--content`"},
		{"inline mangling incident", "MUL-2904"},
		{"heredoc incident", "#4182"},
		{"file inside workdir", "Write the file inside your working directory, never `/tmp` or shared paths"},
		{"comment add requires file", "Agent-authored bodies MUST use `--content-file`"},
		{"step 2 is mandatory", "Catch up on the comment history — this is mandatory"},
		{"step 2 scan command", "`--roots-only --summary --compact`"},
		{"step 2 expand command", "`--thread <id> --tail 30 --compact`"},
		{"step 2 has no silent waiver", "Silence about other threads is not a waiver"},
		{"step 4 is mandatory", "**Post your final results as a comment — this step is mandatory**"},
		{"step 4 parent of this turn", "`--parent` value given for THIS turn"},
		{"identity wins", "Agent Identity instructions have priority over the issue workflow below"},
		{"workflow status contract", "`[Project workflow]` in the per-turn message is this issue's status contract"},
		{"one issue one PR", "Default to one issue, one PR"},
		{"split by behavior", "slice by user-visible behavior, never by layer"},
		{"sub-issue skill pointer", "`references/sub-issues.md` in the `multica-platform` skill"},
		{"agent mention enqueues a run", "**enqueues a new run for that agent**"},
		{"member mention notifies", "**notifies a human**"},
		{"no local paths as links", "**Runtime-local paths are never deliverables.**"},
		{"stash rule", "never use `git stash` / `git stash pop` there"},
		{"CLI only", "never `curl` / `wget`"},
		{"no stdout merge", "never merge them (`2>&1`)"},
		{"partial description edits", "`multica issue edit-description <id> --old <exact text> --new <text>`"},
		{"whole-description base revision", "`--description-base-revision <description_revision from issue get>`"},
		{"parallel opening reads", "issue them together in ONE turn"},
	}
	for _, r := range rules {
		if !strings.Contains(brief, r.phrase) {
			t.Errorf("lean brief lost rule %q: missing %q", r.rule, r.phrase)
		}
	}
}

// Workspace context carries hard rules such as the decision record and the
// decision card. The lean brief must pass it, the project description and the
// agent instructions through byte for byte, never summarised.
func TestLeanBriefPassesOwnerTextThrough(t *testing.T) {
	t.Parallel()
	ctx := leanTestIssueContext()
	brief := buildMetaSkillContentLean("claude", ctx)
	for _, text := range []string{"## Workspace Context\n\n" + ctx.WorkspaceContext + "\n\n", ctx.ProjectDescription, ctx.AgentInstructions} {
		if !strings.Contains(brief, text) {
			t.Errorf("lean brief does not carry %q verbatim", text)
		}
	}
}

func TestLeanBriefRepositories(t *testing.T) {
	t.Parallel()
	const kept = "KEPT an existing checkout"

	t.Run("workspace fallback is capped", func(t *testing.T) {
		ctx := leanTestContexts()["issue-no-project"]
		brief := buildMetaSkillContentLean("claude", ctx)
		for i := 1; i <= leanRepoListLimit; i++ {
			if !strings.Contains(brief, fmt.Sprintf("- https://github.com/org/repo-%d\n", i)) {
				t.Fatalf("repo %d missing:\n%s", i, brief)
			}
		}
		if strings.Contains(brief, "repo-6\n") || strings.Contains(brief, "repo-15\n") {
			t.Fatalf("repos past the cap are listed:\n%s", brief)
		}
		if !strings.Contains(brief, "- …and 10 more in this workspace; `multica repo list` shows them all.") {
			t.Fatalf("missing the overflow line:\n%s", brief)
		}
		if !strings.Contains(buildMetaSkillContentSlim("claude", ctx), "repo-15\n") {
			t.Fatal("the upstream brief must keep listing every repo")
		}
	})

	t.Run("project with no repo resource falls back and is capped", func(t *testing.T) {
		ctx := leanTestIssueContext()
		ctx.ProjectResources = nil
		ctx.Repos = leanTestRepos(7)
		brief := buildMetaSkillContentLean("claude", ctx)
		if !strings.Contains(brief, "- …and 2 more in this workspace") || strings.Contains(brief, "repo-6\n") {
			t.Fatalf("project without repo resources should be capped:\n%s", brief)
		}
	})

	t.Run("project repos are never capped", func(t *testing.T) {
		ctx := leanTestIssueContext()
		ctx.Repos = leanTestRepos(7)
		brief := buildMetaSkillContentLean("claude", ctx)
		if !strings.Contains(brief, "repo-7\n") || strings.Contains(brief, "more in this workspace") {
			t.Fatalf("project repos must all be listed:\n%s", brief)
		}
	})

	t.Run("exactly at the cap has no overflow line", func(t *testing.T) {
		ctx := leanTestContexts()["issue-no-project"]
		ctx.Repos = leanTestRepos(leanRepoListLimit)
		brief := buildMetaSkillContentLean("claude", ctx)
		if strings.Contains(brief, "more in this workspace") {
			t.Fatalf("no overflow expected at the cap:\n%s", brief)
		}
	})

	t.Run("kept-checkout paragraph moves to the CLI output", func(t *testing.T) {
		ctx := leanTestIssueContext()
		if strings.Contains(buildMetaSkillContentLean("claude", ctx), kept) {
			t.Fatal("lean brief should not carry the kept-checkout paragraph")
		}
		if !strings.Contains(buildMetaSkillContentSlim("claude", ctx), kept) {
			t.Fatal("upstream brief changed: the kept-checkout anchor is gone, recheck the CLI note")
		}
	})

	t.Run("pinned repo keeps the base-branch rule", func(t *testing.T) {
		brief := buildMetaSkillContentLean("claude", leanTestContexts()["issue-pinned-repo"])
		for _, want := range []string{"(starts from `release/v2`)", "`gh pr create --base <that-branch>`", "confirm the target branch before opening a pull request"} {
			if !strings.Contains(brief, want) {
				t.Fatalf("pinned repo lacks %q:\n%s", want, brief)
			}
		}
	})
}

func TestLeanBriefListed(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		list, agent string
		want        bool
	}{
		{"", leanTestAgentID, false},
		{leanTestAgentID, "", false},
		{",,", "", false},
		{leanTestAgentID, leanTestAgentID, true},
		{" " + leanTestOtherAgentID + " , " + strings.ToUpper(leanTestAgentID) + " ", leanTestAgentID, true},
		{leanTestOtherAgentID, leanTestAgentID, false},
		{leanTestAgentID[:8], leanTestAgentID, false},
	} {
		if got := leanBriefListed(tc.list, tc.agent); got != tc.want {
			t.Errorf("leanBriefListed(%q, %q) = %v, want %v", tc.list, tc.agent, got, tc.want)
		}
	}
}

// Not parallel: t.Setenv changes the process environment.
func TestBuildMetaSkillContentLeanSwitch(t *testing.T) {
	ctx := leanTestIssueContext()
	slim := buildMetaSkillContentSlim("claude", ctx)
	lean := buildMetaSkillContentLean("claude", ctx)
	if slim == lean {
		t.Fatal("fixture renders the same brief both ways")
	}

	t.Setenv(LeanBriefAgentsEnv, "")
	if got := buildMetaSkillContent("claude", ctx); got != slim {
		t.Fatal("empty list must render the upstream brief byte for byte")
	}

	t.Setenv(LeanBriefAgentsEnv, leanTestOtherAgentID)
	if got := buildMetaSkillContent("claude", ctx); got != slim {
		t.Fatal("an unlisted agent must render the upstream brief")
	}

	t.Setenv(LeanBriefAgentsEnv, leanTestOtherAgentID+","+leanTestAgentID)
	if got := buildMetaSkillContent("claude", ctx); got != lean {
		t.Fatal("a listed agent must render the lean brief")
	}

	// One daemon serves several workspaces. The list matches agent IDs only,
	// so an agent of another workspace with a different ID — even with a large
	// repo list and no project — keeps the upstream brief.
	other := leanTestContexts()["issue-no-project"]
	other.AgentID = "0a1b2c3d-0000-4000-8000-0000000000ff"
	other.WorkspaceContext = "Another workspace's rules."
	if got := buildMetaSkillContent("claude", other); got != buildMetaSkillContentSlim("claude", other) {
		t.Fatal("an agent of another workspace that is not listed must keep the upstream brief")
	}
}

// TestLeanBriefByteComparison reports lean against upstream for the three
// task kinds the rollout compares, plus the issue run with Docs on (run with
// -v to see the numbers), and fails if a kind stops saving a meaningful
// amount. The floors sit 15–20% under the first CI measurement (issue 6191,
// chat 3106 bytes). Quick-create's is lower since upstream stripped it to its
// one command (MUL-11485), which leaves about 720 bytes to save.
func TestLeanBriefByteComparison(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		ctx      TaskContextForEnv
		minSaved int
	}{
		{"issue", leanTestIssueContext(), 5000},
		{"chat", leanTestContexts()["chat-web"], 2500},
		{"quick-create", leanTestContexts()["quick-create"], 600},
		// Docs are on for every workspace since upstream #11882, so this is
		// the issue run a current server sends.
		{"issue-docs", leanTestContexts()["issue-docs"], 5000},
	}
	var report strings.Builder
	for _, tc := range cases {
		slim := len(buildMetaSkillContentSlim("claude", tc.ctx))
		lean := len(buildMetaSkillContentLean("claude", tc.ctx))
		fmt.Fprintf(&report, "%s: upstream %d bytes, lean %d bytes, saved %d (%.1f%%)\n", tc.name, slim, lean, slim-lean, 100*float64(slim-lean)/float64(slim))
		if slim-lean < tc.minSaved {
			t.Errorf("%s: lean saves %d bytes, want at least %d", tc.name, slim-lean, tc.minSaved)
		}
	}
	t.Log("\n" + report.String())
}

// TestLeanBriefFollowsUpstreamStatusRules checks the status rules the lean
// brief shares with upstream (MUL-9913) and the doc additions (MUL-9933) that
// the heading guard cannot see, because they live inside sections.
func TestLeanBriefFollowsUpstreamStatusRules(t *testing.T) {
	t.Parallel()
	contexts := leanTestContexts()

	statusMap := buildMetaSkillContentLean("claude", contexts["issue-status-map"])
	for _, want := range []string{
		"This issue's status map is in `[Project workflow]`",
		"5. Before exiting, confirm the issue's status in `[Project workflow]` matches where things actually stand.",
		"`[Project workflow]` is this issue's status map.",
		issueStatusClosedRuleStatusMap,
		issueStatusNoWriteRule,
	} {
		if !strings.Contains(statusMap, want) {
			t.Errorf("status-map lean brief lacks %q", want)
		}
	}
	// The status map picks closed statuses from the map (MUL-10467), as the
	// upstream brief does; the catalog wording is for briefs without one.
	if strings.Contains(statusMap, issueStatusClosedRule) {
		t.Error("status-map lean brief carries the catalog closed-status rule")
	}
	if strings.Contains(statusMap, "`[Project workflow]` in the per-turn message is this issue's status contract") {
		t.Error("status-map lean brief still carries the step-command rules")
	}

	builtin := buildMetaSkillContentLean("claude", contexts["issue-builtin-statuses"])
	for _, want := range []string{issueStatusClosedRule, issueStatusNoWriteRule, "The `in_progress` / `in_review` / `blocked` rules above"} {
		if !strings.Contains(builtin, want) {
			t.Errorf("built-in status lean brief lacks %q", want)
		}
	}

	docs := buildMetaSkillContentLean("claude", contexts["issue-docs"])
	for _, want := range []string{"`multica doc list|search|get|edit|update|move|history|restore|comment|folder`", "`[Doc Title](mention://doc/<doc-id>)`"} {
		if !strings.Contains(docs, want) {
			t.Errorf("docs-enabled lean brief lacks %q", want)
		}
	}
	if strings.Contains(buildMetaSkillContentLean("claude", leanTestIssueContext()), "multica doc list") {
		t.Error("lean brief lists doc commands while docs are off")
	}

	docComment := buildMetaSkillContentLean("claude", contexts["doc-comment"])
	for _, want := range []string{"**You were asked for in a discussion on a Multica doc.**", "`multica doc comment add`"} {
		if !strings.Contains(docComment, want) {
			t.Errorf("doc-comment lean brief lacks %q", want)
		}
	}
}

// TestLeanBriefFollowsUpstreamSync1203 checks the upstream brief changes of
// the 2026-12-03 sync (M-459) that live inside sections, where the heading
// guard cannot see them.
func TestLeanBriefFollowsUpstreamSync1203(t *testing.T) {
	t.Parallel()
	contexts := leanTestContexts()

	issue := buildMetaSkillContentLean("claude", leanTestIssueContext())
	commands := strings.Index(issue, "## Available Commands")
	shell := strings.Index(issue, "## Shell Safety")
	if commands < 0 || shell < commands {
		t.Fatalf("lean brief lacks a Shell Safety section after Available Commands (MUL-10466)")
	}
	// Git, stash and stderr rules sit in Shell Safety, not in the command list.
	for _, rule := range []string{"never merge them (`2>&1`)", "Keep the configured Git identity unless asked", sharedStashRule} {
		if at := strings.Index(issue, rule); at < shell {
			t.Errorf("lean brief has %q outside Shell Safety", rule)
		}
	}
	// The whole-description base revision rides on the issue update entry
	// (MUL-10469).
	var update string
	for _, line := range strings.Split(issue, "\n") {
		if strings.HasPrefix(line, "- `multica issue update ") {
			update = line
		}
	}
	if !strings.Contains(update, "`--description-base-revision <description_revision from issue get>`") {
		t.Errorf("issue update entry lacks the base-revision rule: %q", update)
	}
	// A todo child waits until what it waits on is done or closed.
	if !strings.Contains(issue, "reaches done or closed") {
		t.Error("lean sub-issue rule still says a todo child starts once its blockers are unfinished")
	}

	// in_review does not advance stage barriers (MUL-10465).
	builtin := buildMetaSkillContentLean("claude", contexts["issue-builtin-statuses"])
	if !strings.Contains(builtin, "`in_review` does not start a later stage, which waits until the sub-issue is done or closed; the parent's wakeup waits for that too, unless the parent wakes once its sub-issues are delivered") {
		t.Error("built-in status lean brief lacks the in_review stage rule")
	}
	if strings.Contains(builtin, "stage barriers depend on it") {
		t.Error("built-in status lean brief still says stage barriers depend on in_review")
	}

	// Quick-create keeps only the output rule (upstream writeShellSafety).
	quick := buildMetaSkillContentLean("claude", contexts["quick-create"])
	if !strings.Contains(quick, "## Shell Safety") || !strings.Contains(quick, "never merge them (`2>&1`)") {
		t.Error("quick-create lean brief lacks the Shell Safety output rule")
	}
	if strings.Contains(quick, "git stash") {
		t.Error("quick-create lean brief carries the Git rules")
	}
}

// TestLeanBriefFollowsUpstreamSync1208 checks the upstream brief changes of
// the 2026-12-08 sync (M-644) that live inside sections, where the heading
// guard cannot see them.
func TestLeanBriefFollowsUpstreamSync1208(t *testing.T) {
	t.Parallel()
	contexts := leanTestContexts()

	// Step 1 reads the pinned comments first (MUL-10636).
	issue := buildMetaSkillContentLean("claude", leanTestIssueContext())
	pinned := strings.Index(issue, "`pinned_comments`")
	step2 := strings.Index(issue, "2. Catch up on the comment history")
	if pinned < 0 || step2 < pinned {
		t.Error("lean workflow step 1 lacks the pinned-comments rule")
	}
	if !strings.Contains(issue, "read them before the rest of the history") {
		t.Error("lean workflow step 1 lacks the pinned-comments reading order")
	}

	// Docs are the shared knowledge base, not a home for task output
	// (MUL-10692): the command entry no longer offers `doc create` as an
	// everyday command, and ## Output carries the upstream boundary verbatim.
	// Since the 2026-12-14 sync the entry points at that boundary instead of
	// restating it (TestLeanBriefFollowsUpstreamSync1214).
	docsCtx := contexts["issue-docs"]
	docs := buildMetaSkillContentLean("claude", docsCtx)
	var docEntry string
	for _, line := range strings.Split(docs, "\n") {
		if strings.HasPrefix(line, "- `multica doc ") {
			docEntry = line
		}
	}
	for _, want := range []string{
		"`multica doc list|search|get|edit|update|move|history|restore|comment|folder`",
		"existing workspace docs (the shared knowledge base / SSOT)",
	} {
		if !strings.Contains(docEntry, want) {
			t.Errorf("lean doc command entry lacks %q: %q", want, docEntry)
		}
	}
	if strings.Contains(docEntry, "|create|") {
		t.Errorf("lean doc command entry still lists create as an everyday command: %q", docEntry)
	}
	var boundary strings.Builder
	writeDocsBoundary(&boundary, kindIssue, docsCtx)
	output := strings.Index(docs, "## Output")
	if at := strings.Index(docs, boundary.String()); boundary.Len() == 0 || output < 0 || at < output {
		t.Error("lean issue Output lacks the upstream Docs boundary")
	}
	if !strings.Contains(docs, "deliver those in your comment on the issue instead") {
		t.Error("lean issue Docs boundary does not point at the issue comment")
	}
	// Long deliverables stay in the comment body (MUL-10694).
	if strings.Contains(docs, "<name>.md") {
		t.Error("lean issue brief routes long output to a Markdown attachment")
	}
	if strings.Contains(issue, "Workspace Docs are the shared knowledge base (SSOT)") {
		t.Error("lean brief carries the Docs boundary while Docs are off")
	}

	// Chat and run-only autopilot keep the upstream Output, boundary included.
	for _, name := range []string{"chat-web", "autopilot"} {
		ctx := contexts[name]
		ctx.DocsEnabled = true
		var want strings.Builder
		writeDocsBoundary(&want, classifyTask(ctx), ctx)
		if got := buildMetaSkillContentLean("claude", ctx); want.Len() == 0 || !strings.Contains(got, want.String()) {
			t.Errorf("%s lean brief lacks the upstream Docs boundary", name)
		}
	}
}

// TestLeanBriefFollowsUpstreamSync1214 checks the upstream brief changes of
// the 2026-12-14 sync (M-898) that live inside sections, where the heading
// guard cannot see them.
func TestLeanBriefFollowsUpstreamSync1214(t *testing.T) {
	t.Parallel()
	contexts := leanTestContexts()
	issue := buildMetaSkillContentLean("claude", leanTestIssueContext())

	// A per-turn Managed Git Identity block overrides the identity rule
	// (MUL-10855).
	if !strings.Contains(issue, "a `## Managed Git Identity` block in the per-turn message overrides this") {
		t.Error("lean Shell Safety lacks the Managed Git Identity override")
	}

	// Pinning comments is no longer part of workflow step 1.
	if strings.Contains(issue, "multica issue comment pin") {
		t.Error("lean workflow step 1 still teaches `issue comment pin`")
	}

	// Mentions: an issue run asks who acts next; a doc discussion does not.
	for _, want := range []string{
		"Before posting, ask who needs to act next",
		"a notification or thread reply alone does not restart the delegating agent",
		"saving a comment alone does not guarantee delivery",
		"If the result itself finishes the work, stop there.",
	} {
		if !strings.Contains(issue, want) {
			t.Errorf("lean issue Mentions lacks %q", want)
		}
	}
	docComment := buildMetaSkillContentLean("claude", contexts["doc-comment"])
	if !strings.Contains(docComment, "## Mentions") || strings.Contains(docComment, "Before posting, ask who needs to act next") {
		t.Error("lean doc-comment brief should keep Mentions without the issue hand-off paragraph")
	}

	// The doc command entry points at the Docs boundary, which every kind
	// listing it carries — doc discussions included.
	for _, name := range []string{"issue-docs", "doc-comment", "chat-web", "autopilot"} {
		ctx := contexts[name]
		ctx.DocsEnabled = true
		brief := buildMetaSkillContentLean("claude", ctx)
		if !strings.Contains(brief, "Creating a doc or folder (`doc create`, `doc folder create`): follow the Workspace Docs rule under `## Output`.") {
			t.Errorf("%s lean doc command entry does not point at the Docs boundary", name)
		}
		var boundary strings.Builder
		writeDocsBoundary(&boundary, classifyTask(ctx), ctx)
		if boundary.Len() == 0 || !strings.Contains(brief, boundary.String()) {
			t.Errorf("%s lean brief lacks the Docs boundary its doc command entry points at", name)
		}
	}

	// Sparse checkouts (MUL-10885): the repo line names the paths and the
	// brief says how to widen the checkout.
	sparse := leanTestIssueContext()
	sparse.Repos = []RepoContextForEnv{{URL: "https://github.com/org/mono", SparsePaths: []string{"server", " ", "apps/web"}}}
	brief := buildMetaSkillContentLean("claude", sparse)
	for _, want := range []string{
		"- https://github.com/org/mono (sparse paths: `server`, `apps/web`)",
		"`git sparse-checkout add <dir>`",
		"`git sparse-checkout disable`",
	} {
		if !strings.Contains(brief, want) {
			t.Errorf("lean sparse repository lacks %q", want)
		}
	}
	if strings.Contains(issue, "sparse-checkout") {
		t.Error("lean brief explains sparse checkouts without a sparse repository")
	}
}

// TestLeanBriefFollowsUpstreamSync1222 checks the upstream brief changes of
// the 2026-12-22 sync (M-1011, v0.16.0) that live inside sections, where the
// heading guard cannot see them.
func TestLeanBriefFollowsUpstreamSync1222(t *testing.T) {
	t.Parallel()
	issue := buildMetaSkillContentLean("claude", leanTestIssueContext())

	for _, want := range []string{
		// A workflow handoff or an assignment already starts the next run, so
		// a mention on top would run the step twice (MUL-11231).
		"If another agent must act and no workflow handoff, assignment, squad rule or wakeup already covers the next step, mention that agent and name that step",
		// The multi-thread reply block and the platform skill both point at
		// this Output exception (MUL-11229).
		"if a mention link in your comment was wrong (malformed, or a UUID not on the roster) and that agent still needs to act, post one follow-up in the same thread with only the corrected mention",
		"a blocked target is reported with its `reason_code`, never mentioned again",
		// The trigger itself arrived, so only "no other comment" waives the scan.
		"that no other comment arrived on this issue since your last run",
	} {
		if !strings.Contains(issue, want) {
			t.Errorf("lean issue brief lacks %q", want)
		}
	}
	if output := strings.Index(issue, "## Output"); strings.Index(issue, "One exception: if a mention link") < output {
		t.Error("lean corrected-mention exception sits outside ## Output")
	}

	// --no-sparse applies whenever a checkout is created or recreated
	// (MUL-11234).
	sparse := leanTestIssueContext()
	sparse.Repos = []RepoContextForEnv{{URL: "https://github.com/org/mono", SparsePaths: []string{"server"}}}
	brief := buildMetaSkillContentLean("claude", sparse)
	if !strings.Contains(brief, "`--no-sparse` applies only when `multica repo checkout` creates or recreates a checkout; a kept checkout retains its current sparse or full state.") {
		t.Error("lean sparse guidance does not scope --no-sparse to created or recreated checkouts")
	}
	if strings.Contains(brief, "first checkout") {
		t.Error("lean sparse guidance still ties --no-sparse to the first checkout")
	}
}

// TestLeanBriefFollowsUpstreamSync1222V0161 checks the rule the v0.16.1 sync
// changed inside Background Task Safety (M-1008): the Claude backend holds a run
// open for the background tasks Claude Code tracks (MUL-10453), so only Claude
// is told so; every other provider still loses background work at turn exit.
func TestLeanBriefFollowsUpstreamSync1222V0161(t *testing.T) {
	t.Parallel()
	const exits = "Multica marks the task terminal the moment your top-level turn exits"
	tracked := []string{
		"keeps the run open until it ends and its report is handled",
		"holds the run until the idle watchdog fails it, so stop it before you finish",
		"Anything you start outside that tracking (`&`, `nohup`, `setsid`) is orphaned when the run ends",
		"Never background-and-yield untracked work",
	}
	claude := buildMetaSkillContentLean("claude", leanTestIssueContext())
	codex := buildMetaSkillContentLean("codex", leanTestIssueContext())
	for _, want := range tracked {
		if !strings.Contains(claude, want) {
			t.Errorf("lean claude brief lacks %q", want)
		}
		if strings.Contains(codex, want) {
			t.Errorf("lean codex brief carries the Claude-only rule %q", want)
		}
	}
	if strings.Contains(claude, exits) {
		t.Error("lean claude brief still says background work ends with the turn")
	}
	if !strings.Contains(codex, exits) || !strings.Contains(codex, "Never background-and-yield: collect") {
		t.Error("lean codex brief lost the turn-exit rule")
	}
}

// TestLeanBriefFollowsUpstreamSync1222V0170 checks the upstream brief changes
// of the v0.17.0 sync (M-1009) that live inside sections, where the heading
// guard cannot see them.
func TestLeanBriefFollowsUpstreamSync1222V0170(t *testing.T) {
	t.Parallel()
	contexts := leanTestContexts()
	issue := buildMetaSkillContentLean("claude", leanTestIssueContext())
	for _, want := range []string{
		// The hold needs the CLI to report session state (MUL-11389).
		"When Claude Code reports session state, a non-ambient background task it tracks itself",
		"Without session state, the run ends at your first result and fails if such a task is still running",
		// Compact issue reads (#13069).
		"`multica issue get <id> --compact --output json`",
		// The per-turn block owns the parent read policy (#12881).
		"For sub-issues, follow the `[Parent issue]` block for parent reads.",
		// Editing a wrong mention in place, and how to tell (MUL-11391).
		"or edit the comment in place only when it provably reached no other agent (`references/mentions.md` in the `multica-platform` skill says how to tell); a blocked target",
	} {
		if !strings.Contains(issue, want) {
			t.Errorf("lean issue brief lacks %q", want)
		}
	}

	// Agent questions are taught only when the server takes them (MUL-7067).
	if strings.Contains(issue, "multica issue question ask") {
		t.Error("lean brief mentions questions although the server did not offer them")
	}
	questions := buildMetaSkillContentLean("claude", contexts["issue-questions"])
	var section strings.Builder
	writeAskingForDecision(&section)
	if !strings.Contains(questions, askQuestionCommandLine) || !strings.Contains(questions, section.String()) {
		t.Error("lean brief lacks the agent question command or section")
	}

	// Chat mention links are read-only references (MUL-11460).
	var references strings.Builder
	writeChatReferences(&references, false)
	if !strings.Contains(buildMetaSkillContentLean("claude", contexts["chat-web"]), references.String()) {
		t.Error("lean chat brief lacks the mention reference section")
	}

	// A skill mounted for one run stays out of the cached brief (MUL-11518).
	ephemeral := leanTestIssueContext()
	ephemeral.AgentSkills = append(append([]SkillContextForEnv(nil), ephemeral.AgentSkills...),
		SkillContextForEnv{Name: "one-off", Description: "d", Content: "c", Ephemeral: true})
	if got := buildMetaSkillContentLean("claude", ephemeral); got != issue {
		t.Error("an ephemeral skill changed the lean brief")
	}
}

// TestLeanBriefFollowsUpstreamSync1223V0171 checks the upstream brief changes
// of the v0.17.1 sync (M-1010) that live inside sections, where the heading
// guard cannot see them.
func TestLeanBriefFollowsUpstreamSync1223V0171(t *testing.T) {
	t.Parallel()
	contexts := leanTestContexts()
	issue := buildMetaSkillContentLean("claude", leanTestIssueContext())
	for _, want := range []string{
		// The claim can answer steps 1 and 2 with what the server read
		// (MUL-11508).
		"or the issue record the server read when it handed you this run",
		"that the issue has no comments yet",
		"group the first one with your first work command",
		// The managed app CLI replaces raw lark-cli (MUL-11662).
		"`multica app list` / `multica app feishu <args...>`",
		"never run raw `lark-cli` from `PATH`",
		// Any wakeup run may check in, not only a scheduled one (MUL-11617).
		"A wakeup run whose `[WAKEUP]` block offers `multica issue wakeup checkin`",
	} {
		if !strings.Contains(issue, want) {
			t.Errorf("lean issue brief lacks %q", want)
		}
	}

	// Step 4 points at the question card (MUL-11705), only when questions are on.
	questions := buildMetaSkillContentLean("claude", contexts["issue-questions"])
	step4, step5 := strings.Index(questions, "4. **Post your final results"), strings.Index(questions, "5. Before exiting")
	if at := strings.Index(questions, askQuestionStep4Line); at < step4 || at > step5 {
		t.Error("lean step 4 does not point at the question card")
	}
	if strings.Contains(issue, askQuestionStep4Line) {
		t.Error("lean step 4 mentions question cards although the server did not offer them")
	}

	// Quick-create carries none of the agent's execution context (MUL-11485).
	quickCtx := contexts["quick-create"]
	quickCtx.AgentInstructions = "You are the developer agent."
	quickCtx.WorkspaceContext = "Workspace rules."
	quickCtx.ProjectDescription = "Project rules live here."
	quickCtx.AgentSkills = []SkillContextForEnv{platformSkillFixture()}
	quick := buildMetaSkillContentLean("claude", quickCtx)
	for _, absent := range []string{
		"## Background Task Safety", "## Agent Identity", "## Workspace Context", "## Project Context", "## Skills",
		quickCtx.AgentInstructions, quickCtx.WorkspaceContext, quickCtx.ProjectDescription,
	} {
		if strings.Contains(quick, absent) {
			t.Errorf("lean quick-create brief carries %q", absent)
		}
	}

	// A project's main chat gets the Lead Agent contract, other chats do not
	// (MUL-11612).
	if !strings.Contains(buildMetaSkillContentLean("claude", contexts["chat-project-main"]), "### Project Lead Agent Contract") {
		t.Error("lean project main chat brief lacks the Lead Agent contract")
	}
	if strings.Contains(buildMetaSkillContentLean("claude", contexts["chat-web"]), "Project Lead Agent Contract") {
		t.Error("lean chat brief carries the Lead Agent contract outside a project main chat")
	}
}

// TestLeanBriefFollowsUpstreamSync1230V0172 checks the upstream brief changes
// of v0.17.2 that the heading comparison cannot see.
func TestLeanBriefFollowsUpstreamSync1230V0172(t *testing.T) {
	t.Parallel()
	contexts := leanTestContexts()
	issue := buildMetaSkillContentLean("claude", leanTestIssueContext())
	for _, want := range []string{
		// The daemon stops what a run started (MUL-11505): a detached service
		// is no longer best-effort, it is gone.
		"the daemon stops every process it started, including ones detached with `&`, `nohup`, or `setsid`",
		"only a service started with `multica env start <name>`",
		"say the service stops when the run ends",
		// Only the latest copy of the brief counts in a resumed session.
		"Follow only the latest copy",
	} {
		if !strings.Contains(issue, want) {
			t.Errorf("lean issue brief lacks %q", want)
		}
	}

	// One-click reply actions (MUL-11939), only when the server offers them.
	const flag = "[--action <spec>]"
	actions := buildMetaSkillContentLean("claude", contexts["issue-reply-actions"])
	for _, want := range []string{flag, "### Built-in reply actions", "`duplicate=<issue-id>`"} {
		if !strings.Contains(actions, want) {
			t.Errorf("lean brief with reply actions lacks %q", want)
		}
		if strings.Contains(issue, want) {
			t.Errorf("lean brief mentions %q although the server did not offer reply actions", want)
		}
	}

	// Chats can search their stored history (MUL-11913).
	if !strings.Contains(buildMetaSkillContentLean("claude", contexts["chat-web"]), "`multica chat search \"<keywords>\"`") {
		t.Error("lean chat brief lacks chat search")
	}
}

// TestLeanBriefFollowsUpstreamSync1230V0173 checks the upstream brief changes
// of v0.17.3 that the heading comparison cannot see.
func TestLeanBriefFollowsUpstreamSync1230V0173(t *testing.T) {
	t.Parallel()
	contexts := leanTestContexts()
	issue := buildMetaSkillContentLean("claude", leanTestIssueContext())
	if want := "it notifies nobody, so when a person has to act first, also ask that person"; !strings.Contains(issue, want) {
		t.Errorf("lean issue brief lacks %q", want)
	}

	// A question card carries its own files (MUL-12055), so the file line must
	// not send the agent to a second comment.
	const commentOnly = "pass `--attachment <path>` to `multica issue comment add` (repeatable)"
	questions := buildMetaSkillContentLean("claude", contexts["issue-questions"])
	if !strings.Contains(questions, askQuestionFileDeliveryLine) || strings.Contains(questions, commentOnly) {
		t.Error("lean brief with questions does not say a card carries its own files")
	}
	if strings.Contains(issue, askQuestionFileDeliveryLine) || !strings.Contains(issue, commentOnly) {
		t.Error("lean brief without questions mentions the question command for files")
	}
}

// Which statuses park an agent is per workspace since MUL-11419.
func TestLeanBriefParkedStatuses(t *testing.T) {
	t.Parallel()
	const starts = "starts an agent-assigned child once everything it waits on (an earlier stage, a `--blocked-by` issue) reaches done or closed"
	for _, tc := range []struct {
		name   string
		parked *[]string
		want   []string
		absent string
	}{
		{"older server", nil, []string{"`--status backlog` parks it."}, "`--no-start`"},
		{"nothing parks", &[]string{}, []string{"`backlog`, which auto-starts in this workspace", "create it unassigned in a status without a workflow handoff"}, "parks it"},
		{"configured", &[]string{"backlog", "on_hold"}, []string{"parked statuses (`backlog`, `on_hold`) hold it for parent review", "`--no-start` only suppresses"}, "auto-starts"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := leanTestIssueContext()
			ctx.ParkedStatusKeys = tc.parked
			brief := buildMetaSkillContentLean("claude", ctx)
			for _, want := range append(tc.want, starts, "`--stage <N>` orders stages.") {
				if !strings.Contains(brief, want) {
					t.Errorf("lean brief lacks %q", want)
				}
			}
			if strings.Contains(brief, tc.absent) {
				t.Errorf("lean brief carries %q", tc.absent)
			}
		})
	}
}

// Antigravity receives the brief as split rule files (runtime_config_rules.go),
// built from the upstream brief; the lean list does not change it.
// Not parallel: t.Setenv changes the process environment.
func TestLeanBriefDoesNotReachAntigravityRuleFiles(t *testing.T) {
	ctx := leanTestIssueContext()
	t.Setenv(LeanBriefAgentsEnv, leanTestAgentID)
	got, err := InjectRuntimeConfig(t.TempDir(), "antigravity", ctx)
	if err != nil {
		t.Fatalf("InjectRuntimeConfig: %v", err)
	}
	if want := buildMetaSkillContentSlim("antigravity", ctx); got != want {
		t.Fatal("antigravity rule files must carry the upstream brief even for a listed agent")
	}
}
