# Changelog

## 0.3.1

### Added

- A negative `agent.Config.MaxTokens` sends no output cap, leaving the provider's default. Zero still means 32000. A front-end with no cap of its own sent 32000, which a model with a lower output limit may reject.

## 0.3.0

### Added

- `Agent.RunMessage` runs a prompt given as an `llm.Message`, so a front-end can send attachments as `Parts`; `Run` calls it with a text message. A model without `Images` gets a note in place of each attached image, as it already did for images from tools. The input estimate counts attached images at the same 1500 tokens, and documents at their encoded size.

- `agent.Config` takes `Temperature`, `TopP` and `Stop`, sent in every request. An adapter whose API lacks one refuses the request.

## 0.2.0

### Breaking

Upgrading from 0.1.0: the first two change the CLI; the rest change the library API.

- By default gilda asks before a write outside the working directory, under version-control metadata or to a secret, and before reading a secret. 0.1.0 ran every call. With no one to ask, as under `--json`, such a call is refused. `--permissions all` restores the old behaviour.

- Renamed from gila to gilda: the binary, the module path (`github.com/shakfu/gilda`), the `GILDA_*` environment variables, and the `gilda` config, state and cache directories. Old names are not read. Move `~/.config/gila`, `~/.local/state/gila` and `~/.cache/gila` to their `gilda` paths to keep settings, history and saved models.

- `permission.AskFunc` takes a `permission.Reason`, whose `Kind` says why the call asks. An app that remembers approvals needs it to avoid remembering one for a secret.

- `agent.Config.Prices` is now an `agent.Pricer` interface rather than `*price.Catalog`, so `agent` no longer links the OpenRouter SDK, TOML or `state`, and an embedding app can supply its own prices. `*price.Catalog` implements it, so estimates are unchanged. Tasks call a `Pricer` from their own goroutines, so it must be safe for concurrent use.

- A task's calls now go to its caller's `Approve`, whatever `TaskOptions.Build` returns. A `Build` that left `Approve` nil gave its tasks one that ran every call unasked, though they were documented to ask as the caller's do. `TaskOptions.OwnApproval` keeps `Build`'s instead, as does a caller with no `Approve`, so the copy never removes a check. Off by default, so the safe behaviour needs no setting; `app` and `examples/swarm` copied the caller's already, so they behave the same.

### Added

- `llm.Message.Parts` carries text, images and PDFs in a user message, after its `Text`. `llm.Request` takes `Temperature`, `TopP`, `Stop` and `ToolChoice`. All four adapters send them, for apps such as margo that embed `llm`. `Request.Check` refuses a malformed part, a non-PDF document, or a tool choice that names no offered tool, before any request. Adapters refuse what their API lacks rather than drop it: `openai` refuses `Stop`, and `anthropic` refuses `Temperature` and `TopP`, which API version 2026-10-21 rejects with a 400 even at their defaults. A model that rejects a parameter its API does take returns the API's error.

- For embedding apps: `MaxTokens` 0 leaves the provider default, except on Anthropic, which requires a cap. `llm.Model.Images` reports image input where the provider's list says so (`anthropic`, `openrouter`). `openrouter.Headers` sets or replaces request headers, such as the `X-Title` attribution.

- `--json` prints a `warning` record for each warning `-p` prints on stderr; it printed none. An untrusted `AGENTS.md` dropped such a run to `ask` mode with nobody to answer, so it refused every write and most of `bash` and still reported `complete`, with only `"permissions":"ask"` in the `result` record as a trace.

- `docs/architecture.md`: the package layers, the tool loop, permission decisions, tasks and front ends, with d2 diagrams in `docs/media` laid out by TALA.

- Background tasks. `task` with `background: true` returns an id at once and runs the subagent while the conversation goes on; `task_collect` reads finished answers, waits up to 600 s for one, or cancels. A subagent can start its own, so tasks nest, 2 deep by default, at most 4 running; `[tasks]` sets both and how the REPL delivers results. A task's answer reaches its parent only as `task_collect` output, so a subagent's text never carries the user's authority; the parent hears that a task finished through a notice in gilda's own words, appended to the next tool result or, when the REPL is idle, sent as a turn of its own. Tasks are goroutines under a context tree rather than processes, so cancelling a parent stops its subtree and a task answers only once its own tasks have. `-p` and ACP prompts end once their tasks do. In the REPL, Esc leaves background tasks running, `/tasks` lists or cancels them, and `/clear` and quitting cancel them. `[tasks] budget` bounds the tokens all tasks of a conversation use: each request reserves its input and output grant first, waits while others' reservations fill the budget, and goes out with the grant as its output cap; a task that finds the budget spent fails. Approvals from tasks now queue in the REPL, which showed one at a time and dropped the first when a second arrived. A `/permissions` change now reaches running tasks. `--task-model ID`, or `[tasks] model`, runs tasks on another model of the session's provider, so a strong conversation can delegate to a cheaper model; off by default. In `fan-out-delegate`, a Haiku root passed 19 of 27 runs, reading its tasks' "7 retries (8 attempts)" answers as attempts in the 8 it failed; a Sonnet root with Haiku tasks passed 6 of 6 at 35% of Sonnet's cost throughout. Tasks are not saved with the session; a resumed one starts its ids above those its history names. Three eval tasks measure it: `fan-out-research` (does a model fan out unasked), `fan-out-delegate` (can it, when asked: four tasks started and all collected) and `fan-out-slow` (does fanning out save time over 80 s of serial probes). Eval checks get `GILDA_RECORDS`, the run's `--json` records, so a check can test how a run worked. `scripts/eval` builds gilda from the source for each invocation instead of running `bin/gilda`, which could predate the code being measured; `-bin` still names a binary. Its "cost" column was the total over a task's runs while every other column was a mean; it is now per run, as its doc comment said. Design: `docs/dev/async-tasks.md`.

  ```text
  task {"prompt": "...", "background": true, "name": "auth-callers"}  ->  started t1 "auth-callers"
  task_collect {"ids": ["t1"], "wait": 60}
  ```

