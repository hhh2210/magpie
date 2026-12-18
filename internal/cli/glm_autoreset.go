package cli

import (
	"errors"
	"fmt"

	"github.com/yetone/magpie/internal/provider"
)

// glmAutoResetCmd: magpie provider auto-reset <id> [on|off] — whether a
// personal GLM plan's key spends its reset cards by itself. off covers
// every key saved, a switched-off one too: it would spend again once it is
// switched back on.
func glmAutoResetCmd(args []string) error {
	if len(args) < 1 || len(args) > 2 || len(args) == 2 && args[1] != "on" && args[1] != "off" {
		return fmt.Errorf("magpie provider auto-reset <id> [on|off] (personal GLM Coding Plan, one key)")
	}
	p, err := provider.Find(args[0])
	if err != nil {
		return err
	}
	if len(args) == 2 && args[1] == "on" {
		on := p.KeysOn()
		if len(on) != 1 {
			return fmt.Errorf("select a provider with exactly one key before enabling auto-reset")
		}
		if err := provider.SetGLMAutoReset(withKey(*p, on[0].Key), true); err != nil {
			return err
		}
	}
	keys := savedKeys(*p)
	if len(args) == 2 && args[1] == "off" {
		var errs []error // one key that can't be turned off keeps no other on
		for _, k := range keys {
			if err := provider.SetGLMAutoReset(withKey(*p, k.Key), false); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", provider.KeyShown(k.Name, k.Key), err))
			}
		}
		if err := errors.Join(errs...); err != nil {
			return err
		}
	}
	if len(keys) == 0 { // says why it can't be turned on
		_, err := provider.GLMAutoReset(*p)
		return err
	}
	for _, k := range keys {
		one := withKey(*p, k.Key)
		on, err := provider.GLMAutoReset(one)
		if err != nil {
			return err
		}
		used, err := provider.GLMResetsUsed(one)
		if err != nil {
			return err
		}
		name := p.Name
		if len(keys) > 1 {
			name += " (" + provider.KeyShown(k.Name, k.Key) + ")"
		}
		state := "off"
		if on {
			state = "on: spend a matching reset only when quota is exhausted and no route remains"
		}
		fmt.Printf("%s auto-reset: %s\n", name, state)
		for _, u := range used[:min(len(used), 5)] {
			fmt.Println(muted.Render("↺"), u.At.Local().Format("2006-01-02 15:04"), muted.Render(glmResetUsedWhy(u)))
		}
	}
	return nil
}

// glmResetUsedWhy says what a card magpie spent was spent for.
func glmResetUsedWhy(u provider.GLMResetUse) string {
	card := "5-hour"
	if u.Window == provider.GLMWeek {
		card = "weekly"
	}
	why := card + " card used by itself: the quota was used up and no route remained"
	if u.Unconfirmed {
		why += " (accepted, but the quota still read used up)"
	}
	return why
}

// savedKeys is every key p holds, once each, switched off or not.
func savedKeys(p provider.Provider) []provider.KeyAccount {
	var out []provider.KeyAccount
	seen := map[string]bool{"": true}
	for _, k := range append([]provider.KeyAccount{{Key: p.Key, Name: p.KeyName}}, p.Keys...) {
		if !seen[k.Key] {
			seen[k.Key] = true
			out = append(out, k)
		}
	}
	return out
}

func withKey(p provider.Provider, key string) provider.Provider {
	p.Key = key
	return p
}
