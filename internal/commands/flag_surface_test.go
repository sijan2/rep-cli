package commands

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Every accepted flag is counted. The completed migration has no exceptions.
var contractFlags = map[string][]string{
	"rep": {"task"}, "rep page": {"section", "find", "reload", "viewport", "capture"},
	"rep guide": {}, "rep page text": {"section"},
	"rep do": {"press", "file", "capture"}, "rep eval": {"timeout", "capture", "out"},
	"rep shot": {"urls", "viewport", "full-page", "selector"}, "rep reference": {"selector"},
	"rep export": {"format"}, "rep net": {}, "rep body": {"request", "find", "out"}, "rep fetch": {"X", "H", "d"},
	"rep records": {"max", "timeout", "keep-tab", "site", "url"}, "rep records controls": {},
	"rep records follow": {"max", "timeout", "keep-tab"},
	"rep replay":         {"set", "matrix", "write", "timeout"}, "rep download": {"overwrite", "timeout"},
	"rep tabs": {}, "rep close": {}, "rep scope": {}, "rep doctor": {}, "rep browser": {},
	"rep browser start": {"headed"}, "rep browser stop": {}, "rep cdp": {"out"},
	"rep cookies": {}, "rep cookies list": {"all-paths"}, "rep cookies export": {"all-paths", "format"},
	"rep cookies import": {"all-domains"}, "rep cookies delete": {"domain", "path", "partition-key"},
}

type surfaceMigration struct {
	Expires  string              `json:"expires"`
	RemoveBy string              `json:"remove_by"`
	Entries  map[string][]string `json:"entries"`
}

func readSurfaceMigration(t *testing.T) surfaceMigration {
	t.Helper()
	data, err := os.ReadFile("testdata/surface-migration.json")
	if err != nil {
		t.Fatal(err)
	}
	var result surfaceMigration
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	for kind, entries := range result.Entries {
		if len(entries) != 0 {
			t.Fatalf("final surface requires an empty allowlist: %s", kind)
		}
	}
	return result
}

func (m surfaceMigration) allows(kind, value string) bool {
	for _, allowed := range m.Entries[kind] {
		if allowed == value {
			return true
		}
	}
	return false
}

func isContractFlag(path, name string) bool {
	for _, expected := range contractFlags[path] {
		if expected == name {
			return true
		}
	}
	return false
}

func surfaceExempt(name string) bool { return name == "help" || name == "version" }

func acceptedFlags(command *cobra.Command) (local, inherited []*pflag.Flag) {
	command.LocalFlags().VisitAll(func(flag *pflag.Flag) {
		if !surfaceExempt(flag.Name) {
			local = append(local, flag)
		}
	})
	command.InheritedFlags().VisitAll(func(flag *pflag.Flag) {
		if !surfaceExempt(flag.Name) {
			inherited = append(inherited, flag)
		}
	})
	return
}

func surfaceDebt() map[string][]string {
	debt := map[string][]string{}
	var walk func(*cobra.Command)
	walk = func(command *cobra.Command) {
		path := command.CommandPath()
		if command.Name() == "help" || command == labCmd {
			return
		}
		if _, ok := contractFlags[path]; !ok {
			debt["commands"] = append(debt["commands"], path)
		}
		if command.Hidden {
			debt["hidden_commands"] = append(debt["hidden_commands"], path)
		}
		for _, alias := range command.Aliases {
			debt["aliases"] = append(debt["aliases"], path+" => "+alias)
		}
		local, inherited := acceptedFlags(command)
		for _, flag := range local {
			if !isContractFlag(path, flag.Name) {
				debt["flags"] = append(debt["flags"], path+" --"+flag.Name)
			}
		}
		for _, flag := range append(local, inherited...) {
			if flag.Hidden {
				debt["hidden_flags"] = append(debt["hidden_flags"], path+" --"+flag.Name)
			}
		}
		for _, child := range command.Commands() {
			walk(child)
		}
	}
	walk(rootCmd)
	for path, names := range contractFlags {
		command, args, err := rootCmd.Find(strings.Fields(path)[1:])
		if err != nil || len(args) > 0 || command.CommandPath() != path {
			debt["pending_commands"] = append(debt["pending_commands"], path)
			continue
		}
		for _, name := range names {
			if command.LocalFlags().Lookup(name) == nil {
				debt["pending_flags"] = append(debt["pending_flags"], path+" --"+name)
			}
		}
	}
	files, _ := filepath.Glob("*.go")
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			panic(err)
		}
		for _, decl := range parsed.Decls {
			function, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(function, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				name, ok := call.Fun.(*ast.Ident)
				if ok && name.Name == "advancedFlags" {
					// Exact call text pins its flag arguments, not just its containing file.
					var args []string
					for _, arg := range call.Args {
						switch a := arg.(type) {
						case *ast.Ident:
							args = append(args, a.Name)
						case *ast.BasicLit:
							args = append(args, a.Value)
						default:
							args = append(args, fmt.Sprintf("%T", a))
						}
					}
					debt["advanced_calls"] = append(debt["advanced_calls"], file+":"+function.Name.Name+"("+strings.Join(args, ",")+")")
				}
				return true
			})
		}
	}
	for kind := range debt {
		sort.Strings(debt[kind])
	}
	return debt
}

