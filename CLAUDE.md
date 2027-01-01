# Gridwell

Gridwell is a personal space: tiles on an infinite grid, nested, over the
node's files and federated across machines. Four primitives (text, url,
shell, door) and a closed, stable experience over an open set of content. `ARCHITECTURE.md`
says how it works. Read it first. This file says how to change it.

## The rule: things stay as you left them

Nothing changes except by the user's explicit action. Step out and look back
and it is byte-identical; step back in and it is the same. Reading never
mutates.

When a decision is unclear, this rule wins — over performance, elegance, and
convenience. Ask of every change: is everything the user didn't touch
byte-for-byte the same, and does every reference still resolve to the thing
it named? That is why ids are never reassigned, a copy is deep, framing
never bumps `version`, and there is no move across a connection.

## The promises

The rule above is the first of these. Each is one sentence a user could
check without reading code, and each is held by counts the build runs
(`test/boundary`) rather than by reading for it. A difference the
code makes that no promise or decision here allows is a hole, whatever the
comment beside it says.

- Things stay as you left them.
- A tile behaves the same wherever its content comes from: yours, a
  file's, or a far node's. The only difference is where the bytes come
  from and who owns the address.
- The node learns of a change by being told, never by asking on a clock. A
  clock is for a source that cannot tell, and then it is the source's.
- An open grid shows what its source knows. A change the source has learned
  reaches every open view without a gesture.
- A link is a path. It resolves one hop at a time along one-way connections,
  to any depth, and a break at any hop reads as dead, never as an error.
- What you can see, you can copy. What the holding node can reach, you can
  link. Anything else is refused with the reason, never stored broken.
- Nothing is done for nobody: no capture, fetch or walk runs unless
  something on screen or in the store needs its result.

## The principles

The promises are about behaviour. These are about the code, and each is
held by a mechanism the build runs, or says that it is not yet. A principle
with no mechanism is not held: the ledger (How to work 10) is where it
gets a count, and the assessment's (`.claude/skills/assessment`) only
job is to find the next one (2026-10-21, 2026-10-22).

1. **Things stay as you left them.** Reading never mutates, every user
   write claims what it saw, and a file a released build wrote opens in
   every later build with every user fact intact. Held by the store write
   funnel, the claim refusals and the migration chain with its fixtures.
2. **One fact, one owner.** Every fact is stored or derived once and read
   from there; a copy is a hole. Held by the tables the code
   derives from (`columns.go`, the kind table in `api/rpc/types.go`), the
   boundary tests on the API server, dial and store shapes, and the
   copied-constant and doc-name counts. Not yet held for the client's
   caches.
3. **Every case is a cell.** Behaviour is kinds times operations times
   owners, and every cell is "same" or a decision named here; a decision is
   a row edit, never a sentence. Held by the parity table, at zero
   (`TestParityIsZero`), the device axis, mouse and touch on every
   surface, at zero (`TestDeviceAxisIsZero`), the stream axis, every read
   with the stream open and in a gap, at zero (`TestStreamAxisIsZero`), and by the flag guard on the proto (`rpc.Flags`,
   `TestFlags`): every wire flag is an axis the table carries, or a
   presentation fact with its reason, and the `axes` row counts the
   uncarried ones.
4. **Nothing silent.** No verb an owner leaves unanswered, no empty cell,
   no failure that only logs, no clock asking a source that can tell, no
   work for nobody. Held by the verb count, the timer list, the log-only
   arm list and the trace budget (`trace-budget.spec.ts`, at zero).
5. **Small enough to hold whole, and only shrinking.** Lines, packages,
   comment share and policy-file size are ceilings, so a fix removes as
   much as it adds. Held by the ledger's ceilings.
6. **Decisions in pure code, everything else glue.** A branch the user can
   see lives where a unit test can call it; the shim and Electron main
   gather inputs and perform effects. Held in part by the boundary tests
   and by the keyboard invariant every e2e and web spec ends on; the rest
   of the shim is still checked by reading.

## Vocabulary

One word per thing, and the same word in the UX, the code, the wire and the
docs. A thing with two names is a hole. A word that only restates a
plain phrase goes; use the phrase. A word that leaves goes on
`scripts/retired-words.txt`, and `scripts/check-vocabulary.sh` fails the
build where one comes back outside the paths it allows. Identifiers, wire
names and MCP tool names use the word (`CopyTile`, `Find`, `MoveTile`;
the MCP tools `copy`, `find`, `move`, `write`); a renamed wire field keeps its
number. The tile kinds, glyphs and text modes are listed once, in
`api/rpc/types.go`, and `test/boundary` pins it. `docs/concepts.md` says what each concept does; this table says
what each one is called.

**The node and its APIs**

| Word | What it names | What it is not |
|---|---|---|
| node | The one process: one id, one `server.yaml`, one `gridwell.db`. | Its home, which is a namespace; its directory, which is `~/.gridwell`. |
| `~/.gridwell` | The node's directory: `server.yaml`, `gridwell.db`, `cache.db`, `web-password`. | A home. |
| API | One interface the node serves: the web API (the browser's calls), the connection API (the socket a connection dials), the MCP API (agents), the shell API (the WebSocket), the content API (the pages of the node's image, video, audio and PDF files), the trace API. The web, connection and MCP APIs each decode onto the one router. | A door, which is a tile. |
| connection | A config row to a far node: an immutable name, a label, how to dial. | |

**Namespaces**

| Word | What it names | What it is not |
|---|---|---|
| namespace | Home, the files or a connection as the node holds it (`internal/namespace`); the segments of an id before the tile's own, and for the files `<node>/~`. | |
| home | The node's own namespace. A connection lands on the far node's home. | The node's directory. |
| files | The node's second source: the host's directories, shown as grids from the roots `server.yaml`'s `files:` declares (`internal/files`). | Home, which holds the rows the user made. |
| root | One directory `files:` declares, with its label: a swatch in the + menu, where the files start. | Home's root grid, where a client lands. |
| directory | A folder on the host, shown as a grid, over which Gridwell tiles sit as the tiles themselves; its door sits in its parent's grid and wears the outside tint. | A grid of home's. |
| source | Home, the files or a connection, as what a grid's rows come from (`SourceInfo`, `EventSourceHealth`); also the tile a copy was made from. The directory or node a source represents has no word of its own: name the thing. | |
| roster | The handshake's list of a node's sources, one `SourceInfo` row each (`HandshakeResponse.sources`): home, the files, then each connection. | The + menu, which draws its swatches from it. |
| cache | What a connection last answered (`cache.db`, `sourcecache`), served while it does not answer. Disposable, rewarmed by use. | Stale; a file's rows, which are node facts. |

**Tiles**

| Word | What it names | What it is not |
|---|---|---|
| grid | A plane of tiles. | |
| tile | One thing on a grid: a text, a url, a shell, a door or a workspace tile. | |
| door | A tile that leads to a grid, its own or, as a link, another's; descending through it pushes a frame. A drop onto a far node links, never moves. `client/door`. | A content tile; an API. |
| content tile | A text, a url or a shell; a pane descends into one and it goes live. | A door; a workspace tile. |
| link | A tile whose content is a path to another tile, drawn dashed, resolved one hop at a time; broken at any hop it reads dead. Deleting one unlinks. A link to a grid is a door. | A copy. |
| copy | A new tile with the same content, copied to any depth when it is made; of a link, another link to the same target. Right-drag copies. | A link; a move, which never crosses a connection or the disk. |
| reference | A Gridwell URL naming a tile or a grid: its place in the client's address grammar under an origin. A browser opens the place; read with the web password it answers the content; clicked out of a live tile it opens the place in the pane below. A right-drop onto a shell or a raw text pastes one. | A link, which is a tile. |
| text | A tile holding a body; its name is the body's first line. | |
| url | A tile holding an address; it goes live on descent. | |
| shell | A tile showing a terminal; it names the tmux it runs in. | |
| workspace tile | A tile holding a layout: a pane tree, with each frame's framing and scroll. | |
| preview | What a tile looks like from outside. A capture is one; a freeze keeps one. | |
| file information | What the disk says of a file, read when it is opened (`FileInfo`): its inode's facts and its type sniffed from its first bytes; and the view that shows it, the text mode `info`. | A listing, which reads no file. |
| hex view | A file's bytes beneath its file information, per row of 16 the offset, the bytes in hex and their UTF-8 decoding, loaded 64K at a time; the text mode `hex`. | The raw source a text's toggle shows. |
| id | A tile's or grid's own segment, qualified by its namespace's: digits for a home row, or `~` plus a file's absolute path, base64url. A namespace's is seven lowercase base36 characters with a leading letter, or a legacy 32-hex. Never reassigned. `docs/ids.md`. | A file's path, which the id encodes. |

**Places and panes**

| Word | What it names | What it is not |
|---|---|---|
| window | The app window: the pane tree a session shows, and its level. | A text tile's scroll. |
| pane | One panel of the window, on a grid or inside a content tile; one has focus. | |
| place | A pane's stack of frames, as the URL names it: an anchor and a path. | A move; a placement. |
| frame | One step of a place: a grid or a content tile reached through a door, with its framing or scroll. | A draw, which is one paint of the screen. |
| level | The workspace tiles the window is inside, outermost first. | A place, the other axis of where you are. |
| crumb | One per frame, in the bar; a click ascends. | |
| bar | The one bottom bar, riding the focused pane (`wsbar`). | |
| keyboard's owner | The one surface typing goes to, derived from state (`gesture.Keyboard`): an open input, else the focused pane's raw editor, live terminal or live page, else the canvas. | The focused tile; pane focus, which it follows. |
| focused tile | The keyboard target a plain click lands on. Session-ephemeral. | The selection. |

**Writes**

| Word | What it names | What it is not |
|---|---|---|
| content | A text body, a url address, a typed name, a workspace tile's layout. A write of it claims and bumps `version`. | |
| version | A count of a tile's content changes; a content write claims it and bumps it. | |
| framing | A grid's center and zoom on the row that owns the door. No bump. | |
| scroll | A text tile's scroll position and mode, where it was left. | The window. |
| placement | Where a tile sits: its grid, x, y, w and h. | A place. |
| move | Writing a tile's placement, claiming the placement it read. `MoveTile`, the MCP tool `move`. | |
| capture | A screenshot of a url or shell tile, kept as its preview. No claim, no bump. | A freeze. |
| freeze | Keeping a captured preview until the reconnect; claims the freeze it saw. | |
| selection | The tiles of a grid the user has in hand, on the grid row, shown the same in every pane on the grid. A select (`SetSelection`) claims nothing. | The focused tile. |
| claim | What a write read: a version, a placement, a freeze. | |
| stale | A claim the row has moved past; refused as a conflict. | A client on another build; a cache. |

**Health**

| Word | What it names | What it is not |
|---|---|---|
| dead | A link whose namespace is not declared, or whose target its source says is gone (`gwerr.DeadLink`). Nothing is said and nothing is asked until the declaration or that source's listing changes. | An error; dark. |
| dark | A source declared but not answering right now: a connection that will not dial, or a root or directory that cannot be read right now, never one the OS refuses this user. Its grids serve what the node holds, a connection's from cache and a directory's from its rows, and the bar's chip shows it. Recovers on its own. | Dead; disabled. |
| disabled | A connection the user switched off from its health notice, until the node restarts. Reads as dark, but nothing tries it again, no notice stands, and a write is refused (`gwerr.SourceDisabled`). The files are never disabled. | Dark. |
| waiting | A connection row minted with no root and no error: asked, not answered yet. The probe's timeout ends the wait. | Broken. |
| broken | A connection's door that will not open, whatever the reason: `Info` failed or the probe timed out (`InfoError` set). One tint; `BrokenReason` carries the detail. | Dark. |
| told | A source whose changes reach the node as they happen (`EventSourceHealth.told`): a connection whose stream is up, or files whose watch is healthy. One that is not told has its grids read on every move, and says nothing. | A failure; dark. |
| gone | A directory not on disk that Gridwell tiles are still over, or over a directory under it: its parent lists it from the rows as a grey door (`Tile.gone`), its grid holding those tiles alone. Reads dead once no tile is left. | Dead, which keeps nothing; dark, a directory that will not read. |
| unknown | Not yet known, neither yes nor no: the callers that return `(value, known)` each pick their own safe default. | |
| notice | A surfaced failure (`client/errsurface`); health notices are shown in a row of them. | A strip. |

