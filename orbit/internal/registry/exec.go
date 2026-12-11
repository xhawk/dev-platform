package registry

import (
	"os/exec"
	"strings"
)

// ExecRunner ajaa oikeita komentoja os/exec:llä.
type ExecRunner struct{}

// Run ajaa komennon ja syöttää stdin-sisällön prosessille (esim. docker login --password-stdin).
func (ExecRunner) Run(stdin, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return &RunError{Command: name + " " + strings.Join(args, " "), Output: string(out), Err: err}
	}
	return nil
}

// RunError sisältää epäonnistuneen komennon tulosteen.
type RunError struct {
	Command string
	Output  string
	Err     error
}

func (e *RunError) Error() string { return e.Command + ": " + e.Err.Error() + " — " + e.Output }
func (e *RunError) Unwrap() error { return e.Err }
