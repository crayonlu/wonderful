package wfcli_test

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Real subprocess driving `wf op serve` on stdio: valid ops, malformed JSON
// lines, and unknown ops must each get one well-formed response line with the
// caller's id echoed (or null), and the loop must keep serving afterward.
func TestOpServeSubprocessWireContract(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "wf")
	build := exec.Command("go", "build", "-o", bin, "../../cmd/wf")
	if b, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build wf: %v\n%s", err, b)
	}
	cmd := exec.Command(bin, "op", "serve")
	cmd.Env = append(cmd.Environ(), "HOME="+t.TempDir(), "XDG_CONFIG_HOME="+t.TempDir())
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := []string{
		`{"control":"wf.control.v1","id":1,"op":"session.list","args":{}}`,
		`{not valid json`,
		`{"control":"wf.control.v1","id":"abc","op":"does.not.exist","args":{}}`,
		`{"control":"wf.control.v1","id":3,"op":"model.list","args":{}}`,
	}
	_, _ = in.Write([]byte(strings.Join(lines, "\n") + "\n"))
	_ = in.Close()

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("wf op serve did not exit cleanly after stdin closed")
	}

	respLines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(respLines) != 4 {
		t.Fatalf("got %d response lines, want 4: %s", len(respLines), out.String())
	}
	ids := []string{"1", "null", `"abc"`, "3"}
	for i, rl := range respLines {
		var env struct {
			ID    any             `json:"id"`
			OK    bool            `json:"ok"`
			Error json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal([]byte(rl), &env); err != nil {
			t.Fatalf("line %d is not JSON: %s", i+1, rl)
		}
		rawID, _ := json.Marshal(env.ID)
		if string(rawID) != ids[i] {
			t.Fatalf("line %d id = %s, want %s", i+1, rawID, ids[i])
		}
		if i == 0 || i == 3 {
			if !env.OK {
				t.Fatalf("line %d should succeed: %s", i+1, rl)
			}
		} else if env.OK || len(env.Error) == 0 {
			t.Fatalf("line %d should fail with error envelope: %s", i+1, rl)
		}
	}
}
