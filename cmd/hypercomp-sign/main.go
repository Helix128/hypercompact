// Command hypercomp-sign signs release checksums with ed25519.
//
//	hypercomp-sign sign <file>   writes <file>.sig (hex signature)
//	hypercomp-sign pubkey        prints the hex public key
//
// The private seed (64 hex chars) is read only from HYPERCOMPACT_SIGNING_SEED
// and is never printed.
package main

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
)

const usage = "usage: hypercomp-sign sign <file> | pubkey (seed in HYPERCOMPACT_SIGNING_SEED)"

func main() {
	if err := run(os.Args[1:], os.Getenv("HYPERCOMPACT_SIGNING_SEED"), os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "hypercomp-sign:", err)
		os.Exit(1)
	}
}

func run(args []string, seedHex string, out io.Writer) error {
	if len(args) == 0 || (args[0] == "sign" && len(args) != 2) || (args[0] == "pubkey" && len(args) != 1) || (args[0] != "sign" && args[0] != "pubkey") {
		return errors.New(usage)
	}
	seed, err := hex.DecodeString(seedHex)
	if err != nil || len(seed) != ed25519.SeedSize {
		return errors.New("HYPERCOMPACT_SIGNING_SEED must be set to a 64-character hex seed")
	}
	key := ed25519.NewKeyFromSeed(seed)
	if args[0] == "pubkey" {
		_, err = fmt.Fprintln(out, hex.EncodeToString(key.Public().(ed25519.PublicKey)))
		return err
	}
	data, err := os.ReadFile(args[1])
	if err != nil {
		return err
	}
	return os.WriteFile(args[1]+".sig", []byte(hex.EncodeToString(ed25519.Sign(key, data))+"\n"), 0o644)
}
