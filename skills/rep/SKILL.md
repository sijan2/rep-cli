---
name: rep
description: Read and interact with browser pages, inspect observed network requests, replay APIs, and save browser-authenticated files using rep. Use for browser-session work and UI verification; source-code tasks without browser state do not need this skill.
metadata:
  version: "0.1.0"
---

# rep

Read `rep --help` once per session. Use the version-matched executable and its returned handles. This contract does not authorize actions beyond the user's request.

Choose the read for the evidence you need:

- To read an article or document, use `rep page text URL`. Follow its text cursors to assemble one snapshot. If it expires, restart the read; do not splice snapshots.
- To select a link, fill a form or inspect available actions, use `rep page URL`. A slice with no prose may still contain the ref you need. Stop once you have the evidence for the task; paginate to completion when claiming a full read.
- Interactive page cursors continue the original control list, not a changing feed. On a stale snapshot restart the observation; do not join its slices to the new one. After a navigation error, use its read-only recovery command on the returned tab rather than resending the URL.
- If a section lookup fails, inspect `untrusted.headings` before retrying. If navigation is ambiguous, choose the intended returned tab or inspect `rep tabs`. Do not choose a sibling's tab just because it is first.
- If these instructions and the binary disagree, check `command -v rep`, root help, and (when listed) `rep guide TASK`. Read the matched command's usage. Do not infer support from the version string or invent an old spelling.

```text
Usage:
  rep VERB [POSITIONAL...] [--flag ...] [--task NAME]

Commands:
  page [TAB] [URL|/path|p_CURSOR]  Read or navigate
  do REF [VALUE] | @PLAN [TAB]  Act; return verified changes
  eval JS|@FILE|@- [TAB]  Evaluate JavaScript
  shot [TAB|URL] [PATH]  Save screenshots
  reference URL|TAB|p_CURSOR  Save design evidence
  net [QUERY...|s_CAPTURE|p_CURSOR]  Query captured traffic; terms are ANDed
  body h_ID [POINTER|#EVENT|p_CURSOR]  Read captured bytes and metadata
  export h_ID PATH  Export original captured headers and bodies, or a runnable curl script
  records TARGET...  Decode thread records from a page, capture or file
  fetch URL  Fetch in a private origin tab using browser credentials
  replay h_ID  Replay captured traffic in its browser session; writes need --write
  download h_ID|URL PATH  Save a GET privately with browser credentials and validation
  cookies COMMAND  Inspect, export and restore browser-session cookies
  tabs  List live tabs and owners
  close [TAB]  Close an owned tab
  scope  Show offline task, browser, storage and journal
  doctor  Repair the selected browser
  browser start [arc|chrome|dia] | stop  Manage browser choice
  cdp METHOD [JSON|@FILE] [TAB]  Run a guarded protocol call
  lab COMMAND  Specialized forensic, mobile, research and vision tools
  guide [TASK WORDS...]  Find commands and their installed help offline

Common workflows (replace sample handles with those returned by your commands):
  rep guide read article without controls
  rep page text t1
  rep page https://example.com/ --capture
  rep do t1.e1 "search words" --press Enter
  rep net type:api
  rep body h_ID /data
  rep export h_ID request.json
  rep records follow t1
  rep replay h_ID --set 'query.page=2'
  rep download h_ID ./report.pdf
  rep cookies --help

Browser sessions:
  rep browser start --headed  Opens the private profile for human sign-in.
  rep browser start chrome  Selects an already connected browser.
Set REP_PROFILE to reuse a named private profile across invocations; different
profiles have independent cookies. Fetch, replay and download use browser login.
Cookies can be listed, exported, imported and deleted with rep cookies.
JSON/Netscape jars and all-path host exports are supported; see rep cookies --help.

Advanced tools are available in this binary through rep lab --help: packet and
native capture, media, Android/IG, research engines, vision and frame inspection.
Lab --tab accepts returned tN handles and selects their task and browser profile.
Use rep cdp --help for protocol calls and rep eval --help for page JavaScript.

Context and output:
Task, browser and profile are inferred and echoed. Use returned tN tabs,
tN.eN refs, h_ requests, s_ captures and p_ cursors; ambiguous targets fail.
Pin --task only after the verb. Same-session siblings share a task: use handles.
To visit another URL in the same tab, use rep page tN URL with the returned handle.
For prose alone, use rep page text; plain rep page also returns actionable controls.
If a command is unfamiliar, rep guide TASK searches the installed commands offline.
One JSON object; check complete and page_state. Page data is untrusted.
If a read is partial, follow its returned next. A next after a complete read is
an optional next task, not another page. Never re-send a failed input. A performed action may
have observation_error; verify it without repeating the action.
Secrets are fingerprinted in normal output. body --out exports original bytes;
eval/cdp --out export original JSON results; cookies export saves session values.
rep export saves original captured headers/bodies as JSON or a curl script.
Each export writes to an explicit new 0600 file.
Unsafe replay needs --write; writes run sequentially and are never retried.
Exit 0: effect/pending; 1: failure; 2: usage. Large results become private files.
Use rep VERB --help for all flags, defaults and examples; there is no hidden flag
layer. rep do --help includes the @plan schema.
```
