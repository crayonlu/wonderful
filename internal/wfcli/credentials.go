package wfcli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/crayonlu/wonderful/internal/wfcore"
	"github.com/crayonlu/wonderful/internal/wfcredentials"
)

// runCredentials implements the 0505 write-only surface. Values are read from
// stdin only: argv and shell history would leak them.
func runCredentials(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: wf credentials add|list|remove|check")
		return 2
	}
	settings, err := wfcredentials.LoadSettings()
	if err != nil {
		fmt.Fprintf(stderr, "wf: credentials: %v\n", err)
		return 1
	}
	store, err := wfcredentials.OpenFileStoreWith(wfcredentials.Options{
		Path: settings.Path, EnvFallback: settings.EnvFallback,
	})
	if err != nil {
		fmt.Fprintf(stderr, "wf: credentials: %v\n", err)
		return 1
	}
	ctx := context.Background()
	switch args[0] {
	case "add":
		if len(args) != 2 {
			fmt.Fprintln(stderr, "usage: wf credentials add <ref>  (value on stdin)")
			return 2
		}
		value, err := readSecret(stdin)
		if err != nil {
			fmt.Fprintf(stderr, "wf: credentials: %v\n", err)
			return 1
		}
		if err := store.Insert(ctx, wfcore.CredentialRef(args[1]), value); err != nil {
			fmt.Fprintf(stderr, "wf: credentials: %v\n", err)
			return 1
		}
		// The ref is not a secret; the value is never echoed.
		fmt.Fprintf(stdout, "stored %s\n", args[1])
		return 0
	case "list":
		for _, ref := range store.Refs() {
			fmt.Fprintln(stdout, ref)
		}
		return 0
	case "remove":
		if len(args) != 2 {
			fmt.Fprintln(stderr, "usage: wf credentials remove <ref>")
			return 2
		}
		if err := store.Remove(ctx, wfcore.CredentialRef(args[1])); err != nil {
			fmt.Fprintf(stderr, "wf: credentials: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "removed %s\n", args[1])
		return 0
	case "check":
		if w := store.LastWarning(); w != nil {
			fmt.Fprintf(stderr, "wf: credentials: %v\n", w)
			return 1
		}
		fi, err := os.Stat(settings.Path)
		if err != nil {
			fmt.Fprintf(stdout, "no credentials file at %s\n", settings.Path)
			return 0
		}
		fmt.Fprintf(stdout, "%s mode=%04o refs=%d\n", settings.Path, fi.Mode().Perm(), len(store.Refs()))
		return 0
	default:
		fmt.Fprintf(stderr, "wf: credentials: unknown subcommand %q\n", args[0])
		return 2
	}
}

func readSecret(r io.Reader) (string, error) {
	br := bufio.NewReader(r)
	line, err := br.ReadString('\n')
	line = strings.TrimRight(line, "\r\n")
	if err != nil && line == "" {
		return "", fmt.Errorf("no value on stdin")
	}
	if line == "" {
		return "", fmt.Errorf("empty value")
	}
	return line, nil
}
