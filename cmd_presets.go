package main

import (
	"flag"
	"fmt"
	"os"
)

// cmdPresets lists all presets with a one-line summary, or, when a NAME argument
// is given, prints that preset as YAML
func cmdPresets(args []string) error {
	fs := flag.NewFlagSet("presets", flag.ContinueOnError)
	presetsFile := fs.String("presets", "", "external presets.yml to load (overrides built-ins by name)")
	fs.Usage = func() {
		fmt.Fprint(os.Stderr, `bench presets - list presets or dump one as YAML.

usage:
  bench presets [--presets FILE]            list every preset NAME + a one-line summary
  bench presets [--presets FILE] NAME       dump NAME as YAML

`)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}

	set, err := loadPresets(*presetsFile)
	if err != nil {
		return err
	}

	rest := fs.Args()
	if len(rest) > 0 {
		if _, err := set.Resolve(rest[0]); err != nil {
			return err
		}
		out, err := set.ResolvedYAML(rest[0])
		if err != nil {
			return err
		}
		_, _ = os.Stdout.Write(out)
		return nil
	}

	srcNote := "built-in only"
	if set.source != "" {
		srcNote = "built-in + " + set.source
	}
	fmt.Fprintf(os.Stderr, "presets (%s):\n", srcNote)
	for _, name := range set.Names() {
		p, err := set.Resolve(name)
		if err != nil {
			fmt.Printf("  %-16s (error: %v)\n", name, err)
			continue
		}
		fmt.Printf("  %-16s %s\n", name, p.summary())
	}
	return nil
}
