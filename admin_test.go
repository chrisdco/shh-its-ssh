package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"net"
	"strings"
	"testing"

	"github.com/charmbracelet/ssh"
	"github.com/charmbracelet/wish"
	gossh "golang.org/x/crypto/ssh"
)

func TestSpamFilter(t *testing.T) {
	blocked := []string{"casino"}
	for _, bad := range []string{
		"visit https://spam.example", "go to www.x.y", "cheap pills at pills.shop",
		"best CASINO bonus", "free.xyz now",
	} {
		if spamReason(bad, blocked) == "" {
			t.Errorf("%q should be rejected", bad)
		}
	}
	for _, ok := range []string{
		"hello from berlin!", "love the vim demo", "node.js + go, nice", "the portrait is wild",
	} {
		if r := spamReason(ok, blocked); r != "" {
			t.Errorf("%q should pass, got %q", ok, r)
		}
	}
}

func TestBlockedWordsFromEnv(t *testing.T) {
	t.Setenv("BLOCKED_WORDS", " Casino, ,crypto pump ")
	got := strings.Join(blockedWords(), "|")
	if got != "casino|crypto pump" {
		t.Fatalf("blockedWords = %q", got)
	}
}

func TestPostRejectsSpamAndKeepsDraft(t *testing.T) {
	h := newHub(newStore())
	if note := h.post("1.1.1.1", "bot", "buy now at https://x.example"); !strings.Contains(note, "links") {
		t.Fatalf("link post should be refused with a note, got %q", note)
	}
	if len(h.snapshot().entries) != 0 {
		t.Fatal("spam must not reach the wall")
	}
	m := testModel()
	m.hub = h
	m.input = "see www.spam.example"
	m = m.postGuestbook()
	if m.input == "" || !strings.Contains(m.gbNote, "links") {
		t.Fatal("a refused post keeps the draft and explains why")
	}
}

func TestAdminListAndRemove(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	h := newHub(newStore())
	for i, txt := range []string{"one", "two", "three", "four"} {
		name := "nova"
		if i%2 == 1 {
			name = "spammer"
		}
		h.post(string(rune('a'+i))+".0.0.1", name, txt)
	}
	out, _ := runAdmin(h, []string{"list"})
	if !strings.Contains(out, "  1  nova") || !strings.Contains(out, "  4  spammer") {
		t.Fatalf("list should number entries:\n%s", out)
	}
	if out, _ := runAdmin(h, []string{"rm", "1", "99"}); !strings.Contains(out, "removed 1 entry") {
		t.Fatalf("rm: %q", out)
	}
	if out, _ := runAdmin(h, []string{"rm-name", "SPAMMER"}); !strings.Contains(out, "removed 2 entries") {
		t.Fatalf("rm-name: %q", out)
	}
	if out, code := runAdmin(h, []string{"rm", "x"}); code == 0 || !strings.Contains(out, "not an entry number") {
		t.Fatal("bad numbers should be refused")
	}
	// Removals persist.
	st := newHub(newStore()).snapshot()
	if len(st.entries) != 1 || st.entries[0].text != "three" {
		t.Fatalf("after removals only 'three' should remain, got %+v", st.entries)
	}
}

func TestAdminKeyFromEnv(t *testing.T) {
	t.Setenv("ADMIN_PUBKEY", "")
	if adminKeyFromEnv() != nil {
		t.Fatal("unset ADMIN_PUBKEY disables admin")
	}
	t.Setenv("ADMIN_PUBKEY", "not a key")
	if adminKeyFromEnv() != nil {
		t.Fatal("a bad key disables admin rather than crashing")
	}
	signer := newSigner(t)
	t.Setenv("ADMIN_PUBKEY", string(gossh.MarshalAuthorizedKey(signer.PublicKey())))
	if k := adminKeyFromEnv(); k == nil || !ssh.KeysEqual(k, signer.PublicKey()) {
		t.Fatal("a valid authorized_keys line should parse")
	}
}

func newSigner(t *testing.T) gossh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := gossh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestAdminOverRealSSH runs the actual auth + middleware stack on a loopback
// port: keyless and random-key visitors still get in, only the admin key can
// run admin commands, and to everyone else "admin" is an unknown command.
func TestAdminOverRealSSH(t *testing.T) {
	adminSigner, otherSigner := newSigner(t), newSigner(t)
	h := newHub(newStore())
	h.post("9.9.9.9", "nova", "hello")

	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := gossh.MarshalPrivateKey(hostPriv, "")
	if err != nil {
		t.Fatal(err)
	}
	opts := append([]ssh.Option{wish.WithHostKeyPEM(pem.EncodeToMemory(block))}, withOpenAuth()...)
	opts = append(opts, wish.WithMiddleware(cliMiddleware, adminMiddleware(h, adminSigner.PublicKey())))
	srv, err := wish.NewServer(opts...)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })

	run := func(auth []gossh.AuthMethod, cmd string) string {
		t.Helper()
		c, err := gossh.Dial("tcp", l.Addr().String(), &gossh.ClientConfig{
			User: "guest", Auth: auth, HostKeyCallback: gossh.InsecureIgnoreHostKey(),
		})
		if err != nil {
			t.Fatalf("dial (%s): %v", cmd, err)
		}
		defer c.Close()
		sess, err := c.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		out, _ := sess.CombinedOutput(cmd)
		return string(out)
	}
	keyless := []gossh.AuthMethod{gossh.KeyboardInteractive(func(string, string, []string, []bool) ([]string, error) {
		return nil, nil
	})}

	if out := run(keyless, "whoami"); !strings.Contains(out, fullName) {
		t.Fatalf("keyless visitors must still get in, got %q", out)
	}
	if out := run(keyless, "admin list"); !strings.Contains(out, "unknown command") {
		t.Fatalf("admin must be hidden from keyless visitors, got %q", out)
	}
	if out := run([]gossh.AuthMethod{gossh.PublicKeys(otherSigner)}, "admin list"); !strings.Contains(out, "unknown command") {
		t.Fatalf("admin must be hidden from other keys, got %q", out)
	}
	if out := run([]gossh.AuthMethod{gossh.PublicKeys(adminSigner)}, "admin list"); !strings.Contains(out, "1  nova") {
		t.Fatalf("the admin key should list entries, got %q", out)
	}
}
