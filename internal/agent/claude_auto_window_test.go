package agent

import (
	"path/filepath"
	"strings"
	"testing"
)

// claudeAutoState is a .claude.json as Claude Code 2.1.336 keeps what it
// fetched of Anthropic's settings: tengu_glimmering_blanket's windows by
// model, the Desktop flag empty, and keys tune doesn't read beside them.
func claudeAutoState(windows string, more ...string) string {
	flags := `"tengu_glimmering_blanket": {"windows": ` + windows + `, "hostPercent": 92, "notice": {"cloudAsWarning": true}}, "tengu_goofy_jellyfish": "", "tengu_jaunty_breeze": 0, "tengu_amber_redwood2": ""`
	for _, m := range more {
		flags += ", " + m
	}
	return `{"numStartups": 12, "cachedGrowthBookFeatures": {` + flags + `}, "cachedGrowthBookFeaturesAt": 1796557552485}`
}

// claudeAutoSandbox is tuneSandbox with none of the switches Claude Code
// reads to pick its auto window left from the shell.
func claudeAutoSandbox(t *testing.T) string {
	home := tuneSandbox(t)
	for _, k := range append(append([]string{claudeCompactPctEnv, "ANTHROPIC_BASE_URL", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CONFIG_DIR"}, claudeFlagsOffSet...), claudeFlagsOffOn...) {
		t.Setenv(k, "")
	}
	return home
}

// A Claude model with no window of its own, or one set to "auto", runs to
// the window Claude Code's auto gives it in a new session: Anthropic's
// setting for the model, as Claude Code last fetched it into .claude.json,
// else its "default". The card was told nothing was set, and guessed
// (hhh2210 on GitHub: Fable 5.2 on auto read 450K, "the agent's default", for 400K).
// A model's own "auto" is its own entry, which Claude Code never takes the
// top level for; a number set anywhere is the user's, with no auto beside
// it.
func TestTuneClaudeAutoIsClaudeCodes(t *testing.T) {
	const fable = "claude-fable-5-2"
	for _, c := range []struct {
		name, settings, state string
		value                 string
		auto                  int
	}{
		{"model on auto", `{"modelSettings": {"claude-fable-5-2": {"autoCompactWindow": "auto"}}}`,
			claudeAutoState(`{"claude-opus-5-5": 400000, "claude-fable-5-2": 400000}`), "", 400000},
		{"model on auto beside a top-level number", `{"autoCompactWindow": 300000, "modelSettings": {"claude-fable-5-2": {"autoCompactWindow": "auto"}}}`,
			claudeAutoState(`{"claude-fable-5-2": 400000}`), "", 400000},
		{"nothing set, the flag's default", `{}`,
			claudeAutoState(`{"claude-opus-5-5": 400000, "default": 450000}`), "", 450000},
		{"top level on auto", `{"autoCompactWindow": "auto"}`,
			claudeAutoState(`{"claude-fable-5-2": 500000}`), "", 500000},
		{"top-level number", `{"autoCompactWindow": 300000}`,
			claudeAutoState(`{"claude-fable-5-2": 400000}`), "300000", 0},
		{"model's own number", `{"modelSettings": {"claude-fable-5-2": {"autoCompactWindow": 600000}}}`,
			claudeAutoState(`{"claude-fable-5-2": 400000}`), "600000", 0},
		{"older cache key", `{}`,
			`{"cachedFeatureFlags": {"tengu_glimmering_blanket": {"windows": {"claude-fable-5-2": 400000}}}}`, "", 400000},
	} {
		t.Run(c.name, func(t *testing.T) {
			home := claudeAutoSandbox(t)
			tuneWrite(t, filepath.Join(home, ".claude", "settings.json"), c.settings)
			tuneWrite(t, filepath.Join(home, ".claude.json"), c.state)
			s, err := TuneRead(home, "claude", TuneCompact, fable)
			if err != nil {
				t.Fatal(err)
			}
			want := ""
			if c.auto > 0 {
				want = AutoRemote
			}
			if s.Value != c.value || s.Auto != c.auto || s.AutoFrom != want {
				t.Fatalf("read %+v; want value %q, auto %d from %q", s, c.value, c.auto, want)
			}
		})
	}
}

// What Claude Code's auto gives can't always be told from here, and then
// tune is told nothing rather than a number Claude Code may not run at: no
// flag fetched, a value outside what Claude Code takes, a flag of another
// shape (renamed or changed), a window Desktop's sessions or the account
// get first, a percent that moves where it compacts, a model through
// magpie. Where Claude Code can't fetch the flags at all it takes 400K of
// its own, whatever the cache says.
func TestTuneClaudeAutoUnknownOrOwn(t *testing.T) {
	const fable, opus48 = "claude-fable-5-2", "claude-opus-4-8"
	auto := `{"modelSettings": {"claude-fable-5-2": {"autoCompactWindow": "auto"}, "claude-opus-4-8": {"autoCompactWindow": "auto"}}}`
	withEnv := func(env string) string {
		return `{"env": {` + env + `}, "modelSettings": {"claude-fable-5-2": {"autoCompactWindow": "auto"}}}`
	}
	for _, c := range []struct {
		name, model, settings, state string
		auto                         int
		from                         string
	}{
		{"no state file", fable, auto, "", 0, ""},
		{"no flags fetched", fable, auto, `{"numStartups": 3}`, 0, ""},
		{"flag renamed", fable, auto, `{"cachedGrowthBookFeatures": {"tengu_other_blanket": {"windows": {"claude-fable-5-2": 400000}}}}`, 0, ""},
		{"model not listed, no default", fable, auto, claudeAutoState(`{"claude-opus-5-5": 400000}`), 0, ""},
		{"under 300K", fable, auto, claudeAutoState(`{"claude-fable-5-2": 250000}`), 0, ""},
		{"the whole 1M", fable, auto, claudeAutoState(`{"claude-fable-5-2": 1000000}`), 0, ""},
		{"a string", fable, auto, claudeAutoState(`{"claude-fable-5-2": "400000"}`), 0, ""},
		{"windows not an object", fable, auto, claudeAutoState(`[400000]`), 0, ""},
		{"Desktop's own window", fable, auto, strings.Replace(claudeAutoState(`{"claude-fable-5-2": 400000}`), `"tengu_goofy_jellyfish": ""`, `"tengu_goofy_jellyfish": "600k"`, 1), 0, ""},
		{"Opus 4.8's own flag", opus48, auto, strings.Replace(claudeAutoState(`{"claude-opus-4-8": 400000}`), `"tengu_amber_redwood2": ""`, `"tengu_amber_redwood2": "500k"`, 1), 0, ""},
		{"Opus 4.8's flag on Fable", fable, auto, strings.Replace(claudeAutoState(`{"claude-fable-5-2": 400000}`), `"tengu_amber_redwood2": ""`, `"tengu_amber_redwood2": "500k"`, 1), 400000, AutoRemote},
		{"the account's own window", fable, auto, strings.Replace(claudeAutoState(`{"claude-fable-5-2": 400000}`), `"numStartups": 12`, `"numStartups": 12, "clientDataCacheSlots": {"s1": {"model": "claude-fable-5-2", "data": {"rowan_thicket": {"window": 500000}}}}`, 1), 0, ""},
		{"a percent", fable, withEnv(`"CLAUDE_AUTOCOMPACT_PCT_OVERRIDE": "80"`), claudeAutoState(`{"claude-fable-5-2": 400000}`), 0, ""},
		{"a model through magpie", "copilot/claude-opus-4.6", `{}`, claudeAutoState(`{"claude-opus-4-6": 400000}`), 0, ""},
		{"telemetry off", fable, withEnv(`"DISABLE_TELEMETRY": "1"`), claudeAutoState(`{"claude-fable-5-2": 500000}`), 400000, AutoOwn},
		{"on Bedrock, no flags fetched", fable, withEnv(`"CLAUDE_CODE_USE_BEDROCK": "1"`), `{}`, 400000, AutoOwn},
		{"telemetry off as \"0\"", fable, withEnv(`"DISABLE_TELEMETRY": "0"`), claudeAutoState(`{"claude-fable-5-2": 500000}`), 400000, AutoOwn},
		{"a switch set off", fable, withEnv(`"DO_NOT_TRACK": "0", "CLAUDE_CODE_USE_VERTEX": "false"`), claudeAutoState(`{"claude-fable-5-2": 500000}`), 500000, AutoRemote},
		{"a gateway's token, flag at 500K", fable, withEnv(`"ANTHROPIC_BASE_URL": "http://127.0.0.1:3425", "ANTHROPIC_AUTH_TOKEN": "t"`), claudeAutoState(`{"claude-fable-5-2": 500000}`), 0, ""},
		{"a gateway's token, flag at its own 400K", fable, withEnv(`"ANTHROPIC_BASE_URL": "http://127.0.0.1:3425", "ANTHROPIC_AUTH_TOKEN": "t"`), claudeAutoState(`{"claude-fable-5-2": 400000}`), 400000, AutoRemote},
	} {
		t.Run(c.name, func(t *testing.T) {
			home := claudeAutoSandbox(t)
			tuneWrite(t, filepath.Join(home, ".claude", "settings.json"), c.settings)
			if c.state != "" {
				tuneWrite(t, filepath.Join(home, ".claude.json"), c.state)
			}
			s, err := TuneRead(home, "claude", TuneCompact, c.model)
			if err != nil {
				t.Fatal(err)
			}
			if s.Value != "" || s.Auto != c.auto || s.AutoFrom != c.from {
				t.Fatalf("read %+v; want auto %d from %q", s, c.auto, c.from)
			}
		})
	}
}

// Claude Code under CLAUDE_CONFIG_DIR keeps its state file in that folder,
// not beside the home's .claude.
func TestTuneClaudeAutoConfigDir(t *testing.T) {
	home := claudeAutoSandbox(t)
	dir := filepath.Join(home, "cc")
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	tuneWrite(t, filepath.Join(dir, "settings.json"), `{}`)
	tuneWrite(t, filepath.Join(dir, ".claude.json"), claudeAutoState(`{"claude-fable-5-2": 500000}`))
	tuneWrite(t, filepath.Join(home, ".claude.json"), claudeAutoState(`{"claude-fable-5-2": 300000}`))
	if s, _ := TuneRead(home, "claude", TuneCompact, "claude-fable-5-2"); s.Auto != 500000 {
		t.Fatalf("read %+v; want CLAUDE_CONFIG_DIR's 500000", s)
	}
}

// Use on a model on auto puts a number in its entry and leaves the
// resolved auto off the card; Undo puts "auto" back, and the card reads
// Claude Code's auto again.
func TestTuneClaudeAutoUseAndUndo(t *testing.T) {
	home := claudeAutoSandbox(t)
	path := filepath.Join(home, ".claude", "settings.json")
	tuneWrite(t, path, `{"modelSettings": {"claude-fable-5-2": {"autoCompactWindow": "auto"}}}`)
	tuneWrite(t, filepath.Join(home, ".claude.json"), claudeAutoState(`{"claude-fable-5-2": 400000}`))
	if err := TuneApply(home, "claude", TuneCompact, "claude-fable-5-2", "520000"); err != nil {
		t.Fatal(err)
	}
	if s, _ := TuneRead(home, "claude", TuneCompact, "claude-fable-5-2"); s.Value != "520000" || !s.Ours || s.Auto != 0 {
		t.Fatalf("after Use %+v; want 520000, magpie's, no auto beside it", s)
	}
	if err := TuneUndo(home, "claude", TuneCompact, "claude-fable-5-2"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(strings.Fields(tuneFile(t, path)), ""); !strings.Contains(got, `"claude-fable-5-2":{"autoCompactWindow":"auto"}`) {
		t.Fatalf("settings.json after Undo:\n%s", got)
	}
	if s, _ := TuneRead(home, "claude", TuneCompact, "claude-fable-5-2"); s.Value != "" || s.Ours || s.Auto != 400000 || s.AutoFrom != AutoRemote {
		t.Fatalf("after Undo %+v; want Claude Code's auto, 400000", s)
	}
}
