package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"text/tabwriter"

	"github.com/mrgb7/slo-calculus/internal/config"
)

func dependencies(args []string, out, report io.Writer) error {
	f := flag.NewFlagSet("dependencies", flag.ContinueOnError)
	f.SetOutput(report)
	input := f.String("input", "", "service YAML (required)")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *input == "" || f.NArg() != 0 {
		return fmt.Errorf("usage: slo-calculus dependencies --input service.yaml")
	}
	file, err := os.Open(*input)
	if err != nil {
		return err
	}
	defer file.Close()
	c, err := config.Read(file)
	if err != nil {
		return err
	}
	return printDependencies(out, c)
}

func printDependencies(out io.Writer, c config.Service) error {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "%s: %d configured dependencies (static, informational)\n", c.Service, len(c.Dependencies))
	if len(c.Dependencies) > 0 {
		fmt.Fprintln(w, "DOWNSTREAM\tTYPE\tJOURNEY")
	}
	for _, d := range c.Dependencies {
		journey := d.Journey
		if journey == "" {
			journey = "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n", d.Service, d.Type, journey)
	}
	return w.Flush()
}
