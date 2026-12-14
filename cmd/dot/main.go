// E3 private serve candidate; public CLI remains a scaffold.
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
		fmt.Println("Dot E3 engineering candidate (public operations not enabled)")
		return
	}
	fmt.Fprintln(os.Stderr, "UNSUPPORTED: public operations not enabled")
	os.Exit(2)
}
