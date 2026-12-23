package wfapproval

import "github.com/crayonlu/wonderful/internal/wfcore"

// rank orders verdicts so the strictest always wins: deny > ask > allow.
func rank(d wfcore.DecisionKind) int {
	switch d {
	case wfcore.DecisionDeny:
		return 2
	case wfcore.DecisionAsk:
		return 1
	default:
		return 0
	}
}

// Strictest returns the more restrictive of two decisions. It is the single
// reduction function every rule goes through, so combining is associative: no
// matter the grouping, deny beats ask beats allow.
func Strictest(a, b wfcore.Decision) wfcore.Decision {
	if rank(a.Kind) >= rank(b.Kind) {
		return a
	}
	return b
}

// Combine folds a set of decisions into one, strictest wins.
func Combine(decisions []wfcore.Decision) wfcore.Decision {
	out := wfcore.Decision{Kind: wfcore.DecisionAllow}
	for _, d := range decisions {
		out = Strictest(out, d)
	}
	return out
}
