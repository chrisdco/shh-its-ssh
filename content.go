package main

import "strings"

// ── Shared content ────────────────────────────────────────────────────────────
// Everything the app says about Chris and his projects. The TUI and the plain
// commands (cli.go) both read from here, so each fact lives in one place.

const (
	fullName = "Chris Dcosta"
	email    = "chrisdcosta.work@gmail.com"
)

const (
	bioLead  = "is a software engineer focused on backend systems: APIs, data pipelines, realtime features, and the cloud infrastructure they run on."
	bioWork  = "He has built search, chat, notifications, and event-driven AWS pipelines in TypeScript and Python, on Postgres, Redis, and Neo4j, and is comfortable across the stack in React and Next.js."
	bioEdu   = "He studied Computer Science, with Honors in AI/ML, at Symbiosis Institute of Technology."
	bioFocus = "He cares about the parts that are easy to demo and hard to get right: retries, idempotency, privacy boundaries, and migrations."
)

type contact struct {
	name, display, url string
}

// Ordered by what a recruiter or collaborator reaches for first.
var contacts = []contact{
	{"Email", email, "mailto:" + email},
	{"LinkedIn", "linkedin.com/in/chrisdco", "https://www.linkedin.com/in/chrisdco/"},
	{"GitHub", "github.com/chrisdco", "https://github.com/chrisdco"},
	{"Website", "chrisdco.vercel.app", "https://chrisdco.vercel.app"},
	{"X", "x.com/chrisdcodes", "https://x.com/chrisdcodes"},
	{"Instagram", "instagram.com/chrisdcosta777", "https://instagram.com/chrisdcosta777"},
}

const (
	githubUser = "chrisdco"
	repoURL    = "https://github.com/chrisdco/shh-its-ssh"
)

type creation struct {
	name, tech, summary string
	url                 string   // empty when the repository is private
	demo                demoKind // playable in the terminal (see demos.go), or demoNone
}

// where is the project's link as text.
func (c creation) where() string {
	if c.url == "" {
		return "private repository"
	}
	return c.url
}

// creations is curated by hand, in the order chrisdco.vercel.app features
// them; the live "recently pushed" line under it comes from the GitHub API
// (see github.go).
var creations = []creation{
	{"VimTex", "Next.js · Yjs · Durable Objects", "Realtime collaborative LaTeX editor with Vim keybindings, live KaTeX preview, and an AI assistant that edits the shared document. One SQLite-backed Durable Object per room owns the document, access and expiry.", "https://github.com/chrisdco/VimTex", demoVimTex},
	{"Incline", "React Native · SQLite · Supabase", "Offline-first strength training app, in alpha on Android with a web companion. On-device SQLite is the source of truth; an outbox syncs to Postgres under row-level security, and a local coach suggests the next weight and reps with a reason for each.", "https://github.com/chrisdco/incline", demoIncline},
	{"Buds", "React Native · Supabase · MapLibre", "Live maps for small groups: share a room code and watch everyone move. Location updates go client to client over a private channel; the database keeps one last-seen spot per person for late joiners, never the route.", "https://github.com/chrisdco/buds", demoBuds},
	{"shh-its-ssh", "Go · Wish · Bubble Tea", "This portfolio, served over SSH: live presence, a shared guestbook, playable demos, and files you can grab with scp.", repoURL, demoNone},
	{"Smart Structuring", "Next.js · FastAPI · Gemini", "Team project turning unstructured documents and images into clean, structured data feeding Informatica IDMC pipelines.", "https://smart-structuring.vercel.app/", demoNone},
	{"circuit-digitization", "Python · Computer vision", "Research with a team: a deterministic pipeline turning hand-drawn circuit schematics into SPICE netlists, with a human-verified connectivity benchmark. The paper is under review.", "https://github.com/chrisdco/circuit-digitization", demoNone},
	{"mint", "JavaScript · CRDT", "Logoot-inspired sequence CRDT playground: two clients editing offline, converging on sync. Zero dependencies.", "https://github.com/chrisdco/mint", demoNone},
	{"devsecops-inic", "Jenkins · K8s · Terraform", "DevSecOps CI/CD pipeline with Jenkins, Docker, Kubernetes, and Terraform on Azure.", "https://github.com/chrisdco/devsecops-inic", demoNone},
	{"gate", "Java · Spring Boot · Redis", "API gateway with JWT auth and MFA, Redis rate limiting, caching, idempotency keys, and graceful degradation.", "", demoNone},
	{"twin", "Expo · Supabase · Widgets", "A quieter way to feel close: ambient-presence widgets for two paired people, with custom text end-to-end encrypted.", "", demoNone},
	{"scribe", "React · Workers · Durable Objects", "Referee for spoken word games: each player's browser transcribes, and one Durable Object per room keeps the score live.", "", demoNone},
}

// papers are the publications listed on the website's resume.
var papers = []struct{ title, venue, url string }{
	{"Deepfake detection via spatial–temporal deep networks: leveraging CNNs and LSTMs for enhanced accuracy", "Discover Applied Sciences, 2026", "https://doi.org/10.1007/s42452-025-08014-w"},
	{"Optimizing Text Summarization and Content Tagging: Benchmarking the Performance of Large Language Models against Domain Specialized Architectures", "International Journal of Fuzzy Logic and Intelligent Systems, 2025", "https://www.ijfis.org/journal/view.html?uid=1129"},
}

