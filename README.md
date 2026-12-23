# claude-p - a Go drop-in for `claude -p`

> Use what you already paid for: `claude -p`-style automation on top of
> your interactive Claude Code subscription session.

[![CI](https://github.com/PeterSR/claude-p/actions/workflows/ci.yml/badge.svg)](https://github.com/PeterSR/claude-p/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/PeterSR/claude-p.svg)](https://pkg.go.dev/github.com/PeterSR/claude-p)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

`claude-p` is a Go implementation of a `claude -p`-compatible CLI and
library, backed by the interactive Claude Code TUI.

It is built for the gap where interactive Claude Code works with your
subscription login, but `claude -p` / programmatic agent workflows are
limited, capped, or otherwise differently-billed in the environment
you're running in.

> **Inspired by [Equality-Machine/claude-p](https://github.com/Equality-Machine/claude-p)** (Python). 

## Why claude-p

Claude Code users increasingly rely on `claude -p` for scripts, agent
harnesses, local evals, and CI-style workflows. As of June 2026,
programmatic `claude -p` usage on Max plans is routed through a separate
Agent SDK credit pool (then "extra usage"), separate from the
interactive subscription limits the user already pays for.

`claude-p` bridges that gap. It exposes the **interactive** Claude Code
TUI through a `claude -p`-compatible CLI and Go library:

- no Anthropic API key required;
- no new account or subscription;
- same local Claude Code login state;
- familiar `claude -p` output formats: `text`, `json`, `stream-json`.

Under the hood, `claude-p` starts interactive `claude` in a pty, types
the prompt, watches Claude Code's own persisted JSONL transcript for
the canonical assistant text, and emits the answer in your chosen
format. The pty substrate comes from
[pupptyeer](https://github.com/PeterSR/pupptyeer): one-shot runs drive an
in-process pty (no extra binary), and `--pupptyeer-daemon` drives a
long-lived daemon so repeated calls continue the same conversation
without paying the TUI-startup cost each time (see
[Daemon mode](#daemon-mode-persistent-multi-turn)).

It also ships an **MCP bridge framework** so the same primitives that
power the CLI can be embedded in your own Go program - for example, an
orchestrator that drives an inner interactive `claude` via MCP tools.

## Install

### npm (prebuilt, resolves your OS/arch automatically)

```sh
npm i -g @petersr/claude-p
```

### Pre-built binaries

Download a release archive from the
[Releases page](https://github.com/PeterSR/claude-p/releases) and drop
the `claude-p` binary somewhere on your `PATH`. Linux, macOS, and
Windows builds are provided for both `amd64` and `arm64`.

### From source

```sh
go install github.com/PeterSR/claude-p/cmd/claude-p@latest
```

### Prerequisites

- `claude` (the official Claude Code CLI) installed and logged in.
  Run `claude` once interactively first and confirm you reach the
  welcome screen.

## CLI usage

```sh
# Same shape as `claude -p`:
claude-p "summarise CHANGELOG.md"

# Or via stdin:
echo "what does this script do?" | claude-p

# JSON envelope:
claude-p --output-format json "write a haiku about Go modules"

# Stream events as they happen:
claude-p --output-format stream-json "factor x^2 - 4"

# Forward arbitrary claude flags:
claude-p --model sonnet --append-system-prompt "Be terse." "..."
```

Run `claude-p --help` for the full list of forwarded flags. The
forwarded set tracks what interactive `claude` accepts; we currently
ship the flags listed by `claude --help` on Claude Code v2.1+.

### Output formats

| Format | What it writes |
|--------|----------------|
| `text` (default) | The final assistant text, nothing else. |
| `json` | A single JSON object on completion: `{"type":"result","subtype":"success","session_id":"…","duration_ms":…,"result":"…","is_error":…,"num_turns":null,"total_cost_usd":null,"usage":null}`. |
| `stream-json` | One JSON event per line as they arrive: a synthetic `system init`, claude's own `assistant` / `user` events from the persisted JSONL, then a final `result` event. |

Note: `total_cost_usd`, `num_turns`, and `usage` are emitted as `null`
because the interactive Claude Code TUI does not expose per-turn token
counts. The shape matches `claude -p` for tools that consume it; the
absence of accurate cost data is a property of the interactive backend.

### Daemon mode (persistent, multi-turn)

By default each `claude-p` call spawns a fresh in-process `claude`, runs
one prompt, and exits - no daemon, no extra binary. That pays the
TUI-startup cost every time and keeps no conversation state between
calls.

With `--pupptyeer-daemon`, claude-p instead drives `claude` inside a
[pupptyeer](https://github.com/PeterSR/pupptyeer) daemon. The `claude`
TUI stays alive between invocations, so a later call with the **same
`--session-id`** continues the same conversation - skipping startup
*and* keeping context:

```sh
# Boots a persistent claude keyed by this session id (in this cwd):
claude-p --pupptyeer-daemon --session-id 5b1d… "remember the number 7"

# Same id, same cwd → reattaches to the live session and continues:
claude-p --pupptyeer-daemon --session-id 5b1d… "what number did I ask you to remember?"
```

The session id you pass *is* the pupptyeer session id; the working
directory ties in because claude resumes a session in the directory it
was created in. If no live session holds the id but a transcript exists,
claude-p boots a fresh `claude --resume <id>` to reload the conversation.

To pre-warm a session without sending anything yet, use
`--pupptyeer-start-idle`. It boots a daemon session, waits until claude is
sitting at the input prompt, prints the session id, and detaches - leaving
the TUI idle and ready. It implies `--pupptyeer-daemon`, so the session
outlives the call. A later `--session-id` run reattaches and continues:

```sh
# Boot a warm, idle session and capture its id:
sid=$(claude-p --pupptyeer-start-idle)

# Later - reattach to the already-ready session and send the first prompt:
claude-p --pupptyeer-daemon --session-id "$sid" "now do the thing"
```

Requirements for daemon mode: a **running** pupptyeer daemon, **>= 0.9.0**
(0.6.0 added the caller-supplied session ids continuation relies on; 0.9.0
added the namespaces claude-p uses for isolation). claude-p connects to the
daemon but never starts or manages it: daemon lifecycle is a
supervisor/system-package concern (think systemd or launchd, e.g. `pupptyeer
daemon install`). If no daemon is reachable, claude-p fails loud with an
actionable error instead of spawning one. Override the socket with
`--pupptyeer-socket`; the default location is `$PUPPTYEER_SOCK` or the standard
per-user path. The sessions claude-p creates are tagged with the `claude-p`
namespace, so they stay isolated from any other apps sharing the same daemon
(`pupptyeer ctl -n claude-p list`).

To get both binaries via npm (install pupptyeer alongside claude-p, then start
its daemon once via your supervisor or `pupptyeer daemon install`):

```sh
npm i -g @petersr/claude-p @petersr/pupptyeer
```

### Accounts

With several Claude Code accounts on one machine, claude-p works with them
through [claude-code-multi-account](https://github.com/PeterSR/claude-code-multi-account-spec).
With one account nothing has to be set up.

```sh
claude-p --account work "hello"      # a name, a login or default
claude-p --resume <session-id> "and then?"
```

- Without `--account` the environment is passed on as it is, and the transcript
  is looked for where that claude writes, also with `CLAUDE_CONFIG_DIR` set.
- With `--account` claude is started on that account. An account that is unknown
  or cannot be used is an error, and nothing is started.
- A session stays in its account. `--resume` of a session that is only in
  another account is an error that names it.
- When the conversation may reach another organization by going on, whose admins
  could then read it, claude-p stops before anything starts and names the
  organizations. Claude Code itself can ask on screen whether to continue a
  session of another account; claude-p types nothing there and stops too. It ends a claude that it has just
  started for this, and leaves a session that was alive before as it is. In both
  cases: resume it once by hand with Claude Code, choose to copy it, and use the
  id of the copy from then on.
- Only a session id is checked before the start. `--continue`, `--from-pr` and
  `--resume` with a name or nothing go through as they are.
- A daemon session runs on the account it was started on. Reattaching needs no
  `--account`, and another one is an error.
- A session that is still alive is not asked about: the checks are made when
  claude is started.
- With `--account`, variables that replace the login (`ANTHROPIC_API_KEY`,
  `CLAUDE_CODE_OAUTH_TOKEN`, `ANTHROPIC_PROFILE` and the like) are taken out. A
  key or `apiKeyHelper` in that account's own settings is its login. An account
  whose settings set `CLAUDE_CONFIG_DIR` elsewhere is an error.

In Go it is `Options.Account` (also on `claudepty.ClaudeLaunch`, where an `Env`
of your own keeps what you put in it).

`claude-p mcp --account work --account default` says which accounts
`launch_claude` may ask for; the first is the default of the sessions that it
starts. Without it the tool takes no account.

### MCP servers and the first prompt

The TUI connects MCP servers in the background and accepts input before their
tools are registered, so a prompt typed at once into a freshly started claude can
be answered as if there were no tools ("no tools are available"); a resumed
session is affected too, because every start is fresh. The screen shows nothing
that says the tools are ready, so when `--mcp-config` is given claude-p waits a
fixed grace after the input prompt appears and before it sends: 2.5s by default,
`--mcp-settle 5s` to change it (a Go duration, so the unit is required),
`--mcp-settle 0s` or a negative value to turn it off. The wait is part of the
`--timeout` budget. A warm daemon session that is continued has already settled
and is not delayed.

The grace is a guess, not a signal. Measured on Claude Code 2.1.303, a server
connected about a second after the prompt appeared and its tools landed 0.3 to
0.8s after that, so 2.5s leaves some margin; a server that is slow to start
(fetched by `npx`, started in a container, on a loaded machine) can still miss
it, and then the answer is a longer `--mcp-settle`. The cost is that every fresh
run with `--mcp-config` is 2.5s slower even when its tools were ready sooner.
Only `--mcp-config` triggers the wait: servers claude loads from its own
settings, a project `.mcp.json` or a plugin race the same way and are not waited
for. (The `CLAUDE_CODE_MCP_*` switches in the Claude Code binary, among them
`CLAUDE_CODE_MCP_STARTUP_WAIT_MS`, only wait for the connection, not for the
tools, and did not remove the race when measured; claude-p strips every
`CLAUDE_CODE_*` variable anyway.)

### High-level driving MCP server (`claude-p mcp`)

`claude-p mcp` runs a Model Context Protocol server (over stdio) that lets an
outer Claude Code - or any MCP client - drive inner, interactive `claude`
sessions with **conversation-shaped** tools instead of raw keystrokes. It is a
level up from a low-level pty MCP (such as pupptyeer's `send_keys` /
`read_screen`): the `prompt` tool does the whole send-and-wait-for-the-answer
dance for you, lifting the reply straight from claude's persisted transcript
rather than scraping the screen.

Add it to Claude Code:

```sh
claude mcp add claude-p-drive -- claude-p mcp --backend daemon
```

(`--backend daemon` is the default and needs a running pupptyeer daemon; use
`--backend inproc` if you'd rather run without one. See the backend note below.)

Tools exposed:

| Tool             | What it does                                                            |
| ---------------- | ----------------------------------------------------------------------- |
| `launch_claude`  | Boot (or, in daemon mode, continue) a session; wait until it's ready    |
| `prompt`         | Send a message and get the model's **full answer back** as text         |
| `prompt_async`   | Send a message **without blocking**; collect the answer later           |
| `read_response`  | Read the result of a `prompt_async` turn (poll, or block up to a budget) |
| `read_transcript`| Review past turns / what an in-flight turn is doing (optionally tools)  |
| `read_screen`    | Peek at the TUI when a turn needs a keystroke, not a reply              |
| `send_keys`      | Answer an interactive prompt (menu choice, Esc, Ctrl-C)                 |
| `wait_for_ready` | Block until the session is back at its input prompt                     |
| `interrupt`      | Send Esc to cancel a running turn                                       |
| `list_sessions`  | List in-process sessions **and** every claude-p session in the daemon  |
| `stop_claude`    | Cleanly stop a session (Ctrl-C twice, then terminate)                  |

**Non-blocking turns.** A long turn doesn't have to block the tool call. Call
`prompt_async` to fire the message and return immediately; it hands back a
`since_offset` and a ready-to-arm `monitor.command` that blocks until the turn
completes, then exits 0:

```
prompt_async  ->  arm monitor.command out-of-band / go do other work
              ->  on wakeup: read_response(since_offset)  ->  {done, text}
```

`monitor.command` is a (hidden) `claude-p await-turn` invocation that waits on
claude's own end-of-turn marker in the transcript, not on pty idle, so it fires
the instant the turn actually finishes and works for both backends. `read_response`
reads that same marker, so you can equally just block on it (`timeout_ms>0`) or
poll it (`timeout_ms=0`) with no monitor at all; either way it is the
authoritative completion check.

**State model.** Daemon-backed sessions are addressed purely by id - the server
keeps no per-session state for them. So `list_sessions` reflects the daemon
itself (sessions left warm by a prior server, or created by another client, show
up automatically), driving a session a fresh server never launched just adopts it
by id, and a server restart loses nothing. In-process sessions are the stateful
exception: the `claude` TUI lives inside the server process, so it is tracked in
a small registry and ends when the server does (each `list_sessions` entry has a
`tracked` flag marking which is which).

`--backend daemon` (the default) is that stateless path and needs a running
[pupptyeer](https://github.com/PeterSR/pupptyeer) daemon;
`--backend inproc` needs nothing external but lives only for the server's
lifetime. Individual `launch_claude` calls can override the backend per session.
The server is built on the `claudep.Session` / `claudep.LaunchDaemon` APIs, so
anything it does you can also do directly from Go.

## Library usage

### Multi-turn session

`claudep.Session` is a live, multi-turn handle to one conversation: launch once,
then `Prompt` repeatedly and get each answer back as text (no screen-scraping).
It is the building block behind `claude-p mcp`.

```go
sess, err := claudep.Open(ctx, claudep.Options{Model: "sonnet"})
if err != nil {
    panic(err)
}
defer sess.Close()

answer, _ := sess.Prompt(ctx, "name three primes")
fmt.Println(answer)
followup, _ := sess.Prompt(ctx, "now their product") // same conversation
fmt.Println(followup)
```


### Quick query

```go
package main

import (
    "context"
    "fmt"
    "os"

    "github.com/PeterSR/claude-p/pkg/claudep"
)

func main() {
    res, err := claudep.Query(context.Background(), claudep.Options{
        Prompt:       "what is 6 * 7?",
        OutputFormat: claudep.FormatText,
        Stdout:       os.Stdout,
    })
    if err != nil {
        panic(err)
    }
    fmt.Fprintln(os.Stderr, "session:", res.SessionID, "took", res.DurationMs, "ms")
}
```

### Driving a pty session yourself

If you want to drive interactive `claude` for something other than the
`claude -p` use case - say, you want to send multiple prompts, observe
the TUI directly, or interleave keystrokes with tool calls - use
`pkg/claudepty` instead.

```go
import (
    "context"
    "fmt"
    "time"

    "github.com/PeterSR/claude-p/pkg/claudepty"
)

func main() {
    ctx := context.Background()
    sess, err := claudepty.LaunchClaude(ctx, claudepty.ClaudeLaunch{
        SessionID:      claudepty.NewSessionID(),
        PermissionMode: "acceptEdits",
    })
    if err != nil { panic(err) }
    defer sess.Close()

    if err := sess.WaitForReady(ctx, 20*time.Second); err != nil { panic(err) }
    _ = sess.SendPrompt("hello")
    _, _ = sess.SettleSnapshot(800*time.Millisecond, 30*time.Second)
    fmt.Println(sess.RenderGrid())
}
```

### MCP bridge: outer claude drives inner claude

`pkg/claudemcp` is a small framework for exposing arbitrary Go tools to
an interactive claude session over MCP. It is the substrate behind the
orchestrator pattern used by, e.g., [bloodhound](https://github.com/PeterSR/claude-code-bloodhound):
an outer interactive claude drives an inner interactive claude through
tools that read its rendered screen and send keystrokes.

The pattern:

1. Your process hosts an in-process `BridgeServer` on a unix socket,
   with whatever tools you want to expose registered against it.
2. You write an MCP config pointing at a small "relay" subcommand in
   your own binary - that subcommand calls `claudemcp/relay.Serve`.
3. You spawn interactive `claude` with `--mcp-config` pointing at the
   config you just wrote.
4. claude launches the relay; the relay dials your bridge socket; tool
   calls flow over the socket into your handlers.

```go
import (
    "encoding/json"

    "github.com/PeterSR/claude-p/pkg/claudemcp"
    "github.com/PeterSR/claude-p/pkg/claudemcp/relay"
    "github.com/PeterSR/claude-p/pkg/claudepty"
)

// In the host process:
bridge, _ := claudemcp.NewServer("")
defer bridge.Close()

// Built-in pty tools (read_pty + send_keys), bound to whichever
// ClaudeSession you want them to act on.
inner, _ := claudepty.LaunchClaude(ctx, claudepty.ClaudeLaunch{ /* ... */ })
bridge.AddTools(claudemcp.PtyTools(inner)...)

// Your own custom tools.
bridge.AddTool(claudemcp.NewTool(
    "my_tool",
    "Description shown to the LLM.",
    []claudemcp.Param{{Name: "arg", Type: "string", Required: true}},
    func(raw json.RawMessage) (any, error) { /* ... */ return nil, nil },
))

go bridge.Serve()

// In your binary's relay subcommand (Cobra/etc.):
//   relay.Serve(relay.Options{SocketPath: socketPath})
```

This pattern lets you keep tool implementations in your own process
(with access to your state, logs, etc.) while still letting an LLM call
them through claude's MCP support.

## Docker

`ghcr.io/petersr/claude-p:<version>` is a ready-to-run image (debian bookworm
slim, linux/amd64 and linux/arm64) that pins all three pieces together:

| Piece | Where it comes from | Pinned by |
| --- | --- | --- |
| claude-p | the binary built by the same release | the image tag |
| pupptyeer | copied from its own image, `ghcr.io/petersr/pupptyeer:<version>` (the binaries, its entrypoint helper and a static tini) | build args `PUPPTYEER_VERSION` (0.10.3) and `PUPPTYEER_DIGEST`, the image's index digest |
| Claude Code CLI | `downloads.claude.ai`: the version's `manifest.json` is checked against its GPG signature and Anthropic's pinned release key fingerprint, the binary against the manifest's sha256 | build arg `CLAUDE_CODE_VERSION` (2.1.303) |

Every check fails the build when it does not match.

The versions are also image labels (`dev.petersr.pupptyeer.version`,
`dev.petersr.claude-code.version`, `dev.petersr.claude-p.version`, plus the
standard `org.opencontainers.image.*`). Claude Code is installed from its
versioned download URL rather than by piping `install.sh`: the installer
always bootstraps the latest build and then installs into the user's home with
symlinks, which neither pins reliably nor survives `COPY --from`. Auto-update
is switched off (`DISABLE_AUTOUPDATER=1`).

Everything is a real file under `/opt/claude-p/bin` (`claude-p`, `pupptyeer`,
`claude`, `tini`, `entrypoint.sh`, plus pupptyeer's `pupptyeer-mcp` and
`pupptyeer-entrypoint`), and that directory leads `PATH`; `claude-p`,
`pupptyeer` and `claude` are also symlinked into `/usr/local/bin`. The
process runs as user `claude` (uid/gid 1000, `HOME=/home/claude`, which is
world-writable so any `--user` uid can use it). The
entrypoint (a small wrapper that sets `DISABLE_AUTOUPDATER` and a default
command, then runs pupptyeer's own helper) runs under tini, starts the pupptyeer
daemon in the background, or reuses one already answering
(socket `/tmp/pupptyeer/daemon.sock`, `PUPPTYEER_SOCK` is exported), waits for
the socket, then `exec`s your command (default `claude-p --help`). The daemon
and its ptys die with the container. The daemon banner goes to stderr, so
stdout stays the command's own.

```sh
docker run --rm \
  -v "$HOME/.claude:/home/claude/.claude" \
  -v "$PWD/container-claude.json:/home/claude/.claude.json" \
  ghcr.io/petersr/claude-p:0.6.0 \
  claude-p --pupptyeer-daemon "hello"
```

(`container-claude.json` is explained under "Credentials" below. Leave out
`-t`: it merges stderr into stdout. On an SELinux host such as Fedora, add
`:z` to each `-v`.)

### As a base image

```dockerfile
FROM ghcr.io/petersr/claude-p:0.6.0
# Add your own code; the entrypoint and PATH are inherited.
COPY . /app
```

### Credentials and `~/.claude`

claude reads its login from `~/.claude/.credentials.json`. That file exists on
a Linux host; a macOS host keeps the login in the Keychain instead, so its
`~/.claude` holds no credentials to mount. claude-p strips `ANTHROPIC_API_KEY`,
`ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_BASE_URL` and every `CLAUDE_CODE_*`
variable (so also `CLAUDE_CODE_OAUTH_TOKEN`) from the environment it starts
claude with, so the mounted file is the way in. Never bake credentials into an
image.

Mount the host directory: `-v $HOME/.claude:/home/claude/.claude`. The
credentials file is mode 0600, so the container user must have the host
user's uid: either `docker run --user "$(id -u):$(id -g)"` (no passwd entry
is needed, HOME stays `/home/claude`) or build with
`--build-arg CLAUDE_UID=$(id -u) --build-arg CLAUDE_GID=$(id -g)`.

The rest of claude's state, onboarding and which folders are trusted, lives in
`~/.claude.json`, which sits next to the directory, not inside it. On a fresh
profile claude shows, in order, a theme picker, a login screen (which valid
mounted credentials should skip; not checked here, no credentials were used),
and a "trust this folder" modal for the working
directory. claude-p answers the theme picker, and on the trust modal moves to
"Yes, I trust this folder" before confirming (in Claude Code 2.1.303 the modal
preselects "No, exit"); if it cannot get there it stops with an error rather
than confirm "No". In a folder inside a git repository 2.1.357 asks "Trust this
repository?" instead, and claude-p answers that with yes too, which trusts the
whole repository, not only the working directory. A form of the question that
also names your home folder is never answered: claude-p stops with an error. Still, give the container a `~/.claude.json` that has
finished onboarding, and if you like one that already trusts the directory
claude runs in (`/home/claude` unless you pass `--cwd` or change the working
directory):

```sh
echo '{"hasCompletedOnboarding": true,
       "projects": {"/home/claude": {"hasTrustDialogAccepted": true}}}' \
  > container-claude.json
```

and mount it as `/home/claude/.claude.json` (claude updates it in place, so
make it writable by the container user). A separate file is better than the
host's own `~/.claude.json`: the host's trust entries are for host paths, and
a host claude and a container claude writing one file at once can lose each
other's changes. Checked without credentials: with only
`{"hasCompletedOnboarding": true}` and an untrusted working directory,
claude-p accepts the trust modal and gets all the way to sending the prompt,
which reports "Not logged in". Setting `CLAUDE_CONFIG_DIR=/home/claude/.claude`
instead makes claude keep `.claude.json` inside the mounted directory, which
starts from a fresh state and so needs the same preparation.

### Using only the binaries on another base

Copy the directory and add what the image otherwise provides:

```dockerfile
FROM python:3.13-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --uid 1000 --create-home claude \
 && chmod 1777 /home/claude
COPY --from=ghcr.io/petersr/claude-p:0.6.0 /opt/claude-p/bin /opt/claude-p/bin
ENV PATH=/opt/claude-p/bin:$PATH DISABLE_AUTOUPDATER=1 HOME=/home/claude
USER claude
WORKDIR /home/claude
ENTRYPOINT ["/opt/claude-p/bin/tini", "-g", "--", "/opt/claude-p/bin/entrypoint.sh"]
```

You must supply: a non-root user whose uid owns the mounted `~/.claude`,
a HOME that user can write (set `HOME` explicitly: a `--user` uid with no
passwd entry otherwise gets `/`; the `chmod 1777` lets any uid write it),
`PATH` including that directory, the entrypoint (or
your own supervision of `pupptyeer daemon`), and CA certificates. `claude-p`,
`pupptyeer` and `tini` are static binaries; `claude` is dynamic and needs
glibc (it runs on Debian 12's 2.36; anything glibc-based and similarly recent
works, Alpine and other musl bases do not, although Anthropic publishes a
separate musl build of claude). The entrypoint is plain `sh` and resolves its
siblings by its own location. Tested with `python:3.13-slim`.

### Building and bumping versions

```sh
make docker        # builds claude-p:local (only that tag, so it never shadows the published image)
make docker DOCKER_CLAUDE_CODE_VERSION=2.1.303
make docker DOCKER_PUPPTYEER_VERSION=0.10.3   # the pupptyeer image tag
```

The defaults live as `ARG`s at the top of `docker/Dockerfile`; to bump one,
edit the default (and the table above), then release. A pupptyeer bump is its
tag plus the image's index digest (`PUPPTYEER_DIGEST`, from `docker buildx
imagetools inspect ghcr.io/petersr/pupptyeer:<version>`), so a re-pushed tag
cannot change what goes in; a Claude Code bump needs nothing else. Find the current
Claude Code version with
`curl -s https://downloads.claude.ai/claude-code-releases/latest`.

## FAQ

### Is this an API client / Anthropic SDK wrapper?

No. `claude-p` spawns the official `claude` CLI in interactive mode
and reads its persisted session JSONL. No HTTP calls are made directly
to Anthropic.

### Does it work with my Pro / Max / Team subscription?

Whatever interactive `claude` is logged into is what `claude-p` uses.
If `claude` works for you, `claude-p` does.

### Does it consume my Agent SDK credit?

No - that's the point. Tokens are billed against your interactive
subscription limits, the same way as normal Claude Code TUI usage.

### Why is `total_cost_usd` always null?

The interactive Claude Code TUI doesn't expose per-turn token counts in
its persisted JSONL the way `claude -p` does in its JSON envelope. We
emit `null` in those fields to keep the shape compatible without making
numbers up.

### Why is `stream-json` simpler than the Anthropic SDK protocol?

We emit Claude Code's own `assistant` / `user` / `result` envelope
events (the same shape `claude -p --output-format stream-json` uses for
its higher-level events), not the lower-level `message_start` /
`content_block_delta` chunks from the streaming API. The interactive
TUI doesn't persist token-level deltas; rebuilding them from the TUI
transcript would be lossy and slow. If you need true per-token
streaming, use the Anthropic API directly.

### Does it work on Windows?

It should - the pty layer uses [creack/pty](https://github.com/creack/pty),
which has ConPTY support on Windows. The persisted JSONL lookup uses
`%USERPROFILE%\.claude\projects`, or the directory of the account that claude
runs on (see [Accounts](#accounts)). Windows is built in CI and shipped as
a release archive, but the project is developed primarily on Linux; if
you hit Windows-specific issues, please file them.

### How is this different from the Python `claude-p`?

[Equality-Machine/claude-p](https://github.com/Equality-Machine/claude-p)
is a Python project with the same goal. This is an independent Go
implementation. There is no shared code; the two projects can be used
side by side or chosen based on your runtime preference. We also expose
a Go library (`pkg/claudepty`, `pkg/claudemcp`, `pkg/claudep`) for
programs that want to embed the behaviour rather than shell out.

### Can I use `--dangerously-skip-permissions`?

You can - the flag is forwarded - but you usually shouldn't. Combining
`--permission-mode acceptEdits` with an explicit `--allowedTools`
allow-list achieves the same auto-approval effect with much smaller
blast radius.

### What's the relationship to bloodhound?

[Bloodhound](https://github.com/PeterSR/claude-code-bloodhound) is the
project that pushed the need for this library. Its self-heal feature
needed to drive an outer interactive `claude` (so its tokens stayed on
the subscription) and have that outer claude drive an inner claude over
MCP. claude-p is the spinout of those primitives. Bloodhound imports
this library; this library has no bloodhound dependencies.

## License

[MIT](LICENSE). © Peter Severin Rasmussen.
