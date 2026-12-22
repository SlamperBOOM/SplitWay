package sidecar

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// StopTimeout is how long Stop waits for a graceful exit before force-killing (rule 2).
var StopTimeout = 5 * time.Second

// Process supervises one sidecar process: combined stdout/stderr lines, stdin, and stop.
// shortcut: child processes of the sidecar are not tracked (no job object); add one if an
// engine starts helpers.
type Process struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	lines   chan string
	done    chan struct{}
	waitErr error
	once    sync.Once
}

// StartProcess launches path with args after the caller verified its hash. Secrets must
// never be passed in args (rule 5).
func StartProcess(path string, args ...string) (*Process, error) {
	return startProcess(false, path, args...)
}

// StartStreamingProcess is for callers that continuously drain Lines and
// require delivery of protocol messages even during a burst of output.
func StartStreamingProcess(path string, args ...string) (*Process, error) {
	return startProcess(true, path, args...)
}

func startProcess(stream bool, path string, args ...string) (*Process, error) {
	cmd := exec.Command(path, args...) // #nosec G204 -- path is a hash-verified pinned binary
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.Stdout, cmd.Stderr = w, w
	stdin, err := cmd.StdinPipe()
	if err != nil {
		_ = r.Close()
		_ = w.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = r.Close()
		_ = w.Close()
		return nil, err
	}
	_ = w.Close()
	p := &Process{cmd: cmd, stdin: stdin, lines: make(chan string, 64), done: make(chan struct{})}
	go func() {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			select {
			case p.lines <- sc.Text():
			default:
				if stream {
					select {
					case p.lines <- sc.Text():
					case <-p.done:
					}
				}
			}
		}
		close(p.lines)
		_ = r.Close()
	}()
	go func() {
		p.waitErr = cmd.Wait()
		close(p.done)
	}()
	return p, nil
}

// Lines yields output lines; closed when the process output ends.
func (p *Process) Lines() <-chan string { return p.lines }

// Done is closed when the process has exited.
func (p *Process) Done() <-chan struct{} { return p.done }

// ExitErr is the result of Wait; valid after Done is closed.
func (p *Process) ExitErr() error { return p.waitErr }

// PID returns the process ID.
func (p *Process) PID() int { return p.cmd.Process.Pid }

// Stdin is the process's standard input (for config or management input; never logged).
func (p *Process) Stdin() io.WriteCloser { return p.stdin }

// Stop asks the process to exit with graceful (nil: close stdin), waits StopTimeout, then
// kills it. It is idempotent and returns only after the process has exited.
func (p *Process) Stop(graceful func() error) {
	p.once.Do(func() {
		if graceful == nil {
			graceful = p.stdin.Close
		}
		_ = graceful()
		select {
		case <-p.done:
			return
		case <-time.After(StopTimeout):
		}
		_ = p.cmd.Process.Kill()
	})
	<-p.done
}

// Kill terminates the process immediately.
func (p *Process) Kill() error { return p.cmd.Process.Kill() }

// ProcessAlive reports whether a process with this PID is still running.
func ProcessAlive(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid)) // #nosec G115 -- PIDs fit in uint32
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h) //nolint:errcheck
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == 259 // STILL_ACTIVE
}
