package main

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"testing/fstest"
	"time"

	"github.com/charmbracelet/ssh"
	"github.com/pkg/sftp"
)

// ── Shared content ────────────────────────────────────────────────────────────
// Used by both the TUI (main.go) and the non-interactive surfaces below, so the
// bio/links live in exactly one place.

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

// ── Downloadable assets (served read-only over scp) ───────────────────────────

func vCard() string {
	var b strings.Builder
	b.WriteString("BEGIN:VCARD\r\n")
	b.WriteString("VERSION:3.0\r\n")
	b.WriteString("FN:" + fullName + "\r\n")
	b.WriteString("N:Dcosta;Chris;;;\r\n")
	b.WriteString("TITLE:Software Engineer\r\n")
	b.WriteString("EMAIL;TYPE=INTERNET:" + email + "\r\n")
	for _, c := range contacts {
		if strings.HasPrefix(c.url, "mailto:") {
			continue // already the EMAIL field
		}
		b.WriteString("URL:" + c.url + "\r\n")
	}
	b.WriteString("NOTE:Software engineer focused on backend systems. You found this over SSH.\r\n")
	b.WriteString("END:VCARD\r\n")
	return b.String()
}

// papers are the publications listed on the website's resume.
var papers = []struct{ title, venue, url string }{
	{"Deepfake detection via spatial–temporal deep networks: leveraging CNNs and LSTMs for enhanced accuracy", "Discover Applied Sciences, 2026", "https://doi.org/10.1007/s42452-025-08014-w"},
	{"Optimizing Text Summarization and Content Tagging: Benchmarking the Performance of Large Language Models against Domain Specialized Architectures", "International Journal of Fuzzy Logic and Intelligent Systems, 2025", "https://www.ijfis.org/journal/view.html?uid=1129"},
}

func resumeText() string {
	indent := func(s string) string {
		return "  " + strings.ReplaceAll(model{}.wrapText(s, plainWidth-2), "\n", "\n  ") + "\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s — Software Engineer\n%s\n\n", fullName, strings.Repeat("=", 40))
	b.WriteString(bioText() + "\nSelected projects\n")
	for _, c := range creations {
		if c.demo != demoNone { // the featured ones
			b.WriteString(indent(c.name + ": " + c.summary))
			b.WriteString("  " + c.where() + "\n\n")
		}
	}
	b.WriteString("Publications\n")
	for _, p := range papers {
		b.WriteString(indent(p.title) + indent(p.venue) + "  " + p.url + "\n\n")
	}
	b.WriteString("Education\n  B.Tech, Computer Science, Honors in AI/ML, 2021–2025\n  Symbiosis Institute of Technology, Pune\n\nLinks\n")
	for _, c := range contacts {
		fmt.Fprintf(&b, "  %-10s %s\n", c.name, c.plainURL())
	}
	b.WriteString("\nWork history: https://chrisdco.vercel.app/resume\n(Fetched over SSH.)\n")
	return b.String()
}

func cardText() string {
	lines := []string{fullName, "Software Engineer", ""}
	for _, c := range contacts {
		lines = append(lines, c.display)
	}
	return boxed(lines, 2)
}

// boxed draws a Unicode box around the given lines, padded horizontally.
func boxed(lines []string, pad int) string {
	w := 0
	for _, l := range lines {
		if n := len([]rune(l)); n > w {
			w = n
		}
	}
	inner := w + pad*2
	var b strings.Builder
	b.WriteString("┌" + strings.Repeat("─", inner) + "┐\n")
	for _, l := range lines {
		trail := inner - pad - len([]rune(l))
		b.WriteString("│" + strings.Repeat(" ", pad) + l + strings.Repeat(" ", trail) + "│\n")
	}
	b.WriteString("└" + strings.Repeat("─", inner) + "┘\n")
	return b.String()
}

// buildAssetFS returns the in-memory file tree exposed over scp.
func buildAssetFS() fs.FS {
	return fstest.MapFS{
		"chris.vcf":  &fstest.MapFile{Data: []byte(vCard()), Mode: 0o644},
		"resume.txt": &fstest.MapFile{Data: []byte(resumeText()), Mode: 0o644},
		"card.txt":   &fstest.MapFile{Data: []byte(cardWithQR()), Mode: 0o644},
	}
}

// ── Non-interactive text surfaces (`ssh host <cmd>` and pipes) ─────────────────

func aboutText() string {
	return fullName + "\n\n" + bioText()
}

// plainWidth wraps the non-interactive output, which can't know the window size.
const plainWidth = 76

