package cmd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"go.vber.ai/cli/internal/api"
	"go.vber.ai/cli/internal/brand"
	"go.vber.ai/cli/internal/ui"
)

func newTasksCmd(a *App) *cobra.Command {
	c := &cobra.Command{
		Use:     "tasks",
		Aliases: []string{"task"},
		Short:   "List, follow, cancel and download tasks",
	}
	c.AddCommand(newTasksListCmd(a), newTasksGetCmd(a), newTasksWaitCmd(a), newTasksCancelCmd(a), newTasksDownloadCmd(a))
	return c
}

var taskStatuses = []string{"queued", "processing", "succeeded", "failed", "canceled"}

func newTasksListCmd(a *App) *cobra.Command {
	var p api.ListTasksParams
	var since time.Duration
	var all bool
	c := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List recent tasks, newest first",
		Example: `
vber tasks list
vber tasks list --status processing
vber tasks list --model <model-id> --since 24h --json`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if p.Status != "" && !contains(taskStatuses, p.Status) {
				return usageErrf("--status must be one of %s", strings.Join(taskStatuses, ", "))
			}
			if p.Limit < 1 || p.Limit > 100 {
				return usageErr("--limit must be between 1 and 100")
			}
			if since > 0 {
				p.CreatedAfter = a.now().Add(-since).Unix()
			}
			client, err := a.client(false)
			if err != nil {
				return err
			}
			var tasks []api.Task
			var next *string
			var raw []byte
			for page := 0; ; page++ {
				list, res, err := client.ListTasks(cmd.Context(), p)
				if err != nil {
					return err
				}
				tasks = append(tasks, list.Data...)
				next, raw = list.NextCursor, res.Body
				if !all || next == nil || *next == "" || page >= 49 {
					break
				}
				p.Cursor = *next
			}
			if a.jsonOut() {
				if !all {
					return a.printJSON(raw)
				}
				return a.printJSON(map[string]any{"object": "list", "data": tasks, "next_cursor": next})
			}
			if len(tasks) == 0 {
				a.note("No tasks yet. Start one: %s run video <model> \"…\"", brand.Binary)
				return nil
			}
			st := a.out()
			t := ui.Table{Columns: []ui.Column{
				{Title: "Task"}, {Title: "Model", Flex: true, Min: 8}, {Title: "Status"}, {Title: "Cost", Align: ui.Right}, {Title: "Created", Align: ui.Right},
			}}
			now := a.now()
			for i := range tasks {
				tk := &tasks[i]
				status := st.Status(tk.Status)
				switch {
				case tk.Status == "processing" && tk.Progress > 0:
					status += st.Dim(fmt.Sprintf(" %d%%", tk.Progress))
				case tk.Status == "queued" && tk.QueuePosition != nil:
					status += st.Dim(fmt.Sprintf(" #%d", *tk.QueuePosition))
				}
				t.Add(tk.ID, tk.Model, status, taskCost(st, tk), st.Dim(ui.Ago(tk.CreatedAt, now)))
			}
			if err := t.Render(a.Stdout, st, a.tableWidth(), ""); err != nil {
				return err
			}
			if next != nil && *next != "" && a.Term.StdoutTTY && !a.opts.quiet {
				fmt.Fprintln(a.Stdout, st.Dim("\nmore: "+brand.Binary+" tasks list --cursor "+*next))
			}
			return nil
		},
	}
	f := c.Flags()
	f.StringVar(&p.Status, "status", "", "filter: "+strings.Join(taskStatuses, ", "))
	f.StringVar(&p.Model, "model", "", "filter by model ID")
	f.IntVar(&p.Limit, "limit", 20, "page size (1-100)")
	f.StringVar(&p.Cursor, "cursor", "", "continue from a previous page")
	f.DurationVar(&since, "since", 0, "only tasks created within this duration, e.g. 24h")
	f.BoolVar(&all, "all", false, "follow every page (up to 50)")
	_ = c.RegisterFlagCompletionFunc("status", cobra.FixedCompletions(taskStatuses, cobra.ShellCompDirectiveNoFileComp))
	_ = c.RegisterFlagCompletionFunc("model", func(cmd *cobra.Command, _ []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
		return a.modelCompletions(cmd.Context(), ""), cobra.ShellCompDirectiveNoFileComp
	})
	return c
}

func taskCost(st ui.Style, t *api.Task) string {
	switch {
	case t.Cost != nil:
		return ui.Money(*t.Cost)
	case t.CostEstimate != nil:
		return st.Dim("~" + ui.Money(*t.CostEstimate))
	}
	return st.Dim("—")
}

func newTasksGetCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:               "get <task>",
		Aliases:           []string{"show"},
		Short:             "Show a task",
		Args:              exactArgs(1, "one task ID"),
		ValidArgsFunction: a.completeTasks(taskAny),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := a.client(false)
			if err != nil {
				return err
			}
			t, res, err := client.GetTask(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if a.jsonOut() {
				return a.printJSON(res.Body)
			}
			a.renderTaskResult(t, nil, true)
			return nil
		},
	}
}

func newTasksWaitCmd(a *App) *cobra.Command {
	var timeout time.Duration
	var output string
	var force bool
	c := &cobra.Command{
		Use:   "wait <task>",
		Short: "Wait for a task to finish (and optionally download it)",
		Long: `Wait for a task to finish, with a live progress line (a queued task shows its place in the
queue). A poll that fails for a passing reason does not end the wait. The exit code tells the outcome: 0 succeeded, 13 canceled, 14 still queued or running at
--timeout (the task carries on), or the code of the task's error.`,
		Example:           "\nvber tasks wait task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VA -o ./out/",
		Args:              exactArgs(1, "one task ID"),
		ValidArgsFunction: a.completeTasks(taskActive),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := a.client(false)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			t, raw, err := a.waitTask(ctx, client, &api.Task{ID: args[0]}, timeout)
			if err != nil {
				return err
			}
			return a.finishTask(ctx, client, t, raw, output, force, "")
		},
	}
	c.Flags().DurationVar(&timeout, "timeout", 30*time.Minute, "give up waiting after this long (exit code 14)")
	c.Flags().Lookup("timeout").DefValue = "30m"
	c.Flags().StringVarP(&output, "output", "o", "", "download the results to this file or directory")
	c.Flags().BoolVar(&force, "force", false, "overwrite existing files")
	return c
}

func newTasksCancelCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "cancel <task>",
		Short: "Cancel a task that is still queued (free)",
		Long: `Cancel a task that is still queued: it never starts, its authorized amount is released in full
and nothing is charged. A task that has started (processing) or finished can no longer be canceled:
the command exits 10 (conflict) and the task is not affected; a running task that returns to the
queue can be canceled again. A task that is already canceled is shown as it is: one stopped by
support after it started can carry a charge, shown as its cost.`,
		Args:              exactArgs(1, "one task ID"),
		ValidArgsFunction: a.completeTasks(taskQueued),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := a.client(false)
			if err != nil {
				return err
			}
			t, res, err := client.CancelTask(cmd.Context(), args[0])
			var ae *api.Error
			if errors.As(err, &ae) && ae.Code == "task_not_cancellable" {
				return &hintError{err: err, hint: a.notCancellableHint(cmd.Context(), client, args[0])}
			}
			if err != nil {
				return err
			}
			if a.jsonOut() {
				return a.printJSON(res.Body)
			}
			if t.Status == "canceled" {
				a.reportCanceled(t)
				return nil
			}
			// Not an answer the API gives (a cancel is canceled or 409); shown as is, never as success.
			a.note("%s is %s", t.ID, a.errs().Status(t.Status))
			return nil
		},
	}
}

// reportCanceled prints the outcome of a cancel from the task the API returned, never from an
// assumption. The customer's own cancel only reaches a queued task and is free, but the same 200
// also answers a task that was canceled already, including one support force-canceled after it
// had started: that one is settled by the cancel rules and can carry a charge.
// Only support can stop a started task, so started_at tells the two apart.
func (a *App) reportCanceled(t *api.Task) {
	st := a.errs()
	charge := "nothing was charged"
	if t.Cost != nil && charged(*t.Cost) {
		charge = "charged " + ui.Money(*t.Cost)
	}
	if t.StartedAt == nil {
		if charge == "nothing was charged" {
			charge = "it never started; nothing was charged"
		}
		a.success("Canceled %s %s", t.ID, st.Dim("("+charge+")"))
		return
	}
	a.success("%s was already canceled %s", t.ID, st.Dim("(stopped by support after it started; "+charge+")"))
}

