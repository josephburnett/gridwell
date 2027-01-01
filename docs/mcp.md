# The MCP API

An AI agent such as Claude Code reaches your Gridwell node through the MCP
API. MCP is the Model Context Protocol: the agent lists the API's tools and
calls them. The API does what the app does when you make the same gesture,
and refuses what the app refuses, with the same reason. This page is the
contract: the tools, what each does, and what each refuses.

## Connecting

The API is `/mcp` on the web API (`web.bind` in `server.yaml`), over
Streamable HTTP. It takes the web password as a bearer token:

```
Authorization: Bearer <the contents of ~/.gridwell/web-password>
```

The browser's login cookie works too. `gridwell serve` prints the line that
registers the API with Claude Code:

```
claude mcp add --transport http gridwell http://127.0.0.1:<port>/mcp -H "Authorization: Bearer <password>" -H 'X-Gridwell-Shell: ${GRIDWELL_SHELL:-}'
```

The second header tells the API which shell tile the agent runs in (see
Here and these). Keep it in single quotes: Claude Code, not the shell you paste the
line into, fills in `${GRIDWELL_SHELL:-}` each time it starts. Inside a shell
tile it is that shell's name; in any other terminal it is empty.

Delete the `web-password` file to rotate the password; the registration then
needs the new one.

## Addresses

Every tile and grid has an id, a path such as `k3x9a2b/12` (a tile at home)
or `k3x9a2b/laptop/m4q8z1c/7` (a tile on a far node, through the connection
named `laptop`). Every answer names tiles by that id. Pass it back exactly.
Grids and tiles are numbered apart, so a grid and a tile may share a
number; each argument says which it takes.

## Claims

