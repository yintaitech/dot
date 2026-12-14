// E0 executable scaffold. No authority or workspace operation is implemented.
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println("dot 0.0.0-e0")
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--help" {
		fmt.Println("Dot E0 foundation (no authority operations implemented)")
		return
	}
	fmt.Fprintln(os.Stderr, "UNSUPPORTED: E0 scaffold; no authority operations")
	os.Exit(2)
}
