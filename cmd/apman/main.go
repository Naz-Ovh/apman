package main

import (
	"fmt"
	"os"

	"apman.naz.ovh/internal/gui"
)

var version = "dev"

func main() {
	if len(os.Args) <= 1 {
		if err := gui.Run(version); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