A write claims what the agent read, as the app does. `read_tiles` and
`read_grid` answer a `version` (and, for a text body, `body_version`, or
`body_stamp` for a file's text). Pass it to a write and a change made since
you read is refused as a conflict; read again and decide. Leave it out and the
API reads the row and claims it as it stands now. A move claims where the
tile sits now; a delete claims its version and where it sits; a freeze in
`set` claims the freeze it read. `select` claims
nothing: it names the tiles it adds and removes, or clears, so the user's own
selects made meanwhile stand beside it. The rest of `set`, a framing, a
scroll or a content zoom, claims nothing either, as the app's own writes of
them do, and the last write wins.

## Lists and verdicts

Every write takes `items`, a list, and applies them in order. Each item is
its own write with its own claim, and the answer is one verdict per item, in
the same order: `ok` with the tile as the write left it, or the refusal, in
the same form as a refused call (see Refusals). A refused item stops nothing:
the items after it still run. `read_tiles` answers the same way, one answer
per id. A call is refused whole only when it is wrong as a whole, such as an
empty list.

## Tools

| Tool | Arguments | What it does |
|---|---|---|
| `sessions` | none | Every screen showing the node, the most recently changed first (see Here and these): its `id`, `label` (`desktop` or `browser`), when its view last `changed`, `away_since` when its stream has closed, the `workspace_tiles` it is inside, outermost first, and its `panes`: each one's `id`, place (`anchor` and `path`), the `grid` it shows, the `content` tile it is inside, and whether it is `focused`. The screen showing the shell you run in is marked `yours`. No screen is an empty list. |
| `sources` | none | The node's sources, as the + menu and the bar show them: home, the files and each connection, each with its id, label, root grid and the grids its + menu row offers (the files' roots, home's trash), and whether it is dark (declared, not answering now), disabled (switched off until the node restarts), told (its changes reach the node as they happen), waiting (a connection asked and not answered yet) or broken (its door will not open, and why); and home's grid, the templates grid and whether shells are off. Each source's `kind` is `home`, `files` or `connection`, its `id` the namespace `disable` names; `framing` is a root grid's, `detail` why it is dark, `live_updates_off` why its changes are not told. The health is what the node holds now, what a screen opening now is first told; nothing is asked of a source for it. The answer carries no secret: not the content token, the password or a path to either. |
| `read_grid` | `id`, optional | A grid's facts (`writable`: its text takes edits; `accepts_tiles`: it takes new tiles; `selection`: the tiles the user has in hand) and its rows, each the whole row `read_tiles` answers: id, kind, name, placement, version, for a link the address it resolves to and whether it is dead, and its framing, scroll, content zoom and freeze. A link answers its target's name and read-only, as a screen shows it, or, dead, the last name its target had; `find` answers a link so too, and matches it by the name it keeps: its target's, as this node was last told it. Its id, placement and version are its own. No id reads the node's home grid, and the id `templates` its templates grid (see Templates). |
| `read_tiles` | `ids`, `info`, `preview`, `bytes` | Read tiles by id, one answer per id in order: its whole row (placement, version, a door's framing, a text's scroll and mode, the content zoom, the freeze, whether it is a link, dead, read-only and why) and what its kind holds: a text's body (with body_version, the claim write takes), a url's address, the tmux a shell names, the grid a door holds, or a workspace tile's whole layout tree, in the shape a write of it takes. A link answers its target's content, or dead. info adds a file's information, preview each tile's preview picture as an image after the answer, labelled with its id, its size in preview_width and preview_height, and bytes a range of a file's bytes, at most 65536 at a time. An id that cannot be read, or has none of what was asked, is that answer's refusal, not the call's. The row's `framing` is a door's `{x, y, zoom}`, `text` a text's `{x, y, mode}` (mode `rendered`, `text`, `info` or `hex`), `content_zoom` absent for 1, `frozen` the claim `set` takes, `presentation` how a file's text presents, `page` a url whose page the node serves from a file, `stamp` a file's claim, `gone` a door onto a directory no longer on disk, `preview` whether it has a picture. `info` is the inode's facts and the type sniffed from the first bytes, as the i button shows them. `bytes` is `{offset, length}`, an offset below 0 counting from the end and a length of 0 the bound, 65536 bytes, one page of the hex view; the answer is the range with the file's `size` and `media_type`, as `text` when it is UTF-8 and `base64` otherwise, and a tile that is not a file is `not supported here`. A workspace tile's `layout` is `{version, root, focus, zoomed}`: `root` is a node, `{split: {dir, ratio, a, b}}` (`dir` `h` stacks `a` over `b`, `v` sets `a` left of `b`, `ratio` is `a`'s share) or `{pane: {id, place, frames, text}}`; `place` is the pane's place as a reference path (see Gridwell references), `frames` the same place level by level, outermost first, each `{grid, door, content, view}`: the first names its grid, each after it the door descended through, with its grid where it crosses into another namespace, or last the content tile the pane is inside, and `view` is where the pane left that grid, `{x, y, zoom}`, absent where it shows the door's own framing; `text` is a text's scroll in the pane, `{x, y}`. `focus` and `zoomed` are pane ids. A workspace tile never arranged has no `root`. |
| `find` | `query`, `scope`, `limit`, `grid`, `recurse`, `created`, `modified`, `content_changed`, `selected`, `kind` | Tiles whose name, body or address matches, everywhere this node reaches or within the namespace or id in `scope`. `id:<tile-id>` finds one tile. The filters narrow it and combine: `grid` keeps the tiles on that grid, and with `recurse` the grids inside its doors, to any depth (a link door is not followed); `created`, `modified` (any write: a move, a framing, content) and `content_changed` keep the tiles whose time falls in the range, `{from, to}`, each an RFC 3339 time such as `2026-10-17T09:00:00Z`, inclusive, either left out for open; `selected` keeps the tiles in their grid's selection; `kind` keeps the tiles of one kind, `text`, `url`, `shell`, `door` or `workspace`, and any other is refused. With a filter the query may be empty, and the answer is what passes, newest first, by the time it filters on, else by when each was made. The files match no text: a text query finds nothing in them, while `id:` and the filters do. Each hit names the doors it sits inside; `skipped` names every namespace that did not answer, the files as `<node>/~`. |
| `write` | `items`: `id`, `grid`, `body`, `address`, `layout`, `version` or `stamp`, `near` | Write tiles' content, a list of items applied in order, a verdict per item. An item with id names exactly one of body, address and layout and replaces it whole (through a link, its target's), claiming the version you read or, with none, the one on disk now: a body only on a text, an address only on a url that is no page the node serves, a layout only on a workspace tile, in the shape read_tiles answers it, each place read through the node and refused, with that pane's reason, where the node owning the workspace tile cannot name it. An item with grid and no id creates a 1×1 text tile there, born with its body, its name the body's first line, at the first free cell or at or below the cell named in near. The claim is a text's `body_version` (`body_stamp` as `stamp` for a file's text), a url's or a workspace tile's `version`; a layout as `read_tiles` answered it carries its own `version`, the claim when the item names none. An address is http or https, a bare host taken as https. A layout is `{root, focus, zoomed}` (see `read_tiles`); a pane names its place by `place`, a reference path or a whole reference URL (its host is not read), whose `x`, `y` and `z` are the view of the grid it ends on, or by `frames`, or both when they agree; a pane with no `id` is given the lowest free `p<N>`. Each frame is read: the first is a grid that answers, each door sits on the grid before it, a content frame is a text, url or shell and the last, and a view is a centre and a zoom above zero. A layout written as `read_tiles` answered it is the same bytes, and changes nothing. In a directory a new text is a Gridwell text over it, never a file. A new tile claims nothing. |
| `create` | `items`: `kind`, `grid`, `at`, `near`, `w`, `h`, `name`, `address`, `body`, `layout` | Creates text, url, door and workspace tiles, files and directories, as the + menu makes them, a list of items applied in order, a verdict per item: each a `w`×`h` tile in `grid`, 1×1 unless `w` and `h` say, at the cell named in `at`, or at the first free cell or at or below the cell named in `near`; the node refuses a tile over another or a size it does not allow, and `at` with `near`. A text is born with its `body`, its name the body's first line; a url needs its `address`, http or https, a bare host taken as https; a door holds a new grid of its own, its `child_grid`; a workspace tile is born with the `layout` named, in the shape `write` takes, or has no panes until it is first entered. A url, door or workspace tile given a `name` has it typed; with none a url follows its page title. On a directory's grid each is a Gridwell tile over it, nothing on disk. A file or a directory, 1×1 with its name, is made on a directory's disk as the + menu's file and directory make it, the file empty: refused on a grid that is not a directory's, on a directory that cannot be written and where the name is taken. A shell is refused. |
| `set` | `items`: `id` or `grid`, and one of `framing`, `text`, `content_zoom`, `frozen` with `claim` | Set how tiles show, a list of items applied in order, a verdict per item, each one operation: framing, a door's view of the grid it opens (with grid in place of id, a root grid's own), {x, y, zoom}; text, a text tile's scroll and mode, {x, y, mode}; content_zoom, the scale of the text, terminal or page inside a tile; or frozen, a url or shell kept at its preview, or not. frozen claims the freeze read_tiles gave, or with none the one it has now; the others claim nothing and the last write wins, as the client's do. Through a link, text, content_zoom and frozen are its target's, and framing the link door's own. A framing's zoom is above zero; a root grid is one the roster roots (see `sources`), and any other grid's framing is its door's. A text's `mode` is `rendered` or `text` (the raw source), and on a file `info` or `hex` too, as the file's presentation allows, an info file `info` and `hex` alone; omitted it keeps the mode, and `x` and `y` omitted are 0. `content_zoom` is refused on a door and outside the client's range, and `frozen` on a kind that does not freeze (a text, a door, a workspace tile). Each item names one operation; two, or none, are refused. |
| `rename` | `items`: `id`, `name`, `version` | Renames a url, shell, door or workspace tile, home's or a file's. A file keeps the typed name on the node's row, over its file name; the file on disk is not renamed. A link has no name of its own, since it shows its target's: renaming one renames its target, here or on a far node, and `version` is the target's (read_tiles of the link's `link`), omitted the one it has now; a dead link's rename is refused with the reason. |
| `move` | `items`: `id`, `x`, `y`, `w`, `h`, `grid` | Moves or resizes a tile. `w`/`h` of 0 keep its size; `grid` moves it to another grid of the same node: a Gridwell tile between home and a directory, a file to another directory, renamed on disk; a file onto a Gridwell grid and a move across a connection are refused. |
| `copy` | `items`: `id`, `grid`, `at`, `link` | Lands in `grid` or the tile's own, at `at` or beside the tile. `link: false` is a deep copy; a directory's door, a file onto a Gridwell grid, a shell across nodes or a source that does not answer lands as a link, and a file into a directory of its node is a copy of the file on disk under its name (one already there is refused). `link: true` is a link to the tile: the same content shown in a second place, drawn dashed. A link to a link names the content. |
| `delete` | `items`: `id`, `version`, `destroy` | Moves a home tile to the trash, on a directory's grid as in home. A file goes to the OS trash, never home's; a directory goes to the OS trash and every Gridwell tile over it, or over a directory under it, to home's. Deleting a link only unlinks. A tile already in the trash, under a trashed door or a month's door included, here or on a far node, is refused unless the item says `destroy: true`, which destroys it for good as the trashcan does, a door with its grid and everything on it, claiming its version and where it sits. `destroy` of a tile outside the trash is refused, so a destroy never skips the trash, and so is `destroy` of a file or a directory: the OS trash is emptied outside Gridwell. |
| `disable` | `items`: `source` | Switch connections off until the node restarts, as the Disable button on a connection's health notice does, a list of items applied in order, a verdict per item: each names a source by the id sources gives. A disabled connection reads as dark, nothing tries it again, and every write to it is refused; nothing is stored, so a restart turns it on again. Home and the files are never disabled, and are refused with the reason. So is a name this node declares no connection by. It claims nothing; a connection already off stays off. |
| `dump` | `origin`, `src`, `kind`, `since`, `limit` | Read the node's trace as the circle menu's Dump logs writes it: the ring's records, the node's, its clients' and the desktop app's, oldest first, then the node's stats and its server.yaml as config chunk records. origin, src, kind and since (an RFC 3339 time) keep only the records that match; the answer is the newest that match, at most limit (200 unless it says, never more than 2000) and at most 512 KiB, with how many matched and how many the ring holds. No record carries the web password, its cookie, the content token or a standing take's lease: each is cut where a record spells it. Each record is `{seq, t, origin, src, kind, msg, kv}` as a dump's line, `t` unix milliseconds; a `msg` is at most 1024 bytes, and server.yaml is the `config` records' msgs in order (`src` `config`, `kind` `chunk`). server.yaml holds paths to secrets, never a secret, and the password file beside it is never read. A dump here writes no file and clears nothing. |
| `select` | `grid`, `add`, `remove`, `clear`, `recurse`, `all` | Changes the grid's selection: `clear` empties it, then `add` puts tiles in and `remove` takes them out; a tile not on the grid is ignored. `clear` with `recurse` also empties every grid inside the grid's doors, to any depth, in the same namespace; `recurse` alone is refused. `clear` with `all` and no grid empties every selection the node holds, and each connected far node's. It claims nothing, and the last select of a tile wins. Use it to hand a set back: "I selected the five I changed". Every pane showing the grid shows it, inside a workspace tile too. |
| `look` | `session` | What one screen showing this node draws now, as data: each pane's rect, place and focus, the live page or terminal over it and the tiles drawn in it (`id`, `kind`, `name`, `rect`, `family`, `selected`, `link`, `dead`, `dark`), a pane or a tile `dark` where its content is drawn as the struck cloud, nothing here holding it and its source dark or disabled, the bar's crumbs and title, the notices with their buttons, the + menu while open, the drag in flight and its verdict, the open input, the keyboard's owner and whether an agent holds the screen. Rects are the page's CSS pixels from its top left. It answers no picture: what a tile looks like is its preview, which `read_tiles` answers (see Screens). Looking needs no permission and shows nothing on the screen; `session` is an id `sessions` lists, and a screen that is away cannot answer. See Screens. |
| `take` | `session`, `name` | Ask the user for one screen, to act on it as they would. The screen shows a popup, "<name> wants to take over this screen", with Approve and Deny, and the call waits for their press: approved, it answers the `lease` every acting call carries, and an orange box goes round the whole screen while you hold it; denied, it is refused. Ending the call withdraws the ask. One agent holds a screen at a time. The user takes it back whenever they like: Esc, Take back on the circle's menu, a press on the box's label, or any press or key of their own, which then acts as it always does. |
| `release` | `session`, `lease` | Give a screen back: the take its lease names ends, and the orange box goes. |
| `press` | `session`, `lease`, `at`, `button`, `modifiers`, `to` | Press on a screen you hold, as the user's mouse does: at is a target look drew (a tile in a pane, a cell of a pane's grid, a pane's edge, the divider between two panes, a crumb, the bar's title, circle or the button beside it, an item of the + menu, a notice or its button, a row of the circle menu, the open input, a pane, or a point), button left, middle or right, modifiers any of shift, ctrl, alt and meta, held through it. A press that starts on a live page in the desktop app is the page's, as the user's is: the page has its moves and release wherever they go, a right-drag that becomes a drag is the pane's gesture there, and it moves pane focus. With to it is a drag to another target, moving through the drag threshold as a hand does, so the ghost and the drop's verdict are the mouse's; to a cell with a tile carried, the tile's top left lands on that cell. A drop the user would be told is refused is refused with that reason, and a right-drop onto a shell is refused: shells are not reachable here. It answers the sight once the screen has settled, or the refusal: not handed to you, a target not on screen, or taken back, which ends what it had in flight as Esc does. |
| `type` | `session`, `lease`, `text` | Type text on a screen you hold, into the keyboard's owner look names, as the user's typing reaches it: the open input (the rename or the entry modal), the editor of a text shown raw, as one edit its save claims, the canvas, a key per character, or a live page in the desktop app, a key per character into its focused field. Refused while a live terminal holds the keyboard, since shells are not reachable here, and on a live page where the client cannot reach into it. It answers the sight once the screen has settled. |
| `key` | `session`, `lease`, `keys` | Press keys in turn on a screen you hold, on the keyboard's owner as the user's keys reach it: each a key named (Enter, Esc, Tab, Backspace, Delete, an arrow, Home, End, PageUp, PageDown, Space) or one character, after any of shift, ctrl, alt and meta joined by +, as ctrl+= zooms a descended tile's content. Enter commits the rename and the entry modal, Esc cancels a drag in flight and closes a menu or an input, and neither ends your hold. Refused as type is, on a live terminal, and on a live page where the client cannot reach into it. It answers the sight once the screen has settled. |
| `wheel` | `session`, `lease`, `at`, `dx`, `dy`, `modifiers` | Turn the wheel on a screen you hold, as the user's mouse does, at a target look drew: dy below zero zooms in where it lands, above zero out; alt over a door zooms the grid inside it; on a live page in the desktop app it scrolls the page. It answers the sight once the screen has settled. |

