package main

import (
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/getfusi/mini/internal/skills"
)

const promptLong = `Prints the instructions of one of mini's prompts, for an agent that can't run it from its own prompt list. ` +
	`With no NAME, lists the prompts. With SERVER, the instructions name that server.`

const promptExample = `  mini prompt
  mini prompt tune-server linear`

func newPromptCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "prompt [NAME [SERVER]]",
		Short:   "Print one of mini's prompts, such as tune-server",
		Long:    promptLong,
		Example: promptExample,
		Args:    usageArgs(cobra.MaximumNArgs(2)),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runPrompt(cmd.OutOrStdout(), args)
		},
	}
}

func runPrompt(out io.Writer, args []string) error {
	if len(args) == 0 {
		return listPrompts(out)
	}
	skill, found, err := skills.Get(args[0])
	if err != nil {
		return err
	}
	if !found {
		return usageErrf("no prompt named %q; `mini prompt` lists them", args[0])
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

func listPrompts(out io.Writer) error {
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
