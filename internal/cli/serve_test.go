package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// hc serve -v logs every request: an attach must still take the connection over through the logger.
func TestLoggedLetsAWebSocketThrough(t *testing.T) {
	srv := httptest.NewServer(logged(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		conn.Close(websocket.StatusNormalClosure, "bye")
	})))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws://"+srv.Listener.Addr().String(), nil)
	if err != nil {
		t.Fatalf("the upgrade failed through the logger: %v", err)
	}
	defer conn.CloseNow()
	if _, _, err := conn.Read(ctx); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Fatalf("got %v, want a normal close", err)
	}
}

func TestOpenNetworkIsWhereHTTPCrossesAsItIs(t *testing.T) {
	for host, want := range map[string]bool{
		"127.0.0.1": false, "::1": false, "localhost": false, "100.101.102.103": false, "fd7a:115c:a1e0::1": false,
		"0.0.0.0": true, "192.168.1.20": true, "::": true, "board.example.com": true,
	} {
		if got := openNetwork(host); got != want {
			t.Errorf("openNetwork(%q) = %v, want %v", host, got, want)
		}
	}
}
