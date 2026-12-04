package main

import (
	"fmt"
	"net/url"
	"os"
	"strings"

	"apman.naz.ovh/internal/gui"
)

var version = "dev"

func extractOpenFiles(args []string) ([]string, bool) {
	if len(args) == 0 {
		return nil, false
	}
	first := args[0]
	if first == "help" || first == "-h" || first == "--help" || strings.HasPrefix(first, "-") {
		return nil, false
	}
	if _, isCmd := usages[first]; isCmd {
		return nil, false
	}
	files := make([]string, 0, len(args))
	for _, arg := range args {
		if strings.HasPrefix(arg, "file://") {
			u, err := url.Parse(arg)
			if err != nil || u.Scheme != "file" || u.Path == "" {
				return nil, false
			}
			files = append(files, u.Path)
			continue
		}
		if strings.HasSuffix(strings.ToLower(arg), ".appimage") {
			files = append(files, arg)
			continue
		}
		if st, err := os.Stat(arg); err == nil && !st.IsDir() {
			files = append(files, arg)
			continue
		}
		return nil, false
	}
	return files, len(files) > 0
}

func main() {
	if len(os.Args) <= 1 {
		if err := gui.Run(version); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if files, ok := extractOpenFiles(os.Args[1:]); ok {
		if err := gui.RunOpenFiles(version, files); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
