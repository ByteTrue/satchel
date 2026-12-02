package localfile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolve(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("HOME", filepath.Join(root, "home"))

	tests := []struct {
		name  string
		value string
		want  string
	}{
		{name: "absolute", value: filepath.Join(root, "a.png"), want: filepath.Join(root, "a.png")},
		{name: "relative", value: "assets/a.png", want: filepath.Join(root, "assets", "a.png")},
		{name: "home", value: "~/a.png", want: filepath.Join(root, "home", "a.png")},
		{name: "file URL", value: "file://" + filepath.Join(root, "a b.png"), want: filepath.Join(root, "a b.png")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := Resolve(test.value)
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Errorf("Resolve(%q) = %q, want %q", test.value, got, test.want)
			}
		})
	}
}

func TestResolveRejectsFileURLHosts(t *testing.T) {
	for _, value := range []string{"file://localhost/tmp/a.png", "file://evil.test/tmp/a.png", "file://user@localhost/tmp/a.png"} {
		if _, err := Resolve(value); err == nil {
			t.Errorf("Resolve(%q) accepted a file URL host", value)
		}
	}
}

func TestResolveRejectsEmptyPath(t *testing.T) {
	if _, err := Resolve("  "); err == nil {
		t.Fatal("empty path resolved")
	}
}

func TestResolveKeepsExistingRelativeFile(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	if err := os.WriteFile("a.png", []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Resolve("a.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(got); err != nil {
		t.Fatal(err)
	}
}