func TestAcceptedFlagSurface(t *testing.T) {
	migration := readSurfaceMigration(t)
	debt := surfaceDebt()
	for kind, values := range debt {
		for _, value := range values {
			if !migration.allows(kind, value) {
				t.Errorf("unapproved %s: %s; delete compatibility surface, do not hide it", kind, value)
			}
		}
	}
	var localTotal, inheritedTotal, verbs int
	var walk func(*cobra.Command)
	walk = func(command *cobra.Command) {
		if command.Name() == "help" {
			return
		}
		// The lab group is one verb here; its tools have their own full help.
		if command == labCmd {
			verbs++
			return
		}
		path := command.CommandPath()
		local, inherited := acceptedFlags(command)
		localTotal += len(local)
		inheritedTotal += len(inherited)
		if command.Parent() == rootCmd {
			verbs++
		}
		surviving := 0
		for _, flag := range local {
			if !migration.allows("flags", path+" --"+flag.Name) {
				surviving++
			}
		}
		budget := 5
		if command == rootCmd {
			budget = 1
		}
		if surviving > budget {
			t.Errorf("%s accepts %d non-shim local flags; maximum %d", path, surviving, budget)
		}
		for _, flag := range inherited {
			allowed := flag.Name == "task"
			for parent := command.Parent(); parent != nil && !allowed; parent = parent.Parent() {
				if parent.PersistentFlags().Lookup(flag.Name) == flag {
					allowed = migration.allows("flags", parent.CommandPath()+" --"+flag.Name)
				}
			}
			if !allowed {
				t.Errorf("%s inherits unexpected --%s", path, flag.Name)
			}
		}
		for _, child := range command.Commands() {
			walk(child)
		}
	}
	walk(rootCmd)
	t.Logf("all accepted flags, including hidden: %d local + %d inherited = %d effective; %d top-level verbs", localTotal, inheritedTotal, localTotal+inheritedTotal, verbs)
	if verbs != len(contractVerbs) {
		t.Errorf("root help lists %d verbs, command tree has %d", len(contractVerbs), verbs)
	}

}

func TestContractHelpExposesAcceptedFlags(t *testing.T) {
	for path := range contractFlags {
		command, args, err := rootCmd.Find(strings.Fields(path)[1:])
		if err != nil || len(args) > 0 || command.CommandPath() != path || command == rootCmd {
			continue
		}
		help := commandContract(command)
		local, inherited := acceptedFlags(command)
		for _, flag := range append(local, inherited...) {
			if !strings.Contains(help, "--"+flag.Name) {
				t.Errorf("%s help omits accepted --%s", path, flag.Name)
			}
		}
	}
}

func TestAcceptedFlagAccountingIncludesHiddenAndInherited(t *testing.T) {
	root := &cobra.Command{Use: "fixture"}
	root.PersistentFlags().Bool("shared", false, "")
	child := &cobra.Command{Use: "child"}
	child.Flags().Bool("hidden", false, "")
	child.Flags().Lookup("hidden").Hidden = true
	root.AddCommand(child)
	local, inherited := acceptedFlags(child)
	if len(local) != 1 || len(inherited) != 1 || !local[0].Hidden {
		t.Fatal("accepted inventory omitted hidden or inherited flags")
	}
}
