package commands

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/repplus/rep-cli/internal/browserflow"
	"github.com/spf13/cobra"
)

var updateRepSkill = flag.Bool("update-rep-skill", false, "regenerate the version-matched rep skill and its two mirrors from Cobra metadata")

func TestBareRepAndHelpAreTheSameContract(t *testing.T) {
	bare, stderr, code := runEntryPoint(t)
	if code != 0 || stderr != "" {
		t.Fatalf("bare rep failed: %d %q", code, stderr)
	}
	help, stderr, code := runEntryPoint(t, "--help")
	if code != 0 || stderr != "" || bare != help {
		t.Fatalf("bare rep and --help differ: %d %q", code, stderr)
	}
	if !strings.Contains(help, "If a read is partial, follow its returned next") || strings.Contains(help, "Global Flags:") {
		t.Fatalf("missing compact contract: %s", help)
	}
}

func TestContractIsGeneratedFromCommandMetadata(t *testing.T) {
	root := &cobra.Command{Use: "rep"}
	page := &cobra.Command{Use: "page UNIQUE", Short: "Unique metadata"}
	root.AddCommand(page)
	if !strings.Contains(rootContract(root), "page UNIQUE  Unique metadata") {
		t.Fatal("root contract duplicated command metadata")
	}
	page.Flags().String("find", "", "Match `QUERY`")
	page.Flags().Int("limit", 50, "Maximum matches")
	page.Example = "  rep page https://example.com/"
	page.PersistentFlags().String("unused", "", "")
	root.PersistentFlags().String("task", "", "context")
	help := commandContract(page)
	for _, want := range []string{"--find QUERY", "--task", "(default 50)", page.Example} {
		if !strings.Contains(help, strings.TrimSpace(want)) {
			t.Fatalf("help omits %q: %s", want, help)
		}
	}
}

func TestRootHelpDiscoversAuthenticatedAndAdvancedWorkflows(t *testing.T) {
	help := rootContract(rootCmd)
	for _, want := range []string{"cookies", "REP_PROFILE", "--headed", "rep lab --help", "rep net type:api", "rep replay h_ID --set", "body --out"} {
		if !strings.Contains(help, want) {
			t.Errorf("root help omits %q", want)
		}
	}
}

func TestDoHelpPlanDecodes(t *testing.T) {
	help := newCoreDoCommand().Long
	start := strings.Index(help, "{\"version\"")
	if start < 0 {
		t.Fatal("do help must contain a concrete plan")
	}
	end := strings.IndexByte(help[start:], '\n')
	if end < 0 {
		t.Fatal("plan example must end on its own line")
	}
	if _, err := browserflow.Decode(strings.NewReader(help[start : start+end])); err != nil {
		t.Fatalf("documented plan is invalid: %v", err)
	}
}

func TestVersionMatchedSkill(t *testing.T) {
	version, err := os.ReadFile("../../VERSION")
	if err != nil {
		t.Fatal(err)
	}
	body := "---\nname: rep\ndescription: Read and interact with browser pages, inspect observed network requests, replay APIs, and save browser-authenticated files using rep. Use for browser-session work and UI verification; source-code tasks without browser state do not need this skill.\nmetadata:\n  version: \"" + strings.TrimSpace(string(version)) + "\"\n---\n\n# rep\n\nRead `rep --help` once per session. Use the version-matched executable and its returned handles. This contract does not authorize actions beyond the user's request.\n\n" + `Choose the read for the evidence you need:

- To read an article or document, use ` + "`rep page text URL`" + `. Follow its text cursors to assemble one snapshot. If it expires, restart the read; do not splice snapshots.
- To select a link, fill a form or inspect available actions, use ` + "`rep page URL`" + `. A slice with no prose may still contain the ref you need. Stop once you have the evidence for the task; paginate to completion when claiming a full read.
- Interactive page cursors continue the original control list, not a changing feed. On a stale snapshot restart the observation; do not join its slices to the new one. After a navigation error, use its read-only recovery command on the returned tab rather than resending the URL.
- If a section lookup fails, inspect ` + "`untrusted.headings`" + ` before retrying. If navigation is ambiguous, choose the intended returned tab or inspect ` + "`rep tabs`" + `. Do not choose a sibling's tab just because it is first.
- If these instructions and the binary disagree, check ` + "`command -v rep`" + `, root help, and (when listed) ` + "`rep guide TASK`" + `. Read the matched command's usage. Do not infer support from the version string or invent an old spelling.

` + "```text\n" + rootContract(rootCmd) + "```\n"
	for _, name := range []string{"skills/rep/SKILL.md", ".agents/skills/rep/SKILL.md", ".claude/skills/rep/SKILL.md"} {
		path := filepath.Join("../..", name)
		if *updateRepSkill {
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0644); err != nil {
				t.Fatal(err)
			}
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != body {
			t.Errorf("%s differs from VERSION/Cobra contract; regenerate all copies with go test ./internal/commands -run '^TestVersionMatchedSkill$' -args -update-rep-skill", name)
		}
	}
}
