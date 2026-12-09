package evidencecli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"

	"hypercompact/internal/adapters/cli/cliargs"
	"hypercompact/internal/domain/evidence"
)

func Run(verb string, args []string, out io.Writer, withAgent bool, readOriginal func(ref, session, agent string) (string, error)) error {
	return run(verb, args, out, withAgent, false, func(_ string, ref, session, agent string) (string, error) {
		return readOriginal(ref, session, agent)
	})
}

func RunWithDir(verb string, args []string, out io.Writer, withAgent bool, readOriginal func(dir, ref, session, agent string) (string, error)) error {
	return run(verb, args, out, withAgent, true, readOriginal)
}

func run(verb string, args []string, out io.Writer, withAgent, withDir bool, readOriginal func(dir, ref, session, agent string) (string, error)) error {
	flags := flag.NewFlagSet(verb, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var agent string
	dir := "."
	session := flags.String("session", "", "session ID")
	valueFlags := map[string]bool{"--session": true}
	if withAgent {
		flags.StringVar(&agent, "agent", "", "agent")
		valueFlags["--agent"] = true
	}
	if withDir {
		flags.StringVar(&dir, "dir", ".", "workspace directory")
		valueFlags["--dir"] = true
	}
	var q evidence.Query
	if verb != "facts" {
		flags.BoolVar(&q.Related, "related", false, "rank lines using the words in the query")
		flags.BoolVar(&q.Regex, "regex", false, "match a regular expression")
		flags.StringVar(&q.Kind, "kind", "", "diagnostics, paths, or symbols")
		flags.IntVar(&q.Limit, "limit", 10, "maximum matches per page")
		flags.IntVar(&q.After, "after", 0, "find matches after this line")
		valueFlags["--kind"], valueFlags["--limit"], valueFlags["--after"] = true, true, true
	}
	if verb == "around" {
		flags.IntVar(&q.Context, "context", 2, "lines on either side")
		valueFlags["--context"] = true
	}

	end := slices.Index(args, "--")
	if end < 0 {
		end = len(args)
	}
	pos, opts := cliargs.SplitPositionalAndFlags(args[:end], valueFlags)
	if end < len(args) {
		pos = append(pos, args[end+1:]...)
	}
	if err := flags.Parse(opts); err != nil {
		return err
	}
	if withDir && dir == "" {
		return errors.New("--dir requires a non-empty path")
	}
	usage := "REF [options] [--] [QUERY]"
	maxArgs := 2
	if verb == "facts" {
		maxArgs = 1
		usage = "REF [options]"
	}
	if len(pos) < 1 || len(pos) > maxArgs || flags.NArg() != 0 {
		return fmt.Errorf("usage: %s %s", verb, usage)
	}
	original, err := readOriginal(dir, pos[0], *session, agent)
	if err != nil {
		return err
	}
	index := evidence.New(original)
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	if verb == "facts" {
		return encoder.Encode(index.Facts())
	}
	if len(pos) == 2 {
		q.Text = pos[1]
	}
	results, err := index.Search(q)
	if err != nil {
		return err
	}
	return encoder.Encode(results)
}
