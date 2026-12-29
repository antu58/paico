// Native fixture, including on Windows. A cmd shim or broken argv fails the probe.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	args := os.Args[1:]
	if filepath.Base(os.Args[0]) == "node.exe" {
		if len(args) < 2 || filepath.SplitList(os.Getenv("PATH"))[0] != filepath.Dir(os.Args[0]) {
			os.Exit(2)
		}
		if _, err := os.Stat(args[0]); err != nil {
			os.Exit(3)
		}
		args = args[1:]
	}
	switch strings.Join(args, " ") {
	case "login status":
		if _, err := os.Stat(filepath.Join(os.Getenv("CODEX_HOME"), "auth.json")); err != nil {
			fmt.Println("Not logged in")
			os.Exit(1)
		}
		fmt.Print("Logged in using ChatGPT\r\n")
	case "debug models --bundled":
		fmt.Print(`{"models":[{"slug":"portable-model","supported_reasoning_levels":[{"effort":"high"}]}]}`)
	case "--version":
		fmt.Fprintln(os.Stderr, "warning: runtime 24.1.0 in private directory")
		fmt.Print("\x1b[32mcodex-cli v0.180.0\x1b[0m\r\n")
	default:
		name := "help"
		if strings.HasPrefix(strings.Join(args, " "), "features list --disable ") {
			name = "features"
		} else if strings.Join(args, " ") != "exec --help" {
			os.Exit(4)
		}
		out, err := os.ReadFile(filepath.Join(filepath.Dir(os.Args[0]), name))
		if err != nil {
			os.Exit(5)
		}
		fmt.Print(string(out))
	}
}
