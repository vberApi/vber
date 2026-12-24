package cmd

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"go.vber.ai/cli/internal/api"
	"go.vber.ai/cli/internal/brand"
	"go.vber.ai/cli/internal/ui"
)

func newFilesCmd(a *App) *cobra.Command {
	c := &cobra.Command{
		Use:     "files",
		Aliases: []string{"file"},
		Short:   "Keep reference files in the asset library",
		Long: `The asset library keeps files until you delete them: reference images, audio, video, 3D
models and documents you use again and again. It is deduplicated by SHA-256 (the same bytes are stored once), and a file is used
as an input by its ID wherever a model takes a URL or a local path:

  ` + brand.Binary + ` run video <model> "…" --image-url file_…

Files given to run and quote as local paths are one-off inputs: they expire after a day and are
not part of the library.

An account opens its library once, before the first upload: ` + brand.Binary + ` files enable (or in the
console under Library). ` + brand.Binary + ` files usage shows whether it is open.`,
	}
	c.AddCommand(newFilesListCmd(a), newFilesUploadCmd(a), newFilesRemoveCmd(a), newFilesMoveCmd(a), newFilesGetCmd(a), newFilesUsageCmd(a), newFilesEnableCmd(a))
	return c
}

var fileTypes = []string{"image", "video", "audio", "3d", "document"}

func newFilesListCmd(a *App) *cobra.Command {
	var p api.ListFilesParams
	var folder string
	var all bool
	c := &cobra.Command{
		Use:     "ls",
		Aliases: []string{"list"},
		Short:   "List the asset library, newest first",
		Example: `
vber files ls
vber files ls --folder characters --recursive --type image
vber files ls --tag reference --query fox --json`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if p.Type != "" && !contains(fileTypes, p.Type) {
				return usageErrf("--type must be one of %s", strings.Join(fileTypes, ", "))
			}
			if p.Limit < 1 || p.Limit > 100 {
				return usageErr("--limit must be between 1 and 100")
			}
			if cmd.Flags().Changed("folder") {
				f := folderPath(folder)
				p.Folder = &f
			} else if p.Recursive {
				return usageErr("--recursive needs --folder (without --folder every folder is listed)")
			}
			client, err := a.client(false)
			if err != nil {
				return err
			}
			var files []api.File
			var next *string
			var raw []byte
			for page := 0; ; page++ {
				list, res, err := client.ListFiles(cmd.Context(), p)
				if err != nil {
					return err
				}
				files = append(files, list.Data...)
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
				return a.printJSON(map[string]any{"object": "list", "data": files, "next_cursor": next})
			}
			if len(files) == 0 {
				if p.Folder != nil || p.Type != "" || p.Tag != "" || p.Query != "" {
					a.note("No files match.")
				} else {
					a.note("The asset library is empty. Add a file: %s files upload <path>", brand.Binary)
				}
				return nil
			}
			st := a.out()
			t := ui.Table{Columns: []ui.Column{
				{Title: "File"}, {Title: "Name", Flex: true, Min: 8}, {Title: "Type"}, {Title: "Size", Align: ui.Right}, {Title: "Folder"}, {Title: "Created", Align: ui.Right},
			}}
			now := a.now()
			for i := range files {
				f := &files[i]
				name := ui.Sanitize(f.Filename)
				if f.Status != "ready" {
					name += " " + st.Status(f.Status)
				}
				t.Add(f.ID, name, f.ContentType, ui.Bytes(f.Size), folderText(st, f.Folder), st.Dim(ui.Ago(f.CreatedAt, now)))
			}
			if err := t.Render(a.Stdout, st, a.tableWidth(), ""); err != nil {
				return err
			}
			if next != nil && *next != "" && a.Term.StdoutTTY && !a.opts.quiet {
				fmt.Fprintln(a.Stdout, st.Dim("\nmore: "+brand.Binary+" files ls --cursor "+*next))
			}
			return nil
		},
	}
	f := c.Flags()
	f.StringVar(&folder, "folder", "", "only this folder (\"\" or / is the top level)")
	f.BoolVar(&p.Recursive, "recursive", false, "with --folder, include the folders below it")
	f.StringVar(&p.Type, "type", "", "filter: "+strings.Join(fileTypes, ", "))
	f.StringVar(&p.Tag, "tag", "", "only files that carry this tag")
	f.StringVar(&p.Query, "query", "", "only files whose name contains this text")
	f.IntVar(&p.Limit, "limit", 20, "page size (1-100)")
	f.StringVar(&p.Cursor, "cursor", "", "continue from a previous page")
	f.BoolVar(&all, "all", false, "follow every page (up to 50)")
	_ = c.RegisterFlagCompletionFunc("type", cobra.FixedCompletions(fileTypes, cobra.ShellCompDirectiveNoFileComp))
	return c
}