// notCancellableHint words the 409 task_not_cancellable by the task's state, read back after the
// refusal (the 409 only says what the task was at that moment): a running task is charged only for
// what it produces and is cancelable again if it returns to the queue, a finished one has nothing
// left to cancel and already carries its cost, and one that is queued again can be canceled now.
// If the task cannot be read, the hint keeps to what is true of every refused cancel.
func (a *App) notCancellableHint(ctx context.Context, client *api.Client, id string) string {
	bin := brand.Binary
	t, _, err := client.GetTask(ctx, id)
	if err != nil {
		return "only a queued task can be canceled; see where this one is: " + bin + " tasks get " + id
	}
	cost := ""
	if t.Cost != nil {
		cost = ", cost " + ui.Money(*t.Cost)
	}
	switch t.Status {
	case "succeeded":
		return "it has already finished (succeeded" + cost + "); get the result: " + bin + " tasks download " + t.ID
	case "failed":
		if t.Cost == nil || !charged(*t.Cost) {
			cost = "; nothing was charged"
		}
		return "it has already finished (failed" + cost + "); see why: " + bin + " tasks get " + t.ID
	case "canceled":
		return "it has already been canceled; see it: " + bin + " tasks get " + t.ID
	case "queued":
		// A started task can return to the queue: it is cancelable again, free.
		return "it is queued again and can be canceled now: " + bin + " tasks cancel " + t.ID
	}
	return "it is running and cannot be canceled now; it is charged only for what it produces, and if it" +
		" returns to the queue it can be canceled again (follow it: " + bin + " tasks wait " + t.ID + ")"
}

func newTasksDownloadCmd(a *App) *cobra.Command {
	var output string
	var force bool
	c := &cobra.Command{
		Use:   "download <task>",
		Short: "Download a task's result files (resumable)",
		Long: `Download every result file of a succeeded task. Interrupted downloads resume where they
stopped; existing files are kept unless --force is given, so running it again after a failure fetches
only what is missing. When -o names a file and the task has several, the first (the video, the model)
goes there and the others beside it. Files that refer to each other by name (an OBJ, its materials and
textures) keep their names, in a directory named after the task.`,
		Example: `
vber tasks download task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VA
vber tasks download task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VA -o clip.mp4
vber tasks download task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VA -o ./renders/ --json`,
		Args:              exactArgs(1, "one task ID"),
		ValidArgsFunction: a.completeTasks(taskAny),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := a.client(false)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			t, _, err := client.GetTask(ctx, args[0])
			if err != nil {
				return err
			}
			if t.Status != "succeeded" {
				if !t.Terminal() {
					return usageHint(fmt.Sprintf("%s is still %s", t.ID, t.Status), "wait and download: "+brand.Binary+" tasks wait "+t.ID+" -o "+orDot(output))
				}
				return &taskEndedError{task: t}
			}
			if t.OutputExpired {
				return usageErrf("%s's result files expired %s and were deleted", t.ID, ui.Timestamp(t.ExpiresAt))
			}
			refs := collectOutputs(t.Output)
			if len(refs) == 0 {
				return usageErrf("%s has no result files", t.ID)
			}
			saved, err := a.saveOutputs(ctx, refs, output, t.ID, force, a.taskRenewer(ctx, client, t.ID))
			if err != nil {
				if a.jsonOut() {
					out := map[string]any{"task": t.ID, "files": saved} // what was saved, on stdout
					var fe *saveFilesError
					if errors.As(err, &fe) {
						out["failed"] = fe.failed
					}
					_ = a.printJSON(out)
				} else {
					a.reportSaved(saved)
				}
				resume := brand.Binary + " tasks download " + t.ID
				if output != "" {
					resume += " -o " + shellQuote(output)
				}
				return &resultSaveError{err: err, taskID: t.ID, hint: "run it again for what is missing: " + resume}
			}
			if a.jsonOut() {
				return a.printJSON(map[string]any{"task": t.ID, "files": saved})
			}
			a.reportSaved(saved)
			return nil
		},
	}
	c.Flags().StringVarP(&output, "output", "o", "", "file or directory (default: current directory)")
	c.Flags().BoolVar(&force, "force", false, "overwrite existing files")
	return c
}

func orDot(s string) string {
	if s == "" {
		return "."
	}
	return s
}

// Task filters of completeTasks.
const (
	taskAny    = iota
	taskActive // not terminal (wait)
	taskQueued // not started yet (cancel)
)

// completeTasks completes recent task IDs: every one, the active ones (wait) or the queued ones
// (cancel).
func (a *App) completeTasks(filter int) cobra.CompletionFunc {
	return func(cmd *cobra.Command, args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
		if len(args) > 0 || a.setup() != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		client, err := a.client(false)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		list, _, err := client.ListTasks(cmd.Context(), api.ListTasksParams{Limit: 30})
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		var out []cobra.Completion
		for _, t := range list.Data {
			if (filter == taskActive && t.Terminal()) || (filter == taskQueued && !t.Cancellable()) {
				continue
			}
			out = append(out, cobra.CompletionWithDesc(t.ID, t.Model+" "+t.Status))
		}
		return out, cobra.ShellCompDirectiveNoFileComp
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
