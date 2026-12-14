package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dm0275/mcrun/pkg/minecraft"
	"github.com/dm0275/mcrun/pkg/mods"
)

func sendMods(t *testing.T, s *Server, method, path, config string, files map[string][]byte, want int) string {
	t.Helper()
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	if err := form.WriteField("config", config); err != nil {
		t.Fatal(err)
	}
	for name, data := range files {
		w, err := form.CreateFormFile("files", name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(method, path, &buf)
	r.Header.Set("Content-Type", form.FormDataContentType())
	res := httptest.NewRecorder()
	s.httpServer.Handler.ServeHTTP(res, r)
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	if res.Code != want {
		t.Fatalf("%s %s: got %d, want %d: %s", method, path, res.Code, want, res.Body)
	}
	return res.Body.String()
}

func TestModUploadRejectsBrowserForms(t *testing.T) {
	r := httptest.NewRequest("POST", "/servers", nil)
	r.Header.Set("Origin", "https://example.com")
	r.Header.Set("Content-Type", "multipart/form-data")
	w := httptest.NewRecorder()
	NewServer("127.0.0.1", 0).httpServer.Handler.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("unexpected response %d", w.Code)
	}
}

func TestModManager(t *testing.T) {
	home, bin := t.TempDir(), t.TempDir()
	t.Setenv("MCRUN_DIR", home)
	t.Setenv("MCRUN_MOD_MAX_UPLOAD_MIB", "1")
	writePrismTestFile(t, filepath.Join(bin, "docker"), "#!/bin/sh\nexit 0\n", 0755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	s := NewServer("127.0.0.1", 0)
	const path = "/servers/test"
	jar := func(n string) []byte { return makePrismTestZIP(t, map[string]string{"META-INF/mods.toml": n}) }
	sendMods(t, s, "POST", "/servers", `{"type":"forge","worldName":"test","maxMemory":"5G"}`, map[string][]byte{"first.jar": jar("one"), "second.jar": jar("two")}, 201)
	load := func() *minecraft.ServerMetadata {
		t.Helper()
		meta, err := minecraft.LoadWorldMetadata("test")
		if err != nil {
			t.Fatal(err)
		}
		return meta
	}
	meta := load()
	if len(meta.Mods) != 2 || len(meta.Mods[0].SHA256) != 64 || meta.MaxMemory != "5G" {
		t.Fatalf("created: %+v", meta)
	}
	dir := filepath.Join(home, "test", "mods")
	writePrismTestFile(t, filepath.Join(dir, "manual.jar"), "manual", 0644)
	for name, data := range map[string][]byte{
		"copy.jar": jar("one"), "MANUAL.jar": jar("different"), "bad.jar": []byte("invalid"),
		"wrong.jar": makePrismTestZIP(t, map[string]string{"fabric.mod.json": "{}"}),
	} {
		sendMods(t, s, "PATCH", path, `{}`, map[string][]byte{name: data}, 422)
	}
	sendMods(t, s, "PATCH", path, `{}`, map[string][]byte{"../bad.jar": jar("bad")}, 400)
	sendMods(t, s, "PATCH", path, `{}`, map[string][]byte{"huge.jar": make([]byte, (1<<20)+1)}, 413)
	sendMods(t, s, "PATCH", path, `{"mods":[]}`, map[string][]byte{"ok.jar": jar("valid"), "bad.jar": {}}, 422)
	if !load().UpdatedAt.Equal(meta.UpdatedAt) {
		t.Fatal("invalid request changed metadata")
	}
	for _, m := range meta.Mods {
		if _, err := os.Stat(filepath.Join(dir, m.FileName)); err != nil {
			t.Fatal(err)
		}
	}
	patch := func(list []mods.Spec, status int) {
		t.Helper()
		b, err := json.Marshal(map[string]any{"mods": list, "expectedUpdatedAt": meta.UpdatedAt})
		if err != nil {
			t.Fatal(err)
		}
		res := prismTestRequest(s, http.MethodPatch, path, "application/json", b)
		if res.Code != status {
			t.Fatalf("patch: %d %s", res.Code, res.Body)
		}
	}
	meta.Mods[0].Disabled = true
	first := filepath.Join(dir, meta.Mods[0].FileName)
	patch(meta.Mods, 200)
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Fatal("disabled JAR still present")
	}
	patch([]mods.Spec{}, 409)
	meta = load()
	meta.Mods[0].Disabled = false
	patch(meta.Mods[:1], 200)
	if _, err := os.Stat(first); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, meta.Mods[1].FileName)); !os.IsNotExist(err) {
		t.Fatal("removed JAR still present")
	}
	sendMods(t, s, "PATCH", path, `{}`, map[string][]byte{"third.jar": jar("three")}, 200)
	if len(load().Mods) != 2 {
		t.Fatal("adding files lost a mod")
	}
	if data, err := os.ReadFile(filepath.Join(dir, "manual.jar")); err != nil || string(data) != "manual" {
		t.Fatal("manual file lost")
	}
}

func TestDeferredCurseForgeAndRollback(t *testing.T) {
	t.Setenv("MCRUN_DIR", t.TempDir())
	cfg := minecraft.NewMinecraftForgeConfig()
	cfg.WorldName = "legacy"
	cfg.Mods = []mods.Spec{{Source: "curseforge", FileName: "legacy.jar", CurseForge: &mods.CurseForgeSpec{ProjectID: 10}}}
	if err := minecraft.SetupDirectories(cfg); err != nil {
		t.Fatal(err)
	}
	if err := minecraft.SaveServerMetadata(cfg); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(cfg.ModsDir, "legacy.jar")
	writePrismTestFile(t, old, "legacy", 0644)
	s := NewServer("127.0.0.1", 0)
	for _, disabled := range []bool{true, false} {
		cfg.Mods[0].Disabled = disabled
		body, err := json.Marshal(UpdateServerRequest{Mods: cfg.Mods})
		if err != nil {
			t.Fatal(err)
		}
		res := prismTestRequest(s, http.MethodPatch, "/servers/legacy", "application/json", body)
		if res.Code != 200 {
			t.Fatalf("toggle legacy mod: %d %s", res.Code, res.Body)
		}
		if _, err := os.Stat(old); os.IsNotExist(err) != disabled {
			t.Fatalf("unexpected file state after setting disabled=%v: %v", disabled, err)
		}
	}
	for _, tc := range []struct {
		method, path string
		want         int
	}{{"POST", "/servers", 400}, {"PATCH", "/servers/legacy", 422}} {
		res := prismTestRequest(s, tc.method, tc.path, "application/json", []byte(`{"worldName":"new","type":"forge","mods":[{"source":"curseforge","curseforge":{"projectId":11}}]}`))
		if res.Code != tc.want || !strings.Contains(res.Body.String(), "deferred") {
			t.Fatalf("%d %s", res.Code, res.Body)
		}
	}
	if err := os.Mkdir(filepath.Join(cfg.McRunDir, "docker-compose-legacy.yaml"), 0755); err != nil {
		t.Fatal(err)
	}
	sendMods(t, s, "PATCH", "/servers/legacy", `{"mods":[],"maxMemory":"6G"}`, map[string][]byte{"new.jar": makePrismTestZIP(t, map[string]string{"META-INF/mods.toml": "new"})}, 500)
	if data, err := os.ReadFile(old); err != nil || string(data) != "legacy" {
		t.Fatal("rollback lost old JAR")
	}
	if _, err := os.Stat(filepath.Join(cfg.ModsDir, "new.jar")); !os.IsNotExist(err) {
		t.Fatal("rollback left a new JAR")
	}
}