// folderPath is a folder as the API names it: no leading or trailing slash, "" for the top level.
func folderPath(s string) string { return strings.Trim(strings.TrimSpace(s), "/") }

func folderText(st ui.Style, folder string) string {
	if folder == "" {
		return st.Dim("—")
	}
	return ui.Sanitize(folder)
}

// uploadedFile is one file of `files upload --json`.
type uploadedFile struct {
	Path string `json:"path"`
	// Existing: the library already held these bytes; File is that file and nothing was sent.
	Existing bool      `json:"existing"`
	File     *api.File `json:"file"`
}

func newFilesUploadCmd(a *App) *cobra.Command {
	var o api.LibraryOptions
	var folder string
	c := &cobra.Command{
		Use:   "upload <path>...",
		Short: "Upload files to the asset library",
		Long: `Upload local files to the asset library, where they are kept until you delete them. Each file is
hashed first: bytes the library already holds are not sent again, the file that holds them is shown
instead (its name, folder and tags stay as they are).`,
		Example: `
vber files upload fox.png
vber files upload front.png side.png --folder characters/fox --tag reference --tag approved`,
		Args: func(c *cobra.Command, args []string) error {
			if len(args) == 0 {
				return usageHint(c.CommandPath()+" expects at least one file", "usage: "+c.UseLine())
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			o.Folder = folderPath(folder)
			// Every path is inspected before anything is sent: a typo in the last one uploads nothing.
			locals := make([]*api.LocalFile, 0, len(args))
			for _, arg := range args {
				lf, err := api.InspectFile(expandHome(arg))
				if err != nil {
					return usageErr(err.Error())
				}
				locals = append(locals, lf)
			}
			client, err := a.client(false)
			if err != nil {
				return err
			}
			st := a.errs()
			done := make([]uploadedFile, 0, len(locals))
			for _, lf := range locals {
				name := filepath.Base(lf.Path)
				live := a.live("Uploading " + name)
				res, err := client.UploadToLibrary(cmd.Context(), a.transfer(), lf, o, func(sent, total int64) {
					if total > 0 {
						live.Progress(float64(sent)/float64(total), ui.Bytes(sent)+" / "+ui.Bytes(total))
					}
					if total > 0 && sent >= total {
						live.Set("Checking " + name)
					}
				})
				live.Stop()
				if err != nil {
					if a.jsonOut() && len(done) > 0 {
						_ = a.printJSON(map[string]any{"files": done})
					}
					return libraryUploadError(err)
				}
				done = append(done, uploadedFile{Path: lf.Path, Existing: res.Existing, File: res.File})
				detail := st.Dim(ui.Bytes(res.File.Size) + "  " + ui.GlyphDot + "  " + res.File.ID)
				if res.Existing {
					a.success("%s is already in the library %s", name, detail)
				} else {
					a.success("Uploaded %s %s", name, detail)
				}
			}
			if a.jsonOut() {
				return a.printJSON(map[string]any{"files": done})
			}
			if !a.Term.StdoutTTY {
				for _, d := range done { // piped: the IDs, one per line, for the next command
					a.println(d.File.ID)
				}
			}
			return nil
		},
	}
	c.Flags().StringVar(&folder, "folder", "", "folder to put the files in, e.g. characters/fox (default: the top level)")
	c.Flags().StringArrayVar(&o.Tags, "tag", nil, "tag the files (repeatable)")
	return c
}

// libraryUploadError words what an upload to the library was refused for: a library the account
// has not opened, a file the validation rejected, or a size the library cannot take.
func libraryUploadError(err error) error {
	var ae *api.Error
	if errors.As(err, &ae) && ae.Code == "invalid_parameter" && ae.Param == "purpose" {
		return &hintError{err: err, hint: "open the library first: " + brand.Binary + " files enable"}
	}
	if errors.As(err, &ae) && ae.Code == "invalid_parameter" && ae.Param == "size" {
		return &hintError{err: err, hint: "see what the library holds: " + brand.Binary + " files usage; free space: " + brand.Binary + " files rm <file>"}
	}
	if errors.Is(err, api.ErrFileRejected) {
		return fmt.Errorf("%w (it is not a supported image, video, audio, 3D or document file)", err)
	}
	return err
}

func newFilesRemoveCmd(a *App) *cobra.Command {
	var yes bool
	c := &cobra.Command{
		Use:     "rm <file>...",
		Aliases: []string{"delete"},
		Short:   "Delete files (asks first)",
		Long: `Delete files and their content at once; the space is free again. It cannot be undone, so the
command asks first; --yes skips the question, and is required where nobody can answer (a script,
a pipe, --json). A task that was created with a file and has not read it yet fails.`,
		Example: "\nvber files rm file_01JF8ZQ4W7X9Z1B3D5F7H9K1MN --yes",
		Args: func(c *cobra.Command, args []string) error {
			if len(args) == 0 {
				return usageHint(c.CommandPath()+" expects at least one file ID", "usage: "+c.UseLine())
			}
			return nil
		},
		ValidArgsFunction: a.completeFiles(true),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := a.client(false)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			if !yes {
				if !a.canAsk() {
					return usageHint("nothing was deleted: deleting cannot be undone and nobody can be asked here", "pass --yes to delete without asking")
				}
				ok, err := a.confirmDelete(ctx, client, args)
				if err != nil {
					return err
				}
				if !ok {
					return errNotDeleted
				}
			}
			deleted := make([]*api.FileDeleted, 0, len(args))
			for _, id := range args {
				d, _, err := client.DeleteFile(ctx, id)
				if err != nil {
					if a.jsonOut() && len(deleted) > 0 {
						_ = a.printJSON(map[string]any{"object": "list", "data": deleted})
					}
					return err
				}
				deleted = append(deleted, d)
				a.success("Deleted %s", d.ID)
			}
			if a.jsonOut() {
				return a.printJSON(map[string]any{"object": "list", "data": deleted})
			}
			return nil
		},
	}
	c.Flags().BoolVarP(&yes, "yes", "y", false, "delete without asking")
	return c
}

