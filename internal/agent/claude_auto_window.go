package agent

// Claude Code's "auto" auto-compact window. A model with no window of its
// own in settings.json, or one set to "auto", runs to the window Claude
// Code picks for it, and for most 1M models that is no longer the whole
// window: Anthropic lowers it per model by a setting it sends Claude Code
// (to about 400K from 2026-12-02), and Claude Code takes a 400K of its own
// where it can't fetch that setting. Tuned for you took such a model for
// one with nothing set and guessed its window from where it had compacted
// over the range, before the change and after it: 450K for a model Claude
// Code ran at 400K, and the advice was measured against that.

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/agentenv"
	"github.com/yetone/magpie/internal/edit"
)

// What Claude Code 2.1.336 reads to pick the window (RMt, DXe and M0s in
// its bundle). The names are its feature flags', which change without
// notice: one this doesn't find leaves the window unknown, never guessed.
const (
	// {"windows": {"<model>": n, "default": n}}: a new session's window,
	// taken from 300K to under 1M
	claudeAutoFlag  = "tengu_glimmering_blanket"
	claudeAutoLeast = 300000
	// Claude Code's own, for a 1M model, when it can't fetch the flag
	claudeAutoOwn = 400000
)

// claudeAutoFirst are flags Claude Code reads before claudeAutoFlag, for
// the model named ("" for every one): one that holds a value picks a
// window this doesn't. Desktop's Code tab has its own ("600k", "500k"),
// and its sessions sit on the same card as the terminal's.
var claudeAutoFirst = []struct{ model, flag string }{
	{"", "tengu_goofy_jellyfish"},
	{"claude-opus-4-8", "tengu_amber_redwood2"},
	{"claude-opus-4-8", "tengu_amber_redwood3"},
}

// claudeFlagsOff are the variables under which Claude Code fetches none
// of Anthropic's settings and runs a 1M model to its own 400K: feature
// flags or telemetry off, a cloud's endpoint or a sign-in of its own (RF
// and OPn in its bundle). It takes these on when set to anything ("0"
// too), and claudeFlagsOffOn when set to a value that is on.
var (
	claudeFlagsOffSet = []string{"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "DISABLE_TELEMETRY", "CLAUDE_CODE_CUSTOM_OAUTH_URL"}
	claudeFlagsOffOn  = append([]string{"CLAUDE_CODE_DISABLE_FEATURE_FLAGS", "DISABLE_GROWTHBOOK", "DO_NOT_TRACK"}, agentenv.ClaudeProviders...)
)

// claudeAutoWindow is the window Claude Code's "auto" gives model in a new
// session, as it would pick it from what it keeps in its state file, and
// where that comes from (AutoRemote, AutoOwn). A session keeps the window
// it started with. 0 when it can't be told from here: no flag fetched, or
// one that doesn't lower the model; a model through magpie (provider/
// model), which Claude Code doesn't know; a percent
// (CLAUDE_AUTOCOMPACT_PCT_OVERRIDE), which turns the lowering off and
// compacts where tune doesn't replay; a window Anthropic set for the
// account (clientData), or a flag that comes first.
func (p tunePlace) claudeAutoWindow(model string) (int, string) {
	name := claudeName(model)
	if name == "" || strings.Contains(model, "/") || p.state == nil || p.on(claudeCompactPctEnv) {
		return 0, ""
	}
	state := p.state()
	if raw, ok := edit.GetJSONRaw(state, "clientDataCacheSlots"); ok && strings.Contains(raw, `"rowan_thicket"`) {
		return 0, ""
	}
	set := func(k string) bool { return strings.TrimSpace(p.envOf(k)) != "" }
	if slices.ContainsFunc(claudeFlagsOffSet, set) || slices.ContainsFunc(claudeFlagsOffOn, p.on) {
		return claudeAutoOwn, AutoOwn
	}
	flag := func(k string) (string, bool) {
		for _, in := range []string{"cachedGrowthBookFeatures.", "cachedFeatureFlags."} {
			if v, ok := edit.GetJSONRaw(state, in+k); ok {
				return v, true
			}
		}
		return "", false
	}
	for _, f := range claudeAutoFirst {
		if v, ok := flag(f.flag); ok && v != `""` && v != "null" && v != "0" && (f.model == "" || f.model == name) {
			return 0, ""
		}
	}
	raw, ok := flag(claudeAutoFlag)
	if !ok {
		return 0, ""
	}
	var b struct {
		Windows map[string]json.RawMessage `json:"windows"`
	}
	if json.Unmarshal([]byte(raw), &b) != nil {
		return 0, ""
	}
	w, ok := b.Windows[name]
	if !ok {
		w = b.Windows["default"]
	}
	var n float64
	if json.Unmarshal(w, &n) != nil || n < claudeAutoLeast || n >= 1000000 {
		return 0, ""
	}
	// through a gateway on a token of its own, Claude Code may count the
	// flags out of reach and take its own 400K instead
	if int(n) != claudeAutoOwn && p.claudeOwnToken() {
		return 0, ""
	}
	return int(n), AutoRemote
}

// on says the switch k is on for the Claude Code at p: set in its
// settings.json's env, or in magpie's own environment, to anything but
// off.
func (p tunePlace) on(k string) bool {
	switch strings.ToLower(strings.TrimSpace(p.envOf(k))) {
	case "", "0", "false", "no", "off":
		return false
	}
	return true
}

// claudeOwnToken says Claude Code sends a token of its own to an endpoint
// other than Anthropic's (wn in its bundle).
func (p tunePlace) claudeOwnToken() bool {
	base := p.envOf("ANTHROPIC_BASE_URL")
	if base == "" || p.envOf("ANTHROPIC_AUTH_TOKEN") == "" {
		return false
	}
	u, err := url.Parse(base)
	return err != nil || u.Host != "api.anthropic.com"
}
