package docker

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const inspectJSON = `{
 "Id":"cccccccccccccccccccccccc","Name":"/worker","Created":"2026-10-20T10:00:00.123456789Z",
 "Image":"sha256:workerimg",
 "State":{"Status":"exited","Running":false,"Restarting":false,"OOMKilled":true,"Dead":false,
  "ExitCode":137,"Error":"","StartedAt":"2026-10-22T09:00:00Z","FinishedAt":"2026-10-22T09:05:00Z",
  "Health":{"Status":"unhealthy","Log":[
   {"End":"2026-10-22T09:04:00Z","ExitCode":1,"Output":"curl fail 1"},
   {"End":"2026-10-22T09:04:20Z","ExitCode":1,"Output":"curl fail 2"},
   {"End":"2026-10-22T09:04:40Z","ExitCode":1,"Output":"curl fail 3"},
   {"End":"2026-10-22T09:05:00Z","ExitCode":1,"Output":"\u001b[31mcurl: (7) refused\u001b[0m\n"}
  ]}},
 "RestartCount":4,
 "Config":{"Image":"worker:2","Env":["PATH=/usr/bin","DB_PASSWORD=secret","APP_URL=postgres://user:pass@db:5432/app"],"Entrypoint":["/bin/entry"],"Cmd":["./worker","-v"],"WorkingDir":"/app","User":"1000:1000","Labels":{"com.docker.compose.project":"core","com.docker.compose.service":"worker"}},
 "HostConfig":{"Memory":67108864,"NanoCpus":0,"CpuQuota":50000,"CpuPeriod":100000,"RestartPolicy":{"Name":"on-failure"},"LogConfig":{"Type":"json-file"}},
 "Mounts":[{"Type":"bind","Source":"/srv/data","Destination":"/data","RW":false}],
 "NetworkSettings":{"Ports":{"8080/tcp":[{"HostIP":"0.0.0.0","HostPort":"9090"}],"9000/udp":null},"Networks":{"backend":{"IPAddress":"172.21.0.4"}}}
}`

func TestInspectContainer(t *testing.T) {
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/containers/worker/json" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Write([]byte(inspectJSON))
	}))
	d, err := c.InspectContainer(context.Background(), "worker")
	if err != nil {
		t.Fatal(err)
	}
	checks := []struct {
		name string
		ok   bool
	}{
		{"name", d.Name == "worker"},
		{"imageID", d.ImageID == "sha256:workerimg"},
		{"compose", d.ComposeProject == "core" && d.ComposeService == "worker"},
		{"oom", d.OOMKilled},
		{"exit", d.ExitCode == 137},
		{"restarts", d.RestartCount == 4},
		{"health", d.Health == "unhealthy"},
		{"healthLog", len(d.HealthLog) == 3 && d.HealthLog[2].Output == "curl: (7) refused"},
		{"policy", d.RestartPolicy == "on-failure"},
		{"memlimit", d.MemoryLimit == 64<<20},
		{"cpus", d.NanoCPUs == 5e8},
		{"entrypoint", reflect.DeepEqual(d.Entrypoint, []string{"/bin/entry"})},
		{"workdir", d.WorkingDir == "/app"},
		{"user", d.User == "1000:1000"},
		{"logdriver", d.LogDriver == "json-file"},
		{"envcount", d.EnvCount == 3},
		{"ports", len(d.Ports) == 2 && d.Ports[0].Private == 8080 && d.Ports[0].Public == 9090 && d.Ports[1].Private == 9000 && d.Ports[1].Proto == "udp"},
		{"started", !d.StartedAt.IsZero()},
		{"mount ro", len(d.Mounts) == 1 && !d.Mounts[0].RW},
		{"network", len(d.Networks) == 1 && d.Networks[0].IP == "172.21.0.4"},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("check %q failed: %+v", c.name, d)
		}
	}

	joined := strings.Join(d.EnvRedacted, ",")
	if !strings.Contains(joined, "PATH=/usr/bin") {
		t.Errorf("expected non-sensitive env preserved, got %v", d.EnvRedacted)
	}
	if !strings.Contains(joined, "DB_PASSWORD=***") || !strings.Contains(joined, "APP_URL=***") {
		t.Errorf("expected secrets redacted, got %v", d.EnvRedacted)
	}
}

func TestParseTimeZero(t *testing.T) {
	if !parseTime("0001-01-01T00:00:00Z").IsZero() || !parseTime("garbage").IsZero() {
		t.Error("zero/invalid timestamps should map to time.Time{}")
	}
}
