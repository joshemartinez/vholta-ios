package tor

import (
	_ "embed"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Transport identifiers used for Tor bootstrap attempts.
const (
	TransportDirect    = "direct"
	TransportSnowflake = "snowflake"
	TransportObfs4     = "obfs4"
	TransportMeek      = "meek"
	TransportConjure   = "conjure"
	TransportCustom    = "custom"

	// BridgeModeAuto tries a direct connection first and then walks through the
	// censorship-resistant transports until Tor bootstraps.
	BridgeModeAuto = "auto"
)

// Fallback copy of the Tor Expert Bundle pt_config.json (built-in bridges). A newer
// pt_config.json placed next to the pluggable transports always takes precedence.
//
//go:embed pt_config.json
var embeddedPTConfig []byte

// testDirectTorrc lets live tests simulate a censored network for the direct attempt.
var testDirectTorrc []string

type ptConfig struct {
	PluggableTransports map[string]string   `json:"pluggableTransports"`
	Bridges             map[string][]string `json:"bridges"`
}

// BridgeConfig selects how Tor reaches the network.
// Mode: "auto" | "direct" | "snowflake" | "obfs4" | "meek" | "conjure" | "custom".
type BridgeConfig struct {
	Mode   string
	Custom []string
}

// NormalizeBridgeMode maps user/settings input onto a supported mode (default "auto").
func NormalizeBridgeMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case TransportDirect, "off", "none":
		return TransportDirect
	case TransportSnowflake:
		return TransportSnowflake
	case TransportObfs4:
		return TransportObfs4
	case TransportMeek, "meek_lite", "meek-azure":
		return TransportMeek
	case TransportConjure:
		return TransportConjure
	case TransportCustom:
		return TransportCustom
	default:
		return BridgeModeAuto
	}
}

