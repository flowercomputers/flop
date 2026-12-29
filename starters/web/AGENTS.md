# bog-starter

A bog: a Rust server that keeps its data with [bogkit](https://github.com/flowercomputers/bogkit), run on Flower Computer with [flop](https://github.com/flowercomputers/flop). This file is for whoever changes it next, a person or an agent.

It starts as the smallest whole example: a page that shows a sum and adds to it, in front of an API where bog keeps that sum. Replace that with what this bog is for, keeping how it is built.

## Run, deploy, call

```
cargo run                         # the page at http://127.0.0.1:7877, its data in ./data
curl -s localhost:7877/add -H 'content-type: application/json' -d '{"amount":2}'
curl -s localhost:7877/sum
cargo test

flop bog deploy --access public   # build it remotely and run it; waits until it is healthy, then prints its address
flop bog curl /sum                 # this project's bog; --bog <name> calls another
flop docs                         # the rest of flop: keys, logs, sizes, failures
```

A deploy uploads this project as it is on disk, all but what `.dockerignore` leaves out (`.git`, `target`, `data`, `.env*`), and builds its `Dockerfile` there. `.gitignore` is not asked: a file the build needs is uploaded even if git ignores it, and one it must not see goes in `.dockerignore`. It needs no commit, and no Rust or Docker on this machine.

`--access public` makes a new bog public, which a page needs: see "This bog is public".

## Where things go

| file | holds | change it for |
|---|---|---|
| `src/schema.rs` | what is stored (sources), what bog derives from it (views), the rules, a test | anything about the data |
| `src/api.rs` | wire types, handlers, routes | anything about the API |
| `web/`, `src/web.rs` | the page's files, and the list that serves them | anything about the page |
| `src/main.rs` | the address and data directory, the `bog` helper, errors, `/healthz`, stopping | rarely |
| `Dockerfile` | how the bog is built, and the image it runs in | a system package, a file beside the binary |

## How it is built

These are preliminary: they will change as bog does. Each is shown once in the code.

1. **The schema is the backend.** Rules (`reject`) and derived data (views) are declared in `schema.rs`, and bog keeps them with every commit. A handler that computes over many rows wants to be a view.
2. **One request, one snapshot or one transaction.** Everything a response reads comes from one `db.read`, so it agrees. A write is one `db.write`: all of it commits, or none.
3. **Stored rows are not the API.** What callers send and get are the wire types in `api.rs`, and handlers turn one into the other. Wire types change freely; stored rows do not (below).
4. **bog blocks.** Its calls read and write the disk, so a handler reaches it only through `bog(&db, |db| ...)` in `main.rs`, which runs the call off the async threads.
5. **One process, one disk.** A bog is a single program with its data directory: see "What the platform gives and asks".

## The page

- The files in `web/` are compiled into the binary (`include_bytes!` in `src/web.rs`): the `Dockerfile` copies the binary alone into the bog's image, so there is no directory to serve from. A change to one needs a build (`cargo run` again). A new file needs a line in `FILES` there, and `cargo test` fails for one left out.
- They are plain HTML, CSS and JavaScript, with no build step: the `Dockerfile`'s build stage has Rust, and no Node. A page made with other tools needs its built files committed into `web/`, or Node added to the `Dockerfile`.
- The page calls the API at its own address (`fetch("/sum")`), so nothing here needs CORS.
- It does not poll. It asks for the sum when it loads, when it is looked at again, and with each addition: a request every few seconds would keep a sleepy bog awake, and billed.

## This bog is public

A browser cannot send a bog key, and a key written into a page belongs to everyone who loads it. So a bog with a page is public: `flop bog deploy --access public` makes a new one so. One deployed without it answers 401 at its address until `flop bog access public`.

Public means the router lets every request through: any method, from anyone. As it stands, anyone can add to the sum. What each caller may do is this bog's own to decide, in its handlers:

- The router tells a bog who is calling: `X-Bog-Auth: anonymous`, or `X-Bog-Auth: key` with `X-Bog-Key-Id` for a request sent with one of its keys (`flop bog keys create`). Only routers can reach a bog, so these headers can be trusted. A handler that is the owner's alone can require `key`.
- For people who log in, the bog keeps its own accounts and sessions: cookies, and an `Authorization` header that is not a bog key, reach it untouched.

`flop docs` has the whole of it.

## Changing the schema

What is stored outlives the code that stored it, and bog has no migrations yet. Checked against the bogkit pinned in `Cargo.lock`:

| change | what happens |
|---|---|
| add or remove a view, or change the steps it is built from | fine: bog rebuilds it from the sources at the next start |
| change only what a closure in a view computes | the view keeps its old answers for the rows already stored, until `main.rs` passes a new number to `.version(...)` before `.build()`: then it is rebuilt |
| add a source | fine: it starts empty |
| change wire types, handlers or routes | fine: nothing stored knows them |
| rename a stored row's type or its fields | fine: a row is stored as its fields in order, without names |
| add, remove, reorder or retype a field of a stored row | the bog does not start: the rows already stored are not what the new type reads |
| rename or remove a source that holds rows | the bog does not start, because `main.rs` opens with `keep_unregistered()`. Without that call the rows are deleted |

A build of the last two kinds fails its deploy (`flop bog deploy` exits 7), and the bog is down until the build before it runs again: what is stored is untouched, so deploy the old code, or pick its image from `flop bog builds` and `flop bog rollout --image <image>`. `/healthz` reads a row of every source (`check` in `schema.rs`) so that such a build fails instead of serving errors: add each new source there.

To change a row's shape, add a new source with a new row type beside the old one, and keep the old one declared. To start the data over: `flop bog undeploy`, then `flop bog destroy`.

## What the platform gives and asks

- `PORT`: listen on it, on every address. `BOG_DATA_DIR`: keep the data there; it outlives deploys and restarts. `main.rs` reads both.
- `GET /healthz` answering 200 means healthy. A deploy waits for it.
- `SIGTERM` means stop: `main.rs` finishes its requests, then checkpoints.
- What runs is the image the `Dockerfile` builds: this package's binary on Debian 13, and nothing else of this repository. A file the bog reads as it runs is embedded, as `src/web.rs` does the page, or copied into the last stage (`COPY`). A system library is an `apt-get install` line: its headers in the first stage, the library itself in the last. A build whose image is too large fails, and says the limit.
- Outside `BOG_DATA_DIR` the bog may write (`/tmp`, say), and loses it at every restart. On a box of its own that is 1 GB at most.
- With no size named it is `sleepy`: it sleeps when idle and wakes on its next request.

## Not here yet

- Live updates, where each change is pushed to clients as it commits. bog reports every commit's changes, but serving them to many clients needs care this starter does not take yet. Answer with requests for now.

## More

- The Flower documentation, for agents: https://docs.flowercomputer.com/llms.txt indexes every page as Markdown, and `flop docs` lists the rest.
- bogkit's own documentation: `cargo doc -p bogkit --open`. Its source is under `~/.cargo/git/checkouts/` once this has built.
- A newer bogkit: `cargo update -p bogkit`, then `cargo test`. The tests keep their data in memory, so they do not show whether the new version reads what is already stored, and it may not: bogkit changes its format on disk between versions and does not convert it. In particular, a bog started on the older `bog` crate cannot be moved to `bogkit` with its data: the new build does not start on it.
- `/openapi.json` describes the API from the handlers' types: a route added with `api_route` in `api.rs` is in it.
