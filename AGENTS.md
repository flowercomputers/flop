# flop for scripts and agents

flop deploys and runs bogs on Flower Computer. Everything a person does with it, a script or an agent can do too, without a terminal: this is how.

## Signing in

- **Automation:** an organization token, made in the panel, which calls it an API key (API keys → Create API key). Give it the bog scopes the job needs:

  | scope | for |
  |---|---|
  | `bog:read` | every command that only reads, and what the others look up first |
  | `bog:create` | `deploy` (its build, and a new bog), `build`, `keys create`, `curl`, `rebox`, `resize`, `restore` |
  | `bog:update` | `deploy` of a bog already deployed (a rollout), `rollout`, `restart`, `env set`, `env secret`, `access`, `grow` |
  | `bog:delete` | `undeploy`, `keys revoke`, `env unset`, `destroy`; `curl` revokes its key with it |

  ```
  export FLOP_TOKEN=<the token> FLOP_ORGANIZATION_ID=<the organization's id>
  export FLOP_API_BASE_URL=https://api.dev.bog.run   # leave unset for production
  ```

  `flop organization list`, run by a person who is logged in, shows the id. An organization token reaches bog commands and `flop sizes` only; it lasts 90 days.
- **A person, through an agent:** `flop auth login --no-browser --json` prints, on stderr, one JSON line `{"event":"verify","url":...,"user_code":...,"expires_at":...}`. Show the URL and code to the person; flop waits until they approve (they have 10 minutes), then prints the login on stdout. A login lasts 30 days. Someone in several organizations chooses the one commands act in with `flop organization use <id or name>` (`flop organization list` shows them).
- `flop auth whoami --json` says who flop acts as.

## Output

Add `--json` to any command (or set `FLOP_OUTPUT=json`):

