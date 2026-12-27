package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"

	"github.com/stdotwork/pluxy/internal/core"
)

func init() {
	commands = append(commands, command{words: "repair", noCore: true,
		summary: "put right what keeps pluxy from starting: a config file it cannot read goes back to the last one that worked, and a port another program took is left for the next free one",
		run:     runRepair})
}

func runRepair(x *invocation) error {
	path, _, err := serviceConfig(x)
	if err != nil {
		return err
	}
	config := ""
	if x.configFlag != "" {
		config = " --config " + quoteArg(path)
	}
	r, err := core.RepairConfig(path, func() bool {
		_, _, answers := holderStatus(x, path)
		return answers
	})
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return notFoundError{fmt.Sprintf("there is no config at %s yet, so there is nothing to repair: pluxy setup%s makes one", path, config)}
	case errors.Is(err, core.ErrNoLastGood):
		return fmt.Errorf("%s cannot be read (%s), and pluxy has no earlier one that worked: correct it by hand, or move it away and run pluxy setup%s to start fresh", path, r.Problem, config)
	case err != nil:
		return err
	}
	if x.json {
		b, err := json.Marshal(r)
		if err != nil {
			return err
		}
		x.printf("%s\n", b)
		return nil
	}
	if r.Restored {
		x.printf("Put back the last settings that worked. The file pluxy could not read is kept as %s.\n", x.cell(r.Damaged))
	}
	if r.ListenFrom != "" {
		x.printf("Another program uses %s, so pluxy now answers at %s. Once it runs, pluxy tool connect --all%s points your coding tools there.\n", x.cell(r.ListenFrom), x.cell(r.Listen), x.cell(config))
	}
	if !r.Restored && r.ListenFrom == "" {
		x.printf("Nothing to repair: %s is fine and its port is free or pluxy's own.\n", x.cell(path))
		return nil
	}
	x.printf("Start it with: pluxy start%s\n", x.cell(config))
	return nil
}
