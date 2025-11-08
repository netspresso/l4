package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/krapi/l4/pkg/lb"
)

type config struct {
	ControlAddr string
	VirtualIP   string
	VirtualPort int
	Protocol    string
	Scheduler   string
	Bootstrap   []lb.Target
}

func main() {
	cfg := loadConfig()
	if err := setupKernel(); err != nil {
		log.Fatalf("kernel prep failed: %v", err)
	}

	svc := lb.VirtualService{
		IP:        cfg.VirtualIP,
		Port:      cfg.VirtualPort,
		Protocol:  cfg.Protocol,
		Scheduler: cfg.Scheduler,
	}

	controller, err := lb.NewBalancer(nil, svc)
	if err != nil {
		log.Fatalf("failed to initialize balancer: %v", err)
	}

	for _, target := range cfg.Bootstrap {
		if err := controller.AddTarget(target); err != nil {
			log.Printf("failed to add bootstrap target %s: %v", target.ID, err)
			continue
		}
		log.Printf("bootstrapped %s -> %s", target.ID, target.Address)
	}

	api := &controlAPI{balancer: controller, svc: svc}
	mux := http.NewServeMux()
	mux.HandleFunc("/targets", api.targetsHandler)
	mux.HandleFunc("/targets/", api.targetByIDHandler)
	mux.HandleFunc("/flows", api.flowsHandler)
	mux.HandleFunc("/service", api.serviceHandler)

	server := &http.Server{
		Addr:              cfg.ControlAddr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("control plane listening on %s for VIP %s", cfg.ControlAddr, svc.String())
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	waitForExit(errCh)
}

func waitForExit(errCh <-chan error) {
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-errCh:
		log.Fatalf("server error: %v", err)
	case sig := <-sigCh:
		log.Printf("received %s, shutting down", sig)
	}
}

type controlAPI struct {
	balancer *lb.Balancer
	svc      lb.VirtualService
}

func (c *controlAPI) targetsHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, c.balancer.Targets())
	case http.MethodPost:
		var req lb.Target
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON payload")
			return
		}
		if strings.TrimSpace(req.ID) == "" || strings.TrimSpace(req.Address) == "" {
			writeError(w, http.StatusBadRequest, "id and address are required")
			return
		}
		if err := c.balancer.AddTarget(req); err != nil {
			if err == lb.ErrTargetExists {
				writeError(w, http.StatusConflict, err.Error())
				return
			}
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, map[string]string{"status": "ok"})
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (c *controlAPI) targetByIDHandler(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.URL.Path, "/targets/") {
		http.NotFound(w, r)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/targets/")
	switch r.Method {
	case http.MethodDelete:
		if err := c.balancer.RemoveTarget(id); err != nil {
			if err == lb.ErrTargetNotFound {
				writeError(w, http.StatusNotFound, err.Error())
				return
			}
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		w.Header().Set("Allow", "DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (c *controlAPI) flowsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	conns, err := c.balancer.Connections()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, conns)
}

func (c *controlAPI) serviceHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, c.svc)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func loadConfig() config {
	virtPort := mustParseInt(getEnv("VIRTUAL_PORT", "80"))
	cfg := config{
		ControlAddr: getEnv("CONTROL_PLANE_ADDR", ":9090"),
		VirtualIP:   getEnv("VIRTUAL_IP", "172.20.0.2"),
		VirtualPort: virtPort,
		Protocol:    strings.ToLower(getEnv("VIRTUAL_PROTOCOL", "tcp")),
		Scheduler:   strings.ToLower(getEnv("SCHEDULER", "rr")),
		Bootstrap:   parseBootstrapTargets(getEnv("BOOTSTRAP_TARGETS", "")),
	}
	return cfg
}

func mustParseInt(value string) int {
	i, err := strconv.Atoi(value)
	if err != nil {
		log.Fatalf("invalid integer %q: %v", value, err)
	}
	return i
}

func getEnv(key, fallback string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return fallback
}

func parseBootstrapTargets(value string) []lb.Target {
	var targets []lb.Target
	for _, entry := range strings.Split(value, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		parts := strings.SplitN(entry, "=", 2)
		if len(parts) != 2 {
			log.Printf("invalid bootstrap target %q (expected id=address)", entry)
			continue
		}
		id := strings.TrimSpace(parts[0])
		address := strings.TrimSpace(parts[1])
		if id == "" || address == "" {
			log.Printf("invalid bootstrap target %q (empty id/address)", entry)
			continue
		}
		targets = append(targets, lb.Target{ID: id, Address: address})
	}
	return targets
}

func setupKernel() error {
	if err := runSilently("modprobe", "ip_vs"); err != nil {
		log.Printf("warning: modprobe ip_vs failed: %v", err)
	}
	if err := runSilently("modprobe", "ip_vs_rr"); err != nil {
		log.Printf("warning: modprobe ip_vs_rr failed: %v", err)
	}
	if err := os.WriteFile("/proc/sys/net/ipv4/ip_forward", []byte("1"), 0644); err != nil {
		return fmt.Errorf("enable ip_forward: %w", err)
	}
	if err := runSilently("iptables", "-P", "FORWARD", "ACCEPT"); err != nil {
		log.Printf("warning: unable to set FORWARD policy: %v", err)
	}
	return nil
}

func runSilently(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w - %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(output)))
	}
	return nil
}