// confirmDelete shows the files about to be deleted, as the API has them, and asks. A wrong ID
// fails here, before anything is deleted.
func (a *App) confirmDelete(ctx context.Context, client *api.Client, ids []string) (bool, error) {
	st := a.errs()
	for _, id := range ids {
		f, err := client.GetFile(ctx, id)
		if err != nil {
			return false, err
		}
		fmt.Fprintf(a.Stderr, "  %s  %s  %s\n", f.ID, ui.Sanitize(f.Filename), st.Dim(ui.Bytes(f.Size)))
	}
	q := "Delete this file?"
	if len(ids) > 1 {
		q = fmt.Sprintf("Delete these %d files?", len(ids))
	}
	return a.askDefault(ctx, q+" "+st.Dim("It cannot be undone."), false, "nothing was deleted")
}

// errNotDeleted: the person answered no at the delete prompt.
var errNotDeleted = &declinedError{msg: "nothing was deleted"}

func newFilesMoveCmd(a *App) *cobra.Command {
	var name, folder string
	var tags []string
	c := &cobra.Command{
		Use:   "mv <file>",
		Short: "Rename, move or re-tag a library file",
		Long: `Change the name, the folder or the tags of a file in the asset library; its content and its ID
stay the same. --tag replaces every tag of the file (--tag "" removes them all), --folder "" moves
it to the top level.`,
		Example: `
vber files mv file_01JF8ZQ4W7X9Z1B3D5F7H9K1MN --folder characters/approved
vber files mv file_01JF8ZQ4W7X9Z1B3D5F7H9K1MN --name fox-front.png --tag reference --tag approved`,
		Args:              exactArgs(1, "one file ID"),
		ValidArgsFunction: a.completeFiles(false),
		RunE: func(cmd *cobra.Command, args []string) error {
			var u api.FileUpdate
			fl := cmd.Flags()
			if fl.Changed("name") {
				if strings.TrimSpace(name) == "" {
					return usageErr("--name must not be empty")
				}
				u.Filename = &name
			}
			if fl.Changed("folder") {
				f := folderPath(folder)
				u.Folder = &f
			}
			if fl.Changed("tag") {
				set := []string{}
				for _, t := range tags {
					if t = strings.TrimSpace(t); t != "" {
						set = append(set, t)
					}
				}
				u.Tags = &set
			}
			if u.Filename == nil && u.Folder == nil && u.Tags == nil {
				return usageHint("nothing to change", "pass --name, --folder or --tag")
			}
			client, err := a.client(false)
			if err != nil {
				return err
			}
			f, res, err := client.UpdateFile(cmd.Context(), args[0], u)
			if err != nil {
				return err
			}
			if a.jsonOut() {
				return a.printJSON(res.Body)
			}
			st := a.errs()
			parts := []string{"folder " + folderText(st, f.Folder)}
			if len(f.Tags) > 0 {
				parts = append(parts, "tags "+ui.Sanitize(strings.Join(f.Tags, ", ")))
			}
			a.success("Updated %s %s %s", f.ID, ui.Sanitize(f.Filename), st.Dim(strings.Join(parts, "  "+ui.GlyphDot+"  ")))
			return nil
		},
	}
	c.Flags().StringVar(&name, "name", "", "new file name")
	c.Flags().StringVar(&folder, "folder", "", "new folder (\"\" or / is the top level)")
	c.Flags().StringArrayVar(&tags, "tag", nil, "replace the tags (repeatable; \"\" removes them all)")
	return c
}

