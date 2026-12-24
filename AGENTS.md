# AGENTS.md

Context for AI agents and contributors working on this repo. Keep it current when
you change architecture.

## What this is

An SSH-accessible terminal portfolio. Visitors run `ssh <host>` and get an
interactive TUI instead of a website. It's a single Go binary built on
[Charm](https://charm.sh): `wish` (SSH server) → `bubbletea` (TUI runtime) →
`lipgloss` (styling).

One `main` package, split by concern:

| File | What |
| --- | --- |
| `main.go` | Model / Update / View, the list pages, connection greeting, server bootstrap |
| `content.go` | **All the words**: bio, contacts, creations, papers, articles |
| `home.go` / `sky.go` | Home page layout and boot intro / the name, stars and moon |
| `article.go` | Markdown reader for Reflections |
| `guestbook.go` | Guestbook page |
| `layout.go` / `theme.go` | Page frame and text helpers / palettes and color profiles |
| `eggs.go` | Konami screen and Snake |
| `cli.go` | CLI commands, plaintext, scp/sftp assets |
| `presence.go` | Live hub (presence, guestbook), `teaMiddleware`, per-session `newModel` |
| `portrait.go` | Monochrome portrait renderer (`assets/portrait.png`) |
| `console.go` | Claude Code–style console page |
| `demos.go` | Playable project demos (VimTex, Incline, Buds) |
| `card.go` | Contact card + QR code (MECARD) |
| `admin.go` | Guestbook moderation (admin key) + spam filter |
| `github.go` | Hourly "recently pushed" fetch |
| `guard.go` | Per-connection limits, panic recovery, log cleaning |
| `ratelimit.go` / `store.go` | Abuse limits / guestbook persistence |
| `tools/portrait` | Makes the portrait asset from a photo (dev-only, not in the image) |

Tests sit next to what they cover (`main_test.go`, `portrait_test.go`,
`console_test.go`, `demos_test.go`, `admin_test.go`).

## Runtime shape

`main()` starts a `wish` server. A session is routed by its shape (middleware
stack, outermost first):

0. `sessionGuard` (`guard.go`) — a panic ends one session, not the server.
1. `logging` — logs each connection, then `rateLimitMiddleware`.
2. `scp` — if the command is an scp transfer, serve it read-only from the
   in-memory asset FS; otherwise fall through.
3. `adminMiddleware` (`admin.go`) — `ssh host admin …` from the `$ADMIN_PUBKEY`
   key only; anyone else falls through (and gets "unknown command").
4. `cliMiddleware` (`cli.go`) — if there's a command (`ssh host whoami`), run it
   and exit; if there's no PTY (a pipe), print the plaintext portfolio and exit;
   otherwise fall through.
5. `teaMiddleware` (`presence.go`) — the interactive TUI, reached only by a PTY
   session with no command. It builds the per-session model, runs the Bubble Tea
   program (mirroring wish's bubbletea middleware: window-size plumbing + graceful
   quit), and registers the program with the hub for the connection's lifetime.

Separately, an **SFTP subsystem** (`withSFTP`, `cli.go`) serves the same asset FS
read-only and is handed the same guard, logging and rate limit (subsystems skip
the middleware stack), so modern `scp` (which speaks SFTP by default), `scp -O` (legacy SCP
via the middleware), and `sftp` all work. There is no `activeterm` — the routing
above subsumes it.

Each interactive session gets its own `model` and `lipgloss.Renderer` (color
profile derived from the client's `$TERM`). The host key is loaded from
`.ssh/term_info_ed25519`; if absent, `wish` generates one. `$SSH_HOST_KEY` (PEM)
overrides it so the identity is stable across redeploys. `$PORT` overrides the
listen port. Idle/max session timeouts bound resource use on small hosts.

## Live presence + guestbook (`presence.go`)

`hub` is the shared state across all sessions: the set of connected `*tea.Program`s
(presence count, in-memory only), the all-time visit count, and the guestbook
`entries` (capped). Presence is "right now" and never persisted; the visit count
and entries are persisted (see below).

`teaMiddleware` calls `hub.join(p)` before running the program and `hub.leave(p)`
after. Any change (join/leave/post) calls `hub.broadcast`, which sends a `hubMsg`
snapshot to every program. Each program has one `feed` goroutine and at most one
waiting snapshot, the newest, because a send blocks while the program is busy or
hasn't started `Run()` yet. A
freshly-connected session also pulls an initial snapshot in `Init` (`hubSnapshotCmd`).

**Persistence** (`store.go`): on join/post the visit count + entries are written
(through `hub.save`, which keeps saves in order) atomically to `$DATA_DIR/guestbook.json` and loaded in `newHub`. With `DATA_DIR`
unset or not writable the store is a no-op (in-memory only) — the app always boots.

**Abuse protection** (`ratelimit.go`): `rateLimitMiddleware` rejects an IP that
opens more than `connsPerMin` sessions/minute (behind a proxy/NAT address that
limit is per connection, plus a larger `sharedConnsPerMin` for the whole address,
see Content plumbing); `hub.post` throttles posts per
key (`postsPerMin`); the model enforces a per-session `postCooldown`. `limiter` is
a generic per-key sliding window reused for both, and sweeps stale keys past
`maxTrackedKeys`.

`guard.go` bounds a single client (and `maxOpenFiles` an SFTP session): command length, bytes sent per connection,
claimed window size (use `windowSize`, never `pty.Window` directly), how fast key
presses and resizes are handled (`pacer`), how long and how many connections may
wait without starting a session (`lobby`; `rateLimitMiddleware` lets them out), and
a hard close just after `maxTimeout`.

The model handles `hubMsg` by storing the snapshot in `m.presence`; the home
screen shows a live count and `pageGuestbook` renders the wall + a text input
(`m.input`) that calls `hub.post` on Enter. **If you add shared live state, route
it through the hub and broadcast the same way.**

## Article reader (Reflections)

Each `article` has an optional Markdown `body`. Opening one (`openArticle`)
renders the Markdown with **glamour** and loads it into a **bubbles `viewport`**
sized to the terminal, so `pageArticle` scrolls (arrows / `j` `k` / pgup/pgdn).
When `body` is empty, `articleMarkdown` generates a stub from the title/summary —
**fill in `body` (Markdown) in the `articles` slice to publish real essays.**

## Non-interactive surfaces (`cli.go`)

Shared content (`content.go`) feeds both the TUI and these surfaces, so they
stay in sync. `cli.go` provides: the CLI command
dispatch (`runCommand`), the plaintext portfolio (`plainPortfolio`), the
generated downloadable assets (`vCard`, `resumeText`, `cardText`, exposed via
`buildAssetFS` as an in-memory `fs.FS`), and the SFTP handler.

## The Bubble Tea model

Standard Elm architecture: `Init` / `Update(msg) -> (model, cmd)` / `View() -> string`.

`page` is an enum that selects which `view*()` renders and how keys are handled in
`Update`. Pages: `pageBoot` (intro), `pageHome` (landing), `pageReflections`,
`pageArticle`, `pageContacts`, `pageCreations`, `pageGuestbook`, `pageConsole`, `pageDemo`, plus the hidden `pageSnake` and
`pageSecret`.

### Animation: the tick + epoch pattern

Animations rest after `restAfter` without a key press and `wake` on the next one.
Every frame sent resets the SSH idle timer, so without the rest a forgotten window
would hold its session until `maxTimeout`.

`tick(epoch)` schedules a `tickMsg{epoch}` every 100ms. Only the boot and home
pages animate, so `Update` reschedules the tick **only** while on those pages.

`tickEpoch` is a monotonic token identifying the *current* animation loop. Any
`tickMsg` whose epoch doesn't match `m.tickEpoch` is dropped. `goHome()` and
`startSnake()` bump the epoch when they (re)start a loop. This guarantees exactly
one live loop even under rapid navigation — without it, returning to an animated
page could spawn duplicate, speed-doubling loops. **If you add another animated
page, gate its tick the same way.**

The Snake game has its own `snakeTick`/`snakeTickMsg` (slower) but shares the same
`tickEpoch` so it can never run alongside the home animation.

## Easter eggs (keep them undocumented in user-facing copy)

On the home page, `Update` appends each keystroke to a small rolling `keyLog` and
checks for hidden sequences via `endsWith`:

- **Konami code** (`konamiCode`) → opens `pageSecret`, sets `foundKonami`.
- Typing **`snake`** (`snakeCode`) → `startSnake()`, sets `foundSnake`.

`pageSecret` shows a secret-hunt meter (`secretsFound` / `totalSecrets`). Update
`totalSecrets` if you add another egg.

## Page layout (`layout.go`)

`View()` runs every page through `canvas()` (width capped at `canvasWidth`, minus
margins) and `place()` (left margin, centered in wide windows). Views therefore
draw from column 0 and treat `m.width` as the space they really have. Build pages
with `header(title, sub)`, `hints(key, label, …)` and `screen(head, body, foot)`;
`screen` cuts the body, never the title or hints, when the window is short.
`marker`/`item` draw selectable rows. `TestEveryPageFitsTheWindow` renders every
page from 50x24 up: **add new pages to it.** Running text wraps at `prose()`.

## Home sky (`sky.go`)

The ASCII name, hand-placed stars that brighten and fade in place, and a line-art
moon on canvases of `moonFrom` columns or more when the portrait is not shown. The home bio drops paragraphs from
the bottom when the window is short.

## Portrait (`portrait.go`)

On by default at the left of home (`homePortrait`), from 80x24 up; smaller windows
drop it. The switcher under it names the styles. It is rendered at runtime from one embedded grayscale tone map,
`assets/portrait.png`. To change the photo, run
`go run ./tools/portrait -crop left,top,right,bottom photo.jpg` and rebuild: no
style is tuned to one face. Dark backdrops work best. It is **monochrome by
design**: every glyph is a shade of the theme's *text* color (`theme.fg`).
Tones below `blackCut` are left empty so the subject floats on the terminal's own
background. Styles, cycled with `p` or `/portrait` (`model.portrait`), then off:

- **stars** (default) — a short ramp of the sky's own glyphs (`·:⋆+*✧✦`).
- **ascii** — a short density ramp (` .:-=+*#%@`), shaded by tone.
- **dots** — unsharp, then Atkinson-dithered braille (2×4 dots), shaded by tone.
  DejaVu draws unlit braille dots as rings, which muddies it, so keep it off the
  default.

`renderPortrait` caches by (style, rows, color profile, tint) since the home page
redraws every tick. A star that twinkles
resends its whole line, portrait included. A dozen shades keep that small;
**avoid styles that color every cell differently**.
The Dockerfile must `COPY assets` — `go:embed` fails the build otherwise.

## Console (`console.go`)

`pageConsole` is a Claude Code–style view over the same content: a welcome
panel, a transcript (`consoleState.log`), a bordered prompt with slash-command
suggestions (filtered by prefix; ↑/↓ select, tab completes, enter runs the
highlighted one), ↑/↓ command history, and a status line. Commands live in
`consoleCmds` — add one there and it shows up in `/help` and completion. Free
text that names a project shows that project; anything else gets a friendly
"not a chatbot" reply. Global `t` is suppressed here (and in the guestbook)
because the visitor is typing.

## Demos (`demos.go`)

`creation.demo` (a `demoKind`) marks a project as playable; Creations shows
"▸ play" and enter/`d` calls `startDemo`, as does `/demo <name>` in the console.
Each demo is a small state struct on the model (`vim`, `lift`, `buds`; only the
active one is non-nil). VimTex and Buds animate with `demoTick`/`demoTickMsg`,
gated by `tickEpoch` like every other loop; Incline is turn-based. Esc returns
to Creations. Global `t` is suppressed on `pageDemo` (the Vim demo takes text).
Keep demos honest: they simulate the idea each project's README describes.

## Card (`card.go`)

`cardWithQR` = `cardText` + a half-block QR of a MECARD (`rsc.io/qr`, pure Go).
Light modules are drawn filled so it scans on dark terminals. Served by
`ssh host card`, `/card`, and `card.txt` over scp/sftp.

## Moderation (`admin.go`)

`hub.post` returns "" or a note for the poster: posts with links (`reLink`) or
`$BLOCKED_WORDS` are refused before the rate limit, and the draft is kept.
With `$ADMIN_PUBKEY` set, `withOpenAuth` adds public-key auth that accepts
**any** key plus prompt-less keyboard-interactive, so the server stays open to
everyone but learns which key a client used; `isAdmin` compares it to the admin
key. `admin list / rm / rm-name` edit the wall through `hub.removeWhere`, which
persists and broadcasts like `post`. `TestAdminOverRealSSH` exercises the real
auth + middleware stack on a loopback port.

## Content plumbing

- `homeNav()` is computed: **Reflections** only appears once an `article` has a
  `body` (`publishedArticles()`), so stubs never ship.
- `creations` (in `content.go`) is curated by hand; `github.go` refreshes the most
  recently pushed public repos hourly (unauthenticated API, 5s timeout, never
  blocks a render) for the Creations footer and `ssh host now`.
- Rate limits: Railway's TCP proxy hides client IPs, so connections from a
  private/CGNAT/loopback address (`isSharedAddr`) use a large shared budget and
  guestbook throttling keys on the connection instead of the IP.
- Untrusted text (SSH usernames, posts, persisted entries) goes through
  `cleanText` — control characters stripped, length capped — before it can reach
  anyone's terminal.

## Theming

`theme` is an accent/fg/dim/rule palette plus a named accent for 16-color
terminals (`theme.on`); `themes[0]` is the default. Use `m.theme()` in views, not
`themes[m.themeIndex]`. `profileFor` maps `$TERM` to a color profile. Articles use
the theme too (`articleStyle`). `makeStyles(r, t)`
builds the per-session `styles` from a renderer + theme. `t` cycles palettes from
any page (handled at the top of the `KeyMsg` case, so it works everywhere) except
while typing in the guestbook or console (`/theme <name>` works there). Runtime theme switching rebuilds `styles` from the
stored `m.renderer`. (The Konami code is a separate easter egg — it opens the
secret-hunt screen; it no longer gates themes.)

## Connection-aware greeting

Computed once at connect in `newModel` and stored on the model:
`greetWord(time.Now().In(greetLocation()))` (time of day in `$GREETING_TZ`,
default Asia/Kolkata — SSH doesn't expose the visitor's zone, and the server
runs on UTC), `greetingName(s)` (the SSH username, e.g. `ssh nova@host`),
`clientHint(s, pty)` (client + `$TERM`). All client-supplied strings pass through
`cleanText`. Shown in the boot sequence.

## Conventions

- Keep files cohesive (see the table above) and `gofmt`-clean (CI enforces).
- No new dependencies without reason; prefer the Charm stack already vendored.
  The build is static (`CGO_ENABLED=0`): pure-Go deps only.
- Never render client-supplied text without `cleanText`.
- Add a test next to new logic. Tests render views with an Ascii (plain-text)
  renderer and assert on substrings — no SSH needed. `TestDumpHome` writes real
  ANSI screens when `HOME_DUMP=<path>` is set, for eyeballing changes.

## Build / test / run

```sh
go test ./...        # unit tests
go build -o portfolio .
go run .              # listens on :23234; ssh -p 23234 localhost
```

CI (`.github/workflows/ci.yml`) runs `gofmt -l`, `go vet`, `go test -race`,
`go build`, and a `docker build` (Railway deploys the Dockerfile, so it must
build too). Dependabot (`.github/dependabot.yml`) proposes Go, Actions and base
image bumps.

## Deploy

Container (`Dockerfile`) → any host that exposes a raw TCP port (Railway today).
See `README.md` (*Railway*) for the live setup: source repo
`chrisdco/shh-its-ssh`@`main` (re-link it if the repo moves — a stale link
silently stopped deploys for months), a volume at `/data` with
`DATA_DIR=/data` and `RAILWAY_RUN_UID=0`, plus `SSH_HOST_KEY` and optional
`ADMIN_PUBKEY` secrets.
