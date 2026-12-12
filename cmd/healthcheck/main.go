// Command healthcheck is a tiny HTTP probe for container health checks. The
// runtime image is distroless (no shell, no curl), so Docker runs this instead:
//
//	HEALTHCHECK CMD ["/app/healthcheck", "http://127.0.0.1:8080/readyz"]
package main

import (
	"fmt"
	"net/http"
	"os"
	"time"
)

func main() {
	url := "http://127.0.0.1:8080/healthz"
	if len(os.Args) > 1 {
		url = os.Args[1]
	}
	c := &http.Client{Timeout: 4 * time.Second}
	res, err := c.Get(url)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "status", res.StatusCode)
		os.Exit(1)
	}
}
