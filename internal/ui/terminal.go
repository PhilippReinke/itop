package ui

import (
	"errors"
	"io"
	"os/exec"
	"syscall"

	tea "github.com/charmbracelet/bubbletea"
	"golang.org/x/sys/unix"
)

type terminalCommand struct {
	*exec.Cmd
}

func (c terminalCommand) SetStdin(r io.Reader)  { c.Stdin = r }
func (c terminalCommand) SetStdout(w io.Writer) { c.Stdout = w }
func (c terminalCommand) SetStderr(w io.Writer) { c.Stderr = w }

func (c terminalCommand) Run() error {
	// The child inherits the same open file descriptions as the TUI and can
	// change their blocking mode. Snapshot all three before running it because
	// stdin, stdout, and stderr can share an open file description.
	input, err := saveBlockingMode(c.Stdin)
	if err != nil {
		return err
	}
	output, err := saveBlockingMode(c.Stdout)
	if err != nil {
		return err
	}
	stderr, err := saveBlockingMode(c.Stderr)
	if err != nil {
		return err
	}

	runErr := c.Cmd.Run()
	return errors.Join(runErr, input(), output(), stderr())
}

func saveBlockingMode(stream any) (func() error, error) {
	file, ok := stream.(syscall.Conn)
	if !ok {
		return func() error { return nil }, nil
	}
	conn, err := file.SyscallConn()
	if err != nil {
		return nil, err
	}
	var flags int
	var flagErr error
	err = conn.Control(func(fd uintptr) {
		flags, flagErr = unix.FcntlInt(fd, unix.F_GETFL, 0)
	})
	if err := errors.Join(err, flagErr); err != nil {
		return nil, err
	}
	return func() error {
		var restoreErr error
		err := conn.Control(func(fd uintptr) {
			restoreErr = unix.SetNonblock(int(fd), flags&unix.O_NONBLOCK != 0)
		})
		return errors.Join(err, restoreErr)
	}, nil
}

func runInteractive(cmd *exec.Cmd, label string) tea.Cmd {
	return tea.Exec(terminalCommand{cmd}, func(err error) tea.Msg {
		return actionMsg{label: label, err: err}
	})
}
