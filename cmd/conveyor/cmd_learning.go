package main

import (
	"errors"
	"flag"
	"fmt"
	"strconv"
	"text/tabwriter"

	"github.com/JayaSuryaOolio/conveyor/internal/core"
	"github.com/JayaSuryaOolio/conveyor/internal/learning"
	"github.com/JayaSuryaOolio/conveyor/internal/store"
)

func init() {
	register("learning", runLearning, "curate learnings (list|accept|reject|edit|apply)")
}

func runLearning(home string, args []string) error {
	const usage = "usage: conveyor learning list [--status s] | accept ID [--target f] | reject ID... [--similar] | reject --category c | edit ID <body> | apply [--repo r]"
	if len(args) == 0 {
		return errors.New(usage)
	}
	fs := flag.NewFlagSet("learning "+args[0], flag.ContinueOnError)
	status := fs.String("status", "", "list: filter by status")
	target := fs.String("target", "", "accept: local (default; Conveyor's LEARNINGS.md for the repo) or a repo file such as CLAUDE.md")
	repo := fs.String("repo", "", "apply: only this repo")
	similar := fs.Bool("similar", false, "reject: also reject every proposed learning sharing the first 40 characters of each ID")
	category := fs.String("category", "", "reject: reject every proposed learning in a junk category (placeholder, personal-env)")
	pos, err := parseArgs(fs, args[1:])
	if err != nil {
		return err
	}
	id := func(n int) (int64, error) {
		if len(pos) != n {
			return 0, errors.New(usage)
		}
		return strconv.ParseInt(pos[0], 10, 64)
	}
	return withService(home, func(s *core.Service) error {
		switch args[0] {
		case "list":
			var st []string
			if *status != "" {
				st = []string{*status}
			}
			ls, err := learning.List(s.DB, st...)
			if err != nil {
				return err
			}
			tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tSTATUS\tREPO\tTARGET\tBODY")
			names := map[int64]string{}
			repos, _ := store.ListRepos(s.DB)
			for _, r := range repos {
				names[r.ID] = r.Name
			}
			for _, l := range ls {
				rn := "(personal)"
				if l.RepoID != nil {
					rn = names[*l.RepoID]
				}
				fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\n", l.ID, l.Status, rn, deref(l.Target), l.Body)
			}
			return tw.Flush()
		case "reject":
			if *category != "" {
				n, err := store.RejectCategory(s.DB, *category)
				fmt.Fprintf(out, "rejected %d\n", n)
				return err
			}
			if len(pos) == 0 {
				return errors.New(usage)
			}
			total := 0
			for _, a := range pos {
				n, err := strconv.ParseInt(a, 10, 64)
				if err != nil {
					return err
				}
				if *similar {
					c, err := store.RejectSamePrefix(s.DB, n)
					if err != nil {
						return err
					}
					total += c
				} else if err := learning.Reject(s.DB, n); err != nil {
					return err
				} else {
					total++
				}
			}
			fmt.Fprintf(out, "rejected %d\n", total)
			return nil
		case "accept":
			n, err := id(1)
			if err != nil {
				return err
			}
			err = learning.Accept(s.DB, s.Home, n, *target)
			if err == nil {
				fmt.Fprintf(out, "accepted %d\n", n)
			}
			return err
		case "edit":
			n, err := id(2)
			if err != nil {
				return err
			}
			return learning.Edit(s.DB, n, pos[1])
		case "apply":
			keys, err := learning.Apply(s, *repo)
			if err != nil {
				return err
			}
			for _, k := range keys {
				fmt.Fprintln(out, "created", k)
			}
			if p, _ := learning.Personal(s.DB); len(p) > 0 {
				fmt.Fprintln(out, "\nPersonal learnings (paste into ~/.claude/CLAUDE.md):")
				for _, l := range p {
					fmt.Fprintf(out, "- %s\n", l.Body)
				}
			}
			return nil
		}
		return fmt.Errorf("unknown learning command %q", args[0])
	})
}
