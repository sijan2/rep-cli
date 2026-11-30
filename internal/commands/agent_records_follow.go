package commands

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"strings"
	"time"

	"github.com/repplus/rep-cli/internal/browserfast"
	"github.com/repplus/rep-cli/internal/governor"
	"github.com/repplus/rep-cli/internal/ledger"
	"github.com/repplus/rep-cli/internal/records"
	"github.com/repplus/rep-cli/internal/sitepolicy"
	"github.com/spf13/cobra"
)

func newCoreRecordsFollowCommand() *cobra.Command {
	o := recordsOptions{Site: "auto", Follow: true}
	cmd := &cobra.Command{Use: "follow URL|TAB", Short: "Read a thread by advancing its own reply controls",
		Args: cobra.ExactArgs(1), Long: `Opens one owned tab or resumes its ledger. Uses ordinary guarded click/key actions,
not direct API requests. Verifies each advance against a captured continuation response.
Stops partial on unsupported controls, no progress, login, rate limits or timeout.
Read meta.coverage and meta.stop; an unconfirmed action is not retried.`,
		Example: `  rep records follow https://www.reddit.com/r/example/comments/abc/title/
  rep records follow t1 --timeout 90s`}
	cmd.Flags().DurationVar(&o.Timeout, "timeout", time.Minute, "Live budget (5s-5m)")
	cmd.Flags().IntVar(&o.Max, "max", 50, "Records inline; does not limit collection")
	cmd.Flags().BoolVar(&o.KeepTab, "keep-tab", false, "Keep a new tab and its ledger for inspection")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if kind := recordsTargetKind(args[0]); kind != "tab" && kind != "url" {
			return coreFailure(cmd, coreArgument("follow takes a live thread URL or owned tab; read files and captures with rep records"))
		}
		if err := coreRecords(cmd, args, o); err != nil {
			return coreFailure(cmd, err)
		}
		return nil
	}
	return cmd
}

type threadFollower struct {
	session *browserfast.Session
	book    *ledger.Client
	gov     *governor.Governor
	policy  *sitepolicy.Policy
	site    string
	inputs  sitepolicy.Inputs
	thread  *records.Thread
	doc     ledger.Entry
	batch   ledger.Batch
	since   uint64
	pending string
	mark    func(string) error

	takenOver, reserveReached bool
	attempts, verified        int
}

