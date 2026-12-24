package main

import (
	"io"
	"runtime"
	"testing"

	"github.com/charmbracelet/ssh"
	"github.com/pkg/sftp"
)

func sftpClient(t *testing.T) *sftp.Client {
	t.Helper()
	_, dial := serveSSH(t, ssh.Option(withSFTP(buildAssetFS())))
	c, err := sftp.NewClient(dial())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestSFTPLimitsOpenFiles(t *testing.T) {
	c := sftpClient(t)
	open := []*sftp.File{}
	for range maxOpenFiles {
		f, err := c.Open("resume.txt")
		if err != nil {
			t.Fatalf("file %d: %v", len(open)+1, err)
		}
		open = append(open, f)
	}
	if _, err := c.Open("resume.txt"); err == nil {
		t.Fatalf("opened more than %d files at once", maxOpenFiles)
	}
	if _, err := c.ReadDir("/"); err == nil {
		t.Fatal("an open folder should count too")
	}
	// Closing one makes room, as often as you like.
	for range 3 * maxOpenFiles {
		_ = open[0].Close()
		f, err := c.Open("resume.txt")
		if err != nil {
			t.Fatal("closing a file should make room:", err)
		}
		open[0] = f
	}
	if b, err := io.ReadAll(open[0]); err != nil || string(b) != resumeText() {
		t.Fatalf("read %d bytes, %v", len(b), err)
	}
}

// Misses and folder listings must give their place back.
func TestSFTPBrowsingIsNotLimited(t *testing.T) {
	c := sftpClient(t)
	for range 3 * maxOpenFiles {
		if _, err := c.Open("missing.txt"); err == nil {
			t.Fatal("opened a file that is not there")
		}
		if files, err := c.ReadDir("/"); err != nil || len(files) != 3 {
			t.Fatalf("listing: %d files, %v", len(files), err)
		}
		if _, err := c.Stat("card.txt"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSFTPOpenDoesNotCopyTheFile(t *testing.T) {
	h := &sftpFS{fsys: buildAssetFS()}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range maxOpenFiles {
		if _, err := h.Fileread(sftp.NewRequest("Get", "/resume.txt")); err != nil {
			t.Fatal(err)
		}
	}
	runtime.ReadMemStats(&after)
	if per := (after.TotalAlloc - before.TotalAlloc) / maxOpenFiles; per > 1024 {
		t.Errorf("each open allocates %d bytes for a %d byte file", per, len(resumeText()))
	}
}
