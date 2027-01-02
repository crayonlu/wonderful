package statusline_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/crayonlu/wonderful/tui/statusline"
)

func TestRunStatusLineReceivesJSONAndFormatsOutput(t *testing.T) {
	p := statusline.Payload{
		SchemaVersion: 1, SessionID: "s-123", CWD: "/tmp/ws",
		Model:   statusline.ModelInfo{ID: "demo/pro"},
		Trigger: "state",
	}
	lines, err := statusline.Run(context.Background(), "", `IFS= read -r line; printf 'echo: %s\n' "$line"`, p, 80, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || !strings.Contains(lines[0], `"session_id":"s-123"`) ||
		!strings.HasPrefix(lines[0], "  echo: ") {
		t.Fatalf("status lines = %#v", lines)
	}

	// Empty script output removes the row.
	empty, err := statusline.Run(context.Background(), "", "true", p, 80, 1, 0)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty output = %v err=%v", empty, err)
	}

	// SGR preserved, non-SGR cursor control stripped, multi-line capped.
	styled, err := statusline.Run(context.Background(), "", `printf '\033[2J\033[31mRED\033[0m\nsecond\n'`, p, 80, 2, 0)
	if err != nil || len(styled) != 2 {
		t.Fatalf("styled output err=%v lines=%q", err, styled)
	}
	if strings.Contains(styled[0], "\033[2J") || !strings.Contains(styled[0], "\033[31mRED\033[0m") {
		t.Fatalf("escape sanitization wrong: %q", styled[0])
	}

	if _, err := statusline.Run(context.Background(), "", "exit 3", p, 80, 1, 0); err == nil {
		t.Fatal("non-zero exit returned no error")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	timed, err := statusline.Run(ctx, "", "sleep 2", p, 80, 1, 0)
	if err != nil || len(timed) != 1 || !strings.Contains(timed[0], "timed out") {
		t.Fatalf("timeout output = %q err=%v", timed, err)
	}
}
