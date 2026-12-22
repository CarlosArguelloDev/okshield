package docker

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDockerActions(t *testing.T) {
	var got []string
	var disconnBody struct {
		Container string
		Force     bool
	}
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.RequestURI())
		switch r.URL.Path {
		case "/networks/n1/disconnect":
			if err := json.NewDecoder(r.Body).Decode(&disconnBody); err != nil {
				t.Errorf("decode disconnect body: %v", err)
			}
		case "/images/prune", "/volumes/prune":
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"SpaceReclaimed":4096}`))
			return
		case "/images/create":
			w.WriteHeader(http.StatusOK)
			w.Write([]byte("{\"status\":\"Pulling\"}\n{\"status\":\"Downloaded\"}\n"))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	ctx := context.Background()
	calls := []struct {
		name string
		fn   func() error
		want string
	}{
		{"start", func() error { return c.StartContainer(ctx, "c1") }, "POST /containers/c1/start"},
		{"stop", func() error { return c.StopContainer(ctx, "c1") }, "POST /containers/c1/stop"},
		{"kill", func() error { return c.KillContainer(ctx, "c1") }, "POST /containers/c1/kill"},
		{"restart", func() error { return c.RestartContainer(ctx, "c1") }, "POST /containers/c1/restart"},
		{"pause", func() error { return c.PauseContainer(ctx, "c1") }, "POST /containers/c1/pause"},
		{"unpause", func() error { return c.UnpauseContainer(ctx, "c1") }, "POST /containers/c1/unpause"},
		{"rm", func() error { return c.RemoveContainer(ctx, "c1", true) }, "DELETE /containers/c1?force=1"},
		{"disconnect", func() error { return c.DisconnectNetwork(ctx, "n1", "c1") }, "POST /networks/n1/disconnect"},
		{"prune-net", func() error { return c.PruneNetworks(ctx) }, "POST /networks/prune"},
		{"rm-vol", func() error { return c.RemoveVolume(ctx, "v1") }, "DELETE /volumes/v1"},
		{"prune-vol", func() error {
			n, err := c.PruneVolumes(ctx)
			if err == nil && n != 4096 {
				t.Errorf("PruneVolumes reclaimed = %d, want 4096", n)
			}
			return err
		}, "POST /volumes/prune"},
		{"pull-img", func() error { return c.PullImage(ctx, "nginx:alpine") }, "POST /images/create?fromImage=nginx%3Aalpine"},
		{"rm-img", func() error { return c.RemoveImage(ctx, "img1") }, "DELETE /images/img1"},
		{"prune-img", func() error {
			n, err := c.PruneImages(ctx)
			if err == nil && n != 4096 {
				t.Errorf("PruneImages reclaimed = %d, want 4096", n)
			}
			return err
		}, "POST /images/prune"},
	}

	for i, tc := range calls {
		if err := tc.fn(); err != nil {
			t.Fatalf("%s failed: %v", tc.name, err)
		}
		if got[i] != tc.want {
			t.Errorf("%s request = %q, want %q", tc.name, got[i], tc.want)
		}
	}
	if disconnBody.Container != "c1" || !disconnBody.Force {
		t.Errorf("disconnect payload = %+v", disconnBody)
	}
}

func TestPullImageNDJSONError(t *testing.T) {
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("{\"status\":\"Pulling\"}\n{\"error\":\"manifest unknown\",\"errorDetail\":{\"message\":\"manifest unknown\"}}\n"))
	}))
	err := c.PullImage(context.Background(), "bad/image:nope")
	if err == nil || !strings.Contains(err.Error(), "manifest unknown") {
		t.Fatalf("expected manifest unknown error, got %v", err)
	}
}

func TestLookupRegistryAuthFromFile(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.json")
	encoded := base64.StdEncoding.EncodeToString([]byte("alice:s3cr3t"))
	if err := os.WriteFile(cfg, []byte(`{"auths":{"ghcr.io":{"auth":"`+encoded+`"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got := lookupRegistryAuthFromFile(cfg, "ghcr.io/org/app:latest")
	if got == "" {
		t.Fatal("expected non-empty X-Registry-Auth header")
	}
	raw, err := base64.URLEncoding.DecodeString(got)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]string
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["username"] != "alice" || payload["password"] != "s3cr3t" || payload["serveraddress"] != "ghcr.io" {
		t.Errorf("unexpected auth payload: %+v", payload)
	}
	if other := lookupRegistryAuthFromFile(cfg, "nginx:alpine"); other != "" {
		t.Errorf("expected empty auth for unconfigured registry, got %q", other)
	}
}

func TestContainerTopAndDiskUsage(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/containers/c1/top", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"Titles":["PID","CMD"],"Processes":[["1","nginx"],["2","\u001b[31mworker\u001b[0m"]]}`))
	})
	mux.HandleFunc("/system/df", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"LayersSize":1000,"Images":[{"Size":500,"Containers":1},{"Size":300,"Containers":0}],"Containers":[{"SizeRw":200}],"Volumes":[{"UsageData":{"Size":400}}],"BuildCache":[{"Size":150}]}`))
	})
	c := newTestClient(t, mux)
	ctx := context.Background()

	titles, rows, err := c.ContainerTop(ctx, "c1")
	if err != nil {
		t.Fatal(err)
	}
	if len(titles) != 2 || len(rows) != 2 || rows[1][1] != "worker" {
		t.Errorf("top = titles=%v rows=%v", titles, rows)
	}
	df, err := c.DiskUsage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if df.LayersSize != 1000 || df.ImagesCount != 2 || df.ImagesSize != 800 || df.ReclaimableImages != 300 || df.ContainersSize != 200 || df.VolumesSize != 400 || df.BuildCacheSize != 150 {
		t.Errorf("df = %+v", df)
	}
}
