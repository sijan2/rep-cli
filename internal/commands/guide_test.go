package commands

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestGuideResolvesInstalledHelpWithoutScope(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "not-an-absolute-directory")
	for _, tc := range []struct{ query, top, flag string }{
		{"read article without controls", "rep page text", "--section"},
		{"records follow", "rep records follow", "--keep-tab"},
		{"mobile screenshot", "rep shot", "--viewport"},
		{"lab element observe", "rep lab element observe", "--tab"},
		{"zzzx-nomatch", "", ""},
	} {
		stdout, stderr, code := runEntryPoint(t, append([]string{"guide"}, strings.Fields(tc.query)...)...)
		var res struct {
			Status, Help string
			Matches      []guideMatch
		}
		if code != 0 || stderr != "" || json.Unmarshal([]byte(stdout), &res) != nil || len(res.Matches) > 5 {
			t.Fatalf("%s: %d %s %s", tc.query, code, stdout, stderr)
		}
		if tc.top == "" {
			if res.Status != "no_match" || len(res.Matches) != 0 || res.Help != "" {
				t.Fatalf("invented a command: %+v", res)
			}
		} else if len(res.Matches) == 0 || res.Matches[0].Command != tc.top || !strings.Contains(res.Help, tc.flag) {
			t.Fatalf("%s: unexpected guide response: %+v", tc.query, res)
		}
	}
}