## Here and these

When the user says "here", they mean the grid in the focused pane of their
screen, or the workspace tile they are in. `sessions` lists the screens and says
where each one is; it does not choose one. "These" is that grid's selection,
the `selection` `read_grid` answers: every pane showing a grid shows its one
selection, inside a workspace tile too, and `select` sets it.

Which screen is theirs: the one marked `yours`, which shows the shell you run
in, live, right now. Every shell tile starts with `GRIDWELL_SHELL` set to its
name, and the registration line sends it as the `X-Gridwell-Shell` header.
Only one screen at a time shows a shell live; when another takes it over,
that one is marked. When none is marked, `note` says why: the shell is live
on no screen, or the node could not tell. A shell started before this API
existed has no `GRIDWELL_SHELL` until it is started again. With no screen
marked, the first is the one whose view changed last; ask the user when more
than one could be theirs.

A screen whose stream closed, as a phone's browser does whenever it goes to
the background, is away. It is still listed for ten minutes
(`subscription.AwayFor`) after it went away, with `away_since`.

Only screens showing this node are listed: a screen on another node that
reaches here through a connection is that node's. The workspaces the user
has used lately are workspace tiles: `find` with `kind` `workspace` and
`content_changed` `{}` (both ends open) lists them by when their layout last
changed, newest first.

