// Command catalogue checks app recipes and sets one up to try it out.
//
//	catalogue check [folder]
//	    check every recipe in the folder (default: apps)
//	catalogue env [-test] <recipe folder> [NAME=value ...]
//	    print the .env file for the recipe's compose.yaml
//	catalogue setup [-test] <recipe folder> <target folder> [NAME=value ...]
//	    write compose.yaml, .env, the storage folders and the settings files
//	    into the target folder, ready for "docker compose up -d"
//
// -test makes up values for settings that have no default, such as passwords.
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
	args := os.Args[2:]
	switch os.Args[1] {
	case "check":
		folder := "apps"
		if len(args) > 0 {
			folder = args[0]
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
	case "env", "setup":
		test := len(args) > 0 && args[0] == "-test"
		if test {
			args = args[1:]
		}
		target := ""
		if os.Args[1] == "setup" && len(args) >= 2 {
			target, args = args[1], append(args[:1:1], args[2:]...)
		} else if os.Args[1] == "setup" {
			usage()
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
		if err != nil {
			fail(err)
		}
		// For test-live.sh: how to tell that the app works.
		if h := recipe.Health; h != nil && h.Running {
			settings = append(settings, catalogue.Setting{Name: "IBRAMENU_HEALTH_RUNNING", Value: "1"})
		} else if h != nil {
			settings = append(settings,
				catalogue.Setting{Name: "IBRAMENU_HEALTH_URL", Value: "http://127.0.0.1:" + recipe.PortValue(h.Port, settings) + h.Path},
				catalogue.Setting{Name: "IBRAMENU_START_SECONDS", Value: fmt.Sprint(max(h.StartSeconds, 30))})
		}
		// For test-live.sh: what the app needs that a test cannot have.
		if len(recipe.Requires.Accounts) > 0 {
			settings = append(settings, catalogue.Setting{Name: "IBRAMENU_NEEDS", Value: strings.Join(recipe.Requires.Accounts, ", ")})
		}
		if target == "" {
			text, err := catalogue.EnvFile(settings)
			if err != nil {
				fail(err)
			}
			fmt.Print(text)
			return
		}
		compose, err := os.ReadFile(filepath.Join(folder, "compose.yaml"))
		if err != nil {
			fail(err)
		}
		if err := recipe.Prepare(target, compose, settings); err != nil {
			fail(err)
		}
	default:
		usage()
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage: catalogue check [folder]
       catalogue env [-test] <recipe folder> [NAME=value ...]
       catalogue setup [-test] <recipe folder> <target folder> [NAME=value ...]`)
	os.Exit(2)
}