type article struct {
	title, summary, link string
	body                 string // Markdown; falls back to a generated stub when empty
}

// publishedArticles returns the articles that have a body to read.
func publishedArticles() []article {
	var out []article
	for _, a := range articles {
		if strings.TrimSpace(a.body) != "" {
			out = append(out, a)
		}
	}
	return out
}

// articles back the Reflections section. Set `body` to Markdown to publish a
// full essay (it renders scrollable via glamour); without one, a stub is shown.
// The build notes below are drawn from each project's README; each project
// also has a playable demo under Creations.
var articles = []article{
	{
		title:   "Build notes: VimTex",
		summary: "A shared math scratchpad: Vim keys, live LaTeX, one buffer for the whole room.",
		link:    "https://github.com/chrisdco/VimTex",
		body: `# Build notes: VimTex

**Vim keybindings. Live LaTeX. Shared buffer. Zero setup.**

Open a room, type TeX the way you'd type in Vim, and watch it render as you go. Share the link and everyone edits the same buffer in realtime. No accounts.

It began as a fork of [Bosco Chanam's VimTex](https://github.com/boscochanam/VimTex), a scratchpad for one. This version adds the rooms, the history and the AI edits.

## How it's put together

- **Editor:** CodeMirror 6 with Replit's Vim mode, so motions and modes behave like Vim.
- **Math:** KaTeX renders a split preview or inline widgets. Bare commands work without dollar signs.
- **Collaboration:** a Yjs document over WebSockets gives a shared doc, live carets and a peer count. On Cloudflare each room is a Durable Object.
- **@vimothy:** mention it in room chat to rewrite an equation. Only the sender calls the model; the whole room sees the edit land in the doc.

## Rooms are deliberately short-lived

- Empty rooms on the Node server are garbage-collected after 30 idle minutes. On the Cloudflare backend, rooms live 30 days.
- Sharing upgrades a room to capability links: an edit link or a view-only link. Stripping a view capability never grants edit.
- An optional PIN and an absolute TTL live under room settings.
- Checkpoints let anyone restore an earlier version for the whole room.

## Try it here

Creations → VimTex → enter. It's a tiny modal editor with a Unicode stand-in for the KaTeX preview, and a simulated collaborator typing into the same buffer. Edit around her caret: both edits survive.
`,
	},
	{
		title:   "Build notes: Incline",
		summary: "An offline-first strength coach that tells you the next weight and why.",
		link:    "https://github.com/chrisdco/incline",
		body: `# Build notes: Incline

> The offline coach that tells you the next weight/reps, shows *why*, and knows when to hold. Not another social logger.

Incline is a React Native + Expo app for logging strength training, built by one developer. It's in alpha on Android, by invitation, with a web companion for reading and reviewing on the same account.

## Local first

- **SQLite on the device is the source of truth.** Every write goes through one mutate path; reads go through TanStack Query.
- **An outbox syncs to Supabase** (Postgres with row-level security, authorised by a Clerk JWT) when the network is there. A badge shows uploads still pending.
- Coaching suggestions are **recomputed from SQLite, never synced**: they're a function of your history, not data of their own.

Sync is built and tested, but it still needs proving across several real phones at once. The README says so, and so does this note.

## Coaching as plain rules

The coach is pure TypeScript with no model keys in the app:

- **Plate-aware double progression:** work up a rep range at one weight, then add the smallest plates you actually own.
- **Reason codes:** every suggestion says why ("all sets at the top of the range", "missed reps", and so on).
- **Fatigue cues and deloads,** optional RPE, and a daily readiness check-in.

## Try it here

Creations → Incline → enter. Log three sets, read the "next time" call and its reason, then press o to go offline and watch sets wait in the outbox.
`,
	},
	{
		title:   "Build notes: Buds",
		summary: "Live maps for small groups, where your steps are never written to the database.",
		link:    "https://github.com/chrisdco/buds",
		body: `# Build notes: Buds

Create a room, share the six-character code, and see your buds move on a shared map in real time. Converge on a destination, follow a leader, or keep a convoy in formation. It's built for about 2–10 people per room.

## The privacy boundary is the architecture

**The steps along the way are never written to the database.** Location ticks fan out client to client over a private Supabase Realtime channel for each room.

What Postgres does keep about where you are is one low-frequency "last seen" spot per person, overwritten each time, so late joiners aren't staring at an empty map. It is cleared shortly after the trip ends or you leave.

Your own path, for the recap at the end, stays on your phone. Other people's paths are never kept.

## An entirely free stack

| Piece | Tech |
| --- | --- |
| App | Expo / React Native dev builds |
| Map | MapLibre + OpenFreeMap tiles (no API key) |
| Realtime, DB, auth | Supabase free tier: Broadcast/Presence, Postgres, anonymous auth |
| Routing | OpenRouteService, then OSRM, then a straight line, behind a shared cache |

Free Supabase projects pause after seven idle days, so a GitHub Action pings the project twice a week.

## Try it here

Creations → Buds → enter. Walk to the ★ with two friends. The relayed-updates counter climbs while Postgres keeps just one last-seen spot for each of you.
`,
	},
}
