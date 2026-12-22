package summarizer

import (
	"fmt"
	"testing"
)

func TestNormalizeLine(t *testing.T) {
	tests := []struct {
		in       string
		wantSev  string
		wantTmpl string
	}{
		{
			"2026-10-22T09:15:02Z [ERROR] Connection refused to 10.0.0.15:5432 after 350ms",
			SevError,
			"Connection refused to <IP>:<PORT> after <NUM>",
		},
		{
			"2026-10-22 09:15:02.111 WARN retry attempt=3 req=550e8400-e29b-41d4-a716-446655440000",
			SevWarn,
			"retry attempt=<NUM> req=<UUID>",
		},
		{
			"INFO open /var/lib/postgresql/data/pg_hba.conf block 0x1a2b3c4d",
			SevInfo,
			"open <PATH> block <HEX>",
		},
		{
			`{"ts":"2026-10-22T09:15:02Z","level":"error","msg":"dial failed","host":"10.0.0.5:6379","attempt":3,"request_id":"abc"}`,
			SevError,
			"dial failed attempt=<NUM> host=<IP>:<PORT>",
		},
		{
			`{"time":"2026-10-22T09:15:02Z","level":"info","msg":"request ok","url":"https://example.com/v1","user":"alice@example.com"}`,
			SevInfo,
			"request ok url=<URL> user=<EMAIL>",
		},
		{
			"2026/10/22 09:15:02 client 2001:db8::1 allocated 64MiB in 12µs",
			SevInfo,
			"client <IP> allocated <NUM> in <NUM>",
		},
		{
			"Oct 22 09:15:02 nginx GET /api/errors 200 12ms",
			SevInfo,
			"nginx GET <PATH> <NUM> <NUM>",
		},
		{
			"[22/Oct/2026:09:15:02 +0000] INFO errors=0 timeout=30s slow_query_log=off retry_budget=5",
			SevInfo,
			"errors=<NUM> timeout=<NUM> slow_query_log=off retry_budget=<NUM>",
		},
		{
			"1:M 22 Oct 2026 09:15:02.123 * Background saving terminated with success",
			SevInfo,
			"Background saving terminated with success",
		},
		{
			"INFO no error found during startup",
			SevInfo,
			"no error found during startup",
		},
		{
			"2026-10-22T09:15:02Z request timeout talking to db",
			SevError,
			"request timeout talking to db",
		},
	}
	for _, tt := range tests {
		sev, tmpl := NormalizeLine(tt.in)
		if sev != tt.wantSev || tmpl != tt.wantTmpl {
			t.Errorf("NormalizeLine(%q) = (%q, %q), want (%q, %q)",
				tt.in, sev, tmpl, tt.wantSev, tt.wantTmpl)
		}
	}
}

func TestClusterLogsDeduplicatesThousandsOfLines(t *testing.T) {
	lines := make([]string, 0, 1005)
	for i := 0; i < 1000; i++ {
		lines = append(lines, fmt.Sprintf("2026-10-22T09:00:%02dZ [ERROR] Connection refused to 10.0.1.%d:5432", i%60, i%254))
	}
	for i := 0; i < 5; i++ {
		lines = append(lines, fmt.Sprintf("2026-10-22T09:01:%02dZ [WARN] slow query took %dms", i, 100+i))
	}

	clusters := ClusterLogs(lines)
	if len(clusters) != 2 {
		t.Fatalf("len(clusters) = %d, want 2", len(clusters))
	}
	if clusters[0].Severity != SevError || clusters[0].Count != 1000 || clusters[0].Template != "Connection refused to <IP>:<PORT>" {
		t.Errorf("clusters[0] = %+v", clusters[0])
	}
	if clusters[1].Severity != SevWarn || clusters[1].Count != 5 {
		t.Errorf("clusters[1] = %+v", clusters[1])
	}
}

func TestClusterLogsDrainMerging(t *testing.T) {
	lines := []string{
		"2026-10-22T09:00:01Z [WARN] Failed login for alice",
		"2026-10-22T09:00:02Z [WARN] Failed login for bob",
		"2026-10-22T09:00:03Z [WARN] Failed login for charlie",
	}
	clusters := ClusterLogs(lines)
	if len(clusters) != 1 {
		t.Fatalf("expected 1 merged Drain cluster, got %d: %+v", len(clusters), clusters)
	}
	if clusters[0].Count != 3 || clusters[0].Template != "Failed login for <*>" {
		t.Errorf("unexpected cluster: %+v", clusters[0])
	}
}

func TestIsIPv4Strict(t *testing.T) {
	if !isIPv4("10.0.0.1") || !isIPv4("255.255.255.255") {
		t.Errorf("valid IPv4 rejected")
	}
	if isIPv4("999.0.0.1") || isIPv4("1.2.3") || isIPv4("1.2.3.4.5") || isIPv4("1.2..4") {
		t.Errorf("invalid IPv4 accepted")
	}
}

func BenchmarkNormalizeLine(b *testing.B) {
	line := "2026-10-22T09:15:02Z [ERROR] Connection refused to 10.0.0.15:5432 req=550e8400-e29b-41d4-a716-446655440000 after 350ms"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = NormalizeLine(line)
	}
}

func BenchmarkNormalizeLineJSON(b *testing.B) {
	line := `{"ts":"2026-10-22T09:15:02Z","level":"error","msg":"dial failed","host":"10.0.0.5:6379","attempt":3}`
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = NormalizeLine(line)
	}
}

func BenchmarkClusterLogs10k(b *testing.B) {
	lines := make([]string, 10000)
	for i := range lines {
		switch i % 4 {
		case 0:
			lines[i] = fmt.Sprintf("2026-10-22T09:00:%02dZ [ERROR] Connection refused to 10.0.1.%d:5432", i%60, i%254)
		case 1:
			lines[i] = fmt.Sprintf("2026-10-22T09:01:%02dZ [WARN] slow query took %dms", i%60, 100+(i%50))
		case 2:
			lines[i] = fmt.Sprintf(`{"ts":"2026-10-22T09:02:%02dZ","level":"info","msg":"http ok","status":200,"ms":%d}`, i%60, i%40)
		default:
			lines[i] = fmt.Sprintf("2026-10-22T09:03:%02dZ [WARN] Failed login for user%d", i%60, i%20)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ClusterLogs(lines)
	}
}

func FuzzNormalizeLine(f *testing.F) {
	seeds := []string{
		"",
		"2026-10-22T09:15:02Z [ERROR] Connection refused to 10.0.0.15:5432",
		`{"level":"warn","msg":"slow","ms":123}`,
		`{"broken":`,
		"Oct 22 09:15:02 host app: errors=0 timeout=30s",
		"[22/Oct/2026:09:15:02 +0000] GET /api/errors 200",
		"1:M 22 Oct 2026 09:15:02.123 * Ready",
		"\x00\x1b[31mboom\x1b[0m\xff",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		sev, _ := NormalizeLine(s)
		if sev != SevError && sev != SevWarn && sev != SevInfo {
			t.Fatalf("unexpected severity %q for input %q", sev, s)
		}
	})
}