// bioText is the bio as wrapped paragraphs.
func bioText() string {
	var b strings.Builder
	for _, p := range []string{"Chris " + bioLead, bioWork, bioEdu + " " + bioFocus} {
		b.WriteString(model{}.wrapText(p, plainWidth) + "\n\n")
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// plainURL is the link as text: an email address reads better without mailto:.
func (c contact) plainURL() string { return strings.TrimPrefix(c.url, "mailto:") }

func linksText() string {
	var b strings.Builder
	for _, c := range contacts {
		fmt.Fprintf(&b, "%-10s %s\n", c.name, c.plainURL())
	}
	return b.String()
}

func projectsText() string {
	var b strings.Builder
	for _, c := range creations {
		summary := strings.ReplaceAll(model{}.wrapText(c.summary, plainWidth-2), "\n", "\n  ")
		fmt.Fprintf(&b, "%s  (%s)\n  %s\n  %s\n\n", c.name, c.tech, summary, c.where())
	}
	return b.String()
}

func nowText() string {
	recent := recentActivity()
	if len(recent) == 0 {
		return "Couldn't reach GitHub just now — see https://github.com/" + githubUser + "\n"
	}
	var b strings.Builder
	b.WriteString("Recently pushed on GitHub:\n")
	now := time.Now()
	for _, r := range recent {
		fmt.Fprintf(&b, "  %-22s %-9s %s\n", r.name, ago(r.pushed, now), r.desc)
	}
	return b.String()
}

func helpText() string {
	return strings.Join([]string{
		fullName + " — this portfolio is an SSH app.",
		"",
		"Commands:",
		"  ssh <host>            open the interactive portfolio (needs a terminal)",
		"  ssh <host> whoami     print a short bio",
		"  ssh <host> social     print contact links",
		"  ssh <host> resume     print a plaintext resume",
		"  ssh <host> projects   list selected projects",
		"  ssh <host> now        what I've been pushing lately (live from GitHub)",
		"  ssh <host> card       business card with a QR code (scan to save the contact)",
		"  ssh <host> repo       link to this project's source",
		"  ssh <host> help       show this help",
		"",
		"Downloads (scp or sftp):",
		"  scp <host>:chris.vcf .    a vCard for your contacts app",
		"  scp <host>:resume.txt .   the resume as a text file",
		"  scp <host>:card.txt .     the business card + QR code",
		"  sftp <host>               browse and grab any of the above",
		"",
		"If you connect on a custom port, add -p <port> to ssh, or -P <port> to",
		"scp and sftp.",
		"",
	}, "\n")
}

// plainPortfolio is served to non-interactive sessions (e.g. `ssh host | less`).
func plainPortfolio() string {
	return aboutText() + "\n" + linksText() + "\nTip: connect from a terminal for the interactive version,\n     or run `ssh <host> help` for commands and downloads.\n"
}

// runCommand handles `ssh host <args...>` and returns output plus an exit code.
func runCommand(args []string) (string, int) {
	switch strings.ToLower(args[0]) {
	case "help", "-h", "--help":
		return helpText(), 0
	case "whoami", "about", "bio":
		return aboutText(), 0
	case "social", "socials", "contact", "contacts", "links":
		return linksText(), 0
	case "resume", "cv":
		return resumeText(), 0
	case "card", "qr":
		return cardWithQR(), 0
	case "repo", "source", "code":
		return repoURL + "\n", 0
	case "projects", "creations", "work":
		return projectsText(), 0
	case "now":
		return nowText(), 0
	default:
		return "unknown command: " + args[0] + "\n\n" + helpText(), 2
	}
}

// cliMiddleware routes non-interactive sessions: a command runs once and exits;
// a session without a PTY (a pipe) gets the plaintext portfolio. Only an
// interactive PTY session with no command falls through to the TUI.
func cliMiddleware(next ssh.Handler) ssh.Handler {
	return func(s ssh.Session) {
		if cmd := s.Command(); len(cmd) > 0 {
			out, code := runCommand(cmd)
			_, _ = io.WriteString(s, out)
			_ = s.Exit(code)
			return
		}
		if _, _, active := s.Pty(); !active {
			_, _ = io.WriteString(s, plainPortfolio())
			_ = s.Exit(0)
			return
		}
		next(s)
	}
}

// ── SFTP subsystem ────────────────────────────────────────────────────────────
// Modern OpenSSH `scp` speaks SFTP by default (legacy SCP needs `scp -O`), and
// `sftp` always does. This serves the same in-memory asset FS read-only so all
// of `scp host:f .`, `scp -O host:f .`, and `sftp host` work.

type sftpFS struct{ fsys fs.FS }

func sftpPath(p string) string {
	if p = strings.TrimPrefix(p, "/"); p == "" {
		return "."
	}
	return p
}

func (h sftpFS) Fileread(req *sftp.Request) (io.ReaderAt, error) {
	b, err := fs.ReadFile(h.fsys, sftpPath(req.Filepath))
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(b), nil
}

func (h sftpFS) Filewrite(*sftp.Request) (io.WriterAt, error) {
	return nil, sftp.ErrSSHFxPermissionDenied
}
func (h sftpFS) Filecmd(*sftp.Request) error { return sftp.ErrSSHFxPermissionDenied }

type listerAt []fs.FileInfo

func (l listerAt) ListAt(out []fs.FileInfo, off int64) (int, error) {
	if off >= int64(len(l)) {
		return 0, io.EOF
	}
	n := copy(out, l[off:])
	if n < len(out) {
		return n, io.EOF
	}
	return n, nil
}

func (h sftpFS) Filelist(req *sftp.Request) (sftp.ListerAt, error) {
	switch req.Method {
	case "List":
		entries, err := fs.ReadDir(h.fsys, sftpPath(req.Filepath))
		if err != nil {
			return nil, err
		}
		infos := make([]fs.FileInfo, 0, len(entries))
		for _, e := range entries {
			info, err := e.Info()
			if err != nil {
				return nil, err
			}
			infos = append(infos, info)
		}
		return listerAt(infos), nil
	case "Stat":
		info, err := fs.Stat(h.fsys, sftpPath(req.Filepath))
		if err != nil {
			return nil, err
		}
		return listerAt{info}, nil
	default:
		return nil, sftp.ErrSSHFxOpUnsupported
	}
}

// withSFTP registers a read-only SFTP subsystem serving fsys.
func withSFTP(fsys fs.FS) ssh.Option {
	return func(srv *ssh.Server) error {
		if srv.SubsystemHandlers == nil {
			srv.SubsystemHandlers = map[string]ssh.SubsystemHandler{}
		}
		h := sftpFS{fsys}
		handlers := sftp.Handlers{FileGet: h, FilePut: h, FileCmd: h, FileList: h}
		srv.SubsystemHandlers["sftp"] = func(s ssh.Session) {
			server := sftp.NewRequestServer(s, handlers)
			defer server.Close()
			_ = server.Serve()
		}
		return nil
	}
}
