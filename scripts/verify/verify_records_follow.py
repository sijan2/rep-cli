"""Exercise records follow through rep only, on two loopback thread fixtures.

Production policies match public hostnames. A Go build overlay substitutes
only the host lists in the two embedded JSON policies; no production switch
or public DNS mapping is needed. Requires a built rep-host and extension.
"""
import argparse
import contextlib
from email import policy
from email.parser import BytesParser
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import subprocess
import tempfile
import threading
from urllib.parse import parse_qs, urlsplit
import uuid

from agent_first_runner import ROOT, Runner


def comment(number, parent, child=""):
    return (f'<shreddit-comment thingid="t1_c{number}" parentid="{parent}" '
            f'author="fixture" created="2026-01-01T00:00:00Z"><div slot="comment">'
            f'Reply {number}</div>{child}</shreddit-comment>')


def loader(cursor):
    return (f'<faceplate-partial loading="action" method="post" src="/svc/shreddit/more-comments/r/demo/t3_abc">'
            f'<input type="hidden" name="cursor" value="{cursor}"><button type="button">'
            '<faceplate-tracker noun="more_replies">More replies</faceplate-tracker></button></faceplate-partial>')


def tweet_entry(id_, parent=""):
    tweet = {"__typename": "Tweet", "rest_id": id_, "core": {"user_results": {"result": {"core": {"screen_name": "fixture"}}}},
             "legacy": {"created_at": "Thu Oct 31 18:00:00 +0000 2024", "full_text": f"Fixture tweet {id_}",
                        "reply_count": 2 if not parent else 0, "in_reply_to_status_id_str": parent}}
    return {"entryId": "tweet-" + id_, "content": {"entryType": "TimelineTimelineItem", "itemContent": {
        "itemType": "TimelineTweet", "tweet_results": {"result": tweet}}}}


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *_args):
        pass

    def reply(self, text, mime="text/html", status=200):
        data = text.encode()
        self.send_response(status)
        self.send_header("Content-Type", mime)
        self.send_header("Content-Length", str(len(data)))
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        u = urlsplit(self.path)
        if u.path == "/i/api/graphql/fixture/TweetDetail":
            cursor = json.loads(parse_qs(u.query)["variables"][0]).get("cursor", "")
            self.server.x_reads.append(cursor)
            if cursor:
                entries = [tweet_entry("102", "100")]
            else:
                entries = [tweet_entry("100"), tweet_entry("101", "100")]
                if parse_qs(u.query).get("mode") == ["show"]:
                    entries.append({"entryId": "conversationthread-101", "content": {
                        "entryType": "TimelineTimelineModule", "items": [{"entryId": "more",
                        "item": {"itemContent": {"itemType": "TimelineTimelineCursor", "cursorType": "ShowMore",
                        "displayTreatment": {"actionText": "Show replies"}, "value": "show-x"}}}]}})
                else:
                    entries.append({"entryId": "cursor-bottom", "content": {"entryType": "TimelineTimelineCursor",
                                   "cursorType": "Bottom", "value": "next-x"}})
            return self.reply(json.dumps({"data": {"threaded_conversation_with_injections_v2": {"instructions": [
                {"type": "TimelineAddEntries", "entries": entries}]}}}), "application/json")
        if u.path == "/fixture/status/100":
            return self.reply("""<main><div data-testid="cellInnerDiv"><article data-testid="tweet"><p>Fixture conversation</p>
              <a href="/fixture/status/101"><time>First reply</time></a></article>
              <button onclick="load('show-x')">Show replies</button></div></main><script>
              const mode=new URLSearchParams(location.search).get('mode')||'bottom';
              const load = cursor => fetch('/i/api/graphql/fixture/TweetDetail?mode='+mode+'&variables='+
                encodeURIComponent(JSON.stringify({focalTweetId:'100',cursor}))).then(r=>r.json());
              load(''); document.addEventListener('keydown',e=>{if(e.key==='End') load('next-x')});
              </script>""")
        if u.path.startswith("/r/demo/comments/abc/"):
            mode = u.path.rstrip("/").rsplit("/", 1)[-1]
            return self.reply('<title>Loopback thread</title><main><h1>Fixture discussion</h1>'
                '<shreddit-post id="t3_abc" comment-count="3"></shreddit-post><shreddit-comment-tree>'
                + comment(1, "t3_abc", loader("one")) + "</shreddit-comment-tree>"
                '<button onclick="fetch(\'/unexpected\', {method:\'POST\'})">More replies</button></main>'
                '<script>document.addEventListener("click",async e=>{const b=e.target.closest("faceplate-partial button");'
                'if(!b)return;const p=b.closest("faceplate-partial"),cursor=p.querySelector("input").value;'
                f'const mode={json.dumps(mode)};'
                'const body=cursor==="two"?new FormData():new URLSearchParams();'
                'body.set("cursor",mode==="unbound"?"different":cursor);'
                'const response=await fetch(p.getAttribute("src")+"?mode="+mode,{method:"POST",body});'
                'if(response.ok && mode!=="unbound")p.outerHTML=await response.text()});</script>')
        self.reply("not found", status=404)

    def do_POST(self):
        data = self.rfile.read(int(self.headers["Content-Length"]))
        u = urlsplit(self.path)
        cursor = parse_qs(data.decode()).get("cursor", [""])[0]
        if self.headers.get_content_type() == "multipart/form-data":
            mime = BytesParser(policy=policy.default).parsebytes(
                b"Content-Type: " + self.headers["Content-Type"].encode() + b"\r\n\r\n" + data)
            cursor = next(p.get_content().strip() for p in mime.iter_parts()
                          if p.get_param("name", header="Content-Disposition") == "cursor")
        self.server.clicks.append(cursor)
        if u.path != "/svc/shreddit/more-comments/r/demo/t3_abc":
            return self.reply("unexpected", status=400)
        if parse_qs(u.query).get("mode") == ["throttled"]:
            return self.reply("stop", status=429)
        self.reply(comment(2, "t1_c1", loader("two")) if cursor == "one" else comment(3, "t1_c2"))