**Sessions**

| Word | What it names | What it is not |
|---|---|---|
| session | One client screen, by the id the client minted at boot and sends on `Subscribe` and `SetView`. | A tmux; the browser's cookies and storage, which every url tile shares. |
| view | What a session shows (`SetView`): its panes, their places and focus, the level, a label, the grids on screen. | Framing. |
| subscription | The grids a session shows; the sources watch the union of every open session's. | The event stream, which `Subscribe` opens. |
| away | A session whose last stream closed, kept ten minutes (`subscription.AwayFor`), watching nothing. | |
| sight | What one paint of a screen drew, as data (`client/sight`): panes, tiles and their rects, the bar, notices, menus, the drag, the input, the keyboard's owner and the control state. What `look` answers. | A screenshot; the e2e hook. |
| take | An agent's hold of one screen, asked by `take` and handed over only by the user's press on its popup; the screen's control state is free, asked or taken (`Control`). | A session; a select. |
| lease | The token an approved take answers, which every acting call on that screen carries and `release` gives back. | The web password; a claim. |
| box | The orange border round the whole screen exactly while it is taken, with its label that takes it back (`theme.Palette.AgentControl`). | A notice; a pane border. |
| command | An agent's word to one screen (`Command`), sent on its session's newest stream and answered by the page (`Answer`) with its verdict and sight. | A gesture; a write. |
| target | What an agent's press or wheel is aimed at: a thing the sight drew, or a point (`sight.Target`), which the page turns into a screen point by the geometry its hit-tests read (`sight.Aim`). | A drop target; a claim. |
| tmux | The tmux a shell tile names: by its own id, or for a copy by the id its source named. At most one tile live on it. | A session. |

**The menu and the chrome**

| Word | What it names | What it is not |
|---|---|---|
| + menu | The menu on the + circle: the primitives, with a folded strip of templates and swatches above. `client/menu`. | A palette. |
| template | A tile on home's templates grid, shown in the + menu's strip above the swatches. A click opens an ephemeral copy of it; a drag out moves or copies it as any tile. | A swatch; a clipboard. |
| copy swatch | The dashed grey + first in the strip's templates, no row of its own: released over a tile or a pane, it copies that tile in as a template. | A template; a swatch. |
| swatch | One item of the + menu's strip, per door seen from outside: a home, a far home, a root. | A directory inside a root; a template. |
| strip | The chevron strip of the folded + menu, above the primitives: rows of templates, then rows of swatches; folded or open, the menu's own state. | A notice. |
| key pad | The keys a phone's keyboard has not, over the live shell it was opened for, opened and closed by the button beside the circle (`shellconn.Pad`). | The + menu; the circle's menu. |
| palette | The colour set (`theme.Palette`). | The + menu. |
| glyph | A namespace's icon, on its swatch, its ghost and the crumb of the grid it roots. | |

## How to work

1. **One fact, one owner.** Before adding a field, map, or piece of state,
   ask where the fact already lives and read it from there. If two layers
   need it, one derives and the rest read. `ARCHITECTURE.md` lists the
   shapes to copy. A change that leaves the copy-count the same has not
   fixed the class; aim for the design where the bug cannot be written.
   An API's socket and server configuration is one such fact with an
   owner, and no harness rewrites it: `server.WebAPIServer` and
   `server.ConnectionAPIServer` are the two shapes, `dial.ClientConn` is
   the one way to dial a connection API, `test/boundary` pins all three,
   and a harness that builds its own serves or dials an API the node never
   runs.
2. **Root-cause first.** State the mechanism in one sentence before touching
   anything. If you cannot name it, keep digging. A retry, a `setTimeout`, or
   a nil-check that hides the nil is not a fix.
3. **Every bug fix is a test first.** A reproducing test that fails for the
   real reason; a fix for the class, not the instance; a commit message that
   answers "why was this not caught?" and closes the gap. If the code isn't
   testable, make it testable.
4. **Test the seam.** A unit test on each side of a contract does not catch
   a contract mismatch. A seam bug's test crosses the seam.
5. **The shim and the Electron main process are where bugs hide.**
   `client/wasm` has no unit tests and `make check` executes none of it.
   Put decisions in a js-free `client/*` package with tests; the shim is
   glue. Same for `apps/desktop/src/main`: pure modules with unit tests, and
   e2e coverage. `webviews.ts` is tested against a fake view in
   `webviews.test.ts` and against the real one in the capture harness; any
   arm you touch there gets a case in one of them.
6. **Errors surface.** A failure that logs and returns looks to the user
   like "it just disappeared." Route through `client/errsurface` or
   `sendError`. A rejected optimistic mutation reconciles visibly.
7. **No client-only state.** Anything the user can change is a server fact,
   written through the store and reflected by an event. The exceptions are
   decided: the session pane tree, each pane's focused tile
   outside a workspace tile, the outer frames of a pane's place, the workspace level stack,
   the browser's own cookies and storage, and the theme — a client view preference, not a fact
   about your things, so it lives in `localStorage` (2026-09-19). Do not add
   to that list without a decision.
8. **DRY is correctness.** If a fix in one place doesn't fix an identical
   behavior elsewhere, unify them.
9. **Commit each logical change on its own.** Never batch. If an
   instruction seems wrong, say so and propose the alternative — never
   quietly do something else. Fix a stale comment in the same commit that
   touches the file.
10. **Simplification is a ledger.** `test/boundary/ratchet.txt` is the
    ledger: one row per measure, each counted by code, with the
    recorded value, its floor, the owner and the mechanism by which the
    count may fall. `make check` fails on a rise and on an unrecorded fall,
    so the ledger is always exact and its diff is the progress report. A
    unit of simplification work is one row: take it in a worktree, lower
    the count by the mechanism the row names and no other, and record the
    new value in the same commit. A count lowered by another means is
    refused like a rise, and a change that lowers one row by raising
    another is refused by the build. A class row falls by the one
    mechanism it names. A ceiling (`lines`, `packages`) falls by any
    change that keeps every decided behaviour: a fact read from the one
    place that holds it instead of written out again, branches that differ
    only in their data folded into one table, a decision made in several
    places moved to one owner, a special case absorbed by the general one,
    two concepts merged where no decided behaviour tells them apart, and a
    path nothing uses deleted. Removing a behaviour this file decides is a
    new decision, never a simplification (2026-10-26). A decision Joe makes
    may raise a ceiling; the rise is entered in `test/boundary/debt.txt`
    with the decision, counted by the `debt` row, and paying it back, by
    those same ways, is the next row of work (2026-10-22). When what is
    left is behaviour Joe decided and none of it is written twice, Joe sets
    the low-water mark where the code is, and the row clears (2026-10-26).
    A row at its floor is deleted and its count stays as a permanent test. The assessment finds a class
    the ledger does not measure and adds it as a row with a count; a
    finding with no count is a note, not a row. There is nothing more to do
    when the ledger is empty (2026-10-21).

## Comments

A comment says what the code cannot: the decision, the constraint, or the
consequence a reader would not guess. If the code says it, no comment.

- Once, at the owner. Every other site names the owner
  (`// see textedit.SaveQueueKey`) instead of restating it.
- No history. What a field was, what was removed, why a bug was not
  caught: commit messages and `reserved` own those.
- No mechanics. Do not narrate what the next lines do.
- A file or package header is one short paragraph: what it owns.
- An exported name gets one sentence. An unexported name that explains
  itself gets none.
- Past five lines a comment is making an argument. State the conclusion
  and the one fact that forces it.
- A stale comment is worse than none. Leave every comment in a file you
  touch true.

`scripts/comment-share.sh` measures it: comment bytes against code bytes,
per file or for the tree. `test/boundary` holds the tree's ceiling.

## Decisions

These were decided deliberately. Do not reverse one without a new decision.

**Data**

- The node is one process with one directory, `~/.gridwell`: one id, one
  `server.yaml` (`id`, `web`, `federation`, `static`, `shell`,
  `disable_shells`, `connections`, `retired_names`, `files`), one
  `gridwell.db`. `cache.db` is disposable. Serve mints what is absent, and that is the only config write.
- The store mints the node's singleton grids (root, scratch, trash,
  templates) when it opens, never on a read; reading never mutates has no
  exception (2026-09-30). The templates grid is an ordinary home grid,
  `templates_grid_id` beside the others in the `system` table, no gesture
  navigating to it; the handshake names it, qualified
  (`HandshakeResponse.templates_grid_id`), and its tiles are the templates
  (Joe 2026-11-09).
