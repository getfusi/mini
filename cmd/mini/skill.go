package main

import (
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/getfusi/mini/internal/skills"
)

const skillLong = `Prints the instructions of one of mini's skills, for an agent that can't load skills from mini itself. ` +
	`With no NAME, lists the skills. With SERVER, the instructions name that server.`

const skillExample = `  mini skill
  mini skill tune-server linear`

func newSkillCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "skill [NAME [SERVER]]",
		Short:   "Print one of mini's skills, such as tune-server",
		Long:    skillLong,
		Example: skillExample,
		Args:    usageArgs(cobra.MaximumNArgs(2)),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSkill(cmd.OutOrStdout(), args)
		},
	}
}

func runSkill(out io.Writer, args []string) error {
	if len(args) == 0 {
		return listSkills(out)
	}
	skill, found, err := skills.Get(args[0])
	if err != nil {
		return err
	}
	if !found {
		return usageErrf("no skill named %q; `mini skill` lists them", args[0])
	}
	server := ""
	if len(args) > 1 {
		server = args[1]
	}
	text, err := skills.WithServer(skill, server)
	if errors.Is(err, skills.ErrInvalidServer) {
		return usageErrf("%q is not a server name; `mini ls` lists them", server)
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, text)
	return err
}

func listSkills(out io.Writer) error {
	all, err := skills.All()
	if err != nil {
		return err
	}
	for _, skill := range all {
		if _, err := fmt.Fprintf(out, "%s\t%s\n", skill.Name, skill.Description); err != nil {
			return err
		}
	}
	return nil
}
