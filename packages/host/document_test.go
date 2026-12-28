package host

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestWorkerDocument(t *testing.T) {
	short := strings.Repeat("a", 32<<10)
	if got, _, err := WorkerDocument(short, nil); err != nil || got != short {
		t.Fatal("inline boundary changed")
	}
	body := short + "😀\r\nTAIL "
	prompt, cleanup, err := WorkerDocument(body, nil)
	if err != nil || strings.Contains(prompt, "TAIL") {
		t.Fatal("instruction inlined")
	}
	defer cleanup()
	_, name, _ := strings.Cut(prompt, "): ")
	file, err := strconv.Unquote(name)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != body {
		t.Fatal("invalid document")
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm()&0222 != 0 {
		t.Fatal("writable document")
	}
	cleanup()
	if _, err = os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("document retained")
	}
}