- `gridwell.db` holds node facts only: minted ids, layout, framing, the
  user's bytes, connections, tombstones. What a connection last answered is
  cache. `gridwell size` reports what it holds, read-only and safe while
  serving; `gridwell clean` removes what nothing reaches (a grid no root or
  owning door reaches, the tiles on it or on a gone grid, a blob no kept
  row names, an ephemeral visit no reached workspace tile's layout names,
  the trash's included), never the trash, the templates or a tombstone,
  through the delete's own
  teardown and refused whole if a reached row would change, then VACUUMs,
  and only while the node is stopped (`store.Analysis`, `store.Clean`,
  2026-11-08).
- The storage format is additive by default. Dead storage — no released
  binary reads it for a user-visible meaning, shown by grep — may be
  retired by a rebuild migration that preserves every surviving row. A row
  the new shape cannot hold is converted, never deleted. Never delete a DB
  to absorb a schema change. Retired wire fields are `reserved`. The
  contract is `internal/local/store/CLAUDE.md`.
- `version` means the user's content bytes: a text body, a typed url, a
  typed name, a workspace tile's layout. Captures, framing, placement and the
  freeze cause no bump. A url's address follows where the user went: the
  address a live view settles on after a navigation, an ascent or a freeze
  is written as content and claims a version like a typed one, and landing
  where the row already points writes nothing (2026-09-30).
- Every write of something the user made or placed claims what it was read
  at, one claim per fact, because content, placement and the freeze are
  three facts with one owner each (2026-10-14): content (a text body, a url
  address, a typed name, a workspace tile's layout) claims the version and bumps
  it; a move or resize claims the placement the press saw (grid, x, y, w, h),
  so a move never conflicts with typing nor ages a body; a freeze or
  unfreeze claims the freeze it saw; a delete claims the version and the
  placement, so we know what we are deleting. A stale claim is refused with
  the version conflict and the client reconciles to the row on disk,
  surfaced, never silently: a layout replaces the open tree whole
  (`pane.Levels.Claim`, `nav.GestureReconcileLevel`), and does so with no
  gesture when the event says another writer moved the open level's tile
  past the version its tree derives from, a parked level's once it is shown
  again, never for the window's own writes on its save chain
  (`nav.GestureAdoptLevel`, 2026-12-19), a move snaps back and
  re-reads its grid (`App.postPlacement`), a refused delete or freeze
  re-reads it. A claim is about the state, not its history: a tile moved
  away and back is where the writer saw it. A write landing where the row
  already is writes nothing and loses nothing. The APIs refuse a user write
  that names no claim (`rpc.UnclaimedWrite`, which the client checks too), so
  only the node's own writers (a reap, the boot sweep) reach a namespace
  without one; the ephemeral cleanup claims the row as its visit's own
  writes left it (2026-10-14, 2026-10-20). A select is the decided exception: it names the tiles it
  adds and removes and claims nothing (2026-10-17). Only framing (pan and
  zoom, the text scroll, content zoom), captures and a select carry no claim. A workspace tile's layout counted as framing
  until this decision.
- The bodies one paint asks for ride one ReadContent (Joe, 2026-11-11:
  chose a bulk read over bodies riding GetGrid): `tile_ids`, chunks tagged
  by id, a verdict per failed id, the fan-out in the router over the one
  content route (`router.readList`); a body is still read only for a tile
  on screen, and the client holds a paint's asks until it ends
  (`inflight.Batch`).
- A write to a tile carries one operation: a rename, a content zoom, a
  freeze or a writeback. One carrying more, or none, is refused with the
  reason before anything lands, by every owner alike, home's, the files' or
  a far node's (`rpc.OneOperation`, 2026-10-26).
- The selection is a node fact (2026-10-15): the set of a grid's tiles the
  user has in hand lives on that grid's row (`grids.selection`), home's
  grids and a directory's alike, and a far grid's on the far node. It persists
  across restarts. It names only tiles on its grid, so a tile that leaves
  the grid leaves the set and lands elsewhere unselected
  (`store.leaveSelection`). A select names what it adds and what it removes
  (`SetSelection{grid, add, remove, clear, recurse}`) and carries no claim,
  so a toggle lands any time: two selects of different tiles merge
  whichever lands first, two of the same tile are the user and an agent
  disagreeing and the last one wins, and nothing is lost that a tap cannot
  redo; an added tile not on the grid is ignored. `clear` empties the
  grid's set without naming it, before the adds; with `recurse` it also
  empties every grid under the grid's doors, to any depth, within its
  namespace, in one write, telling each grid whose set changed; `recurse`
  without `clear` is refused. `clear` with `all` and nothing else empties
  every set the node holds, one write per namespace (home, the files),
  and goes on over each live connection to the far node, whose sets are its
  rows; asked over its connection API, a node clears its own and forwards
  nothing (`router.clearAllSelections`). The + circle's right-click offers
  it as Clear selections, above Dump logs, which stays the bottom row
  (2026-10-17). It bumps no version, the grid's
  or any tile's, so a select never refuses a text save. A tap adds or
  removes one tile, a sweep adds the band, Esc removes the set the pane
  shows (`gesture.Toggle`, `Sweep`, `Clear`). `SelectionChanged` carries the whole set, so no view re-reads the
  grid to learn it. Inside a workspace tile the selection is the grid row's too,
  as everywhere (2026-10-18): a fact about a grid comes from the grid, two
  panes on one grid show one set, a select in either writes the row, and an
  agent reads and sets what the user sees. A layout holds no set; one a blob
  stored before then carries (`sel`) is read past and not written again,
  since a set is redone with a tap. It is not a pane's focused tile, which a plain
  click moves. Shift + left-click toggles a tile; shift + left-drag on the
  background sweeps a cell-snapped band and adds the tiles wholly inside it,
  never one it only touches; Esc with no drag in flight clears the focused
  grid's set; on touch a long-press lifted in place toggles. Shift is the
  only select key, since ctrl and cmd are the split's
  (`gesture.ClassifySelect`). Shift + left-click on a crumb in the bar
  toggles the tile the crumb stands for, a door, a link's included, a
  content tile or a workspace tile, on the grid it sits on, through the same toggle, and
  does not ascend; a crumb that stands for a grid toggles nothing; on
  touch a long-press lifted on the crumb is the same toggle
  (`wsbar.RouteClick`, `pane.NavCrumb.SelectTarget`, 2026-11-06). A
  selected tile's crumb wears the border, so the view lists the grids the
  bar's crumbs sit on (`pane.Showing`). A select is drawn on the press and reconciles
  on the verdict like a move; every selected tile wears the yellow border
  (`theme.Palette.Selection`) in every open view (2026-10-15).
- A tile row keeps three times, one owner each, in unix seconds on home's
  rows and a file's alike, none on the wire (2026-10-17): `created_at`,
  when the row was made; `updated_at`, when anything last wrote it (a move,
  framing, a freeze, content); `content_at`, when its content last changed,
  written only by the version bump (`bumpTileVersion`) and read as
  `created_at` until then. Find filters on them, on a grid (`grid_id`,
  `recurse` through owned doors, never a link), on the selection, and on
  the kind (text, url, shell, door or workspace, 2026-10-18; an unknown one is
  refused); the filters AND, an empty query with one lists what passes, newest first, and
  they are the node's, applied to the rows it holds (`store.tileFilter`).
  A text query answers empty on the files. A file row's times are the node's
  (minted, touched), not the file's.
- Framing is a float center plus a pane-size-independent zoom on the row
  that owns the door; a root keeps the same shape on its grid row. One
  wire verb (`SetFraming`), one store writer, one client function. Inside a
  workspace tile a grid's view is per pane, not the row's: each frame of each
  pane's stack keeps its center and zoom in the layout blob, a pan there
  writes the blob on the layout's settle, an ascent, which is leaving,
  writes the door row's framing as it does anywhere, since the popped frame
  takes its view with it (Joe, 2026-11-09), and the
  one-active-surface rule is the home view's only, since no row is shared
  (`pane.FramingOwner.Layout`, 2026-10-14).
- A text tile's scroll is where its doc is scrolled and its mode, never the
  box it is shown in: the pane's size is the viewer's geometry, so a look
  from a pane of another size, on another device, writes nothing (`textedit.Scroll`,
  2026-10-16). `text_w`/`text_h` are dead storage. The row's scroll is
  where the tile was left: the grid preview crops there and a descent opens
  there. Inside a workspace tile the live scroll is the layout's: a scroll there
  writes the blob on the layout's settle, a settle or a focus takes only the
  mode to the row, and an ascent, which is leaving, writes the row's whole
  scroll as it does anywhere; a leaf the blob has no scroll for starts at
  the row's (`pane.FramingOwner.Layout`, `textedit.RowScroll`, 2026-10-16).
- Ids are 7-char lowercase base36 with a leading letter. Both shapes (short
  and legacy 32-hex) are valid forever. The leading letter is how a URL
  tells a namespace segment from a tile id.
- Navigation asks for a grid or a row only when the cache does not hold it
  current: held, from a source that is answering and whose changes are told
  (`cache.Current`, from `EventSourceHealth.told`; a source whose changes are
  not told is read on every move). The
  event stream keeps those true, so coming back to one reads nothing; a stream
  gap still re-reads every held grid. The planner decides
  (`nav` `planner.fetchGrid`), never the executor (2026-10-14). A paint
  reads only when it holds nothing (Joe, 2026-12-18: "I think I'll just go
  with your recommendation."): a grid, row or body a paint shows is served
  held, current or not, and asked for only on a miss (`nav.PaintRead`), since
  asking for every copy not current would ask on each paint of a dark or
  untold source; the reconnect's re-read covers its gap (`cache.Resync`).
- A copy is eager and deep. COW was tried and removed. A copy keeps its
  name and whether it was typed, across any namespace boundary as within
  home: a url follows its page title until a rename latches the name, and a
  copy of an unrenamed one still follows it. The row's `alt_user` is the one
  owner, `Tile.named` carries it, only a rename sets it, and a create
  honours it (`store.createTile`, 2026-10-20).
- A copy of a link is another link to the same target, never a copy of the
  target: the deep copy is of content, and a link's content is its path
  (2026-10-06).
- A copy whose source is dark lands as a link to it, never a refused or
  empty copy: the copy reads the source before it creates anything, and a
  source that does not answer gets the link a ctrl + right-drag would make
  (`server.deepCopyTile`, 2026-10-06). What a copy of each kind becomes,
  across sources or within home, is `rpc.CopyOf`'s, which the router's walk
  and the store's copy both read.

**Node**

- Inside the node a namespace is a Go value (`internal/namespace`): home
  (`internal/local`), the files (`internal/files`) and each connection.
  gRPC is used at one hop only, the connection API. Both node-side APIs
  decode onto the one router.
- The node runs no code but its own (2026-11-07, reversing the third-party
  API of 2026-08-15). Besides home it reads two kinds of source, its files
  and its connections, both Go values behind `namespace.Namespace`. Nothing
  is spawned, and nothing under `~/.gridwell/plugins` is created, read or
  deleted. A behaviour the files have is the node's code, not a declaration
  on a wire.
- The repo is one Go module (Joe, 2026-11-09, reversing the separate api
  module): one `go.mod`, one `go.sum`, no `go.work`, import paths
  unchanged. Nothing outside the repo builds against `api`, so its v0.x
  tags stay in git history and none is pushed again. The arrows are package
  arrows and `api` imports only the wire and the standard library, both held
  by `test/boundary` (ARCHITECTURE.md, Package boundaries).
- Under the node an id has two shapes and no third (2026-11-07):
  `<node>/<digits>` is a home row, `<node>/~<base64url of an absolute path>`
  is a file or a directory (`rpc.KeyTileID`, `rpc.TileKey`), and
  `<node>/<connection>/...` is a connection's. The files' owner id is
  `<node>/~`, the key form of the empty path: `rpc.OwnerNamespaceOf` answers
  it for every `<node>/~<path>` id, and it is the one owner rule for
  routing, a shared owner, a dead link, the disable verdict and the health
  key. A directory's grid and the
  door that shows it in its parent both name the directory's path; `GetGrid`
  and `GetTile` are separate verbs, and where one id must be classified the
  disk says whether the path is a directory. A path is the thing's address:
  a renamed or moved file retires its old id and a link to it reads dead,
  since a link means the thing at that address (2026-10-22).
- Roots are config (2026-11-07): `files:` in `server.yaml` is a list of
  `{root: <absolute dir>, label: <text>}`. The roster has one files row
  (`<node>/~`, labelled files, the folder glyph) carrying one grid per root,
  between home and the connections, and each root is one swatch in the +
  menu with its label, in config order. A root is a starting point, not a
  boundary (2026-11-08): every absolute path on the host is addressable
  as `<node>/~<base64url of the path>`, and one that exists is live, the
  node's own directory included, because a user who can get a shell on
  the machine owns it. A `server.yaml` that still has `plugins:` or `routes:`
  is refused at parse with a message naming `files:`.
- The files are one package, `internal/files`, reading disk and the
  store's file rows directly (2026-11-07). A directory's grid takes every
  Gridwell tile, home's rows placed over it, and makes a file or a directory
  on disk only through the file and directory primitives (the place
  decision below, 2026-11-08). A directory is a door; an image,
  video, audio or PDF file, a page file, is a url tile whose page the node
  serves, since none of them runs a script; every other file, HTML, CSS,
  JavaScript, JSON and SVG (which can carry a script) included, is a text
  tile, plain or both by its extension, or info: a file whose name renders
  as nothing, by the one table of what renders as text, is a text tile with
  no body that shows its file information (2026-11-08). A name that is no regular file,
  directory or symlink, a FIFO, a socket or a device, is a text tile with
  no body, read-only because it is not a regular file, and nothing opens it
  (2026-11-08). A file
  never placed sits at the placement its place in the listing derives. A
  write to a file claims its content stamp, `<mtime_ns>-<size>`, and a
  stale stamp is refused as a version conflict; a file the node cannot
  write is read-only with the reason. An image file's preview carries a
  stamp, so a changed file redraws; an image whose header declares more
  than 16 million pixels gets no preview, and its tile shows its name. Delete moves the file
  to the OS trash, by a rename: a file on another filesystem than the home
  trash goes to that filesystem's own, `.Trash-<uid>` at its top
  (`.Trashes/<uid>` on macOS), made if absent, and a delete with no trash
  to rename into is refused with the reason; nothing is copied (2026-11-08).
  Move renames within the files, and the file's row (placement,
  name, framing) follows it under its new path's id while the old id
  retires; a move to a far node is refused, and a Gridwell tile moves
  between home and a directory as between two home grids. Find on the files
  locates by `id:` and applies the node's row filters, and a text query
  answers empty: no body is read for it.
- A file's facts the user made are rows, minted on touch (2026-11-07):
  placement, framing, the typed name, the frozen preview and the content
  stamp. A listing is overlaid onto the rows; every listing of a directory
  is authoritative, so a row whose path it no longer names is swept and
  tombstoned. An id is never reassigned: a path listed again is live again
  under the same id.
- A file's name is its file name until a rename, which the node keeps on
  its row as home keeps one (`alt_text`, `alt_user` latched), claiming and
  bumping the version, and the file on disk is not renamed by it. A text
  tile's name stays the file's, since its presentation reads it
  (2026-10-20). A page the node serves has no address of its own, so a
  navigation in it writes nothing (2026-10-21), and a capture of it keeps
  the screenshot alone, in place of an image's own picture: its title is
  the file's name and it has no history (2026-11-08).
- A directory's door never copies (2026-10-20): copied onto a Gridwell
  grid, home's or a far node's, it lands as the link to its grid a
  left-drag makes, and the ghost shows the link before the drop. Every file
  copies onto a Gridwell grid as a link too (2026-11-08): a page file, whose
  page is the node's, has no address to copy (2026-10-21), and a text
  file's bytes stay on disk, markdown included, since nothing is converted
  between the disk and Gridwell (the place decision below). Within the
  files a right-drag copies the file on disk. A door copies as a link when
  the grid it opens takes no new tiles (`rpc.CopyOf`, read by the node and
  the drop verdict alike), so a disabled connection's door links too, as a
  dark one does.
- A directory is a place for Gridwell tiles (2026-11-08): the filesystem
  is the physical space, and Gridwell's tiles sit over it. Any Gridwell
  tile, a text, url, shell, door or workspace tile, is placed on a
  directory's grid as the tile itself: a home row (`<node>/<digits>`) whose
  grid is the directory's, the `grids` row keyed by its path, its bytes in
  `gridwell.db` and nothing on disk. The Gridwell layer is one space, home,
  every directory and every Gridwell grid under one: a left-drag moves
  within it, so a text tile moved onto a directory moves and does not cross
  into the disk; a right-drag copies within it; ctrl + right-drag links.
  Nothing is ever converted between the disk and Gridwell: a file never
  becomes a tile and a tile never becomes a file, which drops the markdown
  copy of the same morning both ways. A file or a directory dragged onto
  any Gridwell grid, home's or a Gridwell door's inside a directory, is a
  link, because disk things never live on a Gridwell grid; within the files
  a left-drag renames and a right-drag copies the file. The ghost shows
  each verdict before the drop, and `rpc.CopyOf` owns them, read by the
  node and the drop verdict alike. A directory's grid answers
  `accepts_tiles` true, so the + menu offers every primitive there, and two
  more: file and directory, each asking for a name before it is made, in
  the url visit's modal (`openEntryModal`, `menu.DiskCreate`; an empty name
  makes nothing), an
  empty file by O_EXCL or a directory by mkdir, a name already there
  refused with the reason, and offered only while the directory is
  writable, the grid's second accepts fact, the disk side's. A shell
  created on a directory's grid starts its tmux in that directory, read
  from the grid its row sits on when the tmux starts; a home grid's starts
  where the node does. `write` of a new text on a directory's grid makes a
  Gridwell text there, never a file; the MCP's `create` makes a file or a directory
  as the swatches do (Joe, 2026-12-19, reversing 2026-11-22). Tint
  is the only tell: a file wears the outside colour, a Gridwell tile its
  kind's, in a directory as in home.
- A directory moved within Gridwell carries its overlay (2026-11-08):
  every Gridwell row under it, subdirectories included, follows to the new
  path, since their grids are keyed by the path that moved. A directory
  that goes away underneath Gridwell, deleted, renamed or moved outside it,
  stays in its parent as a gone door (`Tile.gone`), grey, the muted family
  (`pane.TileFamily`), holding only its Gridwell tiles, its grid still a
  directory's and tinted so: the one door a listing does not supply, made from the
  rows, up to the root, so no Gridwell data is lost to a change of the
  disk; its tiles are moved out by hand. Deleting a directory within
  Gridwell sends the directory to the OS trash and every Gridwell tile
  under it, recursively, to the Gridwell trash grid, where every deleted
  tile is found again; restoring one does not restore the other. Deleting a
  Gridwell tile on a directory's grid alone is the Gridwell trash, as in
  home; deleting a file is the OS trash.
- A symlink is a link (2026-11-07), followed wherever it goes
  (2026-11-08). One to a directory is a door whose
  grid is the target's, drawn as a link because the grid is not its own;
  one to a file is a link tile whose target is the target's path id,
  `~<base64url of its absolute path>`, and a path through a symlinked
  directory resolves. Either is dashed, opens the target, and is dead
  only when the target is gone.
- A directory wears its own tint, the outside colour, a dark red in both
  themes of `theme.Palette`, a hue no kind uses, because a directory is
  outside the system (2026-11-07). A door whose grid is a directory wears
  it wherever it sits, as does every file in a directory, page files
  included. The swatch, the ghost, the door, the crumb, the bar band and
  the pane border all read one classifier (`pane.TileFamily`,
  `pane.FamilyOf`) and one table (`theme.Palette.Family`), so no two of
  them can disagree (2026-11-08). The client reads that a grid is a
  directory from its id's shape (`rpc.IsFilesID`), never from a wire flag.
- The files are dark or told, never disabled (2026-11-07). The node
  watches only the directories some open session shows, with a 200 ms
  debounce and a re-walk on overflow, and tells each change as
  `GridChanged` or `TileChanged`; told is whether that watch is healthy. A
  root or directory that cannot be read right now is dark: its grid serves
  what its rows hold and says so through the health event, as a dark
  connection's serves its cache. One the OS refuses this user (`EACCES`,
  `EPERM`) is refused with the reason on its grid, and on its door once a
  read of it was refused, since a listing opens no subdirectory; it is not
  dark, and the files stay told (2026-11-08, Joe's Mac trace, the Trash on
  macOS). Nothing watches a directory nobody shows, and nothing
  reads one unasked: a recursive Find is the user asking, so it reads the
  directories under the grid it names, never through a link, and a read for
  a Find says nothing of the files' health (2026-11-08).
