package safepath

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWithin(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "eeg"), 0o755); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(outside, "secret.txt")
	os.WriteFile(secret, []byte("x"), 0o600)
	if err := os.Symlink(outside, filepath.Join(base, "eeg", "link")); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		p    string
		want bool
	}{
		{filepath.Join(base, "eeg", "a.pdf"), true},
		{filepath.Join(base, "eeg", "storno", "a.pdf"), true},
		{base, false},
		{"", false},
		{secret, false},
		{"/etc/passwd", false},
		{"/proc/self/environ", false},
		{filepath.Join(base, "..", "etc", "passwd"), false},
		{filepath.Join(base, "eeg", "..", "..", "etc", "passwd"), false},
		{filepath.Join(base, "eeg", "link", "secret.txt"), false},
		{base + "-evil/a.pdf", false},
	}
	for _, c := range cases {
		if got := Within(base, c.p); got != c.want {
			t.Errorf("Within(%q) = %v, want %v", c.p, got, c.want)
		}
	}
}
