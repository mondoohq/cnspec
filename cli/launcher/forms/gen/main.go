// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

// Command gen refreshes connectors.json, the connector metadata (flags,
// arguments, aliases) the launcher's forms are built from when no provider is
// installed. It reads every provider published on the public provider
// registry: each release archive carries the provider's config as <name>.json.
// Providers compiled into cnspec come from the mql module instead.
//
//	make launcher/connectors            # latest release of every provider
//	make launcher/connectors KEEP=1     # the versions already in the file
package main

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Masterminds/semver"
	"github.com/rs/zerolog"
	"github.com/ulikunitz/xz"
	"go.mondoo.com/mql/providers"
	"go.mondoo.com/mql/providers-sdk/v1/plugin"
)

const registry = "https://releases.mondoo.com/providers"

// Provider is one entry of connectors.json.
type Provider struct {
	Name       string
	Version    string
	Connectors []plugin.Connector
}

func main() {
	out := flag.String("out", "connectors.json", "file to write")
	keep := flag.Bool("keep", false, "fetch the provider versions already in -out instead of the latest")
	jobs := flag.Int("j", 8, "parallel downloads")
	flag.Parse()
	zerolog.SetGlobalLevel(zerolog.WarnLevel)
	if err := run(*out, *keep, *jobs); err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
}

func run(out string, keep bool, jobs int) error {
	versions, err := pick(out, keep)
	if err != nil {
		return err
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		cache = os.TempDir()
	}
	cache = filepath.Join(cache, "cnspec-launcher-connectors")
	if err := os.MkdirAll(cache, 0o755); err != nil {
		return err
	}

	var (
		mu   sync.Mutex
		errs []string
		res  []*Provider
		wg   sync.WaitGroup
		sem  = make(chan struct{}, max(jobs, 1))
	)
	for name, version := range versions {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			p, err := fetch(cache, name, version)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, name+" "+version+": "+err.Error())
			} else {
				res = append(res, slim(name, version, p))
			}
		}()
	}
	wg.Wait()
	if len(errs) > 0 {
		sort.Strings(errs)
		return fmt.Errorf("%d providers failed:\n%s", len(errs), strings.Join(errs, "\n"))
	}

	// Providers compiled into cnspec are not published separately. Pointing
	// the provider path at the cache leaves only those.
	providers.CustomProviderPath = cache
	builtins, err := providers.ListAll()
	if err != nil {
		return err
	}
	for _, b := range builtins {
		if b.Provider != nil && versions[b.Name] == "" && b.Name != "mock" && b.Name != "recording" {
			res = append(res, slim(b.Name, "builtin", b.Provider))
		}
	}

	return os.WriteFile(out, encode(dedupe(res)), 0o644)
}

// pick returns the provider versions to fetch: the latest releases, or with
// keep the versions recorded in the existing file.
func pick(out string, keep bool) (map[string]string, error) {
	res := map[string]string{}
	if keep {
		raw, err := os.ReadFile(out)
		if err != nil {
			return nil, err
		}
		var m struct{ Providers []Provider }
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, err
		}
		for _, p := range m.Providers {
			if p.Version != "builtin" {
				res[p.Name] = p.Version
			}
		}
		return res, nil
	}
	raw, err := get(registry + "/latest.json")
	if err != nil {
		return nil, err
	}
	var latest struct {
		Providers []struct{ Name, Version string }
	}
	if err := json.Unmarshal(raw, &latest); err != nil {
		return nil, err
	}
	// A provider whose last release is more than one major version behind
	// the newest is no longer maintained (it was renamed or replaced).
	var newest int64
	for _, p := range latest.Providers {
		if v, err := semver.NewVersion(p.Version); err == nil {
			newest = max(newest, v.Major())
		}
	}
	for _, p := range latest.Providers {
		if v, err := semver.NewVersion(p.Version); err == nil && v.Major() >= newest-1 {
			res[p.Name] = p.Version
		}
	}
	return res, nil
}

var client = &http.Client{Timeout: 5 * time.Minute}

func get(url string) ([]byte, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return io.ReadAll(resp.Body)
}

