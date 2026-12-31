package sandbox

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"syscall"
)

// PastaProvider attaches a per-slot user-mode network namespace using pasta.
type PastaProvider struct {
	bin string
}

// NewPastaProvider creates a NetnsProvider backed by the pasta binary.
func NewPastaProvider(bin string) *PastaProvider {
	if bin == "" {
		bin = "pasta"
	}
	return &PastaProvider{bin: bin}
}

// Available reports whether the pasta binary is installed and executable.
func (p *PastaProvider) Available() bool {
	_, err := exec.LookPath(p.bin)
	return err == nil
}

// Attach starts pasta bound to slotPID's network namespace.
func (p *PastaProvider) Attach(ctx context.Context, slotPID int, _ EgressPolicy) (io.Closer, error) {
	if slotPID <= 0 {
		return nil, fmt.Errorf("sandbox: invalid slotPID %d for pasta", slotPID)
	}
	path, err := exec.LookPath(p.bin)
	if err != nil {
		return nil, fmt.Errorf("sandbox: pasta binary not found: %w", err)
	}
	cmd := exec.CommandContext(ctx, path, "--config-net", "--no-map-gw", strconv.Itoa(slotPID))
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid:   true,
		Pdeathsig: syscall.SIGKILL,
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("sandbox: start pasta: %w", err)
	}
	return &pastaHandle{cmd: cmd}, nil
}

type pastaHandle struct {
	cmd *exec.Cmd
}

func (h *pastaHandle) Close() error {
	if h == nil || h.cmd == nil || h.cmd.Process == nil {
		return nil
	}
	_ = syscall.Kill(-h.cmd.Process.Pid, syscall.SIGKILL)
	_ = h.cmd.Wait()
	return nil
}