// ParseCustomBridges cleans user-pasted bridge lines (accepts "Bridge ..." prefixes, comments, blank lines).
func ParseCustomBridges(raw string) []string {
	var out []string
	seen := map[string]bool{}
	for _, ln := range strings.Split(strings.ReplaceAll(raw, "\r", "\n"), "\n") {
		s := strings.TrimSpace(ln)
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		if len(s) > 7 && strings.EqualFold(s[:7], "bridge ") {
			s = strings.TrimSpace(s[7:])
		}
		// Reject anything that could inject extra torrc directives.
		if strings.ContainsAny(s, "\x00\n\r") || len(s) > 2048 {
			continue
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// ptProgram is the file of a pluggable transport. Android only accepts programs named like libraries.
func ptProgram(name string) string {
	switch runtime.GOOS {
	case "windows":
		return name + ".exe"
	case "android":
		return "lib" + name + ".so"
	}
	return name
}

// FindPTDir locates the pluggable transports folder for a given tor binary
// (portable layout: tor/pluggable_transports, Tor Browser layout: Tor/PluggableTransports).
func FindPTDir(torBin string) string {
	if torBin == "" {
		return ""
	}
	if Inside != nil {
		return insideName
	}
	dir := filepath.Dir(torBin)
	if runtime.GOOS == "android" && fileExists(filepath.Join(dir, ptProgram("lyrebird"))) {
		return dir
	}
	for _, name := range []string{"pluggable_transports", "PluggableTransports"} {
		cand := filepath.Join(dir, name)
		if fileExists(filepath.Join(cand, "lyrebird.exe")) || fileExists(filepath.Join(cand, "lyrebird")) {
			return cand
		}
	}
	return ""
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

func loadPTConfig(ptDir string) ptConfig {
	var base ptConfig
	_ = json.Unmarshal(embeddedPTConfig, &base)
	if ptDir == "" {
		return base
	}
	raw, err := os.ReadFile(filepath.Join(ptDir, "pt_config.json"))
	if err != nil {
		return base
	}
	var disk ptConfig
	if json.Unmarshal(raw, &disk) != nil {
		return base
	}
	// Disk config wins per key; embedded fills any gaps.
	if base.PluggableTransports == nil {
		base.PluggableTransports = map[string]string{}
	}
	if base.Bridges == nil {
		base.Bridges = map[string][]string{}
	}
	for k, v := range disk.PluggableTransports {
		base.PluggableTransports[k] = v
	}
	for k, v := range disk.Bridges {
		if len(v) > 0 {
			base.Bridges[k] = v
		}
	}
	return base
}

// ptExecutableFor reports which PT binary a transport needs.
func ptExecutableFor(transport string) string {
	switch transport {
	case TransportConjure:
		return ptProgram("conjure-client")
	case TransportDirect:
		return ""
	default:
		return ptProgram("lyrebird")
	}
}

// transportUsable checks the PT binary for a transport is present.
func transportUsable(transport, ptDir string, custom []string) bool {
	if transport == TransportDirect {
		return true
	}
	if ptDir == "" {
		return false
	}
	if Inside != nil {
		return len(insideBridges(transport, custom)) > 0
	}
	if transport == TransportCustom {
		return len(custom) > 0 && fileExists(filepath.Join(ptDir, ptProgram("lyrebird")))
	}
	if !fileExists(filepath.Join(ptDir, ptExecutableFor(transport))) {
		return false
	}
	// Built-in transports also need at least one bridge line in pt_config.json.
	return len(loadPTConfig(ptDir).Bridges[bridgeKeyFor(transport)]) > 0
}

// bridgeKeyFor maps a transport onto its pt_config.json "bridges" key.
func bridgeKeyFor(transport string) string {
	return transport
}

// buildPlan returns the ordered transports to try for a bridge config.
func buildPlan(bc BridgeConfig, ptDir string, preferred string) []string {
	mode := NormalizeBridgeMode(bc.Mode)
	if mode != BridgeModeAuto {
		return []string{mode}
	}
	order := []string{TransportDirect}
	if len(bc.Custom) > 0 {
		order = append(order, TransportCustom)
	}
	order = append(order, TransportSnowflake, TransportObfs4, TransportMeek, TransportConjure)

	plan := make([]string, 0, len(order))
	if preferred != "" {
		for _, t := range order {
			if t == preferred && transportUsable(t, ptDir, bc.Custom) {
				plan = append(plan, t)
			}
		}
	}
	for _, t := range order {
		if t == preferred {
			continue
		}
		if transportUsable(t, ptDir, bc.Custom) {
			plan = append(plan, t)
		}
	}
	return plan
}

// stallTimeout is how long a transport may go without bootstrap progress before auto mode moves on.
func stallTimeout(transport string) time.Duration {
	switch transport {
	case TransportDirect:
		return 40 * time.Second
	case TransportObfs4:
		return 75 * time.Second
	default:
		return 100 * time.Second
	}
}

// maxAttemptDuration caps a single transport attempt in auto mode even if it trickles progress.
func maxAttemptDuration(transport string) time.Duration {
	if transport == TransportDirect {
		return 90 * time.Second
	}
	return 4 * time.Minute
}

// torrcLinesFor builds the bridge-related torrc lines for a transport. PT executables are referenced
// relative to the tor binary directory (tor is started with that working directory) so paths with
// spaces never break ClientTransportPlugin parsing.
func torrcLinesFor(transport, torBinDir, ptDir string, custom []string) []string {
	if transport == TransportDirect {
		return testDirectTorrc
	}
	if ptDir == "" {
		return nil
	}
	if Inside != nil {
		return insideLines(transport, custom)
	}
	cfg := loadPTConfig(ptDir)
	rel, err := filepath.Rel(torBinDir, ptDir)
	if err != nil || strings.HasPrefix(rel, "..") || strings.ContainsAny(rel, " \t") {
		rel = ptDir
	}
	ptPath := rel + string(filepath.Separator)
	plugin := func(key string) string {
		line := cfg.PluggableTransports[key]
		if line == "" {
			return ""
		}
		if runtime.GOOS == "android" {
			line = strings.ReplaceAll(line, "${pt_path}lyrebird", "${pt_path}"+ptProgram("lyrebird"))
		}
		return strings.ReplaceAll(line, "${pt_path}", ptPath)
	}

	lines := []string{"UseBridges 1"}
	var bridges []string
	switch transport {
	case TransportSnowflake:
		lines = append(lines, plugin("snowflake"))
		bridges = cfg.Bridges["snowflake"]
	case TransportObfs4:
		lines = append(lines, plugin("lyrebird"))
		bridges = cfg.Bridges["obfs4"]
	case TransportMeek:
		lines = append(lines, plugin("lyrebird"))
		bridges = cfg.Bridges["meek"]
	case TransportConjure:
		lines = append(lines, plugin("conjure"))
		bridges = cfg.Bridges["conjure"]
	case TransportCustom:
		lines = append(lines, plugin("lyrebird"), plugin("snowflake"))
		if fileExists(filepath.Join(ptDir, ptProgram("conjure-client"))) {
			lines = append(lines, plugin("conjure"))
		}
		bridges = custom
	}
	for _, b := range bridges {
		b = strings.TrimSpace(b)
		if b != "" {
			lines = append(lines, "Bridge "+b)
		}
	}
	clean := lines[:0]
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			clean = append(clean, l)
		}
	}
	return clean
}
