package modrinth

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha512"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dm0275/mcrun/pkg/mods"
)

type transport func(*http.Request) *http.Response

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }

func TestModrinth(t *testing.T) {
	var jar bytes.Buffer
	z := zip.NewWriter(&jar)
	if _, err := z.Create("META-INF/mods.toml"); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha512.Sum512(jar.Bytes()))
	version := func(loader string) string {
		return fmt.Sprintf(`{"id":"pinned","version_type":"release","version_number":"4.2","project_id":"abc","loaders":["%s"],"game_versions":["1.20.1"],"files":[{"filename":"sources.jar"},{"primary":true,"filename":"good.jar","url":"https://cdn.modrinth.com/good.jar","hashes":{"sha512":"%s"}}]}`, loader, digest)
	}
	c := New()
	c.http.Transport = transport(func(r *http.Request) *http.Response {
		if r.Method != "GET" || !strings.Contains(r.UserAgent(), "mcrun") {
			t.Fatal("unexpected request")
		}
		data := ""
		switch r.URL.Host + r.URL.Path {
		case "api.modrinth.com/v2/search":
			q := r.URL.Query()
			if q.Get("query") != "name & id" || !strings.Contains(q.Get("facets"), "categories:forge") || !strings.Contains(q.Get("facets"), "versions:1.20.1") {
				t.Fatal(q)
			}
			data = `{"hits":[{"project_id":"abc","title":"Example","project_type":"mod","server_side":"optional"},{"project_id":"xyz","project_type":"mod","server_side":"unsupported"}]}`
		case "api.modrinth.com/v2/project/abc", "api.modrinth.com/v2/project/example":
			data = `{"id":"abc","title":"Example","project_type":"mod","server_side":"optional","client_side":"unsupported"}`
		case "api.modrinth.com/v2/project/abc/version":
			data = "[" + version("fabric") + "," + version("forge") + "]"
		case "api.modrinth.com/v2/version/pinned":
			data = version("forge")
		case "cdn.modrinth.com/good.jar":
			data = jar.String()
		default:
			t.Fatalf("unexpected URL: %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}
	})
	ctx := context.Background()
	target := mods.Target{Loader: "forge", GameVersion: "1.20.1"}
	for _, query := range []string{"name & id", "https://modrinth.com/mod/example"} {
		hits, err := c.Search(ctx, target, query)
		if err != nil || len(hits) != 1 || hits[0].ID != "abc" {
			t.Fatalf("search: %+v %v", hits, err)
		}
	}
	versions, err := c.Versions(ctx, target, "abc")
	if err != nil || len(versions) != 1 || versions[0].ID != "pinned" {
		t.Fatalf("versions: %+v %v", versions, err)
	}
	spec := mods.Spec{Source: mods.SourceModrinth, Modrinth: &mods.ModrinthSpec{ProjectID: "abc", VersionID: "pinned"}, DownloadURL: "https://example.invalid"}
	fetch := func() (mods.Spec, error) {
		a, err := c.Open(ctx, target, spec)
		if err != nil {
			return mods.Spec{}, err
		}
		return mods.Stage(a, filepath.Join(t.TempDir(), "staged"), target.Loader, 1<<20)
	}
	installed, err := fetch()
	if err != nil || installed.FileName != "good.jar" || installed.Modrinth.Version != "4.2" || installed.Name != "Example" || installed.Modrinth.ClientSide != "unsupported" {
		t.Fatalf("install: %+v %v", installed, err)
	}
	digest = strings.Repeat("0", 128)
	if _, err := fetch(); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("bad digest: %v", err)
	}
	target.Loader = "fabric"
	if _, err := fetch(); err == nil || !strings.Contains(err.Error(), "incompatible") {
		t.Fatalf("wrong loader: %v", err)
	}
}
