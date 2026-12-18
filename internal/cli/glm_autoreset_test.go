package cli

import (
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestGLMAutoResetCLI(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	p := provider.Provider{ID: "glm-cli", Name: "GLM", Chat: "https://open.bigmodel.cn/api/coding/paas/v4", Key: "cli-test"}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	for _, arg := range []string{"on", "off"} {
		if err := glmAutoResetCmd([]string{p.ID, arg}); err != nil {
			t.Fatal(err)
		}
		on, err := provider.GLMAutoReset(p)
		if err != nil || on != (arg == "on") {
			t.Fatalf("%s: %v %v", arg, on, err)
		}
	}
	if err := glmAutoResetCmd([]string{p.ID, "invalid"}); err == nil {
		t.Fatal("invalid policy accepted")
	}
	p.Keys = []provider.KeyAccount{{Key: "second"}}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	if err := glmAutoResetCmd([]string{p.ID, "on"}); err == nil {
		t.Fatal("ambiguous keys accepted")
	}
	if err := glmAutoResetCmd([]string{p.ID, "off"}); err != nil {
		t.Fatalf("cannot disable after adding a key: %v", err)
	}
}

// A key switched off keeps what it was told, and spends again once it is
// switched back on: off is for it too.
func TestGLMAutoResetOffCoversSwitchedOffKeys(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	p := provider.Provider{ID: "glm-cli-off", Name: "GLM", Chat: "https://open.bigmodel.cn/api/coding/paas/v4", Key: "first",
		Keys: []provider.KeyAccount{{Key: "resting", Name: "spare", Off: true}}}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	spare := withKey(p, "resting")
	for _, one := range []provider.Provider{p, spare} {
		if err := provider.SetGLMAutoReset(one, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := glmAutoResetCmd([]string{p.ID, "off"}); err != nil {
		t.Fatal(err)
	}
	for _, one := range []provider.Provider{p, spare} {
		if on, err := provider.GLMAutoReset(one); err != nil || on {
			t.Fatalf("key %q still opted in: %v %v", one.Key, on, err)
		}
	}
}
