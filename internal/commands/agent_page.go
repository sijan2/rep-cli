package commands

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/repplus/rep-cli/internal/agentstate"
	"github.com/repplus/rep-cli/internal/bridge"
	"github.com/repplus/rep-cli/internal/browserfast"
	"github.com/repplus/rep-cli/internal/output"
	"github.com/repplus/rep-cli/internal/scope"
	"github.com/spf13/cobra"
)

type corePageOptions struct {
	Section, Find, Viewport, Selector    string
	Reload, Capture, Reference, TextOnly bool
	navigation                           *pageDocument
}

func newCorePageCommand() *cobra.Command {
	options := corePageOptions{}
	command := &cobra.Command{Use: "page [TAB] [URL|/path|p_CURSOR]", Short: "Read or navigate", Args: cobra.MaximumNArgs(2)}
	command.Long = `Open a URL, follow a relative path in a tab, or refresh an observation with a tab handle.
With --capture on an existing tab, the page reloads to record its traffic. Read
complete and page_state; run a returned next verbatim to continue loading or paging.
Navigation verifies the committed document. If it cannot be observed, the error
returns the owned tab and a read-only next; do not resend the navigation.
While paging, meta.pagination distinguishes remaining text bytes from remaining
controls in the original snapshot. If it goes stale, start a fresh observation.
A link marked url_truncated is a preview; use its ref to follow it.
For prose without controls or control-only pages, use rep page text.`
	command.Example = `  rep page https://example.com/ --capture
  rep page t1 --section "Results"
  rep page t1 --find "role:button Load more"
  rep page t1 /products --viewport mobile`
	command.Flags().StringVar(&options.Section, "section", "", "Read one heading section")
	command.Flags().StringVar(&options.Find, "find", "", "Find text, css:SELECTOR, or role:ROLE NAME")
	command.Flags().BoolVar(&options.Reload, "reload", false, "Reload before reading")
	command.Flags().StringVar(&options.Viewport, "viewport", "", "Sticky desktop, mobile, or WIDTHxHEIGHT")
	command.Flags().BoolVar(&options.Capture, "capture", false, "Record traffic during this read or navigation")
	command.RunE = pageRunner(&options)
	text := &cobra.Command{Use: "text [TAB] [URL|/path|p_CURSOR]", Short: "Read article or document text without paging through controls",
		Long: `Use for articles, papers and document exports. Completeness covers the extracted text, not interactive controls.
Text continuations read the same snapshot without requesting the source again. If it expires or the document changes, start a fresh read rather than joining different documents.`,
		Example: "  rep page text t1\n  rep page text t1 --section Method", Args: cobra.MaximumNArgs(2)}
	textOptions := corePageOptions{TextOnly: true}
	text.Flags().StringVar(&textOptions.Section, "section", "", "Read one heading section")
	text.RunE = pageRunner(&textOptions)
	command.AddCommand(text)
	return command
}