func newFilesGetCmd(a *App) *cobra.Command {
	var output string
	var force bool
	c := &cobra.Command{
		Use:     "get <file>",
		Aliases: []string{"download"},
		Short:   "Download a library file (resumable)",
		Long: `Download the content of a file in the asset library, under its own name unless -o names a
file. An interrupted download resumes where it stopped; an existing file is kept unless --force is
given.`,
		Example: `
vber files get file_01JF8ZQ4W7X9Z1B3D5F7H9K1MN
vber files get file_01JF8ZQ4W7X9Z1B3D5F7H9K1MN -o ./refs/`,
		Args:              exactArgs(1, "one file ID"),
		ValidArgsFunction: a.completeFiles(false),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := a.client(false)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			f, err := client.GetFile(ctx, args[0])
			if err != nil {
				return err
			}
			if f.Status != "ready" {
				return usageErrf("%s is %s: it has no content to download", f.ID, f.Status)
			}
			link, err := client.FileContentURL(ctx, f.ID)
			if err != nil {
				return err
			}
			dir, name := destination(output)
			if name == "" {
				name = api.SafeFilename(f.Filename)
			}
			dest := filepath.Join(dir, name)
			live := a.live("Downloading " + name)
			res, err := api.Download(ctx, a.transfer(), link, dest, force, func(done, total int64) {
				if total > 0 {
					live.Progress(float64(done)/float64(total), ui.Bytes(done)+" / "+ui.Bytes(total))
				} else {
					live.Progress(-1, ui.Bytes(done))
				}
			})
			live.Stop()
			if err != nil {
				if errors.Is(err, api.ErrGone) {
					api.DiscardPartial(dest)
				}
				return &hintError{err: err, hint: "run it again to resume: " + brand.Binary + " files get " + f.ID + outputFlag(output)}
			}
			// The link is a short-lived capability: it is not part of the output.
			saved := savedFile{outputRef: outputRef{Field: "content"}, Path: res.Path, Bytes: res.Bytes, Skipped: res.Skipped, Resumed: res.Resumed}
			if a.jsonOut() {
				return a.printJSON(map[string]any{"file": f.ID, "files": []savedFile{saved}})
			}
			a.reportSaved([]savedFile{saved})
			return nil
		},
	}
	c.Flags().StringVarP(&output, "output", "o", "", "file or directory (default: the file's name in the current directory)")
	c.Flags().BoolVar(&force, "force", false, "overwrite an existing file")
	return c
}

func outputFlag(output string) string {
	if output == "" {
		return ""
	}
	return " -o " + shellQuote(output)
}

func newFilesUsageCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "usage",
		Short: "Space used in the asset library, by folder",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := a.client(false)
			if err != nil {
				return err
			}
			u, res, err := client.GetFileUsage(cmd.Context())
			if err != nil {
				return err
			}
			if a.jsonOut() {
				return a.printJSON(res.Body)
			}
			st := a.out()
			w := a.Stdout
			state := st.Warning("not open")
			if u.Enabled {
				state = st.Dim("open")
				if !u.Eligible {
					state = st.Warning("open, adding paused")
				}
			}
			fmt.Fprintf(w, "\n  %s  %s  %s  %s\n\n", st.Bold("Asset library"), st.Dim(plural(u.Files, "file")), st.Dim(ui.GlyphDot), state)
			line := st.AccentBold(ui.Bytes(u.BytesUsed)) + st.Dim(" of "+ui.Bytes(u.BytesLimit))
			if u.BytesLimit > 0 {
				frac := float64(u.BytesUsed) / float64(u.BytesLimit)
				pct := fmt.Sprintf("%3.0f%%", frac*100)
				if frac >= 0.9 {
					pct = st.Warning(pct)
				} else {
					pct = st.Dim(pct)
				}
				line = ui.Bar(st, frac, 24) + " " + pct + "  " + line
			}
			fmt.Fprintln(w, "  "+line)
			if !u.Enabled {
				fmt.Fprintln(w)
				for _, l := range a.libraryClosedLines(u) {
					fmt.Fprintln(w, "  "+l)
				}
			}
			if len(u.Folders) > 0 {
				fmt.Fprintln(w)
				t := ui.Table{Columns: []ui.Column{{Title: "Folder", Flex: true, Min: 8}, {Title: "Files", Align: ui.Right}, {Title: "Size", Align: ui.Right}}}
				for _, f := range u.Folders {
					folder := ui.Sanitize(f.Path)
					if f.Path == "" {
						folder = st.Dim("(top level)")
					}
					t.Add(folder, fmt.Sprint(f.Files), ui.Bytes(f.Bytes))
				}
				if err := t.Render(w, st, a.tableWidth(), "  "); err != nil {
					return err
				}
			}
			fmt.Fprintln(w)
			return nil
		},
	}
}

// libraryClosedLines say what it takes to open a library that is not open: the command when the
// account may open it now, otherwise the total it must have paid against what it has paid.
func (a *App) libraryClosedLines(u *api.FileUsage) []string {
	open := "open it: " + brand.Binary + " files enable"
	if u.Eligible {
		return []string{"Nothing can be added until the library is open; " + open}
	}
	return []string{
		"Nothing can be added until the library is open. It opens once the account has paid " + ui.Money(u.MinPaid) + " in total; it has paid " + ui.Money(u.Paid) + " so far.",
		a.topUpHint() + "; then " + open,
	}
}

func newFilesEnableCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:     "enable",
		Aliases: []string{"open"},
		Short:   "Open the asset library (once per account)",
		Long: `Open the account's asset library. Nothing can be added to a library before its account has
opened it; this is done once and is free. The platform may require the account to have paid a
total amount first (` + brand.Binary + ` files usage shows it): until then the request is refused and
nothing changes. Opening a library that is open changes nothing.`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := a.client(false)
			if err != nil {
				return err
			}
			u, res, err := client.EnableFileLibrary(cmd.Context())
			if err != nil {
				// The only refusal of this request itself: the account has not paid enough in total.
				var ae *api.Error
				if errors.As(err, &ae) && ae.Code == "invalid_parameter" {
					return &hintError{err: err, hint: a.topUpHint() + "; what it takes: " + brand.Binary + " files usage"}
				}
				return err
			}
			if a.jsonOut() {
				return a.printJSON(res.Body)
			}
			a.success("The asset library is open %s", a.errs().Dim(ui.Bytes(u.BytesUsed)+" of "+ui.Bytes(u.BytesLimit)+" used"))
			return nil
		},
	}
}

func plural(n int64, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// completeFiles completes the IDs of recent library files: every argument (rm) or the first one.
func (a *App) completeFiles(every bool) cobra.CompletionFunc {
	return func(cmd *cobra.Command, args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
		if (len(args) > 0 && !every) || a.setup() != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		client, err := a.client(false)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		list, _, err := client.ListFiles(cmd.Context(), api.ListFilesParams{Limit: 30})
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		var out []cobra.Completion
		for _, f := range list.Data {
			if !contains(args, f.ID) {
				out = append(out, cobra.CompletionWithDesc(f.ID, ui.Sanitize(f.Filename)))
			}
		}
		return out, cobra.ShellCompDirectiveNoFileComp
	}
}