func followKey(c records.Continuation) string {
	data, _ := json.Marshal([]string{c.Kind, c.Parent, c.Key.Path, c.Key.Cursor})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (f *threadFollower) checkTab(b ledger.Batch) string {
	if b.State != "open" {
		return "ledger_lost"
	}
	if b.Tab.Active {
		f.takenOver = true
		return "user_took_over"
	}
	for _, nav := range b.Navs {
		if nav.URL != "about:blank" && nav.LoaderID != "" && nav.LoaderID != f.doc.LoaderID {
			f.takenOver = true
			return "tab_changed"
		}
	}
	p, in, ok := sitepolicy.Match(b.Tab.URL)
	if !ok || p.ID != f.policy.ID || !maps.Equal(in, f.inputs) {
		f.takenOver = true
		if code := recordsNavigationStop(f.policy, b.Tab.URL); code != "" {
			return code
		}
		return "tab_changed"
	}
	return ""
}

func (f *threadFollower) read(ctx context.Context, wait time.Duration) string {
	// A client may not consume an error body. Observe response headers even
	// when loadingFinished never arrives; only complete bodies may be merged.
	if wait > time.Second {
		wait = time.Second
	}
	b, err := f.book.Read(ctx, f.since, ledger.Match{AdmittedOnly: true}, wait)
	if err != nil {
		if ctx.Err() != nil {
			return "time_budget"
		}
		return "ledger_lost"
	}
	f.since, f.batch = b.NextSeq, b
	if code := f.checkTab(b); code != "" {
		return code
	}
	for _, e := range b.Entries {
		if e.FrameID != f.doc.FrameID || e.LoaderID != f.doc.LoaderID || e.Response == nil {
			continue
		}
		op, ok := f.policy.Admit(e.Method, e.URL, e.Type)
		if !ok {
			continue
		}
		if stop := f.gov.Observe(f.site, e.Response.Status, e.HTTPHeader(), ""); stop != nil {
			return stop.Code
		}
		f.reserveReached = f.reserveReached || f.lowBudget(e)
		if op != "more_comments" && op != "tweet_detail" {
			continue
		}
		input := recordsLedgerInput(e, nil, "")
		from := recordsResponseContinuation(f.thread, input)
		if from == nil {
			continue
		}
		if e.Body.State == "pending" {
			continue
		}
		if e.Response.Status < 200 || e.Response.Status >= 300 || e.Body.State != "complete" {
			return "fragment_unavailable"
		}
		input.body, input.source.SHA256, err = f.book.Body(ctx, e.Seq)
		if err != nil {
			return "fragment_unavailable"
		}
		page, err := recordsDecodePage(input, f.thread.Site, f.inputs["status"])
		if err != nil || (page.Thread != nil && f.thread.Thread != nil && page.Thread.ID != f.thread.Thread.ID) {
			return "fragment_mismatch"
		}
		f.thread.Merge(page, from)
	}
	return ""
}

func (f *threadFollower) lowBudget(e ledger.Entry) bool {
	r := governor.ParseRate(e.HTTPHeader(), time.Now())
	return r.Remaining >= 0 && (r.Remaining <= f.policy.Pacing.ReserveMin ||
		r.Limit > 0 && float64(r.Remaining) <= float64(r.Limit)*f.policy.Pacing.ReserveFraction)
}

// A rendered control must join to a pending network cursor. In particular, a
// page saying "reply" is not enough evidence to click something in an account.
func (f *threadFollower) targets() ([]browserfast.ThreadTarget, []string) {
	var targets []browserfast.ThreadTarget
	var keys []string
	add := func(t browserfast.ThreadTarget, key string) {
		targets, keys = append(targets, t), append(keys, key)
	}
	for _, c := range f.thread.Continuations {
		if c.State != "pending" || c.Key.Cursor == "" || len(c.Key.Cursor) > 4096 || len(c.Key.Path) > 2048 || len(c.Parent) > 128 || len(targets) >= 128 {
			continue
		}
		key := followKey(c)
		switch c.Kind {
		case "branch", "top_level":
			add(browserfast.ThreadTarget{Kind: c.Kind, Parent: c.Parent, Path: c.Key.Path, Cursor: c.Key.Cursor}, key)
		case "show_more", "show_more_threads":
			if c.Label != "" && len(c.Label) <= 80 {
				add(browserfast.ThreadTarget{Kind: c.Kind, Parent: c.Parent, Label: c.Label}, key)
			}
		case "bottom":
			for i := len(f.thread.Records) - 1; i >= 0 && len(targets) < 128; i-- {
				r := f.thread.Records[i]
				if r.Kind == "tweet" && len(r.ID) <= 32 {
					add(browserfast.ThreadTarget{Kind: c.Kind, Parent: r.ID}, key)
				}
			}
			if len(targets) < 128 && f.thread.Thread != nil {
				add(browserfast.ThreadTarget{Kind: c.Kind, Parent: f.thread.Thread.ID}, key)
			}
		}
	}
	return targets, keys
}

func (f *threadFollower) confirmed() bool {
	for _, c := range f.thread.Continuations {
		if (c.State == "resolved" || c.State == "resolved_short") && followKey(c) == f.pending {
			return true
		}
	}
	return false
}

func (f *threadFollower) run(ctx context.Context) string {
	if f.thread.Thread == nil || f.doc.LoaderID == "" || f.doc.FrameID == "" ||
		(f.thread.Site == "reddit" && !strings.EqualFold(f.thread.Thread.ID, "t3_"+f.inputs["t3"])) ||
		(f.thread.Site == "x" && f.thread.Thread.ID != f.inputs["status"]) {
		return "thread_mismatch"
	}
	pacer := f.gov.Pacer(time.Duration(f.policy.Pacing.MinIntervalMS) * time.Millisecond)
	for {
		if ctx.Err() != nil || pacer.Wait(ctx) != nil {
			return "time_budget"
		}
		if code := f.read(ctx, 0); code != "" {
			return code
		}
		if f.pending != "" {
			if !f.confirmed() {
				return "action_unconfirmed"
			}
			if err := f.mark(""); err != nil {
				return "checkpoint_failed"
			}
			f.pending = ""
		}
		coverage := records.Check(f.thread, records.DefaultContracts())
		if coverage.Status == "complete" {
			if coverage.Records < coverage.Expected {
				return "server_gap"
			}
			return ""
		}
		if coverage.Pending == 0 || (coverage.Code != "frontier_pending" && coverage.Code != "resolved_short") {
			return coverage.Code
		}
		if f.attempts >= f.policy.Pacing.AdvancesPerRead {
			return "advance_budget"
		}
		if f.reserveReached || f.lowBudget(f.doc) {
			return "rate_reserve"
		}
		targets, keys := f.targets()
		if len(targets) == 0 {
			return "no_bound_control"
		}
		pageURL := f.batch.Tab.URL
		view, err := f.session.Eval(ctx, browserfast.Spec{Operation: "thread_target", URL: pageURL, ThreadTargets: targets})
		if err != nil || view.Status != "ready" || view.TargetRef == "" || view.TargetIndex < 0 || view.TargetIndex >= len(targets) {
			var state struct{ Kind string }
			if json.Unmarshal(view.PageState, &state) == nil {
				switch state.Kind {
				case "login", "challenge", "consent", "rate_limited", "loading", "error":
					return state.Kind
				}
			}
			return "no_bound_control"
		}
		if err := governorCooldownError(f.gov, f.site); err != nil {
			return "cooldown"
		}
		t := targets[view.TargetIndex]
		spec := browserfast.Spec{Operation: "do", Action: "click", Ref: view.TargetRef, URL: pageURL, ThreadTargets: []browserfast.ThreadTarget{t}}
		if t.Kind == "bottom" || t.Kind == "top_level" {
			spec.Action = "press"
		}
		// Preparation can scroll a lazy loader into view. Persist before it,
		// including for process death or a lost acknowledgement.
		f.pending = keys[view.TargetIndex]
		if err := f.mark(f.pending); err != nil {
			return "checkpoint_failed"
		}
		f.attempts++
		prepared, err := f.session.Eval(ctx, spec)
		if err != nil || prepared.URL != pageURL {
			return "action_unconfirmed"
		}
		switch {
		case spec.Action == "click" && prepared.Status == "prepared_pointer" && prepared.Point != nil:
			err = f.session.Click(ctx, *prepared.Point, pageURL)
		case spec.Action == "press" && prepared.Status == "prepared":
			// Focusing the lazy Reddit loader already scrolls it into view.
			if t.Kind == "bottom" {
				err = f.session.Press(ctx, "End", spec.Ref, pageURL)
			}
		default:
			return "action_unconfirmed"
		}
		if err != nil {
			return "action_unconfirmed"
		}
		wait, cancel := context.WithTimeout(ctx, recordsLedgerWait)
		deadline, _ := wait.Deadline()
		code := ""
		for !f.confirmed() && wait.Err() == nil && code == "" {
			code = f.read(wait, time.Until(deadline))
		}
		cancel()
		if code != "" && code != "time_budget" && code != "ledger_lost" {
			return code
		}
		if !f.confirmed() {
			return "action_unconfirmed"
		}
		f.verified++
	}
}