func pageRunner(options *corePageOptions) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		if err := corePage(cmd, args, *options); err != nil {
			return coreFailure(cmd, err)
		}
		return nil
	}
}
func corePage(command *cobra.Command, args []string, options corePageOptions) error {
	if options.Viewport != "" {
		if _, _, err := coreViewport(options.Viewport); err != nil {
			return err
		}
	}
	store, err := coreStore()
	if err != nil {
		return err
	}
	selected, _ := scope.Current()
	target, rawURL := "", ""
	var cursor *agentstate.Cursor
	for _, arg := range args {
		switch {
		case agentstate.TabPattern.MatchString(arg):
			if target != "" {
				return coreArgument("provide only one tab")
			}
			target = arg
		case agentstate.CursorPattern.MatchString(arg):
			if len(args) != 1 || options.Section != "" || options.Find != "" || options.Viewport != "" || options.Reload || options.Capture || options.Selector != "" {
				return coreArgument("use the returned cursor command without another target or read options")
			}
			value, lookupErr := store.Cursor(arg)
			if lookupErr != nil {
				return lookupErr
			}
			cursor = &value
			if cursor.Owner != selected.Identity() {
				return agentstate.Failure("owned_by_other_task", "cursor belongs to another task", coreNext("scope"))
			}
			switch {
			case options.Reference && (value.Kind == "reference-legacy" || value.Kind == "reference-sections" || value.Kind == "reference-loading"):
			case options.TextOnly && (value.Kind == "text" || value.Kind == "text-loading"):
			case !options.Reference && !options.TextOnly && (value.Kind == "page" || value.Kind == "loading"):
			default:
				return coreArgument("cursor belongs to a different read mode; use its returned command")
			}
			target = value.Tab
		case coreHTTPURL(arg) || strings.HasPrefix(arg, "/"):
			if rawURL != "" || cursor != nil {
				return coreArgument("provide one URL or cursor")
			}
			rawURL = arg
		default:
			return coreArgument("expected a tab handle, HTTP(S) URL, relative path, or page cursor")
		}
	}
	if rawURL != "" && !strings.HasPrefix(rawURL, "/") {
		parsed, e := url.Parse(rawURL)
		if e != nil || parsed.Host == "" || parsed.User != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return coreArgument("use an HTTP(S) URL without credentials")
		}
	}
	if cursor != nil && cursor.Kind == "reference-legacy" {
		return coreLegacyReferenceContinuation(command, store, *cursor)
	}
	if cursor != nil && cursor.Kind == "reference-sections" {
		return coreReferenceContinuation(command, store, *cursor)
	}
	if cursor != nil && strings.HasPrefix(cursor.Source, "s_") {
		options.Capture = true
		command.SetContext(context.WithValue(command.Context(), coreCapturePrevious{}, cursor.Source))
	}
	if options.Capture && rawURL == "" && cursor == nil {
		options.Reload = true
	}
	var addressed *agentstate.Tab
	if target != "" {
		addressed, err = store.Tab(target)
		if err != nil {
			return err
		}
	}
	budget := 10 * time.Second
	if options.Reference {
		budget = 20 * time.Second
	}
	ctx, cancel := coreTimeout(command, budget)
	defer cancel()
	client, browser, err := resolveCoreBrowser(ctx, store, addressed)
	if err != nil {
		return err
	}
	tab, lease, err := store.Reserve(browser, selected.Identity(), selected.SessionKey, target, selected.TaskSource == "flag", rawURL != "" || options.Reload, budget+time.Second)
	if err != nil {
		return err
	}
	defer store.Release(tab.Handle, lease)
	if rawURL != "" {
		parsed, parseErr := url.Parse(rawURL)
		if parseErr != nil {
			return coreArgument("invalid navigation URL")
		}
		if strings.HasPrefix(rawURL, "/") {
			base, baseErr := url.Parse(tab.URL)
			if baseErr != nil || base.Host == "" {
				return coreArgument("relative navigation requires an observed page")
			}
			parsed = base.ResolveReference(parsed)
		}
		if parsed.Host == "" || parsed.User != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") {
			return coreArgument("use an HTTP(S) URL without credentials")
		}
		rawURL = parsed.String()
	}
	if tab.ChromeID < 0 {
		var created struct {
			Tab struct {
				ID int `json:"id"`
			} `json:"tab"`
			TabID *int `json:"tab_id"`
		}
		if err := client.Call(ctx, "browser.create", map[string]any{"url": "about:blank", "active": false}, &created); err != nil {
			return err
		}
		tab.ChromeID = created.Tab.ID
		if created.TabID != nil {
			tab.ChromeID = *created.TabID
		}
		if tab.ChromeID <= 0 {
			return errors.New("browser did not return a tab")
		}
		if err := store.Change(tab.Handle, lease, func(stored *agentstate.Tab) error { stored.ChromeID = tab.ChromeID; return nil }); err != nil {
			return err
		}
	}
	session := &browserfast.Session{Browser: client, Tab: tab.ChromeID, Owner: selected.Identity()}
	defer session.CloseRead()
	if err := session.Acquire(ctx); err != nil {
		return err
	}
	if options.Capture {
		recording, e := beginCoreCapture(ctx, command, client, session, tab, rawURL)
		if e != nil {
			return e
		}
		defer recording.finish()
	}
	if err := applyCoreViewport(ctx, store, tab, lease, session, options.Viewport); err != nil {
		return err
	}
	if rawURL != "" || options.Reload {
		options.navigation, err = navigatePage(ctx, command, tab, session, rawURL)
		if err != nil {
			return err
		}
	}
	if options.Reference || cursor != nil && strings.HasPrefix(cursor.Kind, "reference-") {
		return coreReadReference(ctx, command, store, tab, lease, session, cursor, options)
	}
	return coreReadPage(ctx, command, store, tab, lease, session, cursor, options)
}
func coreReadPage(ctx context.Context, command *cobra.Command, store *agentstate.Store, tab *agentstate.Tab, lease string, session *browserfast.Session, cursor *agentstate.Cursor, options corePageOptions) error {
	spec := browserfast.Spec{Operation: "page", Readable: true, TextOnly: options.TextOnly, Section: options.Section, Find: options.Find, MaxText: 8000, Limit: 40, WaitMS: 4000, ReadMS: 4000}
	if cursor != nil {
		spec.Section, spec.Find = cursor.Section, cursor.Find
		options.Section, options.Find = cursor.Section, cursor.Find
		spec.TextOffset = cursor.Offset
		spec.ControlOffset = cursor.Controls
		if cursor.Budget > 0 {
			spec.MaxText = cursor.Budget
		}
		if cursor.Kind == "text" || cursor.Kind == "page" {
			if cursor.Snapshot == "" {
				return pageSnapshotFailure(command, tab, options, "page_cursor_expired")
			}
			spec.Cursor = cursor.Snapshot
		}
		if cursor.Kind == "loading" || cursor.Kind == "text-loading" {
			spec.WaitMS = 7000
			spec.ReadMS = 7000
		}
	}
	observed, err := session.Eval(ctx, spec)
	if err != nil {
		if options.navigation != nil {
			return pageNavigationFailure(command, tab, "observation_unavailable", err)
		}
		return err
	}
	if err := options.navigation.verifyRead(ctx, command, tab, session, observed.URL); err != nil {
		return err
	}
	if observed.Status == "failed" {
		if observed.Code == "page_snapshot_stale" || observed.Code == "page_cursor_expired" {
			return pageSnapshotFailure(command, tab, options, observed.Code)
		}
		if observed.Code == "section_not_found" || observed.Code == "section_ambiguous" {
			readArgs := []string{tab.Handle}
			if options.TextOnly {
				readArgs = append([]string{"text"}, readArgs...)
			}
			result := coreTabResult(tab)
			result.Complete = boolPointer(false)
			result.Error = &coreError{Code: observed.Code, Message: "section did not identify one heading; inspect the observed headings or read the whole page", Next: coreNext("page", readArgs...), Retry: "needs-agent"}
			result.Untrusted = map[string]any{"headings": observed.Headings}
			result.Meta = map[string]any{"heading_count": observed.HeadingCount}
			if err := emitCore(command, result); err != nil {
				return err
			}
			return output.MarkReported(output.NewAgentError(observed.Code, command.CommandPath(), result.Error.Message))
		}
		if options.TextOnly {
			return agentstate.Failure(observed.Code, "text observation unavailable; start a fresh text read", coreNext("page", "text", tab.Handle))
		}
		return agentstate.Failure(observed.Code, "page observation failed", coreNext("page", tab.Handle))
	}
	return projectCorePage(command, store, tab, lease, observed, cursor, options)
}

