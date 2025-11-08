package main

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
)

func main() {
	id := getenv("BACKEND_ID", "backend")
	port := getenv("BACKEND_PORT", "8080")

	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		ip := localIP()
		fmt.Fprintf(w, "hello from %s (%s)\n", id, ip)
	})

	addr := fmt.Sprintf(":%s", port)
	log.Printf("%s listening on %s", id, addr)
	if err := http.ListenAndServe(addr, nil); err != nil {
		log.Fatalf("http server error: %v", err)
	}
}

func getenv(key, fallback string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return fallback
}

func localIP() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return "unknown"
	}
	for _, addr := range addrs {
		if ipnet, ok := addr.(*net.IPNet); ok && !ipnet.IP.IsLoopback() && ipnet.IP.To4() != nil {
			return ipnet.IP.String()
		}
	}
	return "unknown"
}
