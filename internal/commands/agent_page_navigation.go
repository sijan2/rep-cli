package commands

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/repplus/rep-cli/internal/agentstate"
	"github.com/repplus/rep-cli/internal/bridge"
	"github.com/repplus/rep-cli/internal/browserfast"
	"github.com/repplus/rep-cli/internal/output"
	"github.com/spf13/cobra"
)

type pageDocument struct {
	ID             string `json:"id"`
	Loader         string `json:"loaderId"`
	URL            string `json:"url"`
	Fragment       string `json:"urlFragment"`
	UnreachableURL string `json:"unreachableUrl"`
}

func (d pageDocument) address() string {
	if strings.Contains(d.URL, "#") {
		return d.URL
	}
	return d.URL + d.Fragment
}

func currentDocument(ctx context.Context, session *browserfast.Session) (pageDocument, error) {
	var result struct {
		Tree struct {
			Frame pageDocument `json:"frame"`
		} `json:"frameTree"`
	}
	err := session.Inspect(ctx, "", "Page.getFrameTree", map[string]any{}, &result)
	d := result.Tree.Frame
	if err == nil && (d.ID == "" || d.Loader == "" || d.URL == "") {
		err = errors.New("missing root document identity")
	}
	return d, err
}

// Dispatch once. An acknowledgement is not a document: 204s, downloads and
// fragment navigations do not commit a new loader, and reload is asynchronous.
func navigatePage(ctx context.Context, cmd *cobra.Command, tab *agentstate.Tab, session *browserfast.Session, target string) (*pageDocument, error) {
	before, err := currentDocument(ctx, session)
	if err != nil {
		return nil, pageNavigationFailure(cmd, tab, "navigation_not_sent", err)
	}
	var reply struct {
		Frame    string `json:"frameId"`
		Loader   string `json:"loaderId"`
		Problem  string `json:"errorText"`
		Download bool   `json:"isDownload"`
	}
	if target == "" {
		err = session.Inspect(ctx, "", "Page.reload", map[string]any{"loaderId": before.Loader}, &reply)
	} else {
		err = session.Inspect(ctx, "", "Page.navigate", map[string]any{"url": target}, &reply)
	}
	if err != nil {
		code := "navigation_unconfirmed"
		if bridge.BeforeDispatch(err) {
			code = "navigation_not_sent"
		}
		return nil, pageNavigationFailure(cmd, tab, code, err)
	}
	if reply.Problem != "" || reply.Download {
		return nil, pageNavigationFailure(cmd, tab, "navigation_failed", nil)
	}
	if target != "" && reply.Frame == "" {
		return nil, pageNavigationFailure(cmd, tab, "navigation_unconfirmed", nil)
	}
	wait, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for {
		d, err := currentDocument(wait, session)
		if err != nil {
			return nil, pageNavigationFailure(cmd, tab, "navigation_unconfirmed", err)
		}
		var committed bool
		switch {
		case target == "":
			committed = d.ID == before.ID && d.Loader != before.Loader
		case reply.Loader != "":
			committed = d.ID == reply.Frame && d.Loader == reply.Loader && d.Loader != before.Loader
		default:
			committed = d.ID == reply.Frame && d.ID == before.ID && d.Loader == before.Loader && d.address() == target
		}
		if committed {
			if d.UnreachableURL != "" {
				return nil, pageNavigationFailure(cmd, tab, "navigation_failed", nil)
			}
			return &d, nil
		}
		select {
		case <-wait.Done():
			return nil, pageNavigationFailure(cmd, tab, "navigation_unconfirmed", nil)
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (d *pageDocument) verifyRead(ctx context.Context, cmd *cobra.Command, tab *agentstate.Tab, session *browserfast.Session, observedURL string) error {
	if d == nil {
		return nil
	}
	now, err := currentDocument(ctx, session)
	if err != nil || now.ID != d.ID || now.Loader != d.Loader || now.UnreachableURL != "" || now.address() != observedURL {
		return pageNavigationFailure(cmd, tab, "observation_unavailable", err)
	}
	return nil
}

func pageNavigationFailure(cmd *cobra.Command, tab *agentstate.Tab, code string, cause error) error {
	result := coreTabResult(tab)
	result.Complete = boolPointer(false)
	message := map[string]string{
		"navigation_not_sent":     "navigation was not sent; inspect the owned tab",
		"navigation_failed":       "navigation did not produce a readable destination document",
		"navigation_unconfirmed":  "could not confirm the navigation; inspect the tab without navigating again",
		"observation_unavailable": "navigation committed, but its observation could not be verified; read the tab without navigating again",
	}[code]
	result.Error = &coreError{Code: code, Message: message, Next: coreNext("page", tab.Handle), Retry: "do-not-retry"}
	var rpc *bridge.RPCError
	if errors.As(cause, &rpc) {
		result.Meta = map[string]any{"browser_error": rpc.Code}
	}
	if err := emitCore(cmd, result); err != nil {
		return err
	}
	return output.MarkReported(output.NewAgentError(code, cmd.CommandPath(), message))
}
