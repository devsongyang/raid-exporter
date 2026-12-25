// Package exec runs vendor CLI commands with a strict read-only allowlist.
//
// Only the fixed query templates below are permitted. Mutating RAID operations
// (fail/delete/locate/blink/rebuild/set/add/create) are intentionally absent.
package exec

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"time"
)

// Runner executes allowlisted read-only CLI invocations.
type Runner struct {
	Timeout time.Duration
	// LookPath can be overridden in tests.
	LookPath func(file string) (string, error)
	// Command builds an *exec.Cmd; overridden in tests.
	Command func(ctx context.Context, name string, arg ...string) *exec.Cmd
}

// New returns a Runner with the given timeout.
func New(timeout time.Duration) *Runner {
	return &Runner{
		Timeout:  timeout,
		LookPath: exec.LookPath,
		Command:  exec.CommandContext,
	}
}

// ReadOnlyArgs returns the fixed argv for a known tool family.
func ReadOnlyArgs(tool string) ([]string, error) {
	switch tool {
	case "perccli", "storcli":
		// JSON dump of all controllers — read only.
		return []string{"/cALL", "show", "all", "J"}, nil
	case "arcconf-list":
		return []string{"LIST"}, nil
	default:
		return nil, fmt.Errorf("unknown read-only tool template %q", tool)
	}
}

// ArcconfGetConfigArgs returns read-only getconfig argv for one controller.
//
// AL is the all-sections report (adapter, logical devices, and physical
// devices). On Arcconf UCLI 4.17, GETCONFIG <id> AD is adapter-only: it has
// controller status and logical-device counts, but no Logical device or
// Physical device sections, so a scrape would publish a healthy controller
// and zero disks.
func ArcconfGetConfigArgs(controllerID string) []string {
	return []string{"GETCONFIG", controllerID, "AL"}
}

// Run executes name with args under a timeout. name must already be a resolved path.
func (r *Runner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if r.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.Timeout)
		defer cancel()
	}
	cmdFn := r.Command
	if cmdFn == nil {
		cmdFn = exec.CommandContext
	}
	cmd := cmdFn(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, fmt.Errorf("command timed out after %s: %s %v", r.Timeout, name, args)
	}
	if err != nil {
		return nil, fmt.Errorf("command failed: %s %v: %w: %s", name, args, err, stderr.String())
	}
	return stdout.Bytes(), nil
}