## Screens

`look` answers what one screen showing this node draws now,
as data: its panes with their rects, places and the tiles drawn in each, the
bar, the notices, the + menu, the drag in flight, the open input, the
keyboard's owner and whether an agent holds the screen. It answers no
picture: what a tile looks like is its preview, which `read_tiles` with
`preview` answers as an image, with its size, `preview_width` by
`preview_height`. Point px, py of a live page's preview is the screen point
x + px * w / `preview_width`, y + py * h / `preview_height` of the live rect
look gives its pane, while the two have one shape. A tile live on a screen
writes its preview when it changes, at most every 5 s, while another screen
shows it, and nothing otherwise; `read_tiles` with `preview` asks the screen
holding it live for one capture of what it shows now, waiting at most 3 s,
and its `preview_from` says whether the picture is that capture or the stored
preview and why. Looking needs no
permission and shows nothing on the screen. Name a screen `sessions` lists;
one that is away cannot answer. Rects are the page's CSS pixels from its top
left. `take` asks the user for a screen, to act on it as they would: a popup
on it names you, and only their press on Approve hands it over, under a
lease; an orange box goes round the whole screen while you hold it. press,
wheel, type and key then act on it as the user's mouse and keys do, aimed
at targets look drew, and each answers the sight once the screen has
settled. One
agent holds a screen at a time, and no timer ends a hold: `release` does, the
screen closing does, and the user takes it back with Esc, Take back on the
circle's menu, a press on the box's label, or any press or key of their
own, which then acts as it always does.