- The node's rows of every namespace but home's are dropped (2026-11-07):
  one rebuild migration deletes every tiles and grids row of a namespace
  other than home's and retires the `ns` column. This is the one decided
  exception to converting a row the new shape cannot hold; the files start
  fresh.
- The handshake's roster carries one row per source, home, the files and
  each connection, and the health event one per source, the files' keyed
  `<node>/~`; their messages are
  named for sources and keep their field numbers (2026-11-07). The
  repository says plugin only where `scripts/retired-words.txt` allows it:
  a `reserved` comment, a migration, a stored spelling (the `plugin_uuid`
  system key, the `plugins:` key the config refuses) and a historical
  ledger.
- A connection is config: an immutable name, a label, how to dial.
  Retiring a name is forever, and explicit: `retired_names:` is the one
  owner, and the stored `deleted` flag is only that list mirrored. Boot
  never retires a name because the config stopped declaring it — the row
  and its landing stay, its links go dead by the roster, and the stanza
  brings them back. Secrets stay host-local file paths.
- A trace dump carries the node's `server.yaml` (2026-11-07): the bytes on
  disk at dump time, comments and order kept, appended after the ring's
  records in the one `.jsonl`, so a reader of a dump sees the node's files
  and connections without asking. The yaml holds paths to secrets,
  never a secret, and the web password is a file of its own that no dump
  reads.
- A source that answers is not dark; dark comes only from a read the
  source did not answer, and a read the caller abandoned says nothing about
  it (`gwerr.IsAbandoned`) (2026-10-02). Whether a source's changes are told
  right now is one fact, `EventSourceHealth.told`, and it is the one fact the
  client's cache reads (`cache.Current`). A declaration is never a notice;
  only a failure is (2026-10-25).
- The connection cache walks a far node's home on every subscribe and
  again when the connection comes back, so a far home reads while its
  connection is down. It is the decided exception to "nothing is done for
  nobody": the store needs the result, because offline readability means
  all of the far home, not only what was visited
  (`sourcecache.kickPrefetch`, 2026-10-06). The walk is home's only, never
  the far node's files (2026-11-08): it stops at a door onto a far
  directory and at any link, because a files root can be a whole home
  directory and a link can lead anywhere, even back. A far directory reads
  live when opened, and while dark serves what the cache last answered for
  it, if it was opened while connected.
- A stream is established by its header, never by time: a source is back
  when it says it is listening, so a change made before then is not missed.
  Both ends of a connection run a build that sends it; a far node that sends
  none reads as dark until it is upgraded (`namespace.Follow`, 2026-10-14).
- A client tells the node what it shows as one view per session
  (`SetView`): its panes, each pane's place and whether it has focus, the
  window's workspace level, a label ("desktop", "browser"), and the grids on
  screen, which the client derives because the layout rects are its own. The
  view is the subscription's one owner: the union the sources watch derives
  from it, and the node holds it in memory per session while a stream
  carrying that session is open, never stored, so the pane tree stays
  session-ephemeral (`subscription.Book`, `Server.Sessions`, 2026-10-15). The
  node keeps an away session's view for `subscription.AwayFor` after its last
  stream closes, listed as away and watching nothing, so an agent sees a
  phone that went to the background, marked away in `sessions` (2026-10-18).
