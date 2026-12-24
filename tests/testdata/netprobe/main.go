// Command netprobe dials one TCP address and exits 0 on success, 1 on failure.
package main

import (
	"net"
	"os"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		os.Exit(2)
	}
	c, err := net.DialTimeout("tcp", os.Args[1], 2*time.Second)
	if err != nil {
		os.Exit(1)
	}
	_ = c.Close()
	os.Exit(0)
}
