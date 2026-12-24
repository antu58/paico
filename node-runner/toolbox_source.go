package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	agyManifests = "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/"
	nodeDist     = "https://nodejs.org/dist/"
	npmRegistry  = "https://registry.npmjs.org/"
)

var (
	errSource     = errors.New("network")
	errIntegrity  = errors.New("integrity")
	errPlatform   = errors.New("unsupported")
	errPackage    = errors.New("package")
	errSelfTest   = errors.New("self_test")
	stableVersion = regexp.MustCompile(`^(0|[1-9][0-9]{0,5})(\.(0|[1-9][0-9]{0,5})){2}$`)
	agyURL        = regexp.MustCompile(`^https://storage\.googleapis\.com/antigravity-public/antigravity-cli/([0-9.]+)-[0-9]+/(.+)$`)
)

type distribution struct {
	version, url string
	digest       []byte
}

type publisher struct{ client *http.Client }

func officialSources() publisher {
	return publisher{&http.Client{Timeout: 15 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) <= 3 && r.URL.Scheme == "https" && r.URL.User == nil && via[0].URL.Host == "api.github.com" && via[0].Header.Get("Accept") == "application/octet-stream" && r.URL.Host == "release-assets.githubusercontent.com" {
			return nil
		}
		return errSource
	}}}
}

func (s publisher) get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, errSource
	}
	if req.URL.Host == "api.github.com" && strings.Contains(req.URL.Path, "/releases/assets/") {
		req.Header.Set("Accept", "application/octet-stream")
	}
	res, err := s.client.Do(req)
	if err != nil {
		return nil, errSource
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, errSource
	}
	return res, nil
}

func (s publisher) metadata(ctx context.Context, url string, dst any) error {
	res, err := s.get(ctx, url)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if err != nil || len(data) >= 2<<20 {
		return errSource
	}
	if raw, ok := dst.(*string); ok {
		*raw = string(data)
		return nil
	}
	if json.Unmarshal(data, dst) != nil {
		return errIntegrity
	}
	return nil
}

func target() (string, string) {
	return packageTarget(runtime.GOOS, runtime.GOARCH)
}

func packageTarget(osName, arch string) (string, string) {
	if osName == "windows" {
		osName = "win32"
	}
	if arch == "amd64" {
		arch = "x64"
	}
	return osName, arch
}