- **stdout** carries exactly one JSON document, the command's result, and nothing else. `flop bog logs --follow --json` streams one JSON object per line instead.
- **stderr** carries everything for a person: progress, build output, waiting. Ignore it, or show it.
- People see the same result rendered as text; the two never disagree.
- Colour is for a person at a terminal: a stream that is not a terminal (a pipe, a file, a script's log) never gets an escape code, nor does anything with `--json`. `NO_COLOR` (set to anything) or `TERM=dumb` turns it off at a terminal too.
- When a newer flop is out, stderr ends with one JSON line `{"event":"update","version":"0.1.0","latest":"1.0.0","breaking":true}`. `breaking` (a new major version) means this flop may no longer work: tell your person, who can run `flop update`. `FLOP_NO_UPDATE_CHECK=1` turns it off.

Result shapes follow Flower's API (a deployment, a bog, a key, ...). `flop bog deploy --json` returns:

```json
{"bog":"search-server","created":false,"build":{"id":"...","package":"search-server","version":"58294f5","image":"...:58294f5-1793200805-9f3a","port":7877},
 "waited":true,"deployment":{"id":"...","generation":4,...},"url":"https://search-server-whlyn.bog.run"}
```

## Failures

A failed command exits non-zero and, with `--json`, prints on stderr:

```json
{"error":{"code":"not_found","message":"bog nope: no such bog (404)","hint":"see what there is: `flop bog list`, ...","status":404}}
```

Branch on `code` (or the exit status); `hint` is the next step, often a command to run.

| exit | code | meaning |
|---|---|---|
| 0 | | it worked |
| 1 | `failed` | anything else |
| 2 | `usage`, `invalid` | wrong arguments or flags, or Flower refused the input |
| 3 | `not_logged_in`, `unauthorized`, `forbidden` | no token, a refused or expired token, a missing scope (the hint names it), or an account Flower Computer suspended (the message says so) |
| 4 | `not_found` | no such bog, deployment, key or build |
| 5 | `conflict` | e.g. still deployed, already moving, past one of the organization's limits |
| 6 | `timeout` | a wait gave up; the bog may still get there |
| 7 | `bog_failed`, `build_failed` | the build failed (its output is on stderr), or the bog could not start or never passed `/healthz` |
| 8 | `unavailable` | Flower's API could not be reached, or failed; try again. Also Flower holding a caller back (too many requests from one address, or too many builds or keys made in an hour): the message says how long to wait |
| 9 | `payment_required` | the organization cannot pay, or the size asked for needs a card on file; add credits or a card in the panel |
| 130 | `interrupted` | ctrl-c (SIGINT) while flop waited. What it waited for carries on at Flower: a deploy, a move, a grow; the message says which and the hint is the command to follow it with. A build is the exception: Flower cancels a build flop leaves, and nothing is deployed |

## Never waiting for a keyboard

Without a terminal (or with `--no-input`, or `FLOP_NO_INPUT=1`) flop asks nothing:

- `flop bog destroy --bog <bog> --confirm <bog>`: destroying data needs the name again; without `--confirm` it refuses (exit 2).
- `flop bog env secret KEY` reads the secret's value from stdin (never from the command line, where shells keep it).
- `flop bog logs` prints the recent lines and ends whenever its output is not a terminal, and always with `--json`: it keeps showing new lines only for a person at a terminal, or with `--follow`. A script run under a pseudo-terminal passes `--json` or `--no-follow` to be sure it ends.

## Which bog

A command that acts on one bog takes `--bog <name>` (`-b`). Without it, the bog is the project's flop runs in: the `[package]` name in the `Cargo.toml` at the root of its git repository, which is what a deploy there names its bog. Outside a project, or in one with no `Cargo.toml`, a command without `--bog` is exit 2. The flows below are written for the project's bog; add `--bog <name>` to any of them for another, and always when the project's bog was deployed under a name of its own.

The name is never an argument: `flop bog status <name>`, as flop before 2.2 took it, is exit 2, and the hint is the command as it is written now.

## Common flows

```
# start a project: a small working bog in ./<name>, with its own AGENTS.md on how to build on it
flop init <name> --json                        # an API, private. .kind, .access, .dir, .files, .next (run those, in order); no login needed
flop init <name> --kind web --json             # an API with a page in front of it: its bog is public (a browser cannot send a key)
flop init <name> --access public --json        # an API anyone may call: .next deploys it with --access public
# at a terminal, without --json, init asks for what it is not told (the name, the kind, the access). Exit 5 inside a git repository, or if ./<name> has anything in it

# deploy the project in the current git repository, and wait until it is healthy
flop bog deploy --json

# a project not made by init has no Dockerfile, and a deploy refuses it (exit 2): write the default one, for a Rust project
flop dockerfile --json                         # .files, written at the repository's root; exit 5 if it has a Dockerfile, which is left as it is

# or deploy, and wait separately
flop bog deploy --no-wait --json
flop bog wait --timeout 10m --json             # exit 0 healthy, 6 timed out, 7 failed

# every bog in the organization, by name; one not deployed is listed while its data or keys are kept
flop bog list --json                           # .bogs[]: .name, .status, .healthy, .url, .deployment, .data, .access

# look at one bog: the project's, or with --bog any other
flop bog status --json
flop bog status --bog <bog> --json

# call it (a key made for this one request; to call it many times, make one key and use it: see below)
flop bog curl /search -d '{"q":"bogs"}' --json   # {"status":200,"body":...}; the path starts with /

# why is it failing?
flop bog logs --since 15m --json               # .events[]: .timestamp, .message; the last 200 lines of the window, oldest first
flop bog logs --since 2d --limit 1000 --json   # 1000 lines at most (more is refused: exit 2, `invalid`); lines are kept 7 days
flop bog logs --since 2d --limit 1000 --until <.events[0].timestamp> --json   # the 1000 before those; lines of that very millisecond come again
flop bog logs --since 2026-12-04T10:00:00Z --until 2026-12-04T10:05:00Z --json   # --since and --until take a timestamp, or how long ago (15m, 6h, 2d)
flop bog status --json                         # deployment errors are in .deployment

# configuration: a variable, then a secret from stdin
flop bog env set FEATURE_X=on --json
printf %s "$TOKEN" | flop bog env secret API_TOKEN --json

# stop it and start it again on the image it has: no build, and whatever is saved for it (--no-restart changes too)
flop bog restart --json                         # returns at once; .deployment.generation is the one to wait for
flop bog wait --json                            # down until it has started: a restart is for a bog that hangs or gave up, not a way to deploy

# roll back: deploy an earlier build's image
flop bog builds --json                          # pick an earlier .builds[].image_ref
flop bog rollout --image <image> --json

# a key for another service, or for many calls of your own
flop bog keys create --name <who> --json         # .secret is shown once; send it as Authorization: Bearer <secret> to .url

# who may call it: private (every request needs a key) or public (anyone, any method)
flop bog access public --json
flop bog deploy --access public --json          # a NEW bog, public from its first deploy. A bog that exists keeps its mode: .access is what it has, whatever was asked

# sizes: what a bog's machine and data may be, what each costs, which this organization may choose
flop sizes --json                               # .sizes[].default, .allowed; .not_allowed says why not
flop bog deploy --size large --data 30 --json   # a new bog at that size; a deployed one rolls out, then moves to it and grows its data
flop bog resize xlarge --json                   # to another size, by name: a new box, down a few minutes; exit 7 if the move fails (it stays where it was)
flop bog resize small --json                    # a sleepy bog, moved with its data to a box of its own
flop bog grow --data 50 --json                  # online, while it serves; data only grows, and on a box of its own once in 6 hours (exit 5 says when)
flop bog status --json                          # .advice: "ran out of memory …", "data is 87% full …"

# a sleepy bog's data is copied once a day, and its last 7 copies kept: start it from one
flop bog copies --json                          # .copies[], newest first; any with "state":"done"
flop bog undeploy --json                        # a restore refuses a deployed bog, and one still stopping (exit 5)
flop bog restore --snapshot <copy id> --json
flop bog status --json                          # deploy it once .data.pending is no longer "restore"
```

`--bog` takes a bog's name; for `rollout`, `restart`, `rebox`, `undeploy`, `resize` and `wait` it also takes a deployment id, or the start of one.

## What a deploy builds

The `Dockerfile` at the root of the git repository, on Flower Computer: nothing is built on this machine, and it needs no Docker.

What is uploaded is the project as it is on disk, committed or not, chosen by one of two rules. The deploy says which (`Uploading 0.4 MB: 14 files, all but what .dockerignore leaves out`):

- **With a `.dockerignore` at the root** (a project made by `flop init` or given one by `flop dockerfile` has one), it alone decides, as it does for docker: every file it does not leave out is uploaded, whatever `.gitignore` says. So a file git ignores that the build needs (generated code, a downloaded asset) is there for a `COPY`, and one the build must not see (`.env`) is named in `.dockerignore`. The `Dockerfile` and the `.dockerignore` are always uploaded, and the root's `.git` never is.
- **Without one**, git decides: tracked files, and untracked ones git does not ignore.

An upload may be 50 MB, gzipped; past that is exit 2, and the message names the directories that weigh most.

- `flop init` writes one with its starter, and `flop dockerfile` writes the same one into a Rust project that has none: it builds the cargo package with `cargo build --release` on `bog-build` (Rust, a C and C++ compiler, make, pkg-config, OpenSSL's headers) and runs its binary on `bog-run` (Debian 13 with certificates, time zones and OpenSSL's libraries).
- It is the project's to change: a system package is an `apt-get install` line, a file the bog reads is a `COPY` into the last stage. Any Dockerfile will do if its image is for Linux, names its command (`CMD` or `ENTRYPOINT`), listens on its port, answers `GET /healthz` there and keeps its data in `BOG_DATA_DIR`.
- A bog receives its requests on one port, and `PORT` is set to it: 7877, or the port the Dockerfile's last stage `EXPOSE`s. So a program that reads `PORT` needs no `EXPOSE`, and one that always listens on 3000 says `EXPOSE 3000`. The deploy prints which (`port 3000 (EXPOSE)`), and `.build.port` has it. flop reads the Dockerfile before uploading anything and refuses (exit 2) more than one port, a range, UDP, a variable (`EXPOSE $PORT`), or a port below 1024; an `EXPOSE` in an earlier stage or in a base image does not count. The port belongs to the build: a `rollout` to an earlier build puts the bog back on that build's port.
- An API and a web front end in one bog are still one port: either one server that answers both, split by path, or a proxy on the bog's port with the others listening on 127.0.0.1, which need no `EXPOSE`.
- The build is named after the `[package]` in the root's `Cargo.toml`, and so is the bog unless `--bog` says. A project with no `Cargo.toml` there passes `--package <name>` (exit 2 without it).
- It is built for linux/amd64, which every bog runs on at every size: leave `--platform` out of its `FROM` lines, or name that one.
- Every build starts on a new machine, with no cache.
- A build fails (exit 7, `build_failed`) if the image is for another architecture, names no command, or is larger than a bog's may be (200 MB, unpacked): the build's last lines say which.
- Do not count on being root: on a box of its own the bog runs as another user, whatever the image says. It can write to `BOG_DATA_DIR`, which is kept, and elsewhere until its next restart: on a box of its own up to 1 GB there, and past it a write fails with `no space left on device`.

## Where a bog runs

A bog's size is one word: `sleepy`, `xsmall`, `small`, `medium`, `large`, `xlarge`. `flop sizes --json` lists them (`.sizes[]`: `name`, `memory_gb`, `vcpus`, `tier`, `price_per_hour`, which is the `default`, and whether this organization is `allowed` it) and the organization's limits (`.limits`). Choose one with `--size <name>` on a deploy, or `flop bog resize <name>`. There are two kinds:

- **`sleepy`** (2 GB of memory, a shared vCPU): where a new bog goes when no size is named. It sleeps after a few minutes without requests and wakes on its next one in under a second; only its time awake is billed. It needs no card, and an organization may run 3 at once. Its data is 1 to 10 GB.
- **The others** (`xsmall` at 2 GB of memory, doubling at each step to `xlarge` at 32 GB): a box of its own, always on. It needs a card on file (exit 9, `payment_required`). Its data is 10 to 1000 GB. Two larger sizes, `2xlarge` and `4xlarge`, are listed for an organization Flower Computer has allowed them.

A sleeping bog is `"status":"asleep"` and `"healthy":false` in `flop bog status`: nothing is wrong, and its next request wakes it. A change to a sleeping bog (a deploy, `env set`, a resize) wakes it too, so the change runs at once and `deploy` waits until it is healthy; it sleeps again when idle. `flop bog wait` on a bog that is asleep with nothing new waits for a request, and gives up with exit 6 if none comes: `flop bog curl /healthz` is one.

Past one of the organization's limits (its bogs' memory in all, the data it keeps, its sleepy bogs) is exit 5 (`conflict`): Flower Computer raises limits.

