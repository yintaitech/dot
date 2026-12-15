// E3 candidate: initial Checkout uses a trusted-editor host configuration.
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) >= 2 && os.Args[1] == "serve" {
		os.Exit(runServe(os.Args[2:]))
	}
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println("dot 0.0.0-e3")
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--help" {
		fmt.Println("Dot E3 engineering candidate: checkout / init / update / status / diff / show / freeze / commit / log / result / resolve / strand / verify / admin (trusted-editor workspace candidate)")
		return
	}
	if len(os.Args) >= 3 && os.Args[1] == "verify" && os.Args[2] == "--authority" {
		os.Exit(runOfflineVerify(os.Args[1:]))
	}
	if len(os.Args) >= 4 && os.Args[1] == "admin" && os.Args[2] == "repository" {
		os.Exit(runRepositoryCreate(os.Args[1:]))
	}
	for _, arg := range os.Args[1:] {
		if arg == "strand" || arg == "admin" || arg == "verify" {
			os.Exit(runCatalog(os.Args[1:]))
		}
		if arg == "log" {
			os.Exit(runLog(os.Args[1:]))
		}
		if arg == "commit" {
			os.Exit(runCommit(os.Args[1:]))
		}
		if arg == "result" || arg == "resolve" {
			for _, a := range os.Args[1:] {
				if a == "--pending" {
					os.Exit(runCommit(os.Args[1:]))
				}
			}
			os.Exit(runRecovery(os.Args[1:]))
		}
		if arg == "freeze" {
			os.Exit(runFreeze(os.Args[1:]))
		}
		if arg == "show" || arg == "diff" && historicalDiffArgs(os.Args[1:]) {
			os.Exit(runDetail(os.Args[1:]))
		}
		if arg == "status" || arg == "diff" {
			os.Exit(runObserve(os.Args[1:]))
		}
		if arg == "checkout" || arg == "init" || arg == "update" {
			os.Exit(runCheckout(os.Args[1:]))
		}
	}
	fmt.Fprintln(os.Stderr, "UNSUPPORTED: operation not enabled")
	os.Exit(2)
}