func supportedPlatform() bool {
	return (runtime.GOOS == "darwin" || runtime.GOOS == "linux" || runtime.GOOS == "windows") && (runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64")
}

func githubAsset(name string) (prefix, file string) {
	_, arch := target()
	if name == "github" {
		platform := map[string]string{"darwin": "macOS", "windows": "windows", "linux": "linux"}[runtime.GOOS]
		ext := ".zip"
		if runtime.GOOS == "linux" {
			ext = ".tar.gz"
		}
		return "v", "gh_VERSION_" + platform + "_" + runtime.GOARCH + ext
	}
	if name == "codex" {
		triple := map[string]string{"arm64": "aarch64", "amd64": "x86_64"}[runtime.GOARCH] + map[string]string{"darwin": "-apple-darwin", "linux": "-unknown-linux-musl", "windows": "-pc-windows-msvc"}[runtime.GOOS]
		return "rust-v", "codex-package-" + triple + ".tar.gz"
	}
	_, tool, _ := strings.Cut(managedTools[name].repo, "/")
	ext := ".tar.gz"
	if runtime.GOOS == "windows" || name == "opencode" && runtime.GOOS == "darwin" {
		ext = ".zip"
	}
	return "v", tool + "-" + runtime.GOOS + "-" + arch + ext
}

func agyAsset() string {
	_, arch := target()
	platform := map[string]string{"darwin": "mac", "linux": "linux", "windows": "windows"}[runtime.GOOS]
	ext := ".tar.gz"
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	return runtime.GOOS + "-" + map[string]string{"x64": "x64", "arm64": "arm"}[arch] + "/cli_" + platform + "_" + arch + ext
}

func (s publisher) release(ctx context.Context, name string) (distribution, error) {
	if !supportedPlatform() {
		return distribution{}, errPlatform
	}
	d, err := s.resolveRelease(ctx, name)
	if err == nil && older(d.version, managedTools[name].minimum) {
		return distribution{}, errSelfTest
	}
	return d, err
}

func (s publisher) resolveRelease(ctx context.Context, name string) (distribution, error) {
	var d distribution
	osName, arch := target()
	switch name {
	case "agy":
		var r struct{ Version, URL, SHA512 string }
		if err := s.metadata(ctx, agyManifests+runtime.GOOS+"_"+runtime.GOARCH+".json", &r); err != nil {
			return d, err
		}
		m := agyURL.FindStringSubmatch(r.URL)
		digest, err := hex.DecodeString(r.SHA512)
		if err == nil && len(digest) == 64 && stableVersion.MatchString(r.Version) && m != nil && m[1] == r.Version && m[2] == agyAsset() {
			return distribution{r.Version, r.URL, digest}, nil
		}
	case "node":
		var sums string
		if err := s.metadata(ctx, nodeDist+"latest-v24.x/SHASUMS256.txt", &sums); err != nil {
			return d, err
		}
		ext := ".tar.gz"
		if osName == "win32" {
			osName, ext = "win", ".zip"
		}
		for line := range strings.SplitSeq(sums, "\n") {
			f := strings.Fields(line)
			if len(f) != 2 || !validHash.MatchString(f[0]) {
				continue
			}
			version, _, _ := strings.Cut(strings.TrimPrefix(f[1], "node-v"), "-")
			if stableVersion.MatchString(version) && strings.HasPrefix(version, "24.") && f[1] == "node-v"+version+"-"+osName+"-"+arch+ext {
				digest, _ := hex.DecodeString(f[0])
				return distribution{version, nodeDist + "v" + version + "/" + f[1], digest}, nil
			}
		}
	case "codex", "pi-agent", "opencode", "github":
		repo := managedTools[name].repo
		api := "https://api.github.com/repos/" + repo + "/releases/"
		var r struct {
			Tag               string `json:"tag_name"`
			Draft, Prerelease bool
			Assets            []struct {
				ID           int64
				Name, Digest string
				URL          string `json:"browser_download_url"`
			}
		}
		if err := s.metadata(ctx, api+"latest", &r); err != nil {
			return d, err
		}
		prefix, file := githubAsset(name)
		version := strings.TrimPrefix(r.Tag, prefix)
		file = strings.Replace(file, "VERSION", version, 1)
		if r.Draft || r.Prerelease || !stableVersion.MatchString(version) || r.Tag != prefix+version {
			return d, errIntegrity
		}
		for _, a := range r.Assets {
			if a.Name != file {
				continue
			}
			url := "https://github.com/" + repo + "/releases/download/" + r.Tag + "/" + file
			digest, err := hex.DecodeString(strings.TrimPrefix(a.Digest, "sha256:"))
			if a.ID <= 0 || a.URL != url || !strings.HasPrefix(a.Digest, "sha256:") || err != nil || len(digest) != sha256.Size {
				return d, errIntegrity
			}
			// Fetch this exact immutable asset ID, not a mutable tag URL.
			return distribution{version, api + "assets/" + strconv.FormatInt(a.ID, 10), digest}, nil
		}
		return d, errPlatform
	default:
		pkg := managedTools[name].pkg
		if pkg == "" {
			return d, errPlatform
		}
		d, err := s.npmRelease(ctx, pkg, "latest")
		if err != nil || name != "claude" {
			return d, err
		}
		// Follow the wrapper's latest, not an independently promoted native
		// package or the postinstall script that replaces its placeholder.
		return s.npmRelease(ctx, pkg+"-"+osName+"-"+arch, d.version)
	}
	return d, errIntegrity
}

func (s publisher) npmRelease(ctx context.Context, pkg, tag string) (distribution, error) {
	var r struct {
		Name, Version string
		Dist          struct{ Tarball, Integrity string }
	}
	if err := s.metadata(ctx, npmRegistry+pkg+"/"+tag, &r); err != nil {
		return distribution{}, err
	}
	_, short, _ := strings.Cut(pkg, "/")
	encoded, ok := strings.CutPrefix(r.Dist.Integrity, "sha512-")
	digest, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if !ok || err != nil || len(digest) != sha512.Size || len(encoded) != base64.StdEncoding.EncodedLen(sha512.Size) ||
		r.Name != pkg || !stableVersion.MatchString(r.Version) || tag != "latest" && r.Version != tag ||
		r.Dist.Tarball != npmRegistry+pkg+"/-/"+short+"-"+r.Version+".tgz" {
		return distribution{}, errIntegrity
	}
	return distribution{r.Version, r.Dist.Tarball, digest}, nil
}

type downloadProgress func(int64, int64)

func (s publisher) download(ctx context.Context, d distribution, path string, progress downloadProgress) error {
	res, err := s.get(ctx, d.url)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return err
	}
	defer out.Close()
	hash := sha256.New()
	if len(d.digest) == 64 {
		hash = sha512.New()
	}
	dst := io.MultiWriter(out, hash)
	var total int64
	for {
		n, err := io.CopyN(dst, res.Body, 256<<10)
		total += n
		if total > 1<<30 {
			return errPackage
		}
		progress(total, res.ContentLength)
		if err == io.EOF {
			break
		}
		if err != nil {
			return errSource
		}
	}
	if subtle.ConstantTimeCompare(hash.Sum(nil), d.digest) != 1 {
		return errIntegrity
	}
	return out.Close()
}

