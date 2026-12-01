package protocol

import "github.com/stdotwork/pluxy/next/llm"

// CommandMinor is the minor version that adds commands: a package's CLI commands, run by its
// program over a call connection of their own.
const CommandMinor = 45

// OpCommand is listed in describe's operations by a program that runs its package's commands
// (minor version 45). Core opens one connection per run and sends a call with Command set; the
// program answers with command.out and command.err frames and ends with one command.exit frame,
// or an error frame. Closing the connection cancels the run.
const OpCommand = "command"

const (
	// TypeCommandOut carries text the command writes to its standard output.
	TypeCommandOut = "command.out"
	// TypeCommandErr carries text the command writes to its standard error.
	TypeCommandErr = "command.err"
	// TypeCommandExit ends a run with the command's exit code.
	TypeCommandExit = "command.exit"
)

// Limits on what crosses a command run.
const (
	// MaxCommandArgs is the most arguments a run takes, MaxCommandArg the longest one in bytes
	// and MaxCommandArgsBytes their total.
	MaxCommandArgs      = 256
	MaxCommandArg       = 16 << 10
	MaxCommandArgsBytes = 64 << 10
	// MaxCommandText is the longest text one command.out or command.err frame carries; a
	// longer write is sent as several frames. Core ends a run whose frame is longer.
	MaxCommandText = 64 << 10
	// MaxCommandExit is the highest exit code.
	MaxCommandExit = 255
)

// CommandRun is what a command call asks the program to run.
type CommandRun struct {
	// Name is the command's name as the manifest declares it.
	Name string `json:"name"`
	// Args are the words that followed the command's name, unchanged: flags such as --json are
	// the command's own.
	Args []string `json:"args"`
	// TTY is true when the output reaches a person's terminal, which may show colour and
	// progress. The run has no input: a command never waits for an answer from a person.
	TTY bool `json:"tty,omitempty"`
}

// CommandFrame is a frame a program sends on a command connection: output text (Type
// TypeCommandOut or TypeCommandErr), the exit (TypeCommandExit with Code), or an error frame
// (llm.EventError with Error) when it cannot run the command at all.
type CommandFrame struct {
	Type  string     `json:"type"`
	Text  string     `json:"text,omitempty"`
	Code  int        `json:"code,omitempty"`
	Error *llm.Error `json:"error,omitempty"`
}
