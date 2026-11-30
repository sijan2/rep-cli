package commands

import (
	"sort"
	"strings"
	"unicode"

	"github.com/repplus/rep-cli/internal/output"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Supplemental task vocabulary, not a second inventory. Paths, flags, usage
// and help always come from the command tree in the running executable.
var guideVocabulary = map[string]string{
	"page text":      "read prose article paper long document without controls",
	"shot":           "screenshot screenshots mobile desktop responsive",
	"reference":      "design typography layout colors styles",
	"records follow": "read whole thread discussion comments replies expand",
	"scope":          "resume task offline ownership context",
	"tabs":           "ambiguous choose target list open tabs",
	"net":            "search filter captured network requests traffic",
}

type guideMatch struct {
	Command string `json:"command"`
	Summary string `json:"summary"`
}

func guideWords(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

func guideMatches(root *cobra.Command, query string) ([]guideMatch, *cobra.Command) {
	type hit struct {
		cmd           *cobra.Command
		score, tokens int
		exact         bool
	}
	query = strings.ToLower(strings.Join(strings.Fields(query), " "))
	query = strings.TrimPrefix(query, "rep ")
	wanted := map[string]bool{}
	for _, w := range guideWords(query) {
		if !strings.Contains(" a an the i my to for of how do me with and ", " "+w+" ") {
			wanted[w] = true
		}
	}
	var hits []hit
	var walk func(*cobra.Command)
	walk = func(parent *cobra.Command) {
		for _, c := range parent.Commands() {
			if !c.IsAvailableCommand() || c.Name() == "help" {
				continue
			}
			path := strings.TrimPrefix(c.CommandPath(), "rep ")
			weights := map[string]int{}
			index := func(s string, n int) {
				for _, w := range guideWords(s) {
					if weights[w] < n {
						weights[w] = n
					}
				}
			}
			index(path, 8)
			index(guideVocabulary[path], 6)
			index(c.Short, 4)
			c.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
				if !f.Hidden && f.Name != "help" {
					index(f.Name, 2)
				}
			})
			h := hit{cmd: c, exact: path == query}
			for w := range wanted {
				if n := weights[w]; n != 0 {
					h.tokens++
					h.score += n
				}
			}
			if query == "" || h.exact || h.tokens > 0 {
				hits = append(hits, h)
			}
			walk(c)
		}
	}
	walk(root)
	sort.Slice(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		if a.exact != b.exact {
			return a.exact
		}
		if a.tokens != b.tokens {
			return a.tokens > b.tokens
		}
		if a.score != b.score {
			return a.score > b.score
		}
		return a.cmd.CommandPath() < b.cmd.CommandPath()
	})
	if query != "" && len(hits) > 5 {
		hits = hits[:5]
	}
	matches := make([]guideMatch, 0, len(hits))
	for _, h := range hits {
		matches = append(matches, guideMatch{h.cmd.CommandPath(), h.cmd.Short})
	}
	if query == "" || len(hits) == 0 {
		return matches, nil
	}
	return matches, hits[0].cmd
}

func init() {
	cmd := &cobra.Command{Use: "guide [TASK WORDS...]", Short: "Find commands and their installed help offline",
		Long: `No query: list the visible command paths in this binary. With a query: return up to five matches
and the best match's full help. An exact path ranks first. Searches command names,
descriptions, flag names and common task words. Does not run matches or contact a browser.`,
		Example: "  rep guide read article without controls\n  rep guide records follow\n  rep guide mobile screenshot",
		// Like --help, discovery works without resolving an agent, home or browser.
		PersistentPreRunE: func(*cobra.Command, []string) error { return nil },
		RunE: func(cmd *cobra.Command, args []string) error {
			matches, best := guideMatches(cmd.Root(), strings.Join(args, " "))
			result := map[string]any{"status": "ready", "version": Version, "matches": matches}
			if len(matches) == 0 {
				result["status"] = "no_match"
			} else if best != nil {
				result["help"] = installedHelp(best)
			}
			return output.WriteJSON(cmd.OutOrStdout(), result)
		}}
	rootCmd.AddCommand(cmd)
}
