package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"sync/atomic"
	"testing/fstest"
	"time"

	"github.com/charmbracelet/ssh"
	"github.com/charmbracelet/wish"
	"github.com/pkg/sftp"
)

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

// maxOpenFiles is how many files and folders one SFTP session may hold open.
// Clients open a handful at a time.
const maxOpenFiles = 64

// sftpFS serves one session.
type sftpFS struct {
	fsys fs.FS
	open atomic.Int32
}

var errTooManyFiles = errors.New("too many open files")

// take claims a place for an open file; the handle's Close gives it back.
func (h *sftpFS) take() error {
	if h.open.Add(1) > maxOpenFiles {
		h.open.Add(-1)
		return errTooManyFiles
	}
	return nil
}

func sftpPath(p string) string {
	if p = strings.TrimPrefix(p, "/"); p == "" {
		return "."
	}
	return p
}

// openFile reads straight from the asset, which every session shares.
type openFile struct {
	io.ReaderAt
	fs *sftpFS
}

func (f openFile) Close() error {
	f.fs.open.Add(-1)
	return nil
}

func (h *sftpFS) Fileread(req *sftp.Request) (io.ReaderAt, error) {
	f, err := h.fsys.Open(sftpPath(req.Filepath))
	if err != nil {
		return nil, err
	}
	r, ok := f.(io.ReaderAt) // folders are not
	if !ok {
		return nil, sftp.ErrSSHFxFailure
	}
	if err := h.take(); err != nil {
		return nil, err
	}
	return openFile{r, h}, nil
}

func (h *sftpFS) Filewrite(*sftp.Request) (io.WriterAt, error) {
	return nil, sftp.ErrSSHFxPermissionDenied
}

func (h *sftpFS) Filecmd(*sftp.Request) error { return sftp.ErrSSHFxPermissionDenied }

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

// openDir is a folder listing that counts as an open file.
type openDir struct {
	listerAt
	fs *sftpFS
}

func (d openDir) Close() error {
	d.fs.open.Add(-1)
	return nil
}

func (h *sftpFS) Filelist(req *sftp.Request) (sftp.ListerAt, error) {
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
		if err := h.take(); err != nil {
			return nil, err
		}
		return openDir{infos, h}, nil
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

// withSFTP registers a read-only SFTP subsystem serving fsys. Subsystems skip the
// server's middleware, so the ones that should apply are passed in (outermost last).
func withSFTP(fsys fs.FS, mws ...wish.Middleware) ssh.Option {
	return func(srv *ssh.Server) error {
		if srv.SubsystemHandlers == nil {
			srv.SubsystemHandlers = map[string]ssh.SubsystemHandler{}
		}
		serve := func(s ssh.Session) {
			h := &sftpFS{fsys: fsys}
			handlers := sftp.Handlers{FileGet: h, FilePut: h, FileCmd: h, FileList: h}
			server := sftp.NewRequestServer(s, handlers)
			defer server.Close()
			_ = server.Serve()
		}
		for _, mw := range mws {
			serve = mw(serve)
		}
		srv.SubsystemHandlers["sftp"] = serve
		return nil
	}
}