- A link on screen shows its target as the target itself (Joe, 2026-12-18:
  "definitely watch the link source. showing old text breaks the
  consistency of the environment. a link should appear and behave just
  like the real thing (except the dashed link and behaviors that are
  necessary by its nature)"). The view lists the target of every leaf link
  drawn in a pane's rect, and of the link a pane stands in, beside the grids
  (`SetView.shown_tile_ids`, `pane.Showing`); the target's owner watches it
  as it watches a grid shown, the files the directory holding it, across
  every hop, and stops when no view lists it. The change reaches the link
  as the target's own event, and the body it ages is a change the client
  paints (`cache.Apply`). A link takes from its target its picture, its
  name, its text mode, scroll and content zoom, its read-only and its
  freeze, and reads dead when the target goes; its dashed border, its
  placement, its id and its selection stay its own (Joe, 2026-12-18: "I
  agree. fix 1-5. keep 6. I know that changes behavior."). It is drawn
  from its target's row, held off any grid and read on a paint's miss
  (`contentrow.Shown`, `cache.PutTarget`); a rename of it renames the
  target on every API (`router.named`, `rpc.NamedID`), a pane in it writes
  the target's framing, and a symlink keeps its file name. A link wears its
  target's family (`pane.TileFamily`), the MCP API answers it as it is
  drawn, every place that draws one lists its target, a bar crumb and the
  open strip included (`pane.Showing`), a pane restored in one reads its
  target's row first, and a dead link keeps its target's last name: the
  write that changes a name writes it onto this node's links to it in its
  own transaction, and a name a far node tells is recorded, never one only
  read (`store.labelLinksTx`, `Server.labelLinks`; Joe, 2026-12-19: "fix 1,
  3, 4-7").
- A node has no grid of its own. A connection lands on the far node's home.
  The + menu's top row is one swatch per declared door: a node's home and
  a connection's far home are places and get a row, and each root is one
  (`client/door.PlacesOf` enumerates, `client/menu.Doors` composes). A
  root carries its framing, so it reopens where it was left. That row is an open set, so it is
  folded: a menu opens on the primitives with a chevron strip for the section
  above it, and every opening starts folded — the fold is the menu's live
  state and dies with it (`client/menu` decides what a state shows and owns
  the flag).
- The + menu's strip holds templates above the swatches (Joe 2026-11-09):
  the templates' rows first, then the swatches' rows of at most five, as
  the primitives are, the two never sharing a row; three rows show and the
  rest scroll in the strip. A template is drawn as its crumb is in the bar:
  its preview filling the square slot, its kind's border on it
  (`pane.SquareCell`, Joe 2026-11-10). The templates are the templates grid
  laid out as the strip (Joe, 2026-12-02: "For the template tiles in the
  menu I would like them to be right aligned and fill in the bottom row
  completely before moving up to the next row. So that once a tile is
  created it never moves. (Things stay as I leave them). And I would like
  to be able to rearrange them too. So if I left drag one and hover
  between the other tiles, they slide away [to make space]. And can you
  please make the background of that part of the menu look like a grid
  with the blue lines and everything. To make it clear what can be done.
  (No resizing tiles though). That grid look does *not* include the
  standard empty template tiles which should look the same. Grid just for
  the user created, movable template tiles."; and of a template's shape,
  Joe, 2026-12-02, chose "Templates become 1x1": "The templates grid is
  literally the strip: five columns of 1x1 tiles. Simplest, but a template
  loses its shape, so a copy out of the menu lands 1x1 and you resize
  it."): the rows fill from the top down, reversing the bottom row
  first (Joe, 2026-12-28: "Can you please make the top row 4 so it's 5 with
  the +. And then resume 5 columns per row after that."; "I think that the +
  should always be in the upper left corner of the template grid. So that no
  tile changes columns without my explicit action."; "I start with + and 4
  empty slots. I make a template and it fills the first slot. After 4 I
  still have one row, but full. The 5th template creates a new row. So the
  top row remains stable."): cell (0, 0) is the copy swatch's and no slot,
  slots 0 to 3 fill the rest of row 0 from its rightmost, each row below
  holds five, and the open strip is as wide as the primitives. A template's
  slot is its own placement and nothing moves it but its own move
  (`rpc.TemplateCell`). The node holds the rule (`rpc.TemplatePlacement`):
  a tile entering the grid lands one cell, and a resize there or a cell that
  is no slot is refused with the reason; v24 laid the templates made before
  into slots, oldest first, and v25 flipped their rows, each keeping its
  column but one in the copy swatch's cell. A new template takes the lowest
  empty slot (`rpc.TemplateFreeSlot`), and one deleted or dragged out leaves its slot
  empty. The slots are drawn as a grid pane's cells, its ground and lines,
  an empty slot an empty cell; the copy swatch, the swatches and the
  primitives look as they did. A left-drag of a template over the slots, a finger's included,
  shows the templates from the slot under it towards its old slot, up to
  the first empty one, sliding one slot over, and the release writes each
  move as its own MoveTile with its own claim, ordered so each lands on a
  slot already left, the dragged one first stepping aside to the lowest
  empty slot when the slide is a rotation (`menu.Reorder`); a drop on an
  empty slot moves it alone, and Esc puts everything back. Left-drag, right-drag and ctrl + right-drag of one move,
  copy and link it as of any tile, a right-drop on a shell or a raw text
  pastes its reference and the trashcan deletes it, so the strip behaves as a copy buffer. A click opens an ephemeral copy:
  the copy is made on the scratch grid first, deep as every copy is (a
  shell's naming the template's tmux), and the visit descends into it, for
  every kind, so the template's row, preview included, is never touched.
  The copy swatch released over a tile, a content pane, a pane inside a
  workspace tile, an ephemeral visit's pane or a shell copies that row onto
  the templates grid by `rpc.CopyOf`'s rules, the ghost showing the verdict;
  released anywhere else it does nothing. Dragging a tile into the strip is
  not a gesture. A view whose strip is open lists the templates grid, so
  the node watches it only then.
  The templates are this node's on every menu, a far node's grid's included,
  from the handshake; the templates grid opened as a place reads as the
  strip does; a copy onto the scratch grid shares a cell, as a visit made there does,
  so two clicks on one template both land. A click on the copy swatch does
  nothing, the menu stays open after a drop on it, and since it is always
  in the strip the fold toggle shows whenever the primitives do.
- Agents reach the node through the MCP API (2026-10-15): `/mcp` on the
  web API, Streamable HTTP, the web password as a bearer beside the cookie,
  and no build gate, since no page is behind it. It decodes onto the one
  router (`internal/mcpapi`): every write reads first and claims what it
  read, every refusal is a tool error with the router's reason, and a tile it
  creates or copies with no cell named lands at the first free cell
  (`store.FreeSlot`), a template at the lowest empty slot. It
  exposes no shells and no config (Joe, 2026-12-19, of the limits no
  shells, nothing written to disk and no destroy from the trash: "let's
  lift all but shells. for both sets.", reversing 2026-11-22's "Let's keep
  these limitations though");
  `docs/mcp.md` is the contract; `read_grid` with the id `templates` reads
  home's templates grid (2026-11-09). Its direct-access tools are what any client
  can ask the node (Joe, 2026-12-19: "this set should essentially be full
  api access that any client gets"), less what is a screen's own (its
  pane tree, captures, visits, cookies, the content token), which `look`,
  `take`, `release`, `press`, `wheel`, `type` and `key`, the sessions' tools, reach on the screen. It has twenty-two tools (2026-10-18,
  2026-11-22, 2026-12-19): `sessions`, `look`, `take`, `release`, `press`, `wheel`, `type`, `key`, `sources`, `read_grid`, `read_tiles`, `find`,
  `write`, `create`, `set`, `rename`, `move`, `copy`, `delete`, `select`,
  `disable` and `dump`,
  and every write
  takes a list and answers a verdict per item in order, each item its own
  write with its own claim, a refused one stopping none after it. `write`
  is the one content write (Joe, 2026-12-19: "rename tools as you see
  fit"), a body, an address or a layout, each only on the kind that holds
  it, a link's target's kind through a link, and a layout is built in the
  client's own types, every place read through the router and one the
  owning node cannot name refused (`pane.EncodeLayout`); the store takes
  only a layout on a workspace tile (`panelayout.Valid`). `set` writes
  framing, a text's scroll and mode, the content zoom or the freeze, one
  operation per item as `rpc.OneOperation` holds, the freeze alone
  claiming, as the decisions above have it. `sources` answers the roster
  and each source's standing health, what a stream opened now is first
  told (`namespace.Standing`), asking no source, and no secret. `disable`
  is the health notice's Disable button, a connection only. `dump` reads
  what Dump logs writes, filtered and bounded (200 records unless it asks,
  at most 2000 and 512 KiB), the web password and its cookie cut where a
  record spells them, and a standing take's lease (`Server.DumpRecords`),
  and writes no file. `delete`
  moves a tile to the trash and refuses one already there unless the item
  says `destroy`, which destroys it as the trashcan does and is refused
  outside the trash, so no delete destroys by accident and none skips the
  trash; the store, which knows where a tile is, decides
  (`store.destroyRefusal`, 2026-12-19). `create`
  makes a text, url, door or workspace tile as the + menu does, a text
  through `write`'s own create, and a file or a directory on a
  directory's grid by the swatch's request (`menu.DiskCreate`), refused
  where the swatch's drop is (`menu.DropOn`), and refuses a shell (Joe,
  2026-11-22: "The MCP server should be able to do everything I can do";
  2026-12-19 lifted the file and directory refusal), and takes an exact cell (`at`) and a shape (`w`, `h`), which
  the node validates as it does a create from the + menu (Joe, 2026-11-22:
  "An agent should be able to specify the placement and shape as well.
  Subject to validation of course on the server"). A session answers only where the user is
  (2026-10-18): `sessions` lists every screen showing the node, newest
  change first, each with its workspace tiles and its panes' places, grids and
  focus, and marks yours the one holding the agent's shell live; it chooses
  none, and no screen is an empty list. What a grid holds and has selected
  is the grid's, from `read_grid`, so "here" is a focused pane's grid or
  workspace tile and "these" is that grid's selection; `read_tiles` on a workspace
  tile answers the panes its layout holds, decoded by the client's own
  decoder (`pane.DecodeLayout`). A new tmux carries
  its key in `GRIDWELL_SHELL`, Claude Code sends it as `X-Gridwell-Shell`,
  and the shell API, the one place a socket and its session are both in
  hand, joins the two (`Server.ShellHolder`).
- A connection the user disables, from the Disable button on its health
  notice, stays disabled until the node restarts. It is held in the node's
  memory only, never in `server.yaml` or
  `gridwell.db`, nothing tries it meanwhile, and it reads as dark, with no
  notice standing (2026-10-09). Disabled is a verdict, not an outage: the
  router refuses a write to it with `gwerr.SourceDisabled`, which the client
  drops without parking or retrying (an optimistic one silently), and every
  grid it serves is stamped `writable=false`, `accepts_tiles=false`, each
  row `read_only` with the reason, so an edit is refused before it is typed;
  a merely-down source keeps parking writes in the outbox (2026-10-09).
- The web API always has a password (the minted 0600 `web-password` file;
  delete it to rotate). The connection API is a 0600 unix socket, never
  TCP. Its `server.yaml` key stays `federation:` and its file stays
  `federation.sock`: an existing `~/.gridwell` already has them written down.
- The node serves a page file's page through its content API
  (2026-11-07), and every other file's bytes as
  `application/octet-stream`, which no browser runs (2026-11-08): a GET or HEAD of `/content/<token>/<qualified tile id>`
  streams the file in chunks as it is read, with its media type, `nosniff`,
  the sandbox CSP and its `Content-Length` when its size is known, and
  honours one byte range (`Range`: 206 with `Content-Range`, 416 past the
  end, a list of ranges answered whole), so a video plays and seeks as it
  arrives and no page is held whole (2026-11-08); nothing else: no subpath,
  no POST, no other request header carried. A permission the disk refuses
  answers 403.
  The token in the path stays, because the desktop's url views run in their
  own partition and cannot present the web cookie, and it is never
  interchangeable with the cookie. ServeContent is the bytes, or one range
  of them, the size and media type of one tile's page and crosses a
  connection, so a far node's image opens
  here. `serves_page` is the one flag that says a url tile's page is the
  content API's, and only a url tile carries it.
- A place URL is a reference (Joe, 2026-11-08): a GET of one whose
  `Accept` does not lead with `text/html`, carrying the web password as a
  bearer or the cookie, answers what the place names: a text's body
  (`text/markdown`, a file that is not markdown `text/plain`), a url's
  address (`text/uri-list`), a page's bytes through the content API, a
  door or a grid as `read_grid` answers it and any other tile as
  `read_tiles` does (`mcpapi.Reader`); a browser's navigation still gets
  the client. The path is read by `pane.DecodeURL`, the client's own
  grammar, never a second parser. Like the content API it is outside the
  build gate: a tool's read names no build. The MCP instructions say how
  to read one, and docs/mcp.md says the same words. A read with no
  password that is not a browser's navigation (`browserNavigation`) is
  answered 401 with a plain message naming the MCP API, preferred, then
  the bearer, never the login page (Joe, 2026-11-18; `passwordRequired`).
- A paste into a shell is one verb, `PasteShell{tile_id, tile_ids,
  origin}` (Joe, 2026-11-08), which the web and connection APIs decode
  onto the router and the MCP API does not expose. The node owning the
  shell's tmux answers it: its router refuses a row of another node
  (`paste.Refusal`), reads the rows and spells the text
  (`paste.Text`): a file or a directory its absolute path, any other
  tile its reference under the client's origin or, with none, as a far
  node is sent none, under its own web address (`paste.BindOrigin`),
  which a shell on its machine reaches; each word single-quoted where a
  shell would split it, space-separated, no newline. Home types it with
  `tmux send-keys -l`, attached or not, so a frozen shell takes a drop; a
  tmux that is not running is refused and none is started, since a paste
  is not an open. The files refuse it and a connection forwards it.
- A url tile opens its own address, and a link followed inside a live page
  navigates that page (2026-11-07, reversing the site pages and address
  rules of 2026-10-25). A link that opens a window opens its address in a
  pane below. A link out of a live tile, a rendered text's, a shell's or
  a page's window, whose address is a reference under the client's own
  origin opens the place it names in the pane below, never a page of the
  client, and makes no visit; a workspace tile's place enters the window
  from that pane, as its descent does; any other address, a far node's
  web address included, opens as a visit (Joe, 2026-11-16, `paste.Place`).

**Experience**

- A pane's place is one stack of frames. Descending through any door
  pushes; ascending pops. The URL and the layout blob encode the stack; the
  crumbs project it. The workspace level is the one second axis.
- Every stacked level stays alive. Descending into a workspace tile parks the
  outer level; resources close only when the pane closes. One live surface
  per content tile — opening it elsewhere takes over.
- Descent goes live. The frozen preview is what a tile looks like from
  outside; entering a url reopens it, entering a shell reconnects. One
  owner decides (`shellconn.DecideAutoLive`). The freeze gesture is the
  standing exception, for url and shell alike: it is a screenshot, so the
  tile keeps that preview, the address and the tmux keep existing, a
  copy taken while frozen keeps the copy, and only the reconnect clears it
  (`shellconn.DecideGoLive`). A live shell whose stream drops, the socket
  breaking with nothing said by the node, as a sleep breaks it, keeps the
  terminal's last frame as its preview, as a park does, and rejoins when
  the node's event stream opens, the one signal that the node is back,
  through the descent's go-live; a frozen one does not, nor one whose tmux
  is gone, nor one another screen took over (Joe, 2026-11-13: "A live
  shell should rejoin of course. A frozen one should not.";
  `shellconn.DecideEnd`).
- A live tile's preview is written while someone needs it (Joe,
  2026-12-20, chose "Only while someone needs it": "When another screen
  shows the tile, or an agent reads it, the screen holding it live saves a
  fresh preview on change, at most every few seconds."). The node derives
  the need from the views it holds (`subscription.needOf`): a tile a
  session holds live (`ViewPane.live_tile_id`) is needed while another
  open session draws its preview, on a grid it previews
  (`SetView.previewed_grid_ids`: a pane's grid or a door's child, never a
  crumb's) or as a link's target, a far node's share included, and the
  node tells the holder each change of the set on its stream (`Needed`).
  A page's live surface is per screen, so two screens can hold one url
  tile live; of the holders it is needed of, the one whose view changed
  last writes.
  While needed, the holder writes a capture on a change, at most every
  `cadence.PreviewNeededMs` (`pane.Fresh`): a page's change is a frame it
  presents (main's frame subscription), a terminal's is its output; an
  idle one writes nothing. It is the capture write, no claim and no bump,
  and a frozen tile is not live. `read_tiles` with preview asks the
  holding screen for one capture (`sight.Capture`), bounded, and says
  which picture it answered (`preview_from`). A pane on the holder's own
  screen is the mirror's (`pane.Mirrored`).
- A file whose name renders as nothing shows its file information
  (Joe, 2026-11-08). Its preview in a directory is its size, as `ls -h`
  spells it, off the stamp, and the type its extension says
  (`rpc.ExtensionType`), so a listing reads no file. A descent asks
  `ReadContent{info}` and shows the inode's facts and the type sniffed
  from its first 512 bytes; see more opens the hex view beneath, which
  asks the content API for 64K at a time by range as it is scrolled.
  Read-only: nothing edits the bytes. Any other file reaches its file
  information by the i button beside the rendered/raw toggle. The info and
  hex modes are the row's text mode, so a file reopens as it was left
  (`textedit.DecideDescent`, `client/fileinfo`). A file's information is
  read when it is opened and never cached for a dark source.
- Content nothing here holds, from a source that is dark or disabled, is
  drawn as one muted mark, a cloud struck through, centred, with no text
  (Joe, 2026-12-20: "re uncaches tiles how about a generic offline icon
  instead. no one wants to read all that ai generated text"). One verdict
  decides (`cache.HeldOf`, `cache.Cache.Body`): bytes held, an empty body
  included, are drawn; not held from a source that answers is loading and
  draws nothing; a dead link keeps the dead look. A text's body on its
  grid and in a pane, focused or not, a workspace tile's layout on its
  grid and a file's information in its pane wear it, a link its target's;
  no overlay or editor stands over it (`cache.Held.Editable`), and the
  read the source's return asks replaces it with no gesture. `look` says
  `dark` on the pane and the tile; `read_tiles` answers that id's refusal.
- An agent looks over the user's shoulder (Joe, 2026-12-19: "I want it to
  be as if the agent was able to look over my shoulder and even take over
  when I ask it to. that includes all actions I can take and see all the
  things I can see."; "no looking does not require taken state. can be done
  anytime without permission."). `look` answers any open screen's sight, no
  permission asked and nothing shown on it: the page's own records of its
  last paint (`client/sight`), never the e2e hook, and no picture of the
  screen (Joe, 2026-12-20: "you dont need to even TAKE screenshots. ...
  previews are screenshots. I know you wont have one of all the tiles
  together, but you can read the correct state of the workspace and have
  the whole picture."; "remove."): what a tile looks like is its preview,
  which `read_tiles` answers with its size, and a point in a live page's
  preview maps to the live rect `look` gives its pane. It rides a command on the
  session's newest stream, answered by the web API's `Answer`, which no
  namespace carries, so the connection API cannot reach it; the waits are
  the node's in memory beside the view (`subscription.Book.Command`), and a
  stream that closes first answers that the screen went away. Taking a
  screen over asks first (Joe, 2026-12-19: "for all session based tools
  (takeover) it should always ask enforced by the client. ... I should see
  a pop up on my screen which says _____ wants to takeover. the agents
  should provide its name. I should approve or deny."; "the second set
  will always show an orange box around the whole screen. so it needs some
  state change to take and release control."; "any screen is good. input
  takes back is good. no timer is fine."). `take {session, name}` puts the
  popup on that screen, a modal, so live views park under it, and waits;
  only the user's own press on Approve or Deny answers it, through
  `SetControl`, which no namespace and no MCP tool carries and the web API
  refuses to a bearer. Approved, the agent gets a lease, one agent holds a
  screen at a time, and the box stands exactly while it is taken, drawn by
  the page and, over native url views, by four strips main keeps topmost
  (`CH.setAgentBox`). The control state is the node's, in memory beside the
  view (`subscription.Book`), never stored, like a disabled connection: no
  timer ends it; `release`, the screen's last stream closing (at once) and
  a restart do, and the user takes it back with Esc, Take back on the
  circle's menu, a press on the box's label, or any press or key of their
  own, a press main hears on a live view included, which then acts as it
  always does (`sight.Hold.TakesBack`). An agent holding a screen acts
  with the user's own input (Joe, 2026-12-19: "same input is good."):
  `press` and `wheel` carry the lease and a target, `type` and `key` the
  lease, and the page plays each as the mouse's or the keyboard's events
  into its own handlers, one command at a time
  in order, answering with the sight once nothing is in flight
  (`sight.Busy`, which the e2e idle hook reads too). Its press is the
  agent's, a third device beside the mouse and a finger, fixed at the
  press (`dragdrop.Agent`), and the device axis holds it to the mouse's
  one action but where shells are (Joe, 2026-12-19: "let's lift all but
  shells. for both sets."): its right-drop onto a shell is refused
  (`dragdrop.AgentNoShell`), told as every refused drop is, and its press
  on a live terminal reaches the pane, never the terminal. A drop the
  user would be told is refused is the command's refusal. Its keys go to
  the keyboard's owner through that owner's own path, an input's text, the
  raw editor's edit, which its save claims, or the canvas's handlers, and
  are refused while a live terminal holds the keyboard, as shells are
  (`sight.KeysRefusal`); its own Esc acts as Esc does and ends no take.
  In the desktop app a live page takes the agent's input as it takes the
  user's: a press or a wheel that starts on a page on screen, and every
  move and release of that press, and its keys while the page owns the
  keyboard, are injected by main into that view (`CH.agentPointer`,
  `CH.agentKeys`, `agentinput.ts`), never the root's webContents, which
  holds no view, so no injection reaches the page's own controls. Main
  tells its injection from the user's input by injecting it
  (`WebviewRegistry.inject`, the input event fires within the call): the
  agent's press moves pane focus as any press does and takes nothing back,
  a right-drag it makes is followed by its own injected moves alone, and
  the user's press on the page takes the button and the screen back. A
  browser reaches into no page, so there its keys to one are refused.
  Only the user's
  own press answers a take-over or takes one back: an agent's on Approve,
  Deny, the box's label or Take back does neither. The user's press or
  key during a command takes the screen back first, and the command
  answers taken back; that, or the agent's call ending, cancels what it
  had in flight by the Esc path (`gesture.Escape`), so a half-done drag
  snaps back, and the user's moves while the agent's button is held are
  not its drag's (`sight.HearsPointer`).
- An ephemeral visit is a tile with no home grid and no other difference
  (2026-10-20): a visit writes its address, title, freeze, name and content
  zoom wherever its row is, and offers the freeze gesture and the rename
  (`urlview.WriteAddress`, `urlview.Writeback`, `contentzoom.Decide`,
  `barslot.Decide`, `bartitle.Decide`, none of which decides a write from
  whether a row is ephemeral). Ephemeral means retirement only, which the grey border and
  the title's "— ephemeral" say, and retirement is the trash (Joe,
  2026-11-20: "Can you [move] it to the trash can so I can get back
  there?"; chose every closed visit, shells included, the tmux running
  until the tile is destroyed from the trash). The row is deleted when the
  visit ends and nothing holds it, no other pane, on screen or parked, and
  no workspace tile's layout, which the node checks (`store.DeleteTile`),
  and a delete of a visit is any delete: the row moves into the trash's
  month grid with its id, version and content, a door with its grid, where
  it is an ordinary tile, whoever closes it, the client, the boot sweep or
  the reap of a destroyed workspace tile's visits. The delete rides the
  row's save chain behind every write on the row and claims the row as
  they left it (`outbox.SaveQueue.EnqueueAfterHolds`).
  A new workspace tile's capture keeps a pane on a visit as it is, so the
  workspace shows exactly what the window showed (Joe, 2026-11-18: "They
  should be captured too. Everything should look exactly the same."). A
  layout is written in its workspace tile's owning node's frame, so a pane
  whose place passes through frames that node cannot name is respelled from
  the first frame it can and never dropped, and one it cannot name at all
  opens at that node's home (Joe, 2026-11-22: "Each pane as a path to RTB.
  So just pick up the address for the layout from RTB."; `pane.Stack.Respelled`).
- A crumb is its tile (Joe, 2026-11-10: "That behavior should be
  consistent"; Joe, 2026-11-11: "for every kind: text, shell, grid and
  workspace alike"; Joe, 2026-11-18: "It should right-click out to make a
  copy (or paste into a shell or text file). Exactly the same as ephemeral
  tiles. Exactly the same as tiles in the menu."; Joe, 2026-11-19: "No,
  left-click or any crumb should not move or delete it. Only right-click to
  copy (non destructive). Yes, the workspace tiles (bands) should right drag
  too. Tiles are tile. Yes, any snap-back that is a denial of my request
  should say why. ... Consistency consistency consistency.", and of a
  visit's crumb, "Right button only, all
  crumbs"; Joe, 2026-11-19, of a visit kept: "The user experience should be
  that what was ephemeral is now persistent. And the pane stay as-is and I
  don't lose changes"). Every crumb in the bar standing for a tile
  (`pane.NavCrumb.SelectTarget`), a door's, a link's, a content tile's, an
  ephemeral visit's the same as any other, the current one included,
  wherever it sits in the place, and every level's boundary band, an outer
  level's too, since a copy, a link or a paste reads the row and not the
  parked tree, right-drags as the tile it is, from the grid it sits on,
  through the one drag and its verdicts (`dragdrop.DecideDrop`,
  `wsbar.RouteClick`): onto a grid it copies, deep as any copy, a visit's
  aside, with ctrl it links, onto a shell or a raw text it pastes its
  reference, and the pane keeps showing it. Nothing is deleted from the
  bar and no crumb left-drags: a left press is the crumb's click, the +
  stays a + while a crumb is dragged rather than turning into the trashcan
  (Joe, 2026-11-19: "Do not show it"; `barslot.ModeTrashcan`), and a
  crumb's drag released over it is refused with "a crumb's drag copies; it
  does not delete",
  told as information and written under the no-entry badge, as every told
  refusal is (`dragdrop.CrumbNoDelete`, `dragdrop.Told`). A visit's crumb
  right-dragged onto a grid moves the visit's row there, so what was
  ephemeral is persistent (`dragdrop.KeepsVisit`): the move claims the
  placement as every move does, and the row keeps its id, its content,
  preview, framing and tmux, a door its grid with everything on it and a
  workspace tile its layout, so nothing unsaved is lost, since the row's
  save chain is by its id. Once the move lands the visiting pane's place is
  re-rooted under the destination pane's, the frames from the row's up as
  they were and a live surface kept, so the pane shows what it showed, and
  the grey border goes because the row's grid is no longer the scratch grid
  (`nav.visitMoved`, `pane.Stack.RelocatedOnto`). A workspace tile's visit
  is an open level, whose panes stay as they are: the level follows the row
  to its grid, where a close-all ascent re-anchors and whose glyph the root
  crumb wears (`pane.Levels.Moved`), and leaving lands where it did.
  Nothing is retired: a sibling pane on the row keeps its place, and its
  ascent or leave retires nothing. Dropped on a far node's grid it is
  refused with "an ephemeral visit does not move across a connection",
  told as information (Joe, 2026-11-19; `dragdrop.EphemeralNoFarMove`).
  A right-drop of it onto a shell or a raw text pastes its reference and
  it stays a visit. The move reads the row, never what a copy of it would
  become, so a visit whose copy would land as a link, a link's, a door's
  onto a directory, a door's whose grid takes no tiles, moves as that row's
  left-drag from a grid moves (Joe, 2026-11-20: "If I drag from a grid,
  from the menu, or from the nav, the answer should be the same."). A
  ctrl + right-drag of a visit links to it as any tile's does, and once the
  visit closes the link leads to the tile in the trash (Joe, 2026-11-20:
  chose to allow the link, since a closed visit goes to the trash). A
  press that never becomes a drag is the crumb's click
  (`wsbar.Hit.Bare`): on the current crumb nothing, on any other an ascent
  to it, and on a level's band its own, left leaving to that level and
  right renaming it.
- Shells ride the web API: a WebSocket at `/shell`, same cookie, same
  origin. Every host with the web client has shells — a phone reaches them
  through the browser, like everything else. The only thing that turns
  shells off is the node (`disable_shells`).
- A live shell on a phone has a key pad (Joe, 2027-01-01: "add a new menu to
  shell panes to the left of the * button to send commands difficult with
  phone keyboard. such as escape and ctrl-c. like how the info button is to
  the left of the A on file panes"; "just on phones. open until i close it.
  arrows and tab is a good addition. give me zoom in and out too"). Its
  button is the info button's place, one verdict for both
  (`barslot.DecideBeside`), shown only where the page's pointer is coarse
  (`caps.Caps.Coarse`) and the focused descent's shell is live. The pad stays
  open over a usable terminal, a tap on it included, until the button's next
  press or until the button goes: another pane focused, an ascent, a freeze,
  the shell's end. A key goes in as a typed one, through xterm's own input,
  to the shell the pad was opened for or to none, and the terminal keeps the
  keyboard; A− and A+ are the content-zoom chord's steps. The keys and their
  places are one table (`shellconn.Pad`). An agent's press on the button or a
  key is refused, as shells are (`dragdrop.PadRefusal`).
- A shell tile names a tmux: its own id, or for a copy the tmux its
  source named (`rpc.ShellTmux`). Any number of tiles may name one
  tmux; at most one is live, and going live on another takes over
  (close and reopen; within one tile the terminal moves). A tmux no tile
  has a preview of was never started, and whichever tile opens it first starts
  it; a started one that is gone is never recreated behind a preview. The
  tmux dies when the last row naming it is destroyed. A shell copied
  across nodes lands as a link (2026-10-01).
- Session-ephemeral: the pane tree, each pane's focused tile (the keyboard
  target a plain click lands on, `pane.SessionState.Selected`; not the
  selection, which is a node fact), the level stack, and, outside a workspace
  tile, the outer frames' viewports. The durable home for a
  layout is the workspace tile, and inside one every frame's viewport is part of
  it (2026-10-14).
  Inside a workspace tile the focused pane and the zoomed pane are part of the
  layout the tile keeps, written with it on every change, so a workspace
  reopens on the pane it was left on; the focused tile is
  session-ephemeral only outside a workspace tile (2026-10-14,
  `pane.LayoutFingerprint`).
- Left-drag moves, right-drag copies, ctrl + right-drag links — the
  modifier flips the right button from copy to link, in the namespace the
  drop lands in or across one. Across a connection a left-drag links too,
  because there is no move across one; between home and a directory a
  Gridwell tile moves, since the Gridwell layer is one space (2026-11-08).
  Over a shell or a raw text the right button pastes and the left is
  refused (2026-11-16). A crumb in the bar standing for a tile right-drags
  as that tile, a visit's moving the visit onto a grid, and never left-drags (Joe, 2026-11-18, 2026-11-19). A right-drag of a directory's door links, because a directory never
  copies (2026-10-20), and so does any file's onto a Gridwell grid, because
  nothing is converted between the disk and Gridwell (2026-11-08). Dashed means link; deleting a link
  unlinks. Ctrl or cmd + left-click descends in a new pane split below —
  the same split a link out of a live tile opens — in any pane; macOS
  reports ctrl + left as a right press with ctrl held, so a ctrl or cmd
  right-click on a tile that never becomes a drag is the same gesture
  (2026-10-09, `gesture.SplitNav`). A press that
  crosses the drag threshold is a drag, even if it drops on its own cell:
  it snaps back and is not a click
  (2026-09-30, `dragdrop.DropRejected`). Esc cancels any drag in flight:
  everything returns to where it was at the press, and the release is a
  no-op (2026-10-01, `gesture.Escape`). A drag or a trashcan drop on a
  selected tile acts on its grid's whole selection, and on an unselected
  tile on that tile alone, leaving the selection be: the set keeps its
  layout, one offset for all, and is refused whole when any tile would land
  on a cell the set does not vacate; each tile is its own write with its
  own claim, so a stale one is refused and snaps back alone
  (2026-10-15, `dragdrop.CarryOf`). Every refused drop is told with its
  reason, and written under the ghost's no-entry badge where the preview
  can know it: a taken cell, a grid that takes no new tiles, a grid that
  does not move tiles, a pane that takes no drop, and of a + menu swatch a
  file or a directory released outside a directory ("a file is made in a
  directory") or on one that cannot be written ("this directory cannot be
  written"), and a door whose source will not open, in the words its click
  says (`sourcehealth.ClickNotice`), each told as information, a blue
  notice (Joe, 2026-11-20: "All the reasons should be blue notification
  bars at the bottoms."; `menu.DropOn`); only a drop back on its
  own cell, a release over no pane and the copy swatch released over no
  tile say nothing (Joe, 2026-11-19: "any snap-back that is a denial of my
  request should say why"; `dragdrop.Told`).
- A right-drop onto a shell or a raw text pane pastes (Joe, 2026-11-08,
  2026-11-16): a release of a right-drag or a ctrl + right-drag over a
  shell, its tile on a grid or its live pane, or over a pane descended
  into a text shown raw, pastes what the carry names and moves nothing;
  only a menu template, a bare click and the trashcan stand above it
  (`dragdrop.DropPaste`). A left-drop there is refused with "only a
  right-drag pastes; a left-drag moves", since a paste leaves the tile
  where it is, as a copy does (`dragdrop.PasteNeedsRight`); a finger's
  drag is a left-drag, so a finger never pastes. Into a shell its tmux
  types it, and it lands when every carried row is of the shell's node,
  refused otherwise with "<name> is not on the shell's node", which the
  ghost reads from the ids alone. Into a text the client inserts every
  row's reference, a file's too, since a reference is what a click opens,
  at the release, as words of their own, through the editor, so it is one
  undo step and the save claims the version (`paste.Text`,
  `textedit.InsertWords`). A text tile on a grid and a rendered, info or
  hex pane take no paste; a text that takes no edits refuses with its
  reason (`paste.TextRefusal`). Every refusal is told and written under
  the no-entry badge; a paste that lands outlines the shell or the text.
  A paste that lands moves pane focus to the pane it landed in, and the
  keyboard's owner follows (Joe, 2026-11-20: "When I drop a tile into a
  pane that can receive it (text or shell) then I want the focus to move
  there too.").
- A finger does not move or delete a file (2026-11-08): on a touch press,
  a file or a directory dropped on another directory's grid, a rename
  across directories, or on the trashcan is refused with the reason ("a
  finger does not move or delete a file; use a mouse"), the ghost wearing
  the no-entry badge with the reason under it and snapping back, nothing asked of the node, because
  a stray finger should not reshape the disk. A finger still places and
  resizes a file within its grid, copies or links it, creates from the +
  menu, and does anything to a Gridwell tile wherever it sits; a mouse does
  all of it (`dragdrop.FingerNoFile`, the press's `DropInput.Touch`).
- A finger is the browser's where the browser has the press (Joe,
  2026-12-06). In a text shown raw and a live shell one finger places the
  caret, selects or scrolls, with no right-button form ("Browser's"); two
  fingers still reach the gesture machine (`touchgest.OverlayClaims`). On
  the circle menu, the entry modal and a rendered text a finger taps, and
  has no right-button form ("Browser's"). Shift + left-drag's band, ctrl or
  cmd + click's split below and ctrl + right-drag's link have no finger
  form ("None"). Every other finger gesture there stays as it is ("Leave
  as is"): on the circle menu, the entry modal and a rendered text a drag
  and a two-finger tap are the browser's, and a pinch does nothing, since
  on a phone the browser's pinch zooms the page (Joe, 2026-12-17: "when I
  punch in a browser on the web ui sometimes it zooms the grid. sometimes
  zooms the *page*"); in a live shell a
  two-finger tap ascends where the middle button is the terminal's, and in
  it and a text shown raw a pinch does nothing where the wheel scrolls. The
  device axis enters each as decided
  (`client/touchgest/deviceaxis_test.go`, `browsers`, `nothing`, `asToday`).
- A link is a path, and a link broken at any hop — a namespace this node
  does not declare, one a node further along the chain does not declare, or
  a target its namespace says is gone — is dead: greyed, inert, still
  labelled, still deletable. It is a state, not an error — nothing is asked
  for it and nothing is said about it (`gwerr.DeadLink` is the answer,
  `client/deadlink` the verdict). A gone key listed again is live again under
  the same id. Dead is not dark: a root that
  cannot be read right now and a declared connection that will not answer are
  health, and they come back. Nor is dead always forever: a retired
  connection name never returns, but a namespace merely undeclared is live
  again the moment it is declared again. `client/deadlink`.
- One bar, at the bottom of the window, always visible, riding the focused
  pane: it spans that pane and slides under it as focus moves, inside a
  full-width row reserved once, so no pane ever resizes. Panes end at that
  row's top edge; a left click on the background beside the bar focuses
  the most recently focused pane of the column above it, that recency being
  part of the session's pane focus (2026-10-09, `wsbar.BandFocus`). A crumb
  click ascends, and a right-drag of one is its tile's (Joe, 2026-11-18);
  middle-click is the in-pane shortcut.
- A click lands on what it hits, in any pane, and pane focus follows in
  the same press (2026-10-02, reversing 'moves focus, nothing else'). No
  press is focus-only. Typing goes to exactly one surface, the keyboard's
  owner, and it is a function of state, never of history (Joe, 2026-11-17:
  "What should happen in all cases should be CRYSTAL CLEAR"): an open
  input, the rename input or the entry modal's, while it is open;
  otherwise the focused pane's surface, the raw editor of a text shown
  raw, the terminal of a live shell, the page of a live url view that is
  not parked; and for everything else, a grid, a rendered, info or hex
  text, a frozen or parked tile, a pane with nothing live, the canvas. The
  owner is derived once (`gesture.Keyboard`), applied in the page by one
  function at every press and at every draw that changes it
  (`applyKeyboard`, the only code in `client/wasm` that focuses an
  element), and made true in the OS by main, which the page tells
  (`setKeyboard`) and which never raises a window the user left
  (`WebviewRegistry.applyKeyboard`, the only call in main that focuses a
  webContents). An input ends on Enter, on Esc, or on any press outside
  it, a press main relays from a page and an ascent included, and the
  press commits it as its blur does, onto the row it was opened on.
  Nothing else moves the keyboard: a focus that lands on any other surface
  with no press behind it, a page's own grab or a Tab, is put back; a blur
  to nothing, a phone dismissing its keyboard, stays until the owner
  changes or the next press. Esc reads the owner, not the element the key
  reached. A press over a live url view is heard
  by main on the view's webContents, from every frame of its page, an
  iframe's included, and names its pane and point (`EV.press`), so it moves
  pane focus as any press does, whatever the page does with it; and a
  press's focus lands while a transition animates, only its gesture waiting
  for the layout to settle (`gesture.PressStartsGesture`) (Joe,
  2026-11-12). The right button acts where it was pressed. A right press
  over a live page is the
  site's unless it becomes a drag (2026-11-06): a right-drag that starts
  anywhere over the view is the pane gesture it would be on the canvas, on
  every platform, and a release without a drag hands the page its own
  `contextmenu`, held from the press where the platform fires it there
  (`urlview-preload.ts`). Gridwell pops no menu of its own over a page; the
  circle's right-click is the pane's menu.
- A left-drag on a pane boundary resizes it. A press grabs at most one
  divider per axis, so at the corner of three panes it grabs both and the
  one drag moves both: two ordinary resizes sharing one gesture, rather than
  a gesture of its own. `pane.GrabDividers`.
- A right-drag from a pane's edge splits it. Inside a workspace tile the outline
  at the window edge is part of the pane it borders, so an edge is as easy
  a target as an interior divider (2026-10-09, `pane.GutterPane`).
- A grid's framing is decided when the user frames it (2026-10-20). The
  stored zoom is the live zoom over the pane's overtake
  (`zoomtrans.Writeback`), and no size change (a window resize, a divider
  drag, a split) rescales a pane's live view, so a pane keeps showing the
  pixels it showed. A pane whose live view has not moved since it last
  settled writes no framing, whatever its size now: a split writes nothing
  from either pane, and the next pan or zoom in a pane writes the ratio at
  that pane's size. A grid's first visit writes nothing either, so the row
  keeps no framing until the user frames it. The settled view is the
  frame's: a navigation lands it, a framing write takes it, and a split's
  copy carries it (`pane.Frame.FramingWrite`). A boundary the user drags,
  an edge split's or a divider's, the corner grab, the crush and a finger's
  included, covers or uncovers and leaves every grid in the pane where it
  was on screen, writing no framing, and an edge split's new pane shows
  the part of the old view its rect covers, so the screen is the same with
  a boundary through it (Joe, 2026-11-24: "the new pand boundary to
  essentially "slice" the pane at the poine where it lands. So I see the
  same thing (no movement) but with a pane boundary in the middle."); a
  split of a pane inside a content tile showed no grid, so its new pane
  ascends and lands as any ascent does; a window resize and the split below a
  ctrl-click or a link opens keep the centre in the middle (Joe, 2026-11-22:
  "the original is then recentered which moves things out of view. i want
  it to stay put."; chose "Split and divider drag", and for the split below
  "Recenter as today": "You did not place that boundary, so the pane above
  recenters and what you clicked stays in view."; `pane.StayPut`,
  `pane.Tree.Reframe`).
- The wheel zooms the grid the pane shows, wherever the cursor is, a door
  included (Joe, 2026-11-20: "I would like zoom *through* a grid tile to
  stop happening. ... I would still like to be able to do it but with a key
  modifier. ... And in that mode we *only* zoom tiles not the grid."). Alt +
  wheel (option on macOS) zooms the grid inside the door under the cursor,
  its framing on the door's row, and nothing else, so over anything but a
  door, the bar included, it does nothing. Alt, because ctrl + wheel is
  what a trackpad pinch sends, shift is the select key, and ctrl and cmd
  are the split's. A finger has no alt, so a pinch always zooms the pane
  (`gesture.ClassifyWheel`).
- Pane closing is progressive crush: drag-through with red warning.
- The rendered view is a sanitized HTML overlay. Task-list checkboxes are
  the one interactive control; everything else is read-only.
- The rendered view colours code (Joe, 2026-12-07: "I would like syntax
  highlighting with color on rendered files."): a markdown fence or an org
  source block that names its language, and a file whose name
  `rpc.CodeLanguage` gives a language, which presents as `code` and has the
  rendered/raw toggle a document has, opening by the same rule. The page's
  highlight.js tokenizes (`markdown.Highlighter`), output holding more than
  escaped text and classed spans shows uncoloured, the theme's token
  colours ride the one rendered stylesheet (`markdown.codeTokens`), and the
  overlay, a pane's picture and a
  grid preview read one rendering per change to the bytes
  (`textedit.RenderedHTML`). Past `markdown.HighlightMax` bytes a document's
  code shows uncoloured. The raw view is unchanged and nothing is written.
- A rendered pane's picture holds no form control: a task checkbox is drawn
  by the one stylesheet, as the overlay's input is, because iOS WebKit
  paints an SVG image holding a control as nothing while it loads
  (`markdown.PictureXHTML`, 2026-10-16).
- A pane shows one document whether or not it has focus. The focused pane
  shows the cached bytes; everything else drawn from them is a picture of them (a wrap, a
  raster) keyed by `cache.BodyGen`, which every change to the bytes moves,
  an unsaved edit included, so no picture outlives the bytes it was made
  of. A slot's last picture stands in only while its successor rasterizes
  (`rasterprev.Cache`). A raster is held only while a paint draws it, plus
  `rasterprev.Allowance` of the most recently drawn others shed to their
  bitmaps, and is made again from the held bytes when its tile is next
  drawn (Joe, 2026-12-18: "why wouldn't we just cache the *contents* and
  render on demand?"). A pane's rendered overlay lays the document out at
  its raster's width, scrollbar gutter kept, so it wraps the same lines
  focused or not (`markdown.RenderedInset`, 2026-10-09).
- The browser's cookies and storage are host-local: one set for every live
  url tile. Nothing about them or networks crosses the wire.
- Modals center on the active pane.
- A client the node served runs the node's build: the web API refuses any call
  from another build, and the client shows one persistent notice with a
  Reload button and reloads only when the user asks (2026-10-07).
- An ascent keeps the door in view (Joe, 2026-11-09): "when I ascend
  from a grid ... I would like to automatically zoom to a center point
  such that my previous location is within view, at least 1/3 of the way
  into the screen." The grid's own view is landed, moved by the smallest
  pan that shows the door or content tile the pane came out of wholly,
  its center in the middle third of each axis, and zoomed out to fit it
  only when it cannot fit at that zoom (`zoomtrans.InView`). Every ascent
  takes it, the crumb, the middle click, out of a content tile and inside
  a workspace tile, and a row the landing grid does not hold, an
  ephemeral visit's, moves nothing. The landing is settled, so it writes
  no framing until the user frames the grid; inside a workspace tile the
  layout the ascent writes carries it. A resize moves nothing.

## Gates

`make check` must be green on every commit. It cannot see the native layer,
and that is where the worst bugs live.

| Gate | Sees | Run it when |
|---|---|---|
| `make check` | Go + TS logic; compiles wasm, executes none of it | every commit |
| `make check-electron` | the `WebContentsView` bridge under xvfb | the live url path, `webviews.ts`, the preload |
| `make check-e2e` | the full app as a black box | any `apps/desktop` change, anything under `client/wasm` or `web/`, the native layer, cross-seam behavior |
| `make check-web` | the browser-mode client: caps, touch, shells, and every control in `test/boundary/controls.txt` pressed by a finger and a mouse | `client/caps`, `client/touchgest`, `client/wasm/touch.go`, any control the page takes a press on, the browser-serving path and its shell API |
| `make check-connections` | the real binaries through a real ssh tunnel | the files and the dialer, the export, id routing; a dependency or toolchain bump — grpc, x/net, or the go line is every seam at once, so run it locally before pushing, plus the native gates for a desktop (npm) dependency |
| `make check-mac` | the url press specs on macOS, pressed by the window server's own pointer; CI's `macos-press` job | `webviews.ts`, the preloads, `forwardeddrag.ts`, a press or a focus over a live view; it runs only on a Mac or in CI |
| `make check-far` | a session of ordinary use on a far node's grids, over a direct hop and one delayed 100 ms each way: every gesture timed to its first paint, the session's own dump audited | anything a gesture draws, any read's order, anything that crosses a connection; CI runs it on every push |

Reading a trace by hand is not a gate (Joe, 2026-11-22: "Yeah, saying a
feature isn't done until it's observed is just relying on chance. It never
happens that a session requires that."). `make check-far` runs what that
reading was for: a scripted session on a far node's grids, through the real
connection with a fixed delay under it, fails on a refused call, a read
repeated with nothing between, an error notice, a pane dropped from a
layout, a gesture drawn on the press that paints over the bound, a gesture
that waits on the far node and is not listed in `far-session.json` (the
list is empty, held there by `TestFarWaitsIsZero`), and a change in the serial reads before a far grid's first
paint or in the saves of one text in flight. A behaviour the session does
not reach is a step added to it.

The Playwright gates run in parallel, every test still with its own app,
node and home: `GRIDWELL_E2E_WORKERS` workers, by default one per core but
one (one on macOS), each Electron worker on an Xvfb of its own that it starts
(`apps/desktop/e2e/display.ts`), so a run needs Xvfb on `PATH` and no outer
`xvfb-run`. A spec that bounds a time carries `@timing` in its title (or
`@far`) and runs in the timing project, one at a time, after the parallel one
(`apps/desktop/e2e/projects.ts`, checked by `projects.test.ts`). Name specs
to run only them: `make check-e2e PW_FLAGS="shell-drop text-paste"`; the gate
fails when no test matched. On CI the parallel project runs in shards, the
timing project, `check-electron` and `check-far` in a job of their own, and
`gates-ok` is the one check that says every gates job passed. Joe,
2026-12-20: "you can tell agents to run only the tests they think are
affected. you must run the whole suite before merging to main however."

If a change touches the native layer or the shim, `make check` passing says
nothing about it. Run the electron or e2e gate and add a spec. The gates rebuild at
start, and `check-e2e` and `check-web` then test the artifacts they copied at
that moment (`apps/desktop/e2e/runtree.ts`), so a rebuild beside a running one
cannot change what it tests; the other gates have no such pin, so still do
not edit sources while one runs. A flake rerun only counts against a freshly
built tree. A spec on `docs/flake-ledger.md` still gets a fresh look before
you blame a change.

A dependency or toolchain bump commits under the `deps:` prefix. A `deps:`
bump or a shim change names the gates it ran in its message: the bump touches
every seam at once, and nothing in `make check` executes the shim, so in both
cases `make check` alone proves little.

## Before you commit

- [ ] I named the mechanism (fix) or the one owner of any new fact
      (feature) in one sentence.
- [ ] I added no copy of an existing fact.
- [ ] A test fails before and passes after, across the seam.
- [ ] For a bug fix, the commit message says why it was not caught.
- [ ] `make check` is green; the native gates too if I touched that layer.
- [ ] A change to what a gesture draws, a read's order or what crosses a
      connection ran `make check-far`, and `far-session.json` changed with it
      only to name a wait and why, or to drop one that is now drawn.
- [ ] For a `deps:` bump or a change under the shim, the commit message
      names the gates it ran.
- [ ] No error is swallowed. Unacknowledged writes park in `client/outbox`
      and nothing user-made is dropped without a server verdict.
- [ ] Nothing the user can change lives only on the client.
- [ ] A new control the page takes a press on is a row in
      `test/boundary/controls.txt`, with its case in
      `web-every-control.spec.ts`.
- [ ] This is one logical change, and the comments in the files I touched
      are true and meet the comment standard.
- [ ] Things stay as the user left them.
