// Package shell tarjoaa jaetun rajapinnan paikallisten komentojen ajamiseen
// (docker, docker compose). Tuotannossa käytetään ExecRunneria; testit fakeaavat.
package shell

import (
	"os/exec"
	"strings"
)

// Runner ajaa komennon ja palauttaa sen yhdistetyn tulosteen.
// stdin syötetään prosessille, jos ei ole tyhjä (esim. docker login --password-stdin).
type Runner interface {
	Run(stdin, name string, args ...string) (string, error)
}

// ExecRunner ajaa oikeita komentoja os/exec:llä.
type ExecRunner struct{}

// Run ajaa komennon ja palauttaa yhdistetyn stdout/stderr-tulosteen.
func (ExecRunner) Run(stdin, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), &RunError{Command: name + " " + strings.Join(args, " "), Output: string(out), Err: err}
	}
	return string(out), nil
}

// RunError sisältää epäonnistuneen komennon tulosteen.
type RunError struct {
	Command string
	Output  string
	Err     error
}

func (e *RunError) Error() string { return e.Command + ": " + e.Err.Error() + " — " + e.Output }
func (e *RunError) Unwrap() error { return e.Err }