`flop bog resize small` (or any size but `sleepy`) moves a sleepy bog, with its data, to a box of its own; `flop bog resize sleepy` moves one back, if its data fits in 10 GB. The bog is down a few minutes while its data moves; if it does not get healthy there, it moves back (exit 7). While it moves, `flop bog status --json` has `.moving`: the `.size` it is going to, its `.phase` (`copying` while it is stopped and its data is copied, then `starting` on the other side) and `.started_at`.

One build runs at every size, so a `rollout` takes any of the bog's builds. An image built before 2026-12-01 for a box of its own is arm64, and no longer runs: deploy the bog again.

## Who may call a bog

The router checks keys; the bog decides what each caller may do. A key is only an identity: a valid one passes any method, and an invalid one is refused (401) whatever the mode. A **private** bog (the default) needs a key on every request; a **public** bog takes anything without one. CORS preflights reach every bog without a key, so a bog answers its own CORS. The bog sees:

- `X-Bog-Auth: key` and `X-Bog-Key-Id: <id>` for a request with a key (the key itself is removed), or `X-Bog-Auth: anonymous`;
- on a public bog, any `Authorization` that isn't a bog key (`bog_…`), untouched: the bog's own login scheme.

Only routers can reach a bog, so these headers can be trusted; any a client sends are dropped. Routers also limit how fast one bog is called, far above ordinary use: past that they answer 429 with `Retry-After`, and the bog never sees the request. Even a private bog gets anonymous `OPTIONS` preflights: answer CORS on `OPTIONS` and do no other work there. The router drops `Domain` from `Set-Cookie` headers so a bog's cookies stay on its hostname, but it can't stop a page's JavaScript setting `document.cookie` for all of `bog.run`.

## What each command does

`flop commands --json` lists every command: its arguments, its flags, whether it **changes** anything (`"changes": true`) or only reads, an example, and for a `flop bog` command the heading its help lists it under (`category`). `flop <command> --help` is each command's page, laid out as a manual page is; `flop --help` has the exit statuses and the environment variables too. Read it before acting; prefer the read-only commands to find out where things stand.

## The documentation

The Flower documentation is at https://docs.flowercomputer.com, written for agents as well as people:

- https://docs.flowercomputer.com/llms.txt: every page, as Markdown, in one index.
- https://docs.flowercomputer.com/.well-known/agent-skills/flower-docs/SKILL.md: the docs as an Agent Skill.
- https://docs.flowercomputer.com/reference/commands.json: every command as JSON, each linked to its section of the docs.
- https://docs.flowercomputer.com/troubleshooting/: each error under its exact text.

Any page also comes as Markdown: ask for it with `Accept: text/markdown`, or add `index.md` to its URL.
