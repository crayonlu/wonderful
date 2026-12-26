// wfsign signs and verifies release checksum files with pure-Go Ed25519
// (issue 1001 / D9.4). No external signing tool or secret is embedded here:
// the private key is generated at release time and kept by the releaser, while
// the public key ships alongside SHA256SUMS for third-party verification.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
)

const usage = `usage:
  wfsign gen-key   -pub <pubfile> -key <keyfile>
  wfsign sign      -key <keyfile> -file <file> -sig <sigfile>
  wfsign verify    -pub <pubfile> -file <file> -sig <sigfile>
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "gen-key":
		err = genKey(os.Args[2:])
	case "sign":
		err = sign(os.Args[2:])
	case "verify":
		err = verify(os.Args[2:])
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "wfsign:", err)
		os.Exit(1)
	}
}

func flags(args []string) (map[string]string, error) {
	out := map[string]string{}
	for i := 0; i < len(args); i += 2 {
		if i+1 >= len(args) || !strings.HasPrefix(args[i], "-") {
			return nil, fmt.Errorf("bad flags: %v", args)
		}
		out[strings.TrimPrefix(args[i], "-")] = args[i+1]
	}
	return out, nil
}

func parseHex(b []byte, size int, label string) ([]byte, error) {
	s := strings.TrimSpace(string(b))
	raw, err := hex.DecodeString(s)
	if err != nil || len(raw) != size {
		return nil, fmt.Errorf("%s must be %d hex bytes", label, size)
	}
	return raw, nil
}

func genKey(args []string) error {
	f, err := flags(args)
	if err != nil {
		return err
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	if err := os.WriteFile(f["pub"], []byte(hex.EncodeToString(pub)+"\n"), 0o644); err != nil {
		return err
	}
	return os.WriteFile(f["key"], []byte(hex.EncodeToString(priv)+"\n"), 0o600)
}

func sign(args []string) error {
	f, err := flags(args)
	if err != nil {
		return err
	}
	keyBytes, err := os.ReadFile(f["key"])
	if err != nil {
		return err
	}
	priv, err := parseHex(keyBytes, ed25519.PrivateKeySize, "private key")
	if err != nil {
		return err
	}
	data, err := os.ReadFile(f["file"])
	if err != nil {
		return err
	}
	sig := ed25519.Sign(ed25519.PrivateKey(priv), data)
	return os.WriteFile(f["sig"], []byte(hex.EncodeToString(sig)+"\n"), 0o644)
}

func verify(args []string) error {
	f, err := flags(args)
	if err != nil {
		return err
	}
	pubBytes, err := os.ReadFile(f["pub"])
	if err != nil {
		return err
	}
	pub, err := parseHex(pubBytes, ed25519.PublicKeySize, "public key")
	if err != nil {
		return err
	}
	sigBytes, err := os.ReadFile(f["sig"])
	if err != nil {
		return err
	}
	sig, err := parseHex(sigBytes, ed25519.SignatureSize, "signature")
	if err != nil {
		return err
	}
	data, err := os.ReadFile(f["file"])
	if err != nil {
		return err
	}
	if !ed25519.Verify(ed25519.PublicKey(pub), data, sig) {
		return fmt.Errorf("signature does not verify")
	}
	return nil
}