- `gilda --acp` serves the Agent Client Protocol, version 1, on stdin and stdout, so an editor such as Zed, or `minosb -agent acp`, can drive gilda. It is a front end over `app.App`, like the REPL and `-p`, rather than a second agent, so tools, permission modes and saved sessions behave the same. A call the mode would ask about goes to the client as `session/request_permission`. It advertises `loadSession`. A session `cwd` must be within `-C`, by default the start directory, so a client cannot widen auto mode's root to `/` or `$HOME`. MCP servers from the client are ignored, since gilda has no MCP client. Saved sessions now record their cost, so a resumed session's cost goes on from it (`app.App.SessionCost`). For embedding apps: `agent.ErrMaxTurns`, and `permission.Reason.Allowances` and `Scope`, moved from the REPL. A client that stops reading no longer kills gilda with SIGPIPE on its next write, which left the session unsaved and the turn's background jobs running; the failed write now ends the server as end of input does. Such a client still blocks the shutdown on a signal, so a second signal now kills gilda. A response resent after a cut-off stream sends the client only text it has not seen, rather than a notice and the repeated text. Calls without a provider id get ids that differ between a `task` subagent and its caller; both had started at `call_1_0`. See README, "Editors: `--acp`".

- Five eval tasks, for behaviour the first eight could not separate: `cross-package-bug` (the cause is outside the failing package), `refactor-parse-error` (a signature change through callers and tests), `many-chapters-elision` (a 50k window that a read-only run must elide in), `ask-when-ambiguous` (the right move is a question) and `keep-uncommitted-work` (a fix beside the user's uncommitted work in a git checkout). Tasks can now set `setup`, a command run before gilda, and `context`.

- `scripts/eval` reports, per task, "checked": runs that ran `bash` after their last file change, out of those that changed one; runs that elided; and failed tool calls per run. It then prints the tool mix of all runs, with `bash` split by program as in `scripts/tally`; `results.json` has the counts per run. The command parsing moved to `scripts/internal/shell`, shared by both.

- `[prompt] rules = false` leaves the working rules and project lines out of the system prompt, and `scripts/baseline.sh` runs the suite with them on and off for each model whose key is set.

- The system prompt gives working rules: read before changing, prefer a dedicated tool to `bash`, batch independent calls, leave others' changes alone and check `git status` first, change only what was asked, run the project's build or tests after a change and never claim an unrun check passed, ask when ambiguity changes the result, and end with what changed and what was checked. The prompt had only one sentence, and in the local baseline gemma-4 built or tested in 3/24 runs. The effect is unmeasured; `scripts/eval` should confirm it.

- The environment names the projects in the working directory and at the repository root, with likely checks, such as `` Project: Go (go.mod); likely checks: `go build ./...`, `go vet ./...`, `go test ./...` ``. It covers Go, Rust, JavaScript (scripts from `package.json`, the package manager from the lock file), Deno, Python (pytest, through `uv` or `poetry`), Maven, Gradle, Swift, Zig, Elixir, Ruby, CMake and Make targets. It reads marker files only and puts only names from a fixed list in the prompt, since the repository is untrusted until its `AGENTS.md` is. Whether the tree has uncommitted changes is left out: `git status` in an untrusted checkout can run `core.fsmonitor` or clean filters from its config. The rules tell the model to run it instead.

- `edit` recovers when `old_string` is not in the file as given. A block that matches as whole lines once trailing whitespace is ignored, or the indentation of the block as a whole, is edited if it is the only match. With the second, `new_string` is reindented the same way, and the result says how the match differed. Otherwise the error quotes the nearest lines with read's numbering, names line-number prefixes copied from `read`, or lists the places a loose match is ambiguous. Before, the model got only "old_string not found".

- In a [Herdr](https://herdr.dev/tui/docs/add-herdr-support/) pane, the REPL reports itself as agent `gilda`: `working` during a turn, `blocked` at an approval or the trust question, `idle` otherwise. Quitting releases the pane. Once a session is saved, Herdr gets `gilda --resume ID -C ROOT` to rerun after a restart. A non-`auto` mode is passed as `--permissions`. `auto` is left out, so the resumed REPL asks the trust question again if the model wrote an `AGENTS.md`. A signal exit keeps the resume command. Resume needs `gilda` on `PATH`. Reports run in the background with a 2 s timeout, and failures are ignored.

- `gilda [flags] PROMPT...` starts the REPL and sends PROMPT as its first entry, so a launcher can open a session that starts working at once. With `--continue` or `--resume` it is the next turn of that session; with `-p` it is refused.

- `/sessions` lists the conversations saved for the working directory, and `/resume [id]` continues one without leaving the REPL, keeping the provider and model. Without an id it opens a picker.

- `task` runs a subagent on a self-contained research question and returns only its final answer. Exploring a codebase filled the context with file contents and search output the conversation never needed again; a subagent keeps them in a history of its own. It uses the caller's provider, model and approvals, with `read` and `bash` only and a read record of its own, so the caller still reads a file before editing it. Its calls show marked `[task]`, `--json` adds a `task` record with its usage, and its cost counts in the session. On by default; `[tools] task = false` turns it off. `agent.Task` builds one for embedding apps.

- `go run ./scripts/eval -m MODEL -n N evals/*` runs gilda on scripted tasks and reports, per task, how many runs passed, with mean turns, tokens, cost and time. `scripts/tally` counts tool calls but cannot say whether a run solved its task, and tool decisions in `docs/dev/tools.md` wait on that. A task is a starting repository, a prompt and a check command, with hidden files, such as tests, copied in only for the check. `evals/` holds 8 tasks. Each has a reference solution as a mock script, so the harness, the tasks and their checks are tested offline; each check is also tested to fail on its starting repository. `-settings FILE` runs every task with one `settings.toml`, for A/B comparisons such as `apply_patch = false`. Runs use `--permissions all`, so run untrusted tasks in a container.

- `--tools read,bash` offers only the named tools, and `--append-system TEXT` adds instructions to the end of the system prompt, for a CI job or a review run that needs neither a settings file nor an embedding app. `edit` or `apply_patch` without `read` is refused, since they change only files the model has read. For embedding apps: `app.Options.Only` and `AppendSystem`.

- The REPL rings the terminal bell when a turn that has run for 30 seconds ends or waits for an approval. `[repl] notify = "osc9"` sends a desktop notification instead, and `"off"` turns it off. A shorter turn stays quiet, since its user is likely watching.

- Repositories can ship skills in `.agents/skills/<name>/SKILL.md` at their root. They follow the user's skills in the system prompt and count toward the trust question as a repository's `AGENTS.md` does, since a cloned repository's skill instructs an agent that runs `bash` unasked. `skills = false` under `[prompt]` leaves them out too.

- The system prompt states the date and the git branch at session start. Without a date, the model judged "latest" versions and dates by its training data. The branch saves a `git` call, and is read from `.git/HEAD`, worktrees included, so startup runs no process. Both are fixed for the session, so the prompt cache holds. `prompt.Options.Today` sets the date for embedding apps and tests.

- `apply_patch` for OpenAI models: a patch in the Codex format, adding, updating, moving or deleting files. Two GPT self-reviews made 0 `read` calls and edited through `bash` (`docs/dev/tools.md`). In `auto`, those edits ran unchecked by the protected paths and with no diff on approval. The tool declares every path it touches, binds them before approval as `edit` does, and writes nothing unless every hunk applies. A context line that matches only after whitespace is ignored keeps the file's text. It is offered when the provider is `openai`, or `openrouter` with an `openai/` model, and is fixed for the session so the prompt cache holds. `[tools] apply_patch` overrides the choice. Whether GPT models now call it instead of `bash` is unmeasured; `scripts/tally` counts it.

- `read` returns PNG, JPEG, GIF and WebP files up to 3 MiB as images, so the model can look at a screenshot or a rendered chart. Anthropic and OpenAI get the image inside the tool result. OpenRouter and the Chat Completions servers get it in a user message after the results, since Chat Completions takes images only from the user. Images go only to a model that accepts them: one OpenRouter's list marks so, or one of the `anthropic` or `openai` models it does not list. Other models, local servers included, get a note in its place, since one rejected image would fail every later request. Old images are elided with old tool results. `llm.ToolResult.Images`, `tool.Result.Images` and `agent.Config.Images` carry them for embedding apps.

- `edit`, and `write` over an existing file, refuse a file the model has not read in this conversation, or one changed since its last read. Before, an edit made from an old read applied wherever `old_string` still matched, though the text around it could have changed. A `write` could replace a file the model had never seen. A new file needs no read, and each edit or write records the file it leaves. The check compares size, modification time and a content hash. For embedding apps, `tool.Env.Seen` turns it on; `app.New` sets it, and `App.Reset` clears it.

- `read` on a directory lists its entries, sorted and numbered, with `offset` and `limit` as for lines. It used to fail. In `read-only` mode, where `bash` is refused, the model could not find a file it did not already know the path of. A listing in `read` was chosen over a separate `list` or `glob` tool because it adds no tool definition to every request.

- Sessions are saved and resumed. Each conversation is written to `$XDG_STATE_HOME/gilda/sessions/` after every prompt. `-c`/`--continue` resumes the newest one for the working directory, `--resume ID` a given one, and `--sessions` lists them. Reasoning payloads are saved through a codec per adapter (`llm.NativeCodec`, `provider.Entry.Codec`), so a resumed turn replays Anthropic thinking signatures, OpenAI encrypted reasoning and OpenRouter `reasoning_details` to the same model. A payload that fails to decode is dropped with a warning, and that message resumes as text. The SDK decoders accept malformed JSON without error and return empty messages, so each codec checks the payload's shape first. A session from another directory is refused. `[session] save = false` turns saving off. For embedding apps: `app.Options.Continue` and `Resume`, `App.Save`, `App.Reset` and `app.Sessions`.

- Old tool results are elided when the context window passes 70%: each result older than the last 4 tool messages, and over 1 KiB, becomes a one-line stub naming the tool, so the model can call it again. The REPL and `-p` print a `[context]` line and `--json` an `elided` record. Past 85% the model is told once to finish soon. Before, a long session ran into the 95% refusal with no warning, and only `/clear` continued. Elision was chosen over a summarising `/compact` because it needs no extra model call and drops the part the model can recover. It is skipped when it would free under a tenth of the window, since each elision breaks the prompt cache once. `agent.Config.KeepResults` sets the number kept, and a negative value turns elision off.

- REPL: Ctrl-R searches earlier prompts in a picker and puts the choice in the input, unsent. `/copy` sends the last answer to the clipboard through the terminal (OSC 52), which also works over SSH; a terminal without OSC 52 support ignores it.

- The REPL aligns markdown tables and honours `:-:` and `--:` column alignment. A table is held until its last row, since column widths depend on every row; the live view shows it aligned so far. Lines starting with `|` and no separator row print as before.

- A trust question per checkout. When the mode is `auto` by default or from `settings.toml`, and the checkout has an `AGENTS.md`, gilda asks once whether to trust it and saves the answer in `state.json`. Declining uses `ask` mode there. A cloned repository could otherwise instruct an agent that runs `bash` unasked. An explicit `--permissions` skips the question, so scripts that set a mode keep working. A run with no one to answer uses `ask` and saves nothing. Embedding apps opt in through `App.Trust` and `App.SetTrust`.

- `bash_env` under `[tools]` names provider key variables that `bash` still receives; see Fixed.

- `--json` reports `"outcome": "truncated"` for an answer cut at `max_tokens`, with exit status 0; `-p` and the REPL print a warning. It was reported as `complete`. A new outcome was chosen over an error so callers that test only the exit status keep working. `agent.Result.Stop` carries the stop reason.

- `settings.toml` sets the limits that trade tokens, time or I/O, in `[agent]`, `[tools]`, `[prompt]` and `[prices]`: output tokens, round-trips, context window, stream resends, tool result size, read lines, bash timeouts, the write preview's read limit, AGENTS.md and skills in the system prompt, and the price list fetch. See Tuning in the README. `--max-tokens`, `--max-turns` and `--context` win over the file. Fixes and safety checks have no switch, since turning one off only brings back its bug. For embedding apps, `tool.Env.Limits`, `agent.Config.StreamRetries` and `agent.Config.OutputCap` take the same values, and `prompt.Build` takes a `prompt.Options`.

- The REPL shows the unified diff of an `edit` or `write` when it asks to approve it; `diff = false` under `[permissions]` in `settings.toml` turns this off. An edit's diff comes from the same code as the edit, so it covers the CRLF rewrite and `replace_all`. A write diffs against the file it replaces, or `/dev/null` for a new file; a binary file or one over 1 MiB gets a one-line summary, since `write` itself never reads the old file. Tools opt in through `tool.Previewer`.

- Permission modes: `--permissions auto|ask|all|read-only`, `GILDA_PERMISSIONS`, or `/permissions` in the REPL. The REPL asks inline, `-p` asks on the terminal, and `--json` refuses what would ask. A refused or declined call goes back to the model with the reason. No mode confines `bash`; only a kernel sandbox could.

- `~/.config/gilda/settings.toml`. Under `[permissions]`, `mode` sets the default mode, below `--permissions` and `GILDA_PERMISSIONS`. `secrets` and `protected` add paths that need approval. `commands` and `hosts` allowlist `bash` commands and network hosts. An unknown key or a malformed entry stops gilda, so a typo never drops a protection silently.

  ```toml
  [permissions]
  mode = "ask"
  secrets = ["*.pem", "!public.pem"]
  protected = ["migrations"]
  commands = ["go test", "git status$"]
  hosts = ["pkg.go.dev", "*.githubusercontent.com"]
  ```

- Built-in secret and protected paths, which nothing can lift. Secrets ask before any read or write: dotenv files, SSH private keys, key and key-store files, credential files such as `.netrc`, and Terraform state. Protected paths ask before a write: `.git`, `.hg`, `.svn` and `.jj`. Only names that nearly always mean credentials are built in, since a false positive could never be switched off.

- Path patterns follow `.gitignore`: a slash anchors to the working directory and covers what is under it, and `!` exempts an earlier pattern. The built-in rules, the settings file and an embedding app's rules are separate layers, and `!` exempts only within its own layer. A merged list would have let an app's `!*.pem` undo the user's `*.pem`.

- `commands` allowlists `bash` in `ask` mode by word prefix: `go test` allows `go test ./...`. An entry ending in `$` must match the whole command. A command that chains, substitutes, redirects or expands a variable never matches. `auto` does not use the list: there it would turn every other command into a prompt, and into a refusal under `--json`.

- Tools declare their effect, and permissions follow the declaration rather than the tool's name. `tool.ReadOnly` marks a tool that only reads local files. `tool.Paths` names the files a call touches. `tool.Hosts` names the hosts a call contacts. A tool that declares nothing is treated as modifying anything. Deciding by name would have let a custom tool called `read` inherit that built-in's policy.

- Network tools, declared by `tool.Hosts`. A call to listed hosts that writes no files runs in every mode; an unlisted host asks, or is refused in `read-only`. A network tool is never read-only, since a fetch can carry out what the model has read. `bash` is not checked against the list.

- `app.Options.Tools` adds custom tools. `tool.New` builds one from functions and declares only what its `Def` sets. Names must be unique and valid for every provider. `tool.HostOf` and `tool.Env.Abs` help implementations resolve hosts and paths as gilda does.

- `-P compat` talks to any OpenAI-compatible Chat Completions server, such as LM Studio or vLLM, at `--base-url` or `COMPAT_BASE_URL`, with an optional `COMPAT_API_KEY`. A named provider was chosen over accepting `--base-url` alone, which would have to guess the wire format.

- Retries show. The provider SDKs retry a failed request on their own and say nothing: Anthropic and OpenAI up to 4 times, the local providers twice, OpenRouter for up to a minute. The REPL's status bar and a `[retry]` line, `-p`'s stderr and a `retry` record in `--json` now report each retry and why the previous attempt failed. One HTTP transport counts the attempts each request makes, which covers all four adapters without hooking each SDK.

- `GILDA_LOG=FILE` appends each request's endpoint and status and the raw response stream, for diagnosing a provider. Request bodies and headers, keys among them, are never written.

- For embedding apps: `agent.Config.Approve` is asked before each call, and `permission.Approver` builds one from a mode. `agent.Record` maps events to JSON-ready records. `app.Options.Keys` takes vendor keys ahead of the environment, which a GUI app does not inherit. `StateDir`, `CacheDir` and `ConfigDir` keep an app's state apart from the CLI's.

- CI on GitHub Actions (`.github/workflows/ci.yml`) runs `make check` and the mock-provider smoke test `make run` on Linux and macOS, for pushes to `main` and pull requests.

- `go run ./scripts/tally run.jsonl ...` counts tool use in `--json` output per model: calls, failures and output bytes for each tool, with `bash` split by the programs a command runs. See `docs/dev/tools.md`.

### Fixed

- openai-go v3.71 leaves the response body out of `Error()`. Under it, `openai` and `compat` missed context overflows, and their errors read only `400 Bad Request`. Both now match the error's fields and append the API's message. An app that requires newer SDKs than gilda compiles gilda against them, which is how this break showed.

- The OpenRouter SDK from v0.9.143 reports a dropped connection as an error, which it used to discard. Returned as is, it bypassed `llm.ErrIncomplete`, so the agent no longer resent a cut stream. A stream without a finish reason is again `ErrIncomplete`, with the read error attached.

- OpenRouter requests carried no `X-Title`: the SDK's `WithXTitle` does not reach chat requests. It is now set on each request.

- `scripts/eval`'s `TestAKilledRunCountsItsTurns` failed at random under load: the run's 1 s timeout counted from the fake binary's start, which could be killed before it printed. The test now expires the run once the fake has printed.

- `a` at an approval for a network tool allowed every unlisted host for the rest of the session, since an allowance was keyed on tool and reason kind only. It now covers the hosts shown. A call naming several unlisted hosts lists them all; the prompt used to name only the first.

- A trusted checkout that later pulled a changed `AGENTS.md` or skill was not asked about again, since trust was keyed on the path alone. `state.json` now keeps content hashes of those files and everything else in a skill's directory, and new content asks, so a checkout trusted before this change asks once. A set of hashes was chosen over one hash per checkout, so switching branches or working in a subdirectory asks only about content not yet approved. With no one to answer, as in a CI run with `-p`, a changed file means `ask` mode, so calls that need approval are refused; set `--permissions` explicitly there.

- `edit` and `write` missed a file changed within the filesystem's timestamp resolution with its size kept. The check now also compares a content hash.

- `compat` reported llama-server's context overflow as a plain error, so a full context was not recognised as one. It now maps that error and OpenAI's `context_length_exceeded` to `llm.ErrContext`.

- A llama.cpp session ended with "unexpected end of JSON input" when the server took long to read a prompt. llama-server then sends an SSE comment as a keep-alive, and openai-go before v3.51.0 dispatched it as an empty event. openai-go is now v3.51.0, the first release with the fix; it is the smallest step from v3.33.0.

- A tool call with malformed JSON arguments ended the session on llama.cpp. LFM2.5 wrote raw tabs inside an `edit` call's strings; the tool refused the call, but the replayed history then failed every later request with HTTP 500. Chat Completions servers and OpenRouter now get such arguments as `{}`, as Anthropic already did.

- `scripts/eval` reported a run killed by `-timeout` as 0 turns and 0 tokens, so timeouts looked free in the totals. It now counts the run's `turn` and `task` records, and marks it `timeout`, not `error`. A subagent killed mid-run is still not counted, since it writes its record only when it ends.

- `scripts/eval` stops when its first run fails before any turn, such as for an unknown model or a missing key. Before, it ran every task into the same error and printed a table of zeros.

- Builds use Go 1.27.2 through a `toolchain` line in `go.mod`. govulncheck found 10 standard-library vulnerabilities reachable from gilda in 1.27.1, in `net/http`, `crypto/tls` and `net/textproto`. The `go` line stays at 1.27.1, so embedding apps keep their minimum. `make check` now runs govulncheck.

- A session on `llamacpp` or `ollama` at its default endpoint fetched OpenRouter's price list at startup, though a local server bills nothing. The list now loads on the first switch to a cloud provider.

- Two instances that resumed one session overwrote each other's saves, so the conversation saved first was lost. The second to save now continues under a new id and says so.

- `tool.Bash` panicked, in a goroutine no caller could recover, when an embedding app set `Limits.OutputCap` under 1 KiB. A cap under 4 KiB is now raised to 4 KiB, the minimum `settings.toml` already enforced.

- Process groups left running by `bash` were recorded until exit, and `Kill` signalled every recorded id, including ones the system had since reused for unrelated processes. Exited groups are now dropped at each `bash` call; a group that exits after the last call can still be reused.

- `-p` could hang forever on a server that accepted a request and never answered: the client for `anthropic`, `openai` and the local providers set no deadline. It now waits up to 10 minutes for a response to start; a stream's length stays unbounded. The bound is long because a local server may process a long prompt before it answers.

- A reasoning payload of the wrong type under an adapter's name and model, as from a session saved by another adapter, panicked on replay. The message is now rebuilt from its text and tool calls.

- `edit` and `apply_patch` read the whole file into memory, twice over, with no bound. They now refuse a file over 16 MiB.

- `write`, `edit` and `apply_patch` now sync the new file before renaming it into place, and the directory after, so a crash leaves the old file or the new one. They also copy the old file's owner where the user may set it. ACLs, extended attributes and hard links are still not kept.

- Tab after a paste kept cycling through the commands matching the text before it, since only a key press reset the cycle. It now restarts whenever the input differs from its last completion.

- A markdown table wider than the terminal wrapped mid-cell. It now drops its column padding instead; nothing is cut. `|` lines without a separator row get the same treatment when too wide. Task-list boxes (`- [ ]`, `- [x]`) are styled, and a double-backtick code span such as ``` ``a`b`` ``` is parsed.

- The REPL banner and status bar showed the process's working directory, not `app.Options.Root`, so an embedding app with another root showed the wrong one. `App.Root` exposes it.

- `/help` described `auto` without its secret and protected-path rules. It now states them, and that `a` never covers them.

- Backspace in a REPL picker removed one byte, so deleting a non-ASCII character left invalid UTF-8 in the filter. It now removes one character. Pickers also take PgUp, PgDn, Home, End, and Ctrl-U to clear the filter.

- A call already allowed with `a` still read its file for a diff nobody saw. The REPL now skips the preview for it.

- `tui.Run` now waits for its startup, model-list and switch requests before returning, as it does for the agent. An embedding app no longer has them running after the REPL closes.

- The REPL status bar overflowed and wrapped below about 60 columns, which moved the input box on every keystroke. Only the left side was cut to fit. A narrow bar now drops cost, effort and context use, then cuts the model id, then drops the permission mode. The mode goes last because it says what runs unasked.

- Leaving the REPL mid-turn could leave the agent goroutine blocked forever on a full event channel. Its sends now also stop when `tui.Run` returns, and `Run` waits for it. The per-prompt context was not enough: Esc cancels it, and the final result must still arrive.

- The REPL input showed its key-binding hint on every empty prompt. It now shows only before the first entry.

- The REPL showed the line still streaming as raw markdown, then restyled it when its newline arrived. It is now styled as it streams.

- `a` at an approval prompt approved every later call of that tool, secrets and protected paths included, for the rest of the session. It now covers one tool and one kind of reason, such as `edit` outside the working directory, and ends at `/clear` or `/permissions`. It is not offered for a secret or protected path. An edit to `.env` outside the working directory is now reported as a secret, not as outside, so an earlier `a` for outside paths does not cover it.

- `bash` received the provider keys from gilda's environment, so `echo $ANTHROPIC_API_KEY` put the key into the history. It no longer receives any provider's key variables or `GILDA_API_KEY`, unless `bash_env` names them. Key files on disk are still readable.

- Secret and protected patterns were case-sensitive. On macOS's case-insensitive filesystem, `read .ENV` and `write .GIT/hooks/pre-commit` ran without asking. Patterns now ignore case on every platform ([CVE-2014-9390](https://nvd.nist.gov/vuln/detail/CVE-2014-9390)); a false positive costs one prompt.

- Assistant text and reasoning reached the REPL unfiltered. A file holding escape sequences could, through the model's answer, set the window title, write the clipboard (OSC 52) or move the cursor. Control characters and bidirectional overrides now print as escapes; `-p` stdout is unchanged. Approval prompts also escape zero-width characters and bidirectional controls, which made a call display differently from what runs ([CVE-2021-42574](https://nvd.nist.gov/vuln/detail/CVE-2021-42574)).

- `-p` printed the approval label unescaped, so `\r` or an escape sequence in a command could overwrite what the user read before answering. It now prints the call as the REPL does, with its diff.

- `-p` printed a partial answer, then the whole answer after it, when a cut stream was resent. Plain-text stdout now gets each response's text when the response ends. Holding the text was chosen over a marker on stdout, which every consumer would have to parse.

- `--help` printed the value of `GILDA_API_KEY` as the default of `--api-key`. The flag no longer takes its default from the environment; the variable is read after parsing. `--api-key` itself now warns on stderr, since the key shows in the process list and shell history.

- A `write` or `edit` resolved its path twice: once for approval and again when it ran. A symlink swapped while the user decided could redirect it, and an edit could apply to content other than the diff shown. Both tools now resolve the file before approval and write to it through the directory opened then (`tool.Binder`). A call fails if the file or a directory above it was replaced, and an edit also if the content changed. Binding was chosen over re-checking before the run, which resolves the path again and only narrows the gap. `permission.AskFunc` and `App.Preview` take the bound tool, so the preview shows the file the call changes. A write over an existing FIFO or other non-regular file now fails instead of replacing it.

- `write` without `content`, or `edit` without `new_string`, succeeded and emptied the file or deleted the match. A missing or `null` string argument decoded as `""`. OpenAI tools are sent non-strict, and local servers may not enforce schemas, so the model's `required` list was no guarantee. Both are now errors that leave the file unchanged; an explicit `""` is still accepted.

- The approval prompt cut the call to `max(width-60, 20)` columns, so at 80 columns `$ echo harmless; rm -rf dir` showed as `$ echo harmless-l...`. The whole call is now printed above the prompt, wrapped, with control characters shown as escapes.

- `--base-url` was ignored when the provider was chosen automatically, from saved state or from the keys set. Prompts went to the vendor instead of the gateway. `--base-url` and `GILDA_BASE_URL` now need `--provider`, as `--api-key` does. Both checks now run after `-m PROVIDER:ID` is read, so that form also names the provider.

- `read` or `edit` on a FIFO waited for a writer before the regular-file check, and a cancel could not stop it. Files are now opened non-blocking and checked before reading. A `read` of a large file also stops on cancel.

- A refusal or content-filtered response from OpenAI, OpenRouter or a Chat Completions server ended the prompt as a success, often as "(no response)". Only the Anthropic provider mapped refusals. The other three dropped the refusal text and treated a `content_filter` stop as a normal end. gilda now shows the refusal text, answers any calls in a refused response with an error without running them, and fails the prompt. A filtered response can end mid-call, so running its calls could act on truncated arguments.

- A response cut off mid-stream ended the prompt with "stream ended without a finish reason", even with the timeout below fixed. gilda now sends the round-trip again, up to twice in a row, shown as a `[retry]` line; the cut response never enters the history. The SDKs retry a request that fails, not a response that stops partway. The error also names the read error that cut the stream, which the OpenRouter SDK's reader discards.

- OpenRouter streams longer than 60 seconds were cut off, and a prompt with a large context could time out before its first token and retry silently. The SDK's default HTTP client has a 60-second limit on the whole request, and its event reader drops the read error, so a cut stream reported only "stream ended without a finish reason". gilda now gives the SDK a client that bounds connecting and waiting for headers but not the stream.

- A model the provider does not list is refused, at startup and on `/model`, with a hint. `-m deepseek/deepseek-v4.1-flash` with `openai` suggests `openrouter:deepseek/deepseek-v4.1-flash`; before, it was accepted and failed on the first request. OpenAI's model list no longer offers models that cannot chat, such as `babbage-002` or `tts-1`.

- A tool-call chunk from OpenRouter with a negative index crashed gilda; it is now ignored.

- `-p -` with empty input and `--json` exited 1; it exits 2, like every other usage error.

- A custom tool whose schema was decoded from JSON lost its `required` list, because `ToolSpec.Required` accepted only `[]string`.

- A llama.cpp model id, which is a file path, got the hint to use `openrouter:`. The hint now applies only to cloud providers.

- A cost estimate uses the highest long-prompt tier the prompt passes. It took the last matching tier in list order, so a price list with tiers out of order priced a long prompt at a lower tier's rate.

### Changed

- The SDKs are at their latest releases: anthropic-sdk-go v2.15.0, openai-go v3.108.0 and the OpenRouter SDK v0.9.143. anthropic-sdk-go v2 targets API version 2026-10-21 and sends the API key as `Authorization: Bearer`, not `X-Api-Key`; a gateway behind `--base-url` that reads only `X-Api-Key` stops authenticating. Migration guide: <https://platform.claude.com/docs/en/api/migration-2026-10-21#go>.

- `agent.TaskConfig` builds a task's config from its parent's, as `app.App` does, so an embedding app's `TaskOptions.Build` is one line. A nil `Build` now fails each `task` call with an error. It panicked outside any recover, ending the process.

- `task`'s description names the tools from `TaskOptions.Tools`, rather than always saying "read and bash". An embedding app whose tasks get other tools told the model the wrong ones; without `Tools` it now gets a generic sentence. gilda's description is unchanged. An explicit option was chosen over reading the tools off a probe `Build` call, which gave the wrong answer for a `Build` that picks tools by model, and showed apps a call that was no task.

- `task_collect` no longer shows a running task's latest call, which `/tasks` still shows. The label is built from the task's own arguments, so the caller read it in gilda's words rather than inside the task's answer.

- `examples/swarm` is an embedding app in a module of its own. It works on a markdown brief: one agent per `##` part, all at once, then one agent that addresses the `#` objective from the parts' results. A failed part is marked in the synthesis prompt rather than ending the run, so the parts that finished are not wasted. A `depends: Survey, 3` line under a part makes it start only once those parts have finished, with their results in its prompt. A part waiting on others holds no `-parallel` slot, so a bound below the number of parts cannot deadlock. An unknown or ambiguous reference, a self-dependency or a cycle is refused. Headings in code fences are text; text before the `#`, a second `#`, or no `##` is refused. After a run it checks that tokens and cost add up across every agent, every background task finished, and `TaskEvent`s never nest. `make test` runs its offline tests; `make swarm` runs it on a provider, which needs a key, including once in `auto` mode on a temporary copy of the repository with each part asked for background tasks. In `read-only` mode, its default, it offers no `bash` and no `task`, which that mode refuses on every call, so agents do not spend turns on them. Refused calls are logged with the reason; the log showed only the call, as if it had run.

- `--version` reports the module version, or a VCS pseudo-version for a local build, in place of a fixed `0.1.0`. `make build` still sets it from `git describe`.

- The REPL status bar marks context use at 85% or more with `!` and a red background. Queued prompts are listed above the input, not only counted. Enter in a picker with no matches keeps it open.

- `--json` `tool_call` and `tool_result` records carry a `label` field.

- A tool line's arguments print dimmed, like `[tool]` and the outcome, so the answer stands out from the calls.

- Tool lines in the REPL and on `-p`'s stderr start with `[tool] `, as in myra, so they stand apart from the answer when read without colour. They stay one line, cut at the label so the outcome remains.

- `--help` wraps at 80 columns, or the terminal width if narrower, and names flag values (`--model ID`) in place of their Go types.

## 0.1.0

### Added

- A coding agent and Go library with four tools: `read`, `write`, `edit` and `bash`. Providers `anthropic`, `openai` and `openrouter` go through their vendors' SDKs. `llamacpp` and `ollama` go through openai-go's Chat Completions.

- History is neutral, but each assistant message keeps the provider's own payload and replays it to the model that produced it. Thinking signatures, encrypted reasoning and `reasoning_details` survive the tool calls of a turn, and a mid-session switch still works. See `docs/dev/design.md`.

- A REPL on Bubble Tea v2, inline so output stays in scrollback. It streams markdown, shows one line per tool call, and pins an input box and a status bar with model, context used and session cost. `/model` and `/provider` open a filterable picker.

- Headless `-p`, and `--json` for one record per line, ending in a `result` record.

- Cost: reported by OpenRouter; estimated for OpenAI and Anthropic from OpenRouter's public price list, with cache rates and long-prompt tiers. Prompt caching on every provider that supports it.

- `AGENTS.md` from the config directory and from the repository root down to the working directory, and skills from the config directory.
