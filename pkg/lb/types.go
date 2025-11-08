package lb

import "fmt"

// Target represents a backend server registered with the load balancer.
type Target struct {
	ID      string `json:"id"`
	Address string `json:"address"`
}

// VirtualService defines the VIP/protocol that IPVS should expose.
type VirtualService struct {
	IP        string
	Port      int
	Protocol  string
	Scheduler string
}

func (v VirtualService) String() string {
	return fmt.Sprintf("%s:%d/%s", v.IP, v.Port, v.Protocol)
}

func (v VirtualService) address() string {
	return fmt.Sprintf("%s:%d", v.IP, v.Port)
}

// Connection mirrors a single entry from the IPVS connection table.
type Connection struct {
	Protocol    string `json:"protocol"`
	State       string `json:"state"`
	Source      string `json:"source"`
	Virtual     string `json:"virtual"`
	Destination string `json:"destination"`
	ExpiresIn   string `json:"expires_in"`
}
