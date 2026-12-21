package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"go.vber.ai/cli/internal/api"
	"go.vber.ai/cli/internal/ui"
)

func newAccountCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "account",
		Short: "Balance, available credit and concurrency limits",
		Long: `Balance, the amount that can be authorised now, the key in use and every concurrency pool:
its limit, what is in use (synchronous requests and started tasks), the tasks queued for a free slot
and the next spend tier. A model listed by name has a pool of its own; every other model counts in
its category's pool.`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := a.client(false)
			if err != nil {
				return err
			}
			acct, res, err := client.GetAccount(cmd.Context())
			if err != nil {
				return err
			}
			if a.jsonOut() {
				return a.printJSON(res.Body)
			}
			st := a.out()
			w := a.Stdout
			fmt.Fprintf(w, "\n  %s  %s\n\n", st.Bold("Account"), st.Dim(acct.ID)+"  "+st.Status(acct.Status))
			var kv ui.KV
			bal := ui.Money(acct.Balance)
			if n, err := ui.ParseNano(acct.Balance); err == nil && n < 0 {
				bal = st.Danger(bal) + st.Dim("  in debt")
			} else {
				bal = st.AccentBold(bal)
			}
			kv.Add("Balance", bal)
			kv.Add("Available", ui.Money(acct.Available)+st.Dim("  can be authorised now"))
			kv.Add("Spend", tierText(st, acct))
			kv.Add("Key", ui.Sanitize(acct.Key.Name)+st.Dim("  "+acct.Key.ID+"  "+ui.GlyphDot+"  "+acct.Key.Kind)+keyCapText(st, acct))
			if err := kv.Render(w, st, "  "); err != nil {
				return err
			}
			fmt.Fprintln(w)
			if err := poolTable(st, acct).Render(w, st, a.tableWidth(), "  "); err != nil {
				return err
			}
			fmt.Fprintln(w)
			return nil
		},
	}
}

// poolTable lists every concurrency pool: the five categories, then the models with a pool of
// their own.
func poolTable(st ui.Style, acct *api.Account) *ui.Table {
	t := &ui.Table{Columns: []ui.Column{
		{Title: "Concurrency", Flex: true, Min: 8}, {Title: "In use", Align: ui.Right}, {Title: "Limit", Align: ui.Right},
		{Title: "Queued", Align: ui.Right}, {Title: "", Flex: true, Min: 10},
	}}
	c := acct.Concurrency
	row := func(name string, p api.Pool) {
		limit, usage := st.Dim("no limit"), ""
		switch {
		case p.Limit == nil:
		case *p.Limit == 0:
			limit = st.Dim("not available")
		default:
			limit = ui.Itoa(*p.Limit)
			usage = ui.Bar(st, float64(p.InUse)/float64(*p.Limit), 12)
		}
		queued := st.Dim("—")
		if p.Queued > 0 {
			queued = st.Info(ui.Itoa(p.Queued))
		}
		note := usage
		switch {
		case p.DowngradeTo != nil && c.DowngradeAt != nil:
			note = joinNote(note, st.Warning(fmt.Sprintf("%d from %s", *p.DowngradeTo, ui.Timestamp(*c.DowngradeAt))))
		case p.NextTier != nil:
			note = joinNote(note, st.Dim(fmt.Sprintf("%d after %s more", p.NextTier.Concurrency, ui.Money(p.NextTier.Remaining))))
		}
		t.Add(name, ui.Itoa(p.InUse), limit, queued, note)
	}
	for _, p := range c.Categories {
		row(p.Category, p)
	}
	for _, p := range c.Models {
		row(ui.Sanitize(p.Model)+st.Dim(" ("+p.Category+")"), p)
	}
	return t
}

func joinNote(a, b string) string {
	if a == "" {
		return b
	}
	return a + "  " + b
}

