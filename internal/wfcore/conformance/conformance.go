// Package conformance holds the capability-interface conformance suites.
//
// Every capability interface ships one suite; a plugin is not a plugin until it
// passes the suite for its kind (docs/003-plugin-abi.md § Conformance). The suites
// grow as each capability issue fills in its interface semantics.
package conformance

import (
	"context"
	"testing"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcore/message"
)

// TurnEngine is the conformance suite for wfcore.TurnEngine.
func TurnEngine(t *testing.T, impl wfcore.TurnEngine) {
	t.Helper()
	if impl == nil {
		t.Fatal("conformance.TurnEngine: nil implementation")
	}
	if _, err := impl.RunTurn(context.Background(), &wfcore.TurnCtx{}); err != nil {
		t.Fatalf("conformance.TurnEngine: RunTurn returned error: %v", err)
	}
}

// Provider is the conformance suite for wfcore.Provider.
func Provider(t *testing.T, impl wfcore.Provider) {
	t.Helper()
	if impl == nil {
		t.Fatal("conformance.Provider: nil implementation")
	}
	s, err := impl.Stream(context.Background(), &wfcore.Request{})
	if err != nil {
		t.Fatalf("conformance.Provider: Stream returned error: %v", err)
	}
	if s == nil {
		t.Fatal("conformance.Provider: nil Stream")
	}
}

// SessionStore is the conformance suite for wfcore.SessionStore.
func SessionStore(t *testing.T, impl wfcore.SessionStore) {
	t.Helper()
	if impl == nil {
		t.Fatal("conformance.SessionStore: nil implementation")
	}
	if _, err := impl.Append(message.SessionEvent{Kind: "conformance"}); err != nil {
		t.Fatalf("conformance.SessionStore: Append: %v", err)
	}
	if _, err := impl.Replay(0); err != nil {
		t.Fatalf("conformance.SessionStore: Replay: %v", err)
	}
}

// Tool is the conformance suite for wfcore.Tool.
func Tool(t *testing.T, impl wfcore.Tool) {
	t.Helper()
	if impl == nil {
		t.Fatal("conformance.Tool: nil implementation")
	}
	if len(impl.Schema()) == 0 {
		t.Fatal("conformance.Tool: empty schema")
	}
	if _, err := impl.Invoke(context.Background(), []byte(`{}`)); err != nil {
		t.Fatalf("conformance.Tool: Invoke: %v", err)
	}
}

// Compactor is the conformance suite for wfcore.Compactor.
func Compactor(t *testing.T, impl wfcore.Compactor) {
	t.Helper()
	if impl == nil {
		t.Fatal("conformance.Compactor: nil implementation")
	}
	out, err := impl.Compact(context.Background(), nil)
	if err != nil {
		t.Fatalf("conformance.Compactor: Compact(nil): %v", err)
	}
	if out != nil {
		t.Fatalf("conformance.Compactor: empty input must yield no outcome, got %+v", out)
	}
}
