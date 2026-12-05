package mailstore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteMessage(t *testing.T) {
	dataDir := t.TempDir()
	raw := []byte("Subject: Hello\r\n\r\nBody\r\n")
	path, err := WriteMessage(dataDir, "inbox", raw, []string{`\Seen`, `\Flagged`})
	if err != nil {
		t.Fatalf("WriteMessage: %v", err)
	}
	if !strings.HasPrefix(path, filepath.Join(dataDir, "mail", "inbox", "cur")) {
		t.Fatalf("unexpected path %s", path)
	}
	if !strings.Contains(filepath.Base(path), "F") || !strings.Contains(filepath.Base(path), "S") {
		t.Fatalf("flags missing from %s", path)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(raw) {
		t.Fatalf("content mismatch: %q", got)
	}
	entries, err := os.ReadDir(filepath.Join(dataDir, "mail", "inbox", "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("tmp directory is not empty: %d entries", len(entries))
	}

	path2, err := WriteMessage(dataDir, "inbox", raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	if path == path2 {
		t.Fatal("second message reused the same path")
	}
}

func TestFlagsFromMaildir(t *testing.T) {
	flags := FlagsFromMaildir("FS")
	if len(flags) != 2 {
		t.Fatalf("flags = %v", flags)
	}
	want := map[string]bool{`\Flagged`: true, `\Seen`: true}
	for _, f := range flags {
		if !want[f] {
			t.Fatalf("unexpected flag %q", f)
		}
	}
}
