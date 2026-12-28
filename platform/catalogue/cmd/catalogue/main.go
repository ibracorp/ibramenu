// Command catalogue checks app recipes and writes the settings to try one out.
//
//	catalogue check [folder]       check every recipe in the folder (default: apps)
//	catalogue env <recipe folder> [NAME=value ...]
//	                               print a .env file for the recipe's compose.yaml
//	catalogue env -test <recipe folder>
//	                               the same, with made-up values for settings that
//	                               have no default, such as passwords
//
// The .env file also gets lines for test-live.sh: where the app answers when
// it works and how long it may take to start, or that it only has to run.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ibracorp/ibramenu/platform/catalogue"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "check":
		folder := "apps"
		if len(os.Args) > 2 {
			folder = os.Args[2]
		}
		recipes, problems := catalogue.LoadAll(os.DirFS(folder))
		for _, p := range problems {
			fmt.Println(p)
		}
		if len(problems) > 0 {
			fmt.Printf("\n%d problem(s) found.\n", len(problems))
			os.Exit(1)
		}
		fmt.Printf("%d recipe(s) checked, no problems.\n", len(recipes))
	case "env":
		args := os.Args[2:]
		test := len(args) > 0 && args[0] == "-test"
		if test {
			args = args[1:]
		}
		if len(args) < 1 {
			usage()
		}
		folder := filepath.Clean(args[0])
		recipe, problems := catalogue.Load(os.DirFS(filepath.Dir(folder)), filepath.Base(folder))
		if len(problems) > 0 {
			for _, p := range problems {
				fmt.Fprintln(os.Stderr, p)
			}
			os.Exit(1)
		}
		given := map[string]string{}
		if test {
			given = recipe.TestValues()
		}
		for _, arg := range args[1:] {
			name, value, ok := strings.Cut(arg, "=")
			if !ok {
				usage()
			}
			given[name] = value
		}
		settings, err := recipe.Settings(given)
		if err == nil {
			var text string
			if text, err = catalogue.EnvFile(settings); err == nil {
				fmt.Print(text)
				// For test-live.sh: how to tell that the app works.
				if h := recipe.Health; h != nil && h.Running {
					fmt.Println("IBRAMENU_HEALTH_RUNNING=1")
				} else if h != nil {
					fmt.Printf("IBRAMENU_HEALTH_URL=http://127.0.0.1:%s%s\n", recipe.PortValue(h.Port, settings), h.Path)
					fmt.Printf("IBRAMENU_START_SECONDS=%d\n", max(h.StartSeconds, 30))
				}
				return
			}
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: catalogue check [folder]\n       catalogue env [-test] <recipe folder> [NAME=value ...]")
	os.Exit(2)
}
