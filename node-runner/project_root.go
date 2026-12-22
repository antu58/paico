package main

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// nativeProject is only a launch-directory hint for an already approved local
// target. It cannot authorize a remote-supplied project ID or change a cloud
// worker's sandbox.
type nativeProject struct {
	dir          string
	agyProjectID string
	agyNew       bool
}

func (p nativeProject) binding(generation string) string {
	return hash([]byte(generation + "\x00" + p.dir + "\x00" + p.agyProjectID))
}

func canonicalProjectPath(path string) string {
	if !filepath.IsAbs(path) {
		return ""
	}
	path = filepath.Clean(path)
	if actual, err := filepath.EvalSymlinks(path); err == nil {
		return filepath.Clean(actual)
	}
	return path
}

func existingProjectDir(path string) string {
	if !filepath.IsAbs(path) {
		return ""
	}
	actual, err := filepath.EvalSymlinks(filepath.Clean(path))
	if err != nil {
		return ""
	}
	if info, err := os.Stat(actual); err != nil || !info.IsDir() {
		return ""
	}
	return actual
}

type projectRootGuard struct {
	config
	home, routerDir string
	tempDirs        []string
}

func newProjectRootGuard(c config, home, routerDir string) projectRootGuard {
	c.StateDir = canonicalProjectPath(c.StateDir)
	g := projectRootGuard{config: c, home: canonicalProjectPath(home), routerDir: canonicalProjectPath(routerDir)}
	for _, path := range []string{os.TempDir(), "/tmp", "/private/tmp", "/var/tmp", "/private/var/tmp"} {
		if canonical := canonicalProjectPath(path); canonical != "" {
			g.tempDirs = append(g.tempDirs, canonical)
		}
	}
	return g
}

func (g projectRootGuard) eligible(path string) bool {
	if path == "" || g.grant(path) == "" {
		return false
	}
	// Never enlarge a target to a home, router, temp root, or their
	// ancestors. A named project within a temporary volume can itself be
	// explicit, but the broad temporary-directory root is not a project.
	if g.home != "" && inside(path, g.home) ||
		g.routerDir != "" && (inside(path, g.routerDir) || inside(g.routerDir, path)) {
		return false
	}
	for _, temp := range g.tempDirs {
		if inside(path, temp) {
			return false
		}
	}
	for _, component := range strings.Split(filepath.ToSlash(path), "/") {
		if strings.HasPrefix(component, ".") {
			return false
		}
	}
	return true
}

func (g projectRootGuard) match(approved, path string) string {
	// Check both the configured spelling and the resolved target; a
	// hidden or unsafe symlink is not a valid project registration.
	if !filepath.IsAbs(path) || !g.eligible(filepath.Clean(path)) {
		return ""
	}
	path = existingProjectDir(path)
	if !g.eligible(path) || !inside(path, approved) {
		return ""
	}
	return path
}

// Codex registers projects as TOML tables keyed by absolute directory.
// Parse TOML, not individual lines: quoted paths may contain escapes, and
// text in a multiline value must not be mistaken for a project table.
func (g projectRootGuard) codexProject(approved, home string) string {
	var config struct {
		Projects map[string]map[string]any `toml:"projects"`
	}
	if toml.Unmarshal(readProbeFile(filepath.Join(home, ".codex", "config.toml")), &config) != nil {
		return ""
	}
	best := ""
	for path := range config.Projects {
		if root := g.match(approved, path); len(root) > len(best) {
			best = root
		}
	}
	return best
}

// Agy resource URIs may use percent-encoded Unicode and can name ordinary
// or Git folders. Only local absolute directories participate in matching.
func projectFolderPath(uri string) string {
	if filepath.IsAbs(uri) {
		return uri
	}
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || u.Opaque != "" || u.User != nil ||
		(u.Host != "" && !strings.EqualFold(u.Host, "localhost")) ||
		u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	path, err := url.PathUnescape(u.EscapedPath())
	if err != nil {
		return ""
	}
	if runtime.GOOS == "windows" && len(path) >= 3 && path[0] == '/' && path[2] == ':' {
		path = path[1:]
	}
	return filepath.FromSlash(path)
}

func (g projectRootGuard) agyProject(approved, home string) (string, string) {
	dir := filepath.Join(home, ".gemini", "config", "projects")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", ""
	}
	best, id := "", ""
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") || entry.IsDir() {
			continue
		}
		var project struct {
			ID               string `json:"id"`
			ProjectResources struct {
				Resources []struct {
					FolderURI string `json:"folderUri"`
					GitFolder struct {
						FolderURI string `json:"folderUri"`
					} `json:"gitFolder"`
				} `json:"resources"`
			} `json:"projectResources"`
		}
		if json.Unmarshal(readProbeFile(filepath.Join(dir, entry.Name())), &project) != nil ||
			len(project.ProjectResources.Resources) != 1 || project.ID == "default-cli-project" || !sessionIDPattern.MatchString(project.ID) {
			continue
		}
		for _, resource := range project.ProjectResources.Resources {
			if resource.FolderURI != "" && resource.GitFolder.FolderURI != "" {
				continue
			}
			for _, uri := range []string{resource.FolderURI, resource.GitFolder.FolderURI} {
				root := g.match(approved, projectFolderPath(uri))
				// os.ReadDir sorts by name, making tied registrations stable.
				if len(root) > len(best) {
					best, id = root, project.ID
				}
			}
		}
	}
	return best, id
}

func (g projectRootGuard) nearestGitRoot(approved string) string {
	for path := approved; g.eligible(path); path = filepath.Dir(path) {
		// Git repositories and worktrees use a directory or a file.
		// Do not follow a symlink pretending to be the repository marker.
		if info, err := os.Lstat(filepath.Join(path, ".git")); err == nil &&
			(info.IsDir() || info.Mode().IsRegular()) {
			return path
		}
	}
	return ""
}

func resolveNativeProject(c config, routerDir, approved, engine string) nativeProject {
	result := nativeProject{dir: approved}
	// This branch deliberately precedes even the home/temporary path
	// lookup, so cloud workers never inspect any host-native projects.
	if c.shared != nil || approved == routerDir || (engine != "codex" && engine != "agy") {
		return result
	}
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		// Without a reliable home boundary, leave the approved working
		// directory untouched rather than adopting an overbroad root.
		return result
	}
	g := newProjectRootGuard(c, home, routerDir)
	approved = existingProjectDir(approved)
	if !g.eligible(approved) {
		return result
	}
	if engine == "codex" {
		if root := g.codexProject(approved, managedHome()); root != "" {
			result.dir = root
			return result
		}
	} else if root, id := g.agyProject(approved, managedHome()); root != "" {
		result.dir, result.agyProjectID = root, id
		return result
	}
	if root := g.nearestGitRoot(approved); root != "" {
		result.dir = root
	} else {
		result.dir = approved
	}
	result.agyNew = engine == "agy"
	return result
}

// Agy takes its prompt in the final --print argument. Project flags apply
// only to new sessions: a runner-owned resume is already bound to its
// original conversation and must not create or switch projects.
func (p nativeProject) agyArguments(args []string, sessionRef string) []string {
	if sessionRef != "" || (!p.agyNew && p.agyProjectID == "") {
		return args
	}
	flags := []string{"--new-project"}
	if p.agyProjectID != "" {
		flags = []string{"--project", p.agyProjectID}
	}
	return append(append(append([]string{}, args[:len(args)-1]...), flags...), args[len(args)-1:]...)
}
