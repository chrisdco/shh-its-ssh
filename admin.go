package main

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/charmbracelet/ssh"
	"github.com/charmbracelet/wish"
	gossh "golang.org/x/crypto/ssh"
)

// ── Moderation ────────────────────────────────────────────────────────────────
// The guestbook is public and persisted, so it needs two things: a filter that
// keeps obvious spam off the wall, and a way for Chris to remove what gets past.
//
// Admin access is tied to an SSH key: set ADMIN_PUBKEY to an authorized_keys
// line, and a session that authenticates with that key can run
// `ssh host admin …`. Visitors are unaffected — any key, or none, still gets
// in — and to everyone else "admin" is just an unknown command.

// adminKeyFromEnv parses $ADMIN_PUBKEY; nil disables moderation commands.
func adminKeyFromEnv() ssh.PublicKey {
	line := strings.TrimSpace(os.Getenv("ADMIN_PUBKEY"))
	if line == "" {
		return nil
	}
	key, _, _, _, err := gossh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		fmt.Println("ADMIN_PUBKEY is not a valid public key; moderation disabled:", err)
		return nil
	}
	return key
}

// withOpenAuth keeps the server open to everyone while still learning which
// key a client used. Without any auth handler the server allows "none" auth
// and never sees a key; with these, clients that have keys authenticate with
// one (any key is accepted) and keyless clients pass keyboard-interactive with
// no prompts.
func withOpenAuth() []ssh.Option {
	return []ssh.Option{
		wish.WithPublicKeyAuth(func(ssh.Context, ssh.PublicKey) bool { return true }),
		wish.WithKeyboardInteractiveAuth(func(ssh.Context, gossh.KeyboardInteractiveChallenge) bool { return true }),
	}
}

func isAdmin(s ssh.Session, admin ssh.PublicKey) bool {
	return admin != nil && s.PublicKey() != nil && ssh.KeysEqual(s.PublicKey(), admin)
}

// adminMiddleware handles `ssh host admin …` for the admin key and passes
// everything else (including non-admins typing "admin") down the stack.
func adminMiddleware(h *hub, admin ssh.PublicKey) wish.Middleware {
	return func(next ssh.Handler) ssh.Handler {
		return func(s ssh.Session) {
			cmd := s.Command()
			if len(cmd) == 0 || cmd[0] != "admin" || !isAdmin(s, admin) {
				next(s)
				return
			}
			out, code := runAdmin(h, cmd[1:])
			_, _ = io.WriteString(s, out)
			_ = s.Exit(code)
		}
	}
}

const adminHelp = `admin commands:
  admin list              numbered guestbook entries, oldest first
  admin rm <n> [n…]       delete entries by number
  admin rm-name <name>    delete every entry posted under a name
`

func runAdmin(h *hub, args []string) (string, int) {
	if len(args) == 0 {
		return adminHelp, 0
	}
	switch args[0] {
	case "list", "ls":
		entries := h.snapshot().entries
		if len(entries) == 0 {
			return "guestbook is empty\n", 0
		}
		var b strings.Builder
		for i, e := range entries {
			fmt.Fprintf(&b, "%3d  %-24s %s\n", i+1, e.name, e.text)
		}
		return b.String(), 0
	case "rm", "del":
		var idx []int
		for _, a := range args[1:] {
			n, err := strconv.Atoi(a)
			if err != nil || n < 1 {
				return "not an entry number: " + cleanText(a, 16) + "\n", 2
			}
			idx = append(idx, n-1)
		}
		if len(idx) == 0 {
			return "usage: admin rm <n> [n…]\n", 2
		}
		n := h.remove(idx)
		return fmt.Sprintf("removed %d entr%s\n", n, plural(n)), 0
	case "rm-name":
		if len(args) < 2 {
			return "usage: admin rm-name <name>\n", 2
		}
		name := strings.Join(args[1:], " ")
		n := h.removeWhere(func(e guestEntry) bool { return strings.EqualFold(e.name, name) })
		return fmt.Sprintf("removed %d entr%s by %s\n", n, plural(n), cleanText(name, maxNameLen)), 0
	default:
		return adminHelp, 2
	}
}

func plural(n int) string {
	if n == 1 {
		return "y"
	}
	return "ies"
}

// remove deletes entries by index (out-of-range ones are ignored) and returns
// how many went.
func (h *hub) remove(idx []int) int {
	drop := map[int]bool{}
	for _, i := range idx {
		drop[i] = true
	}
	i := -1
	return h.removeWhere(func(guestEntry) bool { i++; return drop[i] })
}

// removeWhere deletes matching entries, persists, and broadcasts the new wall.
func (h *hub) removeWhere(match func(guestEntry) bool) int {
	h.mu.Lock()
	kept := h.entries[:0:0]
	for _, e := range h.entries {
		if !match(e) {
			kept = append(kept, e)
		}
	}
	n := len(h.entries) - len(kept)
	h.entries = kept
	visits := h.visits
	entries := append([]guestEntry(nil), kept...)
	h.mu.Unlock()
	if n > 0 {
		h.store.save(visits, entries)
		h.broadcast()
	}
	return n
}

// ── Spam filter ───────────────────────────────────────────────────────────────

// reLink matches URLs and bare domains: almost all guestbook spam is a link.
var reLink = regexp.MustCompile(`(?i)(https?://|www\.|\b[a-z0-9-]+\.(com|net|org|io|xyz|ru|cn|top|ly|me|co|info|biz|click|shop|site|online|app|dev)\b)`)

// blockedWords comes from $BLOCKED_WORDS (comma-separated, case-insensitive),
// so the list can grow without a release.
func blockedWords() []string {
	var out []string
	for _, w := range strings.Split(os.Getenv("BLOCKED_WORDS"), ",") {
		if w = strings.ToLower(strings.TrimSpace(w)); w != "" {
			out = append(out, w)
		}
	}
	sort.Strings(out)
	return out
}

// spamReason returns why a post is rejected, or "" if it's fine.
func spamReason(text string, blocked []string) string {
	if reLink.MatchString(text) {
		return "links aren't allowed on the wall"
	}
	lower := strings.ToLower(text)
	for _, w := range blocked {
		if strings.Contains(lower, w) {
			return "that message can't be posted"
		}
	}
	return ""
}
