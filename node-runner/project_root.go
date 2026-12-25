package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type nativeProject struct {
	dir          string
	agyProjectID string
	agyNew       bool
}

func (p nativeProject) binding(engine string) string {
	info, err := os.Stat(p.dir)
	if err != nil || !info.IsDir() {
		return ""
	}
	return "native-v1:" + hash([]byte(fmt.Sprintf("%s\x00%s\x00%v\x00%s", engine, p.dir, directoryIdentity(info), p.agyProjectID)))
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

func agyProject(dirPath, home string) string {
	dir := filepath.Join(home, ".gemini", "config", "projects")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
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
				if existingProjectDir(projectFolderPath(uri)) == dirPath {
					return project.ID
				}
			}
		}
	}
	return ""
}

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