// fetch reads <name>.json from a provider's linux/amd64 archive (the metadata
// is the same for every platform). The archive is checked against the
// release's SHA256SUMS before anything reads it, and is only ever parsed here,
// never extracted or run. Verified archives are cached.
func fetch(cache, name, version string) (*plugin.Provider, error) {
	base := fmt.Sprintf("%s/%s/%s/", registry, name, version)
	file := fmt.Sprintf("%s_%s_linux_amd64.tar.xz", name, version)
	sums, err := get(base + fmt.Sprintf("%s_%s_SHA256SUMS", name, version))
	if err != nil {
		return nil, err
	}
	want, err := checksum(sums, file)
	if err != nil {
		return nil, err
	}
	archive := filepath.Join(cache, file)
	data, err := os.ReadFile(archive)
	if err != nil || sha256Hex(data) != want {
		if data, err = get(base + file); err != nil {
			return nil, err
		}
		if got := sha256Hex(data); got != want {
			return nil, fmt.Errorf("%s: sha256 %s, SHA256SUMS says %s", file, got, want)
		}
		if err := os.WriteFile(archive+".part", data, 0o644); err != nil {
			return nil, err
		}
		if err := os.Rename(archive+".part", archive); err != nil {
			return nil, err
		}
	}
	raw, err := readMember(data, name+".json")
	if err != nil {
		return nil, fmt.Errorf("cannot read %s.json from %s: %w", name, file, err)
	}
	var p plugin.Provider
	return &p, json.Unmarshal(raw, &p)
}

// checksum finds a file's hash in a SHA256SUMS listing.
func checksum(sums []byte, file string) (string, error) {
	for line := range strings.Lines(string(sums)) {
		f := strings.Fields(line)
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == file && len(f[0]) == sha256.Size*2 {
			return strings.ToLower(f[0]), nil
		}
	}
	return "", fmt.Errorf("SHA256SUMS lists no %s", file)
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// maxMember bounds what one member may decompress to.
const maxMember = 64 << 20

// readMember returns one file of a .tar.xz archive.
func readMember(archive []byte, name string) ([]byte, error) {
	xr, err := xz.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(xr)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil, errors.New("not in the archive")
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeReg && path.Clean(h.Name) == name {
			b, err := io.ReadAll(io.LimitReader(tr, maxMember+1))
			if err == nil && len(b) > maxMember {
				err = errors.New("too large")
			}
			return b, err
		}
	}
}

// slim keeps only what a form needs.
func slim(name, version string, full *plugin.Provider) *Provider {
	p := &Provider{Name: name, Version: version}
	for _, c := range full.Connectors {
		if c.IsHidden {
			continue
		}
		c.Long, c.Maturity = "", ""
		for i := range c.Flags {
			c.Flags[i].Short, c.Flags[i].ConfigEntry = "", ""
		}
		p.Connectors = append(p.Connectors, c)
	}
	return p
}

// dedupe drops providers without connectors, and gives a connector declared
// by two providers (a renamed provider) to the newer one.
func dedupe(in []*Provider) []*Provider {
	sort.Slice(in, func(i, j int) bool {
		if in[i].Version != in[j].Version {
			return newer(in[i].Version, in[j].Version)
		}
		return in[i].Name < in[j].Name
	})
	seen := map[string]bool{}
	var out []*Provider
	for _, p := range in {
		var keep []plugin.Connector
		for _, c := range p.Connectors {
			if !seen[c.Name] {
				seen[c.Name] = true
				keep = append(keep, c)
			}
		}
		if p.Connectors = keep; len(keep) > 0 {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// newer orders builtins first, then by descending version.
func newer(a, b string) bool {
	if a == "builtin" || b == "builtin" {
		return a == "builtin"
	}
	va, ea := semver.NewVersion(a)
	vb, eb := semver.NewVersion(b)
	if ea != nil || eb != nil {
		return a > b
	}
	return va.GreaterThan(vb)
}

// encode writes one provider per line, so a refresh diffs per provider.
func encode(ps []*Provider) []byte {
	var b bytes.Buffer
	b.WriteString("{\n\"generated\": \"Code generated by `make launcher/connectors`. DO NOT EDIT.\",\n")
	fmt.Fprintf(&b, "\"source\": %q,\n\"providers\": [\n", registry)
	for i, p := range ps {
		line, _ := json.Marshal(p)
		b.Write(line)
		if i < len(ps)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString("]}\n")
	return b.Bytes()
}
