package protocol

import (
	"testing"
)

func TestDeviceHomeAlias(t *testing.T) {
	for _, tc := range []struct{ raw, home, want string }{
		{"~/Desktop", "/Users/demo", "/Users/demo/Desktop"},
		{"~/Desktop/Project", `C:\Users\demo`, `C:\Users\demo\Desktop\Project`},
		{`~\Desktop`, `C:\Users\demo`, `C:\Users\demo\Desktop`},
		{"~/Desktop", "", "~/Desktop"},
		{"~other/Desktop", "/home/demo", "~other/Desktop"},
	} {
		if got := ExpandDeviceHome(tc.raw, tc.home); got != tc.want {
			t.Error(tc, got)
		}
	}
}