// keyCapText notes the key's own cap on its in-flight requests, across every pool.
func keyCapText(st ui.Style, acct *api.Account) string {
	if acct.Key.ConcurrencyLimit == nil {
		return ""
	}
	return st.Dim(fmt.Sprintf("  %s  at most %d at once", ui.GlyphDot, *acct.Key.ConcurrencyLimit))
}

func tierText(st ui.Style, acct *api.Account) string {
	c := acct.Concurrency
	days := c.WindowDays
	if days <= 0 {
		days = 28
	}
	return ui.Money(c.Spend28d) + st.Dim(fmt.Sprintf(" in the last %d days  %s  sets the concurrency tiers", days, ui.GlyphDot))
}

func newUsageCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "usage",
		Short: "Recent spend against your limits",
		Long:  "Recent spend: this month, today and this month for the current key, and the 28-day spend that sets the concurrency tiers.",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := a.client(false)
			if err != nil {
				return err
			}
			acct, _, err := client.GetAccount(cmd.Context())
			if err != nil {
				return err
			}
			if a.jsonOut() {
				return a.printJSON(map[string]any{
					"object":   "usage",
					"currency": acct.Currency,
					"account": map[string]any{
						"month_spend": acct.Limits.MonthSpend, "monthly_spend_limit": acct.Limits.MonthlySpendLimit,
						"spend_28d": acct.Concurrency.Spend28d, "spend_window_days": acct.Concurrency.WindowDays,
					},
					"key": map[string]any{
						"id": acct.Key.ID, "name": acct.Key.Name,
						"day_spend": acct.Key.DaySpend, "daily_limit": acct.Key.DailyLimit,
						"month_spend": acct.Key.MonthSpend, "monthly_limit": acct.Key.MonthlyLimit,
					},
				})
			}
			st := a.out()
			w := a.Stdout
			fmt.Fprintf(w, "\n  %s  %s\n\n", st.Bold("Usage"), st.Dim("UTC day and month"))
			t := ui.Table{Columns: []ui.Column{{Title: "Scope"}, {Title: "Spent", Align: ui.Right}, {Title: "Limit", Align: ui.Right}, {Title: ""}}}
			t.Add("Account, this month", st.AccentBold(ui.Money(acct.Limits.MonthSpend)), limitText(st, acct.Limits.MonthlySpendLimit), limitBar(st, acct.Limits.MonthSpend, acct.Limits.MonthlySpendLimit))
			t.Add("Key, today", ui.Money(acct.Key.DaySpend), limitText(st, acct.Key.DailyLimit), limitBar(st, acct.Key.DaySpend, acct.Key.DailyLimit))
			t.Add("Key, this month", ui.Money(acct.Key.MonthSpend), limitText(st, acct.Key.MonthlyLimit), limitBar(st, acct.Key.MonthSpend, acct.Key.MonthlyLimit))
			t.Add("Last 28 days", ui.Money(acct.Concurrency.Spend28d), st.Dim("—"), st.Dim("sets your concurrency tiers"))
			if err := t.Render(w, st, a.tableWidth(), "  "); err != nil {
				return err
			}
			fmt.Fprintln(w)
			fmt.Fprintln(w, "  "+st.Dim("Key: "+ui.Sanitize(acct.Key.Name)+" ("+acct.Key.ID+")  "+ui.GlyphDot+"  per-request history is in the console"))
			fmt.Fprintln(w)
			return nil
		},
	}
}

func limitText(st ui.Style, limit *string) string {
	if limit == nil {
		return st.Dim("none")
	}
	return ui.Money(*limit)
}

func limitBar(st ui.Style, spent string, limit *string) string {
	if limit == nil {
		return ""
	}
	s, err1 := ui.ParseNano(spent)
	l, err2 := ui.ParseNano(*limit)
	if err1 != nil || err2 != nil || l <= 0 {
		return ""
	}
	frac := float64(s) / float64(l)
	pct := fmt.Sprintf("%3.0f%%", frac*100)
	if frac >= 0.9 {
		pct = st.Warning(pct)
	} else {
		pct = st.Dim(pct)
	}
	return ui.Bar(st, frac, 12) + " " + pct
}
