// Package ghclient makes the HTTP transport the controller and the MCP server call GitHub with.
package ghclient

import (
	"net/http"
	"time"
)

// GitHub answers over HTTP/2, so every call shares one connection. After the machine slept or a
// middlebox dropped the connection, nothing tells the client that it is gone: each call waits for
// its own timeout and the next one takes the same dead connection. A connection that was silent
// for sendPing is therefore pinged, and closed when no answer comes within pingTimeout.
const (
	sendPing    = 10 * time.Second
	pingTimeout = 5 * time.Second
)

// Transport is http.DefaultTransport with a health check of its HTTP/2 connections.
func Transport() *http.Transport { return transport(sendPing, pingTimeout) }

func transport(send, answer time.Duration) *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.HTTP2 = &http.HTTP2Config{SendPingTimeout: send, PingTimeout: answer}
	return t
}
