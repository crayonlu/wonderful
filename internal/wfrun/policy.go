package wfrun

import (
	"context"
	"fmt"
	"os"

	"github.com/crayonlu/wonderful/internal/wfconfig"
	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfdurable"
	"github.com/crayonlu/wonderful/internal/wfpolicy"
	"github.com/crayonlu/wonderful/internal/wftool"
)

// applyPolicy runs the pre-graph policy stage and points WF_CONFIG at the merged
// result, so every plugin reads the same four-layer configuration instead of the
// single raw file (BF-0002-PLUGINCFG).
func applyPolicy(trust bool) (*wfpolicy.Policy, func(), error) {
	pol, err := wfpolicy.Load(wfpolicy.Options{
		Config: wfconfig.DefaultOptions(), TrustedForce: trust,
	})
	if err != nil {
		return nil, func() {}, err
	}
	path, cleanup, err := pol.WriteEffective()
	if err != nil {
		return nil, func() {}, err
	}
	prev, had := os.LookupEnv("WF_CONFIG")
	if err := os.Setenv("WF_CONFIG", path); err != nil {
		cleanup()
		return nil, func() {}, err
	}
	// Project-scoped resources (hooks, skills) key off the same trust decision.
	prevTrust, hadTrust := os.LookupEnv("WF_TRUST_PROJECT")
	if pol.WritesAllowed() {
		_ = os.Setenv("WF_TRUST_PROJECT", "1")
	} else {
		_ = os.Unsetenv("WF_TRUST_PROJECT")
	}
	restore := func() {
		if had {
			_ = os.Setenv("WF_CONFIG", prev)
		} else {
			_ = os.Unsetenv("WF_CONFIG")
		}
		if hadTrust {
			_ = os.Setenv("WF_TRUST_PROJECT", prevTrust)
		} else {
			_ = os.Unsetenv("WF_TRUST_PROJECT")
		}
		cleanup()
	}
	return pol, restore, nil
}

// ManagedModelKey is the dotted key a managed layer may lock to pin the model.
const ManagedModelKey = "plugins.options.provider.goai.default_model"

// checkManagedModel keeps a CLI flag from defeating an admin-forced model
// (0602 AC-03).
func checkManagedModel(pol *wfpolicy.Policy, flag string) error {
	if flag == "" || !pol.Locked(ManagedModelKey) {
		return nil
	}
	if forced, _ := pol.InForce(ManagedModelKey); forced == flag {
		return nil
	}
	return &wfcore.WFError{Code: wfcore.WF6501, Op: "managed_model",
		Msg:  "--model " + flag + " cannot override the managed model",
		Hint: "the admin locked " + ManagedModelKey}
}

// PolicyWriteGuard returns the guard that makes an untrusted project read-only,
// or nil when the project is trusted. It is exported so the rule can be tested
// without a full run.
func PolicyWriteGuard(pol *wfpolicy.Policy) func(context.Context, wfcore.ToolCall, wfcore.Tool) error {
	if pol == nil || pol.WritesAllowed() {
		return nil
	}
	return func(_ context.Context, call wfcore.ToolCall, tool wfcore.Tool) error {
		if tool.IsReadOnly() {
			return nil
		}
		return &wfcore.WFError{Code: wfcore.WF6503, Op: "project_untrusted_tool",
			Msg:  "tool " + call.Name + " writes while the project is untrusted",
			Hint: "rerun with --trust-project after reviewing .wf/"}
	}
}

// installPolicyGuard makes an untrusted project read-only after a plugin's own
// guard is in place (AddWriteGuard composes, SetWriteGuard would replace).
func installPolicyGuard(running *wfcore.Running, pol *wfpolicy.Policy) {
	notice := pol.TrustNotice()
	if notice == nil {
		return
	}
	reg, ok := wfcore.Get[wfcore.ToolRegistrar](running.Ctx(wftool.PluginID))
	if !ok {
		return
	}
	registry, ok := reg.(*wftool.Registry)
	if !ok {
		return
	}
	registry.AddWriteGuard(PolicyWriteGuard(pol))
	fmt.Fprintf(os.Stderr, "wf: %v\n", notice)
}

// recordPolicy writes the frozen provenance into the session so a replay can
// prove which layers produced the run.
func recordPolicy(ctx context.Context, sess *wfdurable.Session, pol *wfpolicy.Policy) error {
	if sess == nil || pol == nil {
		return nil
	}
	_, err := sess.Commit(ctx, func(tx *wfdurable.Tx) error {
		return tx.PutDocument(wfdurable.RootConversationID, "wf.policy", 1, pol.Auditable())
	})
	return err
}
