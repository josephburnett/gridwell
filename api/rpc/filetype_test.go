package rpc

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestStampSize(t *testing.T) {
	if n, ok := StampSize(ContentStamp(1794193844311182665, 1234567)); !ok || n != 1234567 {
		t.Errorf("StampSize = %d, %v", n, ok)
	}
	for _, bad := range []string{"", "12", "12-x", "12--3"} {
		if _, ok := StampSize(bad); ok {
			t.Errorf("StampSize(%q) is ok", bad)
		}
	}
}

func TestExtensionType(t *testing.T) {
	for name, want := range map[string]string{
		"archive.tar.gz": "gzip",
		"FIRMWARE.BIN":   "binary",
		"thing.xyz":      "xyz",
		"Makefile":       "file",
		".bashrc":        "file",
		"trailing.":      "file",
	} {
		if got := ExtensionType(name); got != want {
			t.Errorf("ExtensionType(%q) = %q, want %q", name, got, want)
		}
	}
}

// A file's language is read off its whole name before its extension, case
// aside, and a name with neither row is no code.
func TestCodeLanguage(t *testing.T) {
	for name, want := range map[string]string{
		"main.go":             "go",
		"/srv/app/Widget.TSX": "typescript",
		"Makefile":            "makefile",
		"build.mk":            "makefile",
		"Dockerfile":          "dockerfile",
		"pyproject.toml":      "ini",
		"notes.md":            "",
		"app.log":             "",
		"README":              "",
		".bashrc":             "",
	} {
		if got := CodeLanguage(name); got != want {
			t.Errorf("CodeLanguage(%q) = %q, want %q", name, got, want)
		}
	}
}

// Every language the table names is one the page's highlight.js registers,
// in its common bundle or a grammar of its own beside it, so no code file
// shows uncoloured for want of one.
func TestEveryCodeLanguageIsOneThePageColours(t *testing.T) {
	dir := filepath.Join("..", "..", "web", "vendor", "highlight")
	common, err := os.ReadFile(filepath.Join(dir, "highlight.min.js"))
	if err != nil {
		t.Fatal(err)
	}
	for name, lang := range codeLanguages {
		own, _ := os.ReadFile(filepath.Join(dir, lang+".min.js"))
		if !bytes.Contains(common, []byte("grmr_"+lang+":")) && !bytes.Contains(own, []byte(`registerLanguage("`+lang+`"`)) {
			t.Errorf("%s names %q, which web/vendor/highlight does not register", name, lang)
		}
	}
}
