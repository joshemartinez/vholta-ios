package tor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakePTDir(t *testing.T) (torDir, ptDir string) {
	t.Helper()
	torDir = filepath.Join(t.TempDir(), "my tor dir")
	ptDir = filepath.Join(torDir, "pluggable_transports")
	if err := os.MkdirAll(ptDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"lyrebird.exe", "conjure-client.exe"} {
		if err := os.WriteFile(filepath.Join(ptDir, f), []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return torDir, ptDir
}

func TestBuildPlanAutoOrderAndPreferred(t *testing.T) {
	torDir, ptDir := fakePTDir(t)
	if FindPTDir(filepath.Join(torDir, "tor.exe")) != ptDir {
		t.Fatal("FindPTDir should locate pluggable_transports")
	}
	plan := buildPlan(BridgeConfig{Mode: "auto"}, ptDir, "")
	want := []string{TransportDirect, TransportSnowflake, TransportObfs4, TransportMeek}
	if strings.Join(plan, ",") != strings.Join(want, ",") {
		t.Fatalf("plan = %v, want %v (conjure has no built-in bridge lines and must be skipped)", plan, want)
	}
	plan = buildPlan(BridgeConfig{Mode: "auto"}, ptDir, TransportSnowflake)
	if plan[0] != TransportSnowflake || len(plan) != 4 {
		t.Fatalf("preferred transport should go first: %v", plan)
	}
	plan = buildPlan(BridgeConfig{Mode: "auto", Custom: []string{"obfs4 1.2.3.4:443 FP cert=x iat-mode=0"}}, ptDir, "")
	if plan[1] != TransportCustom {
		t.Fatalf("custom bridges should be tried right after direct: %v", plan)
	}
	if p := buildPlan(BridgeConfig{Mode: "auto"}, "", ""); len(p) != 1 || p[0] != TransportDirect {
		t.Fatalf("without PTs only direct is possible: %v", p)
	}
}

func TestTorrcLinesUseRelativePTPath(t *testing.T) {
	torDir, ptDir := fakePTDir(t)
	lines := torrcLinesFor(TransportSnowflake, torDir, ptDir, nil)
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "UseBridges 1") {
		t.Fatal("missing UseBridges")
	}
	if !strings.Contains(joined, "ClientTransportPlugin snowflake exec pluggable_transports"+string(filepath.Separator)+"lyrebird.exe") {
		t.Fatalf("plugin path must be relative (no spaces): %s", joined)
	}
	if strings.Count(joined, "Bridge snowflake ") < 1 {
		t.Fatalf("missing snowflake bridges: %s", joined)
	}
	if torrcLinesFor(TransportDirect, torDir, ptDir, nil) != nil {
		t.Fatal("direct must not set bridges")
	}
	custom := torrcLinesFor(TransportCustom, torDir, ptDir, []string{"webtunnel [2001:db8::1]:443 FP url=https://x.example/y ver=0.0.1"})
	if !strings.Contains(strings.Join(custom, "\n"), "Bridge webtunnel ") {
		t.Fatalf("custom bridge missing: %v", custom)
	}
}

func TestParseCustomBridges(t *testing.T) {
	in := "# comment\nBridge obfs4 1.2.3.4:443 AAA cert=x iat-mode=0\r\n\nwebtunnel [2001:db8::1]:443 BBB url=https://e.example/p ver=0.0.1\nobfs4 1.2.3.4:443 AAA cert=x iat-mode=0\n"
	got := ParseCustomBridges(in)
	if len(got) != 2 || !strings.HasPrefix(got[0], "obfs4 ") || !strings.HasPrefix(got[1], "webtunnel ") {
		t.Fatalf("got %#v", got)
	}
}