@contextlib.contextmanager
def fixture():
    with ThreadingHTTPServer(("127.0.0.1", 0), Handler) as server:
        server.clicks, server.x_reads = [], []
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            yield server
        finally:
            server.shutdown()
            thread.join()


def run(runner, server):
    reddit = f"http://127.0.0.1:{server.server_port}/r/demo/comments/abc/"
    x_url = f"http://localhost:{server.server_port}/fixture/status/100"
    def read(target, *args):
        return runner.call("records", "follow", target, "--keep-tab", *args)

    ready = read(reddit + "normal")
    assert ready["complete"] and ready["meta"]["coverage"]["records"] == 3, ready
    assert ready["meta"]["follow"] == {"attempts": 2, "verified": 2} and server.clicks == ["one", "two"]
    artifact = Path(ready["meta"]["artifact"]["dir"]) / "records.ndjson"
    rows = [json.loads(line) for line in artifact.read_text().splitlines()]
    assert len({r["src"]["request_id"] for r in rows}) == 3 and all(r["src"]["sha256"] for r in rows)
    stopped = read(reddit + "unbound", "--timeout", "5s")
    assert not stopped["complete"] and stopped["meta"]["stop"] == "action_unconfirmed", stopped
    again = read(stopped["tab"])
    assert not again["complete"] and again["meta"]["follow"]["attempts"] == 0 and server.clicks == ["one", "two", "different"], again
    limited = read(reddit + "throttled")
    assert not limited["complete"] and limited["meta"]["stop"] == "rate_limited", limited
    denied = runner.call("records", "follow", reddit + "normal", expected=1)
    assert denied["error"]["code"] == "cooldown" and server.clicks == ["one", "two", "different", "one"]
    x = read(x_url, "--timeout", "12s")
    assert x["complete"] and x["meta"]["coverage"]["records"] == 2 and server.x_reads == ["", "next-x"], x
    shown = runner.call("records", "follow", x_url + "?mode=show", "--timeout", "12s")
    assert shown["complete"] and server.x_reads[-2:] == ["", "show-x"], shown
    tabs = runner.call("tabs")["untrusted"]["tabs"]
    assert not any(t.get("id") == shown["tab"] for t in tabs), "automatic tab cleanup failed"
    runner.tabs.discard(shown["tab"])
    print("PASS: nested Reddit controls, form and multipart evidence, no retry across runs, 429 cooldown, X bottom and Show replies, tab cleanup")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--host", type=Path, required=True)
    parser.add_argument("--extension", type=Path, required=True)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="rep-follow-", dir="/tmp") as tmp:
        slot = Path(tmp)
        replace = {}
        for site, host in (("reddit", "127.0.0.1"), ("x", "localhost")):
            path = ROOT / "internal/sitepolicy/policies" / (site + ".json")
            data = json.loads(path.read_text())
            data["hosts"] = [host]
            for op in data["body_ops"]:
                op["host"] = host
            override = slot / path.name
            override.write_text(json.dumps(data))
            replace[str(path)] = str(override)
        overlay = slot / "overlay.json"
        overlay.write_text(json.dumps({"Replace": replace}))
        subprocess.run(["go", "build", "-overlay", str(overlay), "-o", str(slot / "rep"), "./cmd/rep"],
                       cwd=ROOT, env={**os.environ, "CGO_ENABLED": "0"}, check=True)
        (slot / "rep-host").symlink_to(args.host.resolve(strict=True))
        for key, name in (("XDG_DATA_HOME", "data"), ("XDG_RUNTIME_DIR", "runtime")):
            (slot / name).mkdir(mode=0o700)
            os.environ[key] = str(slot / name)
        os.environ.update(REP_PROFILE="follow-" + uuid.uuid4().hex[:12], REP_EXTENSION_PATH=str(args.extension.resolve()))
        runner = Runner(slot / "rep")
        try:
            runner.start()
            with fixture() as server:
                run(runner, server)
        finally:
            runner.close()


if __name__ == "__main__":
    main()
