package main

import (
	"net/http"
	"strings"
	"time"
)

// selfHealthcheck — shu konteyner ichidagi API'ga GET /healthz (FF-20).
// 0 — sog'lom, 1 — javob yo'q yoki 200 emas.
func selfHealthcheck() int {
	addr := listenAddr
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	c := &http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get("http://" + addr + "/healthz")
	if err != nil {
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
