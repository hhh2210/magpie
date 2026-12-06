package gui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/sessions"
)

// tuneCompacted is Claude Code's conversations on one model that grow by
// 10K a call from 57K and compact back to it at 417K, as they did under a
// 450K window: the range's compactions say 450K whatever runs now.
func tuneCompacted(model string) []sessions.Call {
	var out []sessions.Call
	t0 := time.Now().Add(-48 * time.Hour)
	for s := range 2 {
		p := 57000
		for i := range 150 {
			c := sessions.Call{Time: t0.Add(time.Duration(s)*time.Hour + time.Duration(i)*20*time.Second), Agent: "claude",
				Session: fmt.Sprint("s", s), Model: model, File: fmt.Sprintf("/sessions/claude-%d.jsonl", s)}
			c.Input, c.Output = p, 800
			out = append(out, c)
			if p += 10000; p > 417000 {
				p = 57000
			}
		}
	}
	return out
}

// A Claude model on "auto" runs to the window Claude Code's auto gives it,
// which Anthropic lowered to 400K for most 1M models on 2026-12-02. The
// card took it for nothing set and read Now from where the range's
// compactions were made, 450K, and weighed the advice against that
// (hhh2210 on GitHub: Fable 5.2 on auto read "the agent's default", Now 450K,
// "already the leanest"). Now it is the 400K Claude Code's state file
// holds for it; with no such file it is still read from the compactions,
// and says it was.
func TestTuneClaudeAutoIsWhatClaudeCodeRuns(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	for _, k := range []string{"CLAUDE_CONFIG_DIR", "CLAUDE_CODE_AUTO_COMPACT_WINDOW", "CLAUDE_AUTOCOMPACT_PCT_OVERRIDE", "ANTHROPIC_BASE_URL", "ANTHROPIC_AUTH_TOKEN",
		"DISABLE_TELEMETRY", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "DO_NOT_TRACK", "CLAUDE_CODE_DISABLE_FEATURE_FLAGS", "DISABLE_GROWTHBOOK", "CLAUDE_CODE_CUSTOM_OAUTH_URL"} {
		t.Setenv(k, "")
	}
	write := func(path, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	advice := func(home string) tuneAdvice {
		t.Helper()
		st := tuneOf(tuneCompacted("claude-fable-5-2"), 7, home)
		for _, ag := range st.Agents {
			for _, a := range ag.Advice {
				if a.Knob == "compact" && a.Compact != nil {
					return a
				}
			}
		}
		t.Fatalf("no compaction advice for Claude Code: %+v", st)
		return tuneAdvice{}
	}

	home := t.TempDir()
	write(filepath.Join(home, ".claude", "settings.json"), `{"modelSettings": {"claude-fable-5-2": {"autoCompactWindow": "auto"}}}`)
	write(filepath.Join(home, ".claude.json"), `{"cachedGrowthBookFeatures": {"tengu_glimmering_blanket": {"windows": {"claude-opus-5-5": 400000, "claude-fable-5-2": 400000}, "hostPercent": 92}, "tengu_goofy_jellyfish": ""}}`)
	a := advice(home)
	if a.Compact.Current != 400000 || a.Compact.Guessed || a.Setting.Auto != 400000 || a.Setting.AutoFrom != "remote" {
		t.Errorf("Fable 5.2 on auto: now %d (guessed %v), setting %+v; want Claude Code's auto, 400000", a.Compact.Current, a.Compact.Guessed, a.Setting)
	}

	bare := t.TempDir()
	write(filepath.Join(bare, ".claude", "settings.json"), `{"modelSettings": {"claude-fable-5-2": {"autoCompactWindow": "auto"}}}`)
	if a := advice(bare); a.Compact.Current != 450000 || !a.Compact.Guessed || a.Setting.Auto != 0 {
		t.Errorf("Fable 5.2 on auto, no state file: now %d (guessed %v), setting %+v; want 450000 read from the compactions, said to be", a.Compact.Current, a.Compact.Guessed, a.Setting)
	}
}
