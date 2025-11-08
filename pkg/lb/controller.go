package lb

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"sync"
)

var (
	// ErrTargetExists indicates the target ID is already registered.
	ErrTargetExists = errors.New("target already exists")
	// ErrTargetNotFound indicates the target ID was not found.
	ErrTargetNotFound = errors.New("target not found")
)

// CommandRunner abstracts shell execution.
type CommandRunner interface {
	Run(name string, args ...string) ([]byte, error)
}

// ExecRunner executes commands via os/exec.
type ExecRunner struct{}

func (ExecRunner) Run(name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		return append(stdout.Bytes(), stderr.Bytes()...), err
	}
	return stdout.Bytes(), nil
}

// Balancer controls kernel IPVS state.
type Balancer struct {
	mu        sync.RWMutex
	svc       VirtualService
	runner    CommandRunner
	targets   map[string]storedTarget
	scheduler string
}

type storedTarget struct {
	target   Target
	resolved string
}

// NewBalancer ensures the virtual service exists and returns a controller.
func NewBalancer(runner CommandRunner, svc VirtualService) (*Balancer, error) {
	if runner == nil {
		runner = ExecRunner{}
	}
	if svc.Protocol == "" {
		svc.Protocol = "tcp"
	}
	if svc.Scheduler == "" {
		svc.Scheduler = "rr"
	}
	b := &Balancer{
		svc:       svc,
		runner:    runner,
		targets:   make(map[string]storedTarget),
		scheduler: svc.Scheduler,
	}
	if err := b.ensureService(); err != nil {
		return nil, err
	}
	return b, nil
}

// AddTarget registers a backend with IPVS and memory state.
func (b *Balancer) AddTarget(t Target) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, exists := b.targets[t.ID]; exists {
		return ErrTargetExists
	}
	if strings.TrimSpace(t.Address) == "" {
		return fmt.Errorf("target address required")
	}
	resolved, err := b.resolveAddress(t.Address)
	if err != nil {
		return err
	}
	if err := b.addKernelTarget(resolved); err != nil {
		return err
	}
	b.targets[t.ID] = storedTarget{target: t, resolved: resolved}
	return nil
}

// RemoveTarget deletes the backend from IPVS.
func (b *Balancer) RemoveTarget(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	target, ok := b.targets[id]
	if !ok {
		return ErrTargetNotFound
	}
	if err := b.removeKernelTarget(target.resolved); err != nil {
		return err
	}
	delete(b.targets, id)
	return nil
}

// Targets returns the registered backends.
func (b *Balancer) Targets() []Target {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]Target, 0, len(b.targets))
	for _, t := range b.targets {
		out = append(out, t.target)
	}
	return out
}

// Connections returns the IPVS connection table.
func (b *Balancer) Connections() ([]Connection, error) {
	args := []string{"-Lnc", "--numeric"}
	output, err := b.runner.Run("ipvsadm", args...)
	if err != nil {
		return nil, fmt.Errorf("listing connections: %w\n%s", err, string(output))
	}
	return parseConnections(string(output)), nil
}

func (b *Balancer) ensureService() error {
	exists, err := b.serviceExists()
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	flag, err := protocolFlag(b.svc.Protocol)
	if err != nil {
		return err
	}
	args := []string{"-A", flag, b.svc.address(), "-s", b.scheduler}
	if output, err := b.runner.Run("ipvsadm", args...); err != nil {
		return fmt.Errorf("creating virtual service: %w\n%s", err, string(output))
	}
	return nil
}

func (b *Balancer) serviceExists() (bool, error) {
	output, err := b.runner.Run("ipvsadm", "-Ln")
	if err != nil {
		return false, fmt.Errorf("listing services: %w\n%s", err, string(output))
	}
	sought := strings.ToUpper(b.svc.Protocol) + "  " + b.svc.address()
	for _, line := range strings.Split(string(output), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, strings.ToUpper(b.svc.Protocol)) && strings.Contains(line, b.svc.address()) {
			return true, nil
		}
		if strings.HasPrefix(line, sought) {
			return true, nil
		}
	}
	return false, nil
}

func (b *Balancer) addKernelTarget(address string) error {
	flag, err := protocolFlag(b.svc.Protocol)
	if err != nil {
		return err
	}
	args := []string{"-a", flag, b.svc.address(), "-r", address, "-m", "-w", "1"}
	if output, err := b.runner.Run("ipvsadm", args...); err != nil {
		return fmt.Errorf("adding target %s: %w\n%s", address, err, string(output))
	}
	return nil
}

func (b *Balancer) removeKernelTarget(address string) error {
	flag, err := protocolFlag(b.svc.Protocol)
	if err != nil {
		return err
	}
	args := []string{"-d", flag, b.svc.address(), "-r", address}
	if output, err := b.runner.Run("ipvsadm", args...); err != nil {
		return fmt.Errorf("removing target %s: %w\n%s", address, err, string(output))
	}
	return nil
}

func protocolFlag(proto string) (string, error) {
	switch strings.ToLower(proto) {
	case "tcp":
		return "-t", nil
	case "udp":
		return "-u", nil
	default:
		return "", fmt.Errorf("unsupported protocol %q", proto)
	}
}

func (b *Balancer) resolveAddress(address string) (string, error) {
	switch strings.ToLower(b.svc.Protocol) {
	case "tcp":
		addr, err := net.ResolveTCPAddr("tcp", address)
		if err != nil {
			return "", fmt.Errorf("resolve tcp address %q: %w", address, err)
		}
		if addr.IP == nil {
			return "", fmt.Errorf("resolved tcp address missing IP for %q", address)
		}
		return net.JoinHostPort(addr.IP.String(), strconv.Itoa(addr.Port)), nil
	case "udp":
		addr, err := net.ResolveUDPAddr("udp", address)
		if err != nil {
			return "", fmt.Errorf("resolve udp address %q: %w", address, err)
		}
		if addr.IP == nil {
			return "", fmt.Errorf("resolved udp address missing IP for %q", address)
		}
		return net.JoinHostPort(addr.IP.String(), strconv.Itoa(addr.Port)), nil
	default:
		return "", fmt.Errorf("unsupported protocol %q", b.svc.Protocol)
	}
}

func parseConnections(output string) []Connection {
	lines := strings.Split(output, "\n")
	var conns []Connection
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) != 6 {
			continue
		}
		if strings.ToUpper(fields[0]) == "PRO" {
			continue
		}
		conns = append(conns, Connection{
			Protocol:    strings.ToUpper(fields[0]),
			ExpiresIn:   fields[1],
			State:       fields[2],
			Source:      fields[3],
			Virtual:     fields[4],
			Destination: fields[5],
		})
	}
	return conns
}
