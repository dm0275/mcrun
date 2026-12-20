// Package modrinth implements read-only catalog and pinned file access.
package modrinth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/dm0275/mcrun/pkg/mods"
)

const base = "https://api.modrinth.com/v2"

type Client struct{ http *http.Client }

func New() *Client {
	return &Client{http: &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}}
}

type Project struct {
	ID          string `json:"project_id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	ServerSide  string `json:"server_side"`
	ClientSide  string `json:"client_side"`
	Type        string `json:"project_type"`
}

type Version struct {
	ID        string    `json:"id"`
	Number    string    `json:"version_number"`
	Type      string    `json:"version_type"`
	Published time.Time `json:"date_published"`
	Project   string    `json:"project_id"`
	Loaders   []string  `json:"loaders"`
	Games     []string  `json:"game_versions"`
	Files     []File    `json:"files,omitempty"`
}

type File struct {
	Name    string `json:"filename"`
	URL     string `json:"url"`
	Primary bool   `json:"primary"`
	Hashes  struct {
		SHA512 string `json:"sha512"`
	} `json:"hashes"`
}

func (c *Client) get(ctx context.Context, address string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "dm0275/mcrun (https://github.com/dm0275/mcrun)")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, errors.New("could not reach Modrinth")
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		if resp.StatusCode == 429 {
			return nil, errors.New("Modrinth rate limit reached. Try again later.")
		}
		return nil, fmt.Errorf("Modrinth returned HTTP %d", resp.StatusCode)
	}
	return resp.Body, nil
}

func (c *Client) read(ctx context.Context, path string, dst any) error {
	body, err := c.get(ctx, base+path)
	if err != nil {
		return err
	}
	defer body.Close()
	if err := json.NewDecoder(io.LimitReader(body, 16<<20)).Decode(dst); err != nil {
		return errors.New("could not read Modrinth response")
	}
	return nil
}

func (c *Client) project(ctx context.Context, id string) (Project, error) {
	var p struct {
		Project
		CanonicalID string `json:"id"`
	}
	if err := c.read(ctx, "/project/"+url.PathEscape(id), &p); err != nil {
		return Project{}, err
	}
	if p.Type != "mod" || p.ServerSide == "unsupported" || p.CanonicalID == "" {
		return Project{}, errors.New("select a server-compatible Modrinth mod")
	}
	p.Project.ID = p.CanonicalID
	return p.Project, nil
}

func (c *Client) Search(ctx context.Context, target mods.Target, query string) ([]Project, error) {
	if err := target.Validate(); err != nil {
		return nil, err
	}
	if strings.HasPrefix(query, "https://modrinth.com/mod/") {
		u, err := url.Parse(query)
		if err != nil {
			return nil, errors.New("invalid Modrinth URL")
		}
		id := strings.Split(strings.TrimPrefix(u.Path, "/mod/"), "/")[0]
		if !mods.ValidIdentifier(id) {
			return nil, errors.New("invalid Modrinth project")
		}
		p, err := c.project(ctx, id)
		if err != nil {
			return nil, err
		}
		return []Project{p}, nil
	}
	facets, _ := json.Marshal([][]string{{"project_type:mod"}, {"categories:" + target.Loader}, {"versions:" + target.GameVersion}, {"server_side:required", "server_side:optional"}})
	params := url.Values{"query": {query}, "facets": {string(facets)}, "limit": {"20"}}
	var result struct {
		Hits []Project `json:"hits"`
	}
	if err := c.read(ctx, "/search?"+params.Encode(), &result); err != nil {
		return nil, err
	}
	hits := make([]Project, 0, len(result.Hits))
	for _, p := range result.Hits {
		if p.Type == "mod" && p.ServerSide != "unsupported" && mods.ValidIdentifier(p.ID) {
			hits = append(hits, p)
		}
	}
	return hits, nil
}

func (v Version) compatible(t mods.Target, project string) bool {
	return v.Project == project && slices.Contains(v.Loaders, t.Loader) && slices.Contains(v.Games, t.GameVersion)
}

func (v Version) file() (File, error) {
	if len(v.Files) == 0 {
		return File{}, errors.New("no file for this version")
	}
	file := v.Files[0]
	for _, f := range v.Files {
		if f.Primary {
			file = f
			break
		}
	}
	u, err := url.Parse(file.URL)
	if err != nil || u.Scheme != "https" || u.Host != "cdn.modrinth.com" || u.User != nil ||
		!mods.ValidJarName(file.Name) || len(file.Hashes.SHA512) != 128 {
		return File{}, errors.New("no verifiable Modrinth JAR for this version")
	}
	return file, nil
}

func (c *Client) Versions(ctx context.Context, t mods.Target, id string) ([]Version, error) {
	if err := t.Validate(); err != nil {
		return nil, err
	}
	if !mods.ValidIdentifier(id) {
		return nil, errors.New("invalid project ID")
	}
	loaders, _ := json.Marshal([]string{t.Loader})
	games, _ := json.Marshal([]string{t.GameVersion})
	params := url.Values{"loaders": {string(loaders)}, "game_versions": {string(games)}}
	var versions []Version
	if err := c.read(ctx, "/project/"+id+"/version?"+params.Encode(), &versions); err != nil {
		return nil, err
	}
	out := make([]Version, 0, len(versions))
	for _, v := range versions {
		if !v.compatible(t, id) {
			continue
		}
		if _, err := v.file(); err != nil {
			continue
		}
		v.Files = nil
		out = append(out, v)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Published.After(out[j].Published) })
	return out, nil
}

func (c *Client) Open(ctx context.Context, t mods.Target, s mods.Spec) (mods.Artifact, error) {
	if err := t.Validate(); err != nil {
		return mods.Artifact{}, err
	}
	if err := s.Validate(); err != nil || s.Modrinth == nil {
		return mods.Artifact{}, errors.New("invalid Modrinth selection")
	}
	m := s.Modrinth
	p, err := c.project(ctx, m.ProjectID)
	if err != nil {
		return mods.Artifact{}, err
	}
	var v Version
	if err := c.read(ctx, "/version/"+m.VersionID, &v); err != nil {
		return mods.Artifact{}, err
	}
	if v.ID != m.VersionID || p.ID != m.ProjectID || !v.compatible(t, p.ID) {
		return mods.Artifact{}, fmt.Errorf("%s is incompatible with %s %s", p.Title, t.Loader, t.GameVersion)
	}
	file, err := v.file()
	if err != nil {
		return mods.Artifact{}, err
	}
	body, err := c.get(ctx, file.URL)
	if err != nil {
		return mods.Artifact{}, err
	}
	return mods.Artifact{Body: body, SHA512: file.Hashes.SHA512, Spec: mods.Spec{
		Source: mods.SourceModrinth, Name: p.Title, FileName: file.Name,
		Modrinth: &mods.ModrinthSpec{ProjectID: p.ID, VersionID: v.ID, Version: v.Number, ClientSide: p.ClientSide},
	}}, nil
}