func pageSnapshotFailure(cmd *cobra.Command, tab *agentstate.Tab, options corePageOptions, code string) error {
	args := []string{}
	if options.TextOnly {
		args = append(args, "text")
	}
	args = append(args, tab.Handle)
	if options.Section != "" {
		args = append(args, "--section", options.Section)
	}
	if options.Find != "" {
		args = append(args, "--find", options.Find)
	}
	result := coreTabResult(tab)
	result.Complete = boolPointer(false)
	result.Error = &coreError{Code: code, Message: "the original snapshot is unavailable or changed; start a fresh observation rather than joining slices", Next: coreNext("page", args...), Retry: "needs-agent"}
	if err := emitCore(cmd, result); err != nil {
		return err
	}
	return output.MarkReported(output.NewAgentError(code, cmd.CommandPath(), result.Error.Message))
}
func projectCorePage(command *cobra.Command, store *agentstate.Store, tab *agentstate.Tab, lease string, observed browserfast.Result, cursor *agentstate.Cursor, options corePageOptions) error {
	result, err := buildCorePage(store, tab, lease, observed, cursor, options)
	if err != nil {
		return err
	}
	return emitCore(command, result)
}
func buildCorePage(store *agentstate.Store, tab *agentstate.Tab, lease string, observed browserfast.Result, cursor *agentstate.Cursor, options corePageOptions) (coreResult, error) {
	raw := make([]string, len(observed.Controls))
	for i, control := range observed.Controls {
		raw[i] = control.Ref
	}
	refs, err := store.MintRefs(tab.Handle, lease, observed.Generation, raw)
	if err != nil {
		return coreResult{}, err
	}
	controls := make([]map[string]any, len(raw))
	hasInput := false
	for i, control := range observed.Controls {
		item := map[string]any{"ref": refs[i], "role": control.Role, "name": control.Name}
		if !control.Enabled {
			item["enabled"] = false
		}
		if control.HasValue != nil && *control.HasValue {
			item["has_value"] = true
			hasInput = true
		}
		if control.URL != "" {
			item["url"] = control.URL
			if control.URLTruncated {
				item["url_truncated"] = true
			}
		}
		controls[i] = item
	}
	var protection struct {
		HasInput   *bool `json:"has_input"`
		Dialogs    int   `json:"dialogs"`
		HTTPStatus int   `json:"response_status"`
	}
	_ = json.Unmarshal(observed.PageState, &protection)
	if protection.HasInput != nil {
		hasInput = *protection.HasInput
	}
	var coverage struct {
		Offset            int `json:"text_offset"`
		Controls          int `json:"control_offset"`
		Remaining         int `json:"remaining_text_bytes"`
		RemainingControls int `json:"remaining_controls"`
	}
	_ = jsonDecode(observed.Coverage, &coverage)
	result := coreTabResult(tab)
	result.Status = observed.Status
	result.PageState = map[string]any{"kind": fastPageStateKind(&observed)}
	if protection.HTTPStatus >= 100 && protection.HTTPStatus <= 599 {
		result.PageState.(map[string]any)["http_status"] = protection.HTTPStatus
	}
	meta := map[string]any{}
	kind := fastPageStateKind(&observed)
	complete := observed.Status == "ready" && kind == "content" && coverage.Remaining == 0 && coverage.RemainingControls == 0
	result.Complete = boolPointer(complete)
	if cursor != nil {
		result.ContentChanged = cursor.Digest != observed.ContentHash || cursor.URL != observed.URL
	}
	pageKind, loadingKind := "page", "loading"
	pageArgs := []string{}
	if options.TextOnly {
		pageKind, loadingKind = "text", "text-loading"
		pageArgs = []string{"text"}
		meta["view"] = "text"
	}
	if observed.Status == "loading" {
		if cursor != nil && cursor.Kind == loadingKind {
			result.Next = coreNext("shot", tab.Handle)
		} else {
			id, e := store.SaveCursor(agentstate.Cursor{Tab: tab.Handle, Owner: tab.Owner, Kind: loadingKind, URL: observed.URL, Digest: observed.ContentHash, Budget: 8000, Section: options.Section, Find: options.Find})
			if e != nil {
				return coreResult{}, e
			}
			result.Next = coreNext("page", append(pageArgs, id)...)
		}
	} else if kind != "content" {
		result.Next = coreNext("shot", tab.Handle)
	} else if coverage.Remaining > 0 || coverage.RemainingControls > 0 {
		meta["pagination"] = map[string]int{"remaining_text_bytes": coverage.Remaining, "remaining_controls": coverage.RemainingControls}
		c := agentstate.Cursor{Tab: tab.Handle, Owner: tab.Owner, Kind: pageKind, URL: observed.URL, Digest: observed.ContentHash, Offset: coverage.Offset + len(observed.Text), Controls: coverage.Controls + len(controls), Budget: 8000, Section: options.Section, Find: options.Find}
		c.Snapshot = observed.NextCursor
		id, e := store.SaveCursor(c)
		if e != nil {
			return coreResult{}, e
		}
		result.Next = coreNext("page", append(pageArgs, id)...)
	}
	if err := store.Change(tab.Handle, lease, func(stored *agentstate.Tab) error {
		stored.URL = observed.URL
		stored.HasInput = hasInput
		stored.Dialog = protection.Dialogs > 0
		return nil
	}); err != nil {
		return coreResult{}, err
	}
	result.Untrusted = map[string]any{"url": observed.URL, "title": observed.Title, "controls": controls, "text": observed.Text}

	if !complete && result.Next == "" {
		result.Next = coreNext("shot", tab.Handle)
	}
	if len(observed.Content) > 0 {
		var content map[string]any
		_ = json.Unmarshal(observed.Content, &content)
		if content["source"] != "rendered_dom" {
			if u, ok := content["source_url"]; ok {
				result.Untrusted.(map[string]any)["source_url"] = u
				delete(content, "source_url")
			}
			meta["content"] = content
		}
	}
	if len(meta) > 0 {
		result.Meta = meta
	}
	if coverage.Remaining > 0 {
		headings := []string{}
		for _, line := range strings.Split(observed.Text, "\n") {
			if strings.HasPrefix(line, "#") && len(headings) < 20 {
				headings = append(headings, line)
			}
		}
		var content struct {
			Headings []struct {
				Level int    `json:"level"`
				Text  string `json:"text"`
			} `json:"headings"`
		}
		_ = json.Unmarshal(observed.Content, &content)
		if len(content.Headings) > 0 {
			headings = []string{}
			for i, h := range content.Headings {
				if i >= 20 {
					break
				}
				headings = append(headings, strings.Repeat("#", h.Level)+" "+h.Text)
			}
		}
		result.Untrusted.(map[string]any)["outline"] = headings
	}
	return result, nil
}

func jsonDecode(raw []byte, out any) error { return json.Unmarshal(raw, out) }

// Used by the migration path to register a legacy numeric tab once its bridge
// has the new profile handshake. No invented profile identity is accepted.
func registerLegacyTab(client *bridge.Client, chromeID int, created bool) (*agentstate.Tab, error) {
	store, err := coreStore()
	if err != nil {
		return nil, err
	}
	selected, _ := scope.Current()
	name := client.Registry.Browser
	privateName := ""
	if browserSelector == "headless" {
		name = "headless"
		privateName = strings.TrimSpace(os.Getenv("REP_PROFILE"))
		if privateName == "" {
			privateName = "default"
		}
	}
	return store.Register(browserIdentity(client, name, privateName), chromeID, selected.Identity(), selected.SessionKey, created)
}
