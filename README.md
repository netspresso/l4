## L4

L4 is a L4 load balancer from scratch in Go using IPVS.

### Features
- Control-plane API (`/targets`, `/targets/{id}`, `/flows`, `/service`) to manage virtual services and backends.
- Uses Linux IPVS (NAT mode) so TCP connections are never terminated in user space.
- Parses `ipvsadm -Lnc` output to show active flows directly from the kernel connection table.
- Docker-based lab: three HTTP backends that announce their IPs and a `netshoot` client to generate traffic. The control plane auto-registers the backends through `BOOTSTRAP_TARGETS`.
- Target addresses can be provided as DNS names (`backend1:8080`) or literal IPs; the controller resolves them before programming IPVS.

### Running the Docker Lab
> **Host requirement**  
> The lab must run on a Linux host (bare metal, VM, or WSL2) with IPVS kernel modules available. Docker Desktop on macOS/Windows ships a LinuxKit kernel without `ip_vs`, so the stack cannot function there.

1. Build and start the stack (requires a Linux Docker host with IPVS modules available):
   ```bash
   docker compose up -d --build
   ```
2. Confirm the control plane bootstrapped all targets:
   ```bash
   curl http://localhost:9090/targets | jq
   ```
3. “SSH” into the client and send HTTP GETs to the VIP (`172.20.0.2` listening on port 80 inside the overlay):
   ```bash
   docker compose exec netshoot sh -c "curl -s http://172.20.0.2/"
   docker compose exec netshoot sh -c "curl -s http://172.20.0.2/"
   ```
   Each response includes the backend ID/IP, demonstrating kernel-level load balancing with no TCP termination.
4. Inspect the live IPVS connection table via the control plane:
   ```bash
   curl http://localhost:9090/flows | jq
   ```
5. Tear the lab down:
   ```bash
   docker compose down
   ```

> **Troubleshooting hostname errors**  
> The control plane resolves backend addresses from inside the `l4` container using Docker DNS. Register targets with names that exist on the `l4net` network (e.g., `backend1:8080`, `backend2:8080`) or with explicit IPs (`172.20.0.11:8080`). An alias `backend` is also provided for convenience, but it round-robins across the servers at resolution time. Using any hostname without a DNS record on `l4net` will return `resolve tcp address ... no such host`.

### Control Plane Configuration

| Variable | Default | Description |
|----------|---------|-------------|
| `CONTROL_PLANE_ADDR` | `:9090` | Address the HTTP API binds to. |
| `VIRTUAL_IP` | `172.20.0.2` | VIP that IPVS exposes; clients send packets here. |
| `VIRTUAL_PORT` | `80` | TCP/UDP port for the VIP. |
| `VIRTUAL_PROTOCOL` | `tcp` | Transport protocol (`tcp` or `udp`). |
| `SCHEDULER` | `rr` | IPVS scheduling algorithm (e.g., `rr`, `lc`, `wlc`). |
| `BOOTSTRAP_TARGETS` | _empty_ | Comma-separated list of `id=address` pairs automatically registered at startup. |

Backends (simple HTTP servers in `cmd/backend`) accept:

| Variable | Default | Description |
|----------|---------|-------------|
| `BACKEND_ID` | `backend` | Identifier echoed in responses. |
| `BACKEND_PORT` | `8080` | Listen port inside the container. |

### API Overview
- `GET /service` — returns the configured VIP/protocol/scheduler.
- `GET /targets` — list registered targets.
- `POST /targets` — register a target (`{"id":"backend-1","address":"backend1:8080"}`).
- `DELETE /targets/{id}` — remove a target.
- `GET /flows` — dump the live IPVS connection table (`ipvsadm -Lnc`).

### How Transparency Is Achieved
The `l4` container runs privileged with `NET_ADMIN` so it can:
1. Enable kernel IP forwarding.
2. Ensure IPVS modules are loaded (`ip_vs`, `ip_vs_rr`, etc.).
3. Create/modify the virtual service and its destinations with `ipvsadm`.

Clients connect directly to the VIP (`172.20.0.2:80`). IPVS rewrites only the TCP/IP headers (DNAT+SNAT) before forwarding packets to the chosen backend, so the TCP session lives entirely inside the kernel. This mirrors Kubernetes’ IPVS-mode kube-proxy but in a minimal, self-contained playground.

### Next Steps
1. **Health probing:** periodically check backend endpoints (HTTP or TCP) and automatically deregister failing ones from IPVS.
2. **State reconciliation:** rebuild kernel state from desired config on startup so the controller survives restarts without manual re-registration.
3. **Multiple VIPs:** extend the control plane to manage more than one virtual service with different schedulers/protocols.
4. **Metrics/exporters:** surface IPVS stats (connection counts, packet counters) via Prometheus or logs for better observability.
