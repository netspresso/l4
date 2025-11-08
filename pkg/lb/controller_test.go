package lb

import (
	"strings"
	"testing"
)

func TestParseConnections(t *testing.T) {
	sample := `
IPVS connection entries
pro expire state       source             virtual            destination
TCP 00:01  ESTABLISHED 172.20.0.30:53872  172.20.0.2:80      172.20.0.11:8080
TCP 00:02  SYN_RECV    172.20.0.31:60000  172.20.0.2:80      172.20.0.12:8080
`
	conns := parseConnections(sample)
	if len(conns) != 2 {
		t.Fatalf("expected 2 connections got %d", len(conns))
	}
	if conns[0].State != "ESTABLISHED" {
		t.Fatalf("expected ESTABLISHED got %s", conns[0].State)
	}
	if !strings.Contains(conns[1].Destination, "172.20.0.12") {
		t.Fatalf("unexpected destination %s", conns[1].Destination)
	}
}
