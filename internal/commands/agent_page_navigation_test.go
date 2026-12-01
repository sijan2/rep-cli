package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/repplus/rep-cli/internal/bridge"
)

func TestInterruptedNavigationObservationReturnsOwnedTabWithoutRedispatch(t *testing.T) {
	for _, lost := range []bool{true, false} {
		name := "superseded_loader"
		if lost {
			name = "lost_observation"
		}
		t.Run(name, func(t *testing.T) {
			recordsTestScope(t)
			t.Setenv("REP_BROWSER", "dia")
			const target = "https://example.test/article"
			var reads atomic.Int32
			server := newRecordsBridge(t, func(req bridge.RPCRequest) fakeBrowserBridgeReply {
				ok := func(v any) fakeBrowserBridgeReply { return fakeBrowserBridgeReply{result: v} }
				cdp := func(v any) fakeBrowserBridgeReply { return ok(map[string]any{"result": v}) }
				switch fakeBrowserRequestName(req) {
				case "bridge.ping":
					return ok(map[string]any{"connected": true})
				case "browser.create":
					return ok(map[string]any{"tab_id": 31})
				case "browser.lease.acquire":
					return ok(map[string]any{"lease_id": "l_" + strings.Repeat("a", 32), "generation": "g1"})
				case "browser.lease.release":
					return ok(map[string]any{})
				case "browser.cdp/Page.getFrameTree":
					loader, address := "before", "about:blank"
					switch reads.Add(1) {
					case 2:
						loader, address = "requested", target
					case 3:
						// Same URL is not proof of the same document.
						loader, address = "replacement", target
					}
					return cdp(map[string]any{"frameTree": map[string]any{"frame": map[string]any{"id": "root", "loaderId": loader, "url": address}}})
				case "browser.cdp/Page.navigate":
					return cdp(map[string]any{"frameId": "root", "loaderId": "requested"})
				case "browser.cdp/Runtime.evaluate":
					if lost {
						return fakeBrowserBridgeReply{rpcErr: &bridge.RPCError{Code: "chrome_api_error", Message: "execution context changed"}}
					}
					return cdp(map[string]any{"result": map[string]any{"value": map[string]any{"status": "ready", "url": target, "text": "wrong document"}}})
				}
				return fakeBrowserBridgeReply{rpcErr: &bridge.RPCError{Code: "unexpected_call"}}
			})
			cmd := newCorePageCommand()
			cmd.SetContext(context.Background())
			var stdout bytes.Buffer
			cmd.SetOut(&stdout)
			err := cmd.RunE(cmd, []string{target})
			var got coreResult
			if err == nil || json.Unmarshal(stdout.Bytes(), &got) != nil || got.Error == nil || got.Error.Code != "observation_unavailable" ||
				got.Complete == nil || *got.Complete || got.Tab == "" || got.Error.Next != coreNext("page", got.Tab) || got.Error.Retry != "do-not-retry" || got.Untrusted != nil {
				t.Fatalf("lost recovery: %v %s", err, &stdout)
			}
			names := fakeBrowserRequestNames(server.Requests())
			at := slices.Index(names, "browser.cdp/Page.navigate")
			if at < 0 || slices.Contains(names[at+1:], "browser.cdp/Page.navigate") || !slices.Contains(names, "browser.lease.release") {
				t.Fatalf("navigation not sent exactly once under lease: %v", names)
			}
		})
	}
}
