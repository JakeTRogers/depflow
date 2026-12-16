package progress

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// openTerminal opens a pseudo-terminal of 80 columns, and returns it with a function that closes it
// and returns everything that was written to it.
func openTerminal(t *testing.T) (terminal *os.File, written func() string) {
	t.Helper()

	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal to test with: %v", err)
	}
	t.Cleanup(func() { _ = master.Close() })
	if err := unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatalf("unlocking the pseudo-terminal: %v", err)
	}
	number, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatalf("finding the pseudo-terminal: %v", err)
	}
	terminal, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.IoctlSetWinsize(int(terminal.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: 24, Col: 80}); err != nil {
		t.Fatalf("sizing the pseudo-terminal: %v", err)
	}

	output := make(chan string)
	go func() {
		var all bytes.Buffer
		// Linux ends the read with an error once the terminal is closed.
		_, _ = io.Copy(&all, master)
		output <- all.String()
	}()
	return terminal, func() string {
		_ = terminal.Close()
		return <-output
	}
}

func TestTrackerAboveKeepsTheBarIntact(t *testing.T) {
	t.Parallel()

	stderr, terminalOutput := openTerminal(t)
	redirected := &bytes.Buffer{}

	tr := NewTracker(stderr, 2)
	tr.SetStatus("working")
	// A stdout on the terminal shares it with the bar, and a redirected one doesn't.
	if _, err := fmt.Fprintln(tr.Above(stderr), "line on the terminal"); err != nil {
		t.Fatalf("Above() of the terminal: %v", err)
	}
	if _, err := fmt.Fprintln(tr.Above(redirected), "line elsewhere"); err != nil {
		t.Fatalf("Above() of another stream: %v", err)
	}
	if got := redirected.String(); got != "line elsewhere\n" {
		t.Errorf("redirected stream = %q, want its line at once", got)
	}
	tr.Stop()

	got := terminalOutput()
	line, bar := strings.LastIndex(got, "line on the terminal\r\n"), strings.LastIndex(got, "progress ")
	if strings.Count(got, "line on the terminal") != 1 || bar < line || !strings.Contains(got[bar:], "  working") {
		t.Errorf("terminal got %q, want the line once, with the bar and its status drawn below it", got)
	}
	if strings.Contains(got, "line elsewhere") {
		t.Errorf("terminal got %q, want no line meant for the redirected stream", got)
	}
}

// TestTrackerRedrawsFromTheStartOfTheLine puts ^C after the bar, as a terminal does on Ctrl+C. The
// next draw has to go back to the start of the line first, or the line above the bar would start
// with the first two characters of the bar.
func TestTrackerRedrawsFromTheStartOfTheLine(t *testing.T) {
	t.Parallel()

	stderr, terminalOutput := openTerminal(t)
	tr := NewTracker(stderr, 1)
	if _, err := fmt.Fprint(stderr, "^C"); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintln(tr.Above(stderr), "line"); err != nil {
		t.Fatalf("Above() error = %v", err)
	}
	tr.Stop()
	if got := terminalOutput(); !strings.Contains(got, "^C\r") {
		t.Errorf("terminal got %q, want a carriage return after ^C", got)
	}
}

func TestTrackerAboveATerminalWithoutABar(t *testing.T) {
	t.Parallel()

	// With stderr redirected there is no bar, so stdout's lines go straight to its terminal.
	stdout, terminalOutput := openTerminal(t)
	tr := NewTracker(&bytes.Buffer{}, 1)
	if _, err := fmt.Fprintln(tr.Above(stdout), "line"); err != nil {
		t.Fatalf("Above() error = %v", err)
	}
	tr.Stop()
	if got := terminalOutput(); got != "line\r\n" {
		t.Errorf("terminal got %q, want only the line", got)
	}
}

// TestTrackerAboveAnotherTerminal gives stdout a terminal of its own, as in depflow execute
// >/dev/pts/2. Its lines belong there, not above the bar on the terminal of stderr.
func TestTrackerAboveAnotherTerminal(t *testing.T) {
	t.Parallel()

	stderr, barOutput := openTerminal(t)
	stdout, lineOutput := openTerminal(t)
	tr := NewTracker(stderr, 1)
	if _, err := fmt.Fprintln(tr.Above(stdout), "line"); err != nil {
		t.Fatalf("Above() error = %v", err)
	}
	tr.Stop()
	if got := lineOutput(); got != "line\r\n" {
		t.Errorf("terminal of stdout got %q, want only the line", got)
	}
	if got := barOutput(); strings.Contains(got, "line") || !strings.Contains(got, "progress ") {
		t.Errorf("terminal of stderr got %q, want only the bar", got)
	}
}

// controllingTerminalVariable names the environment variable that makes
// TestTrackerAboveTheTerminalUnderItsOtherName check the terminal of its own process.
const controllingTerminalVariable = "DEPFLOW_TEST_CONTROLLING_TERMINAL"

// TestTrackerAboveTheTerminalUnderItsOtherName opens the terminal that the bar is on as /dev/tty, as
// depflow execute >/dev/tty does. That name is for the terminal of the process, so the test runs
// itself again as a process that has one.
func TestTrackerAboveTheTerminalUnderItsOtherName(t *testing.T) {
	if os.Getenv(controllingTerminalVariable) != "" {
		stdout, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		tr := NewTracker(os.Stderr, 1)
		defer tr.Stop()
		if tr.Above(stdout) == io.Writer(stdout) {
			t.Error("Above() of /dev/tty goes straight to the terminal that the bar is on")
		}
		return
	}
	t.Parallel()

	terminal, terminalOutput := openTerminal(t)
	process := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$")
	process.Env = append(os.Environ(), controllingTerminalVariable+"=1")
	process.Stdin, process.Stdout, process.Stderr = terminal, terminal, terminal
	process.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := process.Run(); err != nil {
		t.Errorf("the process ended with %v:\n%s", err, terminalOutput())
	}
}