// Only ordinary files in the published binary/runtime trees enter a new,
// private staging directory. Never unpack links, devices or traversal paths.
func unpack(ctx context.Context, archive, dir, tool string) error {
	remaining := int64(2 << 30)
	extract := func(name string, r io.Reader) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		name = strings.TrimPrefix(name, "./")
		if !filepath.IsLocal(name) || filepath.ToSlash(filepath.Clean(name)) != name || strings.ContainsAny(name, "\\:") {
			return errPackage
		}
		switch tool {
		case "github":
			if runtime.GOOS == "windows" {
				if name != "bin/gh.exe" {
					return nil
				}
				name = "gh.exe"
			} else {
				if _, tail, _ := strings.Cut(name, "/"); tail != "bin/gh" {
					return nil
				}
				name = "gh"
			}
		case "agy":
			if name != "antigravity" {
				return nil
			}
			name = "agy"
		case "node":
			_, name, _ = strings.Cut(name, "/")
			name = strings.TrimPrefix(name, "lib/")
			if name != "bin/node" && name != "node.exe" && !strings.HasPrefix(name, "node_modules/npm/") {
				return nil
			}
			name = "runtime/" + name
		}
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
		if err != nil {
			return err
		}
		defer file.Close()
		n, err := io.Copy(file, io.LimitReader(r, remaining+1))
		remaining -= n
		if remaining < 0 {
			return errPackage
		}
		return err
	}
	if strings.HasSuffix(archive, ".zip") {
		z, err := zip.OpenReader(archive)
		if err != nil {
			return err
		}
		defer z.Close()
		for _, file := range z.File {
			if !file.Mode().IsRegular() {
				continue
			}
			r, err := file.Open()
			if err != nil {
				return err
			}
			err = extract(file.Name, r)
			r.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag == tar.TypeReg {
			if err := extract(h.Name, tr); err != nil {
				return err
			}
		}
	}
}

func nodeBinary(dir, platform string) string {
	if platform == "windows" {
		return filepath.Join(dir, "runtime", "node.exe")
	}
	return filepath.Join(dir, "runtime", "bin", "node")
}

func (s publisher) stage(ctx context.Context, dir, name string, d distribution, progress downloadProgress) error {
	if name == "agy" && runtime.GOOS == "windows" {
		return s.download(ctx, d, filepath.Join(dir, "agy.exe"), progress)
	}
	filename := d.url
	if managedTools[name].repo != "" {
		_, filename = githubAsset(name)
	}
	path := filepath.Join(dir, "download"+filepath.Ext(filename))
	defer os.Remove(path)
	npm := managedTools[name].pkg != ""
	var packageBytes int64
	report := progress
	if npm {
		report = func(n, _ int64) { packageBytes = n; progress(n, 0) }
	}
	if err := s.download(ctx, d, path, report); err != nil {
		return err
	}
	if !npm {
		return unpack(ctx, path, dir, name)
	}
	node, err := s.release(ctx, "node")
	if err != nil {
		return err
	}
	if err = s.stage(ctx, dir, "node", node, func(n, total int64) {
		if total > 0 {
			total += packageBytes
		}
		progress(packageBytes+n, total)
	}); err != nil {
		return err
	}
	// No user .npmrc, external registries, global prefix, lifecycle scripts or
	// inherited secrets. These packages ship self-contained tarballs.
	scratch := filepath.Join(dir, "npm-home")
	if err = os.Mkdir(scratch, 0700); err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	cmd := exec.CommandContext(ctx, nodeBinary(dir, runtime.GOOS), filepath.Join(dir, "runtime", "node_modules", "npm", "bin", "npm-cli.js"), "install", "--offline", "--ignore-scripts", "--omit=optional", "--no-fund", "--no-audit", "--no-save", "--no-package-lock", "--prefix", dir, "--cache", scratch, "--userconfig", filepath.Join(scratch, "npmrc"), path)
	cmd.Dir = dir
	cmd.Env = withEnv(localProcessEnv(safeEnv()), "PATH", filepath.Dir(cmd.Path))
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
		cmd.Env = withEnv(cmd.Env, key, scratch)
	}
	configureProcess(cmd)
	if cmd.Run() != nil {
		return errPackage
	}
	if name == "claude" {
		return os.RemoveAll(filepath.Join(dir, "runtime"))
	}
	return nil
}
