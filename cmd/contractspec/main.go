// Command contractspec derives Atlas event schema bodies from the SEP-0048
// spec embedded in deployed Soroban contracts.
//
//	go run ./cmd/contractspec -rpc https://mainnet.sorobanrpc.com \
//	    -contract CB23WRDQWGSP6YPMY4UV5C4OW5CBTXKYN3XEATG7KJEZCXMJBYEHOUOV -out ./out
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/naralabs/naralabs-atlas/internal/tools/contractspec"
)

func main() {
	rpcURL := flag.String("rpc", "", "Soroban RPC URL of the target network (required)")
	contracts := flag.String("contract", "", "comma-separated contract IDs (C...)")
	outDir := flag.String("out", "", "directory for one JSON file per event schema (optional)")
	flag.Parse()

	if *rpcURL == "" || *contracts == "" {
		fmt.Fprintln(os.Stderr, "usage: contractspec -rpc URL -contract C...[,C...] [-out DIR]")
		os.Exit(2)
	}

	fetcher := contractspec.NewFetcher(*rpcURL)
	exit := 0
	for _, id := range strings.Split(*contracts, ",") {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if err := run(fetcher, id, *outDir); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", id, err)
			exit = 1
		}
	}
	os.Exit(exit)
}

func run(fetcher *contractspec.Fetcher, id, outDir string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	wasm, err := fetcher.WasmForContract(ctx, id)
	if err != nil {
		return err
	}
	section, err := contractspec.CustomSection(wasm, contractspec.SpecSectionName)
	if err != nil {
		return err
	}
	entries, err := contractspec.ParseSpecEntries(section)
	if err != nil {
		return err
	}
	bodies, skipped := contractspec.EventSchemas(entries)

	fmt.Printf("== %s: wasm=%d bytes, spec entries=%d, event schemas=%d, skipped=%d\n",
		id, len(wasm), len(entries), len(bodies), len(skipped))
	for _, b := range bodies {
		line, err := b.JSON()
		if err != nil {
			return err
		}
		fmt.Println(line)
		if outDir != "" {
			if err := os.MkdirAll(outDir, 0o755); err != nil {
				return err
			}
			path := filepath.Join(outDir, id+"__"+b.Name+".json")
			if err := os.WriteFile(path, []byte(line+"\n"), 0o644); err != nil {
				return err
			}
		}
	}
	for _, s := range skipped {
		fmt.Printf("skipped %s: %s\n", s.Name, s.Reason)
	}
	return nil
}
