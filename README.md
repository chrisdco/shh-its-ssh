# shh-its-ssh

A personal portfolio you visit over **SSH**. No website, no browser — just a
terminal UI that streams to anyone who connects.

```
ssh -p 16664 shortline.proxy.rlwy.net
```

> That is the live one. In the examples below, `<host>` stands for that address;
> add `-p 16664` to `ssh`, or `-P 16664` to `scp` and `sftp`.

Built with [Charm](https://charm.sh)'s [`wish`](https://github.com/charmbracelet/wish)
(SSH server), [`bubbletea`](https://github.com/charmbracelet/bubbletea) (TUI), and
[`lipgloss`](https://github.com/charmbracelet/lipgloss) (styling).

## Features

- A short animated boot sequence and a connection-aware greeting (it knows your SSH username, client, and the time of day).
- A live **guestbook** wall with real-time presence — see who else is connected right now and leave a mark everyone sees instantly.
- **Reflections** render as scrollable, styled Markdown (via [glamour](https://github.com/charmbracelet/glamour)): build notes for the featured projects.
- ASCII name under a quiet starfield on the landing page, and a crescent moon in wide windows when the portrait is off.
- A portrait drawn from a photo in the terminal's text color: stars, ASCII or dots (the switcher sits under it, on `p`).
- A **Claude Code–style console** (press `/` on the home page): a prompt with slash-command completion, history, and a transcript — `/projects`, `/project vimtex`, `/now`, `/theme amber`, `/help`.
- **Creations** browser with a live "recently pushed" line pulled from the GitHub API.
- **Playable demos** of the featured projects (enter on a project marked ▸ play, or `/demo <name>`): a Vim-style LaTeX editor with a simulated co-editor (VimTex), a double-progression coach with an offline outbox (Incline), and a meet-up map where steps are relayed and Postgres keeps only one last-seen spot per person (Buds).
- A **contact card with a QR code** (`ssh <host> card`, or `/card` in the console). Scanning it with a phone camera offers to save the contact.
- Keyboard-driven navigation between **Creations**, **Reflections**, **Contacts**, the **Guestbook** and the **Console**.
- Switchable color themes (teal, amber, synthwave, mono) — press `t` anytime.
- Clickable links (OSC&nbsp;8 hyperlinks) in supporting terminals.
- Per-session color-profile detection (truecolor / 256 / ANSI / mono), including Kitty, Ghostty, Alacritty, WezTerm and foot.
- Responsive layout: every page fits from 50 columns up, and centers in wide windows.
- A couple of hidden surprises for the curious. 👀

### Controls

| Key | Action |
| --- | --- |
| `←` `→` / `tab` / `h` `l` | Move between sections (home) |
| `↑` `↓` / `k` `j` | Move within a list / scroll an article |
| `enter` | Open the selected section / item |
| `p` | Change the portrait on the home page (stars / ascii / dots / off) |
| `/` | Open the console (home page) |
| `t` | Cycle the color theme |
| `esc` | Go back |
| `q` / `ctrl+c` | Quit |

## Non-interactive use

The portfolio also answers like a CLI, so it works from scripts and pipes:

```sh
ssh <host> whoami      # short bio
ssh <host> social      # contact links
ssh <host> resume      # plaintext resume with projects, papers and education
ssh <host> projects    # selected projects
ssh <host> now        # recently pushed repos (live from GitHub)
ssh <host> help        # all commands
ssh <host> | less      # plaintext portfolio (no terminal needed)
```

And you can download a few generated files over `scp`/`sftp`:

```sh
scp <host>:chris.vcf .     # a vCard for your contacts app
scp <host>:resume.txt .    # the resume as a text file
scp <host>:card.txt .      # an ASCII business card + QR code
sftp <host>                # browse and grab any of them
```

(Files are served read-only from memory — there's nothing to upload.)

## Run locally

Requires Go 1.24+.

```sh
go run .
# then, in another terminal:
ssh -p 23234 localhost
```

The server listens on `0.0.0.0:23234` by default. Set `PORT` to override.
On first start it generates an SSH host key under `.ssh/` (this directory is
git-ignored and must never be committed).

## Configuration

| Variable | Default | Description |
| --- | --- | --- |
| `PORT` | `23234` | TCP port to listen on. |
| `SSH_HOST_KEY` | _(unset)_ | PEM-encoded ed25519 private key used as the server's host key. Set this to a stable value so the host identity survives redeploys. |
| `GREETING_TZ` | `Asia/Kolkata` | Timezone for the time-of-day greeting (SSH doesn't reveal the visitor's). |
| `GITHUB_LIVE` | _(on)_ | Set to `0` to stop the hourly fetch of recently pushed repos from the GitHub API. |
| `DATA_DIR` | _(unset)_ | Directory for persisting the guestbook + visit count. Unset → in-memory only (resets on restart). Point it at a mounted volume to make them durable. |
| `ADMIN_PUBKEY` | _(unset)_ | An `authorized_keys` line (e.g. the contents of `~/.ssh/id_ed25519.pub`). Whoever connects with that key can moderate the guestbook (see below). Unset → no admin commands. |
| `BLOCKED_WORDS` | _(unset)_ | Comma-separated words or phrases the guestbook refuses (case-insensitive). Links are always refused. |

Session limits (`idleTimeout`, `maxTimeout`), per-IP connection rate limiting,
and a per-session guestbook post cooldown (all in code) keep this public,
no-auth server resource-friendly and civil on small hosts — no platform
configuration required.

### Persisting the guestbook (optional)

The guestbook and visitor count live in memory by default and reset on restart.
To keep them, mount a persistent volume and set `DATA_DIR` to its path (e.g. on
Railway: add a Volume, then set `DATA_DIR=/data`). State is written atomically to
`$DATA_DIR/guestbook.json`. If the directory isn't writable, the app logs a notice
and falls back to in-memory — it never fails to boot over storage.

### Moderating the guestbook

Posts containing links are refused (almost all guestbook spam is a link), as
are posts containing any of `BLOCKED_WORDS`. For whatever gets past, set
`ADMIN_PUBKEY` to your public key and moderate over SSH:

```sh
ssh -i ~/.ssh/id_ed25519 -o IdentitiesOnly=yes -p <port> <host> admin list
ssh -i ~/.ssh/id_ed25519 -o IdentitiesOnly=yes -p <port> <host> admin rm 3 7
ssh -i ~/.ssh/id_ed25519 -o IdentitiesOnly=yes -p <port> <host> admin rm-name spammer
```

`IdentitiesOnly=yes` makes ssh present that key first: the server accepts any
key (visitors are never locked out), so it uses whichever key the client offers
first. To anyone without the admin key, `admin` is just an unknown command.

### Stable host key (recommended for production)

By default a new host key is generated on each fresh deploy, which makes
returning visitors see SSH's *"REMOTE HOST IDENTIFICATION HAS CHANGED"* warning.
To pin a stable identity, generate a key once and store it as a secret:

```sh
ssh-keygen -t ed25519 -f hostkey -N ""
# put the contents of ./hostkey into an env var named SSH_HOST_KEY on your host
```

## Deploy

The included [`Dockerfile`](./Dockerfile) builds a small static image and runs
as a non-root user. Any platform that can run a container and expose a raw TCP
port works (Railway, Fly.io, Render, a VPS, …). Point the platform at port
`23234` (or whatever `PORT` you set).

### Railway (production today)

- **Source:** the service deploys `chrisdco/shh-its-ssh` on `main`. If the repo
  is ever renamed or moved, re-link it in the service's *Settings → Source*;
  otherwise merges silently stop deploying.
- **Networking:** a TCP proxy forwards the public port to `23234`.
- **Storage:** a volume mounted at `/data`, with `DATA_DIR=/data`.
  `RAILWAY_RUN_UID=0` is set because Railway volumes are owned by root and the
  image's default user can't write to them.
- **Secrets:** `SSH_HOST_KEY` (stable identity) and, optionally, `ADMIN_PUBKEY`.
- **Sleep:** app sleeping is on, so the first connection after an idle spell
  takes a few seconds to wake the container.

## License

[MIT](./LICENSE)