## Templates

The + menu's templates are the tiles of home's templates grid, an ordinary
home grid no gesture navigates to. `read_grid` with the id `templates`
reads it, and its answer names the grid's id: `copy` onto it makes a
template, and `move`, `copy` and `delete` take a template like any tile.
The grid is the menu's strip: five columns of one-cell tiles, slot 0 at x 4,
y 0, the top row filling leftwards to x 1, since x 0 there is the copy
swatch's, and then the row below, y 1, from x 4 to x 0. A
tile lands there one cell whatever its shape, at the cell `at` or `near`
names, else at the lowest empty slot; a cell off the five columns, above row
0 or the copy swatch's is refused, and so is a resize there.

## Gridwell references

A Gridwell reference is a URL naming a tile or a grid, such as
`https://<host>/<node>/3/12` or `https://<host>/?w=<node>%2F40`: the address the
app shows for that place, and what a drop onto a shell pastes. To read one
here, turn its path into an id. With `w=` the id is its value, decoded, a workspace
tile. Otherwise the segments up to and including the first that is all
digits or starts with `~` name the anchor grid, and every segment after it is
a tile, qualified as `<the anchor without its last segment>/<segment>`; a path
that starts with such a segment has the home grid as its anchor and the
node's id as that qualifier. The last tile is the one named, and with no
tile the anchor grid is. Read a grid with `read_grid` and a tile with
`read_tiles`; a door names its grid as `child_grid`. Anything else reads it with
`curl -H 'Authorization: Bearer <the web password>' <url>`: a text answers its
body, a url its address, a page its bytes, a door or a grid `read_grid`'s
JSON, and any other tile `read_tiles`' JSON. With no password it answers 401
and a line naming this API, preferred, then the bearer. A browser opening it shows the
place, or with no password the login page.

