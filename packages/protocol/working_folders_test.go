package protocol

import (
	"slices"
	"testing"
)

func TestWorkingFolderGrantPaths(t *testing.T) {
	for _, p := range []string{"", " ", "~", "a", "../src", "/", "/Applications", "/etc", "/boot", "/System/a", "/home/user", "/Users/user", "/var", "/private/var/db", "/src/.ssh", "/src/.Pi/keys", "/src/.git", "/src/../project", "/src\nproject", "/src\u202e/hidden", "/src/.aws/key", `C:\`, `\\server\files`, `C:\Windows\Temp`, `C:\src\..\other`, `C:\Users\me\AppData\a`, `C:\src\file:stream`} {
		if GrantPaths([]string{"/src/good", p}) != nil {
			t.Errorf("accepted %q", p)
		}
	}
	if got := GrantPaths([]string{"/src/a//", "/src/./a", "/src/b", "c:/src/c", `C:\src\c`}); !slices.Equal(got, []string{"/src/a", "/src/b", `C:\src\c`}) {
		t.Fatal(got)
	}
	if GrantPaths(nil) != nil || GrantPaths(slices.Repeat([]string{"/src"}, 21)) != nil || len(GrantPaths(slices.Repeat([]string{"/src"}, 20))) != 1 {
		t.Fatal("batch limit")
	}
}
