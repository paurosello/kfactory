package controller

import (
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestProtobufWireFormat pins the protobuf and gRPC-Web bytes kagent's SessionService reads
// and writes, byte for byte.

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestProtobufWireFormat(t *testing.T) {
	// varints, one to ten bytes
	for i, c := range []struct {
		n    uint64
		want string
	}{{0, "00"}, {1, "01"}, {127, "7f"}, {128, "8001"}, {300, "ac02"}, {16384, "808001"},
		{1 << 32, "8080808010"}, {1 << 63, "80808080808080808001"}} {
		if got := hex.EncodeToString(varint(c.n)); got != c.want {
			t.Errorf("varint case %d (%d): %s, want %s", i, c.n, got, c.want)
		}
	}
	// a length-delimited string field
	if got := hex.EncodeToString(fieldString(1, "abc")); got != "0a03616263" {
		t.Errorf("field: %s", got)
	}
	// a 200-byte string field: a two-byte length
	if got := hex.EncodeToString(fieldString(3, strings.Repeat("x", 200))); got != "1ac801"+strings.Repeat("78", 200) {
		t.Errorf("field of 200 bytes: %s", got)
	}
	// a nested message field
	nested := field(5, append(fieldString(1, "kf"), fieldString(2, "author-r-1")...))
	if got := hex.EncodeToString(nested); got != "2a100a026b66120a617574686f722d722d31" {
		t.Errorf("nested: %s", got)
	}
	// bool fields: true is written, false is left out
	if got := hex.EncodeToString(boolField(2, true)); got != "1001" {
		t.Errorf("bool true: %s", got)
	}
	if len(boolField(2, false)) != 0 {
		t.Error("bool false is left out")
	}
	// The CreateSession request for agent spec-gate-r-1 in namespace kf.
	create := createSessionRequest("kf", "spec-gate-r-1", "kfactory-spec-gate-r-1-issue-a1")
	const wantCreate = "2a130a026b66120d737065632d676174652d722d311a1f6b666163746f72792d737065632d676174652d722d312d69737375652d6131"
	if got := hex.EncodeToString(create); got != wantCreate {
		t.Errorf("CreateSession request: %s", got)
	}
	// the gRPC-Web frame: a zero flag byte, a four-byte big-endian length, the message
	if got := hex.EncodeToString(grpcWebFrame(create)); got != "0000000036"+wantCreate {
		t.Errorf("frame: %s", got)
	}
	// the DeleteSession request for session s-123
	if got := hex.EncodeToString(deleteSessionRequest("s-123")); got != "0a05732d3132331001" {
		t.Errorf("DeleteSession request: %s", got)
	}
	// readField skips varint (300), fixed64 and fixed32 fields and returns the first match.
	mixed := unhex(t, "08ac021101010101010101011d02020202220477616e7422067365636f6e64")
	if got, err := readField(mixed, 4); err != nil || string(got) != "want" {
		t.Errorf("readField 4: %q %v", got, err)
	}
	if got, err := readField(mixed, 9); err != nil || len(got) != 0 {
		t.Errorf("readField of an absent field: %q %v", got, err)
	}
	// a nested message whose lengths take two bytes
	long := unhex(t, "0a99010a9601"+strings.Repeat("73", 150))
	inner, err := readField(long, 1)
	if err != nil {
		t.Fatal(err)
	}
	if id, err := readField(inner, 1); err != nil || string(id) != strings.Repeat("s", 150) {
		t.Errorf("long nested field: %d bytes, %v", len(id), err)
	}
	// A cut message is an error, not a panic.
	if _, err := readField(long[:10], 1); err == nil {
		t.Error("a cut message must be an error")
	}
	if _, err := readField([]byte{0x0b}, 1); err == nil {
		t.Error("wire type 3 must be an error")
	}
}

func tokenFile(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(p, []byte("sa-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestKagentWire(t *testing.T) {
	var seen []*http.Request
	var bodies [][]byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		seen = append(seen, r)
		bodies = append(bodies, body)
		switch {
		case strings.HasSuffix(r.URL.Path, "/CreateSession"):
			answer := field(1, fieldString(1, "sess-1"))
			w.Header().Set("Content-Type", "application/grpc-web+proto")
			_, _ = w.Write(grpcWebFrame(answer))
			trailer := []byte("grpc-status: 0\r\ngrpc-message: \r\n")
			frame := grpcWebFrame(trailer)
			frame[0] = 0x80
			_, _ = w.Write(frame)
		case strings.HasSuffix(r.URL.Path, "/DeleteSession"):
			trailer := []byte("grpc-status: 5\r\ngrpc-message: session%20not%20found")
			frame := grpcWebFrame(trailer)
			frame[0] = 0x80
			_, _ = w.Write(frame)
		case strings.HasPrefix(r.URL.Path, "/agents/kf/"):
			var rpc map[string]any
			_ = json.Unmarshal(body, &rpc)
			switch rpc["method"] {
			case "SendMessage":
				params := rpc["params"].(map[string]any)
				msg := params["message"].(map[string]any)
				if msg["contextId"] == "busy" {
					_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":"x","error":{"message":"resource conflict","data":["skip",{"metadata":{"reason":"KAGENT_TURN_ACTIVE"}}]}}`))
					return
				}
				_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":"x","result":{"task":{"id":"t1"}}}`))
			case "GetTask":
				_, _ = w.Write([]byte(`{"jsonrpc":"2.0","result":{"task":{"status":{"state":"TASK_STATE_COMPLETED","message":{"parts":[{"text":"first"}]}},"artifacts":[{"parts":[{"text":" last line \n"},{"kind":"data"}]}]}}}`))
			}
		}
	}))
	defer srv.Close()
	k := &Kagent{URL: srv.URL, Namespace: "kf", TokenFile: tokenFile(t), Client: srv.Client(), NewID: func() string { return "id-1" }}

	sid, err := k.CreateSession("spec-gate-r-1", "kfactory-spec-gate-r-1-issue-a1")
	if err != nil || sid != "sess-1" {
		t.Fatalf("CreateSession: %q %v", sid, err)
	}
	r := seen[0]
	if r.Method != "POST" || r.URL.Path != "/kagent.api.v1.SessionService/CreateSession" {
		t.Errorf("request %s %s", r.Method, r.URL.Path)
	}
	for k, v := range map[string]string{"Content-Type": "application/grpc-web+proto", "X-Grpc-Web": "1", "Authorization": "Bearer sa-token"} {
		if r.Header.Get(k) != v {
			t.Errorf("header %s: %q", k, r.Header.Get(k))
		}
	}
	if hex.EncodeToString(bodies[0]) != hex.EncodeToString(grpcWebFrame(createSessionRequest("kf", "spec-gate-r-1", "kfactory-spec-gate-r-1-issue-a1"))) {
		t.Errorf("body %x", bodies[0])
	}

	err = k.DeleteSession("sess-1")
	if err == nil || err.Error() != "kagent DeleteSession: gRPC status 5: session not found" {
		t.Errorf("DeleteSession: %v", err)
	}

	id, err := k.Send("author-r-1", "sess-1", "Round 1.")
	if err != nil || id != "t1" {
		t.Fatalf("Send: %q %v", id, err)
	}
	var rpc map[string]any
	_ = json.Unmarshal(bodies[2], &rpc)
	want := `{"id":"id-1","jsonrpc":"2.0","method":"SendMessage","params":{"configuration":{"returnImmediately":true},"message":{"contextId":"sess-1","messageId":"id-1","parts":[{"text":"Round 1."}],"role":"ROLE_USER"}}}`
	if got, _ := json.Marshal(rpc); string(got) != want {
		t.Errorf("SendMessage body %s", got)
	}
	if seen[2].URL.Path != "/agents/kf/author-r-1" || seen[2].Header.Get("A2A-Version") != "1.0" ||
		seen[2].Header.Get("Content-Type") != "application/json" {
		t.Errorf("A2A request %s %v", seen[2].URL.Path, seen[2].Header)
	}

	_, err = k.Send("author-r-1", "busy", "Round 1.")
	if !isTurnActive(err) || err.Error() != "kagent SendMessage: resource conflict KAGENT_TURN_ACTIVE" {
		t.Errorf("refused send: %T %v", err, err)
	}

	state, last, err := k.Task("author-r-1", "t1")
	if err != nil || state != "TASK_STATE_COMPLETED" || last != "last line" {
		t.Errorf("Task: %q %q %v", state, last, err)
	}
}

func TestGRPCWebStatusInHeaders(t *testing.T) {
	h := http.Header{}
	h.Set("grpc-status", "7")
	h.Set("grpc-message", "denied")
	if _, err := parseGRPCWeb("CreateSession", h, nil); err == nil || err.Error() != "kagent CreateSession: gRPC status 7: denied" {
		t.Errorf("%v", err)
	}
	// a body that is cut short gives what was read, never a panic
	if _, err := parseGRPCWeb("CreateSession", http.Header{}, []byte{0, 0, 0, 0, 9, 1}); err != nil {
		t.Errorf("%v", err)
	}
}