## Refusals

A refused call is a tool error, and a refused item's verdict is text; each
starts with the kind of refusal, then the node's reason:

- `conflict:` the claim is stale (something changed since you read), or the
  cells are taken. Nothing was written.
- `disabled:` the source is one the user switched off. It is read-only until
  the node restarts.
- `dead link:` the path ends in nothing: a namespace not declared, or a
  target its source says is gone.
- `unreachable:` a directory or a far node did not answer. Try again later.
- `refused:` the request itself is wrong, such as renaming a text tile, whose
  name is its first line.
- `not supported here:` the namespace does not do this.
- `PermissionDenied:` the OS refuses this user the directory or the file.
  It stands until someone changes the permission; it is not an outage.
- `not found:` no such tile or grid.

## Not exposed

The tools are what any client of the node can ask of it (Joe, 2026-12-19:
"this set should essentially be full api access that any client gets"),
less what is a screen's own. By decision, the API has nothing that touches a
shell (creating one, opening, typing into, pasting into or reading a
terminal; the shell header only says which screen is yours), and nothing
that changes the node's configuration or its login. A screen's own pane
tree and view, a live page's capture, an ephemeral visit, which is a pane's,
the browser's cookies and the content token are a screen's, not the
node's, and are not here. There is no configuration for the API itself: it
is on whenever the web API is.
