package backend

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	cmdexec "github.com/devsongyang/raid-exporter/internal/exec"
	"github.com/devsongyang/raid-exporter/internal/model"
)

// Backend collects a vendor-neutral RAID snapshot using a read-only CLI.
type Backend interface {
	Name() string
	Collect(ctx context.Context) (*model.Snapshot, error)
}

// Paths holds optional CLI path overrides from config.
type Paths struct {
	PercCLI string
	StorCLI string
	Arcconf string
}

// Detect selects the active backend. Prefer perccli over storcli when both exist.
// Returns nil when no usable tool is found; callers should degrade gracefully.
func Detect(runner *cmdexec.Runner, paths Paths) Backend {
	if b := tryMega(runner, "perccli", paths.PercCLI, perccliCandidates()); b != nil {
		return b
	}
	if b := tryMega(runner, "storcli", paths.StorCLI, storcliCandidates()); b != nil {
		return b
	}
	if b := tryArcconf(runner, paths.Arcconf, arcconfCandidates()); b != nil {
		return b
	}
	return nil
}

type megaBackend struct {
	name   string
	bin    string
	runner *cmdexec.Runner
}

func (m *megaBackend) Name() string { return m.name }

func (m *megaBackend) Collect(ctx context.Context) (*model.Snapshot, error) {
	args, err := cmdexec.ReadOnlyArgs(m.name)
	if err != nil {
		return nil, err
	}
	out, err := m.runner.Run(ctx, m.bin, args...)
	if err != nil {
		return nil, err
	}
	return ParseMegaRAIDJSON(m.name, out)
}

type arcconfBackend struct {
	bin    string
	runner *cmdexec.Runner
}

func (a *arcconfBackend) Name() string { return "arcconf" }

func (a *arcconfBackend) Collect(ctx context.Context) (*model.Snapshot, error) {
	listArgs, err := cmdexec.ReadOnlyArgs("arcconf-list")
	if err != nil {
		return nil, err
	}
	listOut, err := a.runner.Run(ctx, a.bin, listArgs...)
	if err != nil {
		return nil, err
	}
	ids, err := ParseArcconfList(listOut)
	if err != nil {
		return nil, err
	}
	configs := map[string][]byte{}
	var lastErr error
	for _, id := range ids {
		out, err := a.runner.Run(ctx, a.bin, cmdexec.ArcconfGetConfigArgs(id)...)
		if err != nil {
			lastErr = err
			continue
		}
		configs[id] = out
	}
	snap, err := ParseArcconfSnapshot(configs)
	if err != nil {
		if lastErr != nil {
			return nil, fmt.Errorf("%v (last controller error: %w)", err, lastErr)
		}
		return nil, err
	}
	return snap, nil
}

func tryMega(runner *cmdexec.Runner, name, override string, candidates []string) Backend {
	bin := resolveBinary(runner, override, candidates)
	if bin == "" {
		return nil
	}
	return &megaBackend{name: name, bin: bin, runner: runner}
}

func tryArcconf(runner *cmdexec.Runner, override string, candidates []string) Backend {
	bin := resolveBinary(runner, override, candidates)
	if bin == "" {
		return nil
	}
	return &arcconfBackend{bin: bin, runner: runner}
}

func resolveBinary(runner *cmdexec.Runner, override string, candidates []string) string {
	look := runner.LookPath
	if look == nil {
		look = func(file string) (string, error) { return "", fmt.Errorf("not found") }
	}
	if override != "" {
		if st, err := os.Stat(override); err == nil && !st.IsDir() {
			return override
		}
		if p, err := look(override); err == nil {
			return p
		}
		return ""
	}
	for _, c := range candidates {
		if filepath.IsAbs(c) {
			if st, err := os.Stat(c); err == nil && !st.IsDir() {
				return c
			}
			continue
		}
		if p, err := look(c); err == nil {
			return p
		}
	}
	return ""
}

func perccliCandidates() []string {
	return []string{
		"/opt/MegaRAID/perccli/perccli64",
		"/opt/MegaRAID/perccli/perccli",
		"/usr/sbin/perccli64",
		"/usr/sbin/perccli",
		"perccli64",
		"perccli",
	}
}

func storcliCandidates() []string {
	return []string{
		"/opt/MegaRAID/storcli/storcli64",
		"/opt/MegaRAID/storcli/storcli",
		"/usr/sbin/storcli64",
		"/usr/sbin/storcli",
		"storcli64",
		"storcli",
	}
}

func arcconfCandidates() []string {
	return []string{
		"/usr/sbin/arcconf",
		"/usr/StorMan/arcconf",
		"arcconf",
	}
}
