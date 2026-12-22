package controller

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// kagent (OSS) is reached over plain HTTP: sessions over gRPC-Web with hand-written protobuf,
// turns over the A2A JSON-RPC binding, signed in with a projected ServiceAccount token (audience
// kagent-invocation). The wire calls were checked against a running kagent. This code is tested
// against pinned protobuf byte strings (kagent_test.go) and against an in-memory fake, not
// against kagent itself.

// doneStates are the A2A task states in which a turn has ended.
var doneStates = map[string]bool{
	"TASK_STATE_COMPLETED": true, "TASK_STATE_FAILED": true, "TASK_STATE_CANCELED": true, "TASK_STATE_REJECTED": true,
}

// ErrTurnActive is kagent refusing a send because a turn is running on the session
// (reason KAGENT_TURN_ACTIVE).
type ErrTurnActive struct{ Text string }

func (e *ErrTurnActive) Error() string { return e.Text }

func isTurnActive(err error) bool {
	var t *ErrTurnActive
	return errors.As(err, &t)
}

// varint is a protobuf base-128 varint.
func varint(n uint64) []byte {
	var out []byte
	for {
		b := byte(n & 0x7F)
		if n > 0x7F {
			b |= 0x80
		}
		out = append(out, b)
		n >>= 7
		if n == 0 {
			return out
		}
	}
}

// field is a length-delimited protobuf field (strings and nested messages).
func field(number int, data []byte) []byte {
	out := varint(uint64(number)<<3 | 2)
	out = append(out, varint(uint64(len(data)))...)
	return append(out, data...)
}

func fieldString(number int, s string) []byte { return field(number, []byte(s)) }

// boolField is a varint protobuf field holding a bool (left out when false, as protobuf does).
func boolField(number int, value bool) []byte {
	if !value {
		return nil
	}
	return append(varint(uint64(number)<<3|0), varint(1)...)
}

var errProtobuf = errors.New("malformed protobuf message")

// readField returns the first length-delimited field `number` of a protobuf message, or an
// empty slice. A cut message is an error.
func readField(message []byte, number int) ([]byte, error) {
	i := 0
	readVarint := func() (uint64, error) {
		var v uint64
		var shift uint
		for {
			if i >= len(message) || shift > 63 {
				return 0, errProtobuf
			}
			b := message[i]
			i++
			v |= uint64(b&0x7F) << shift
			shift += 7
			if b&0x80 == 0 {
				return v, nil
			}
		}
	}
	for i < len(message) {
		key, err := readVarint()
		if err != nil {
			return nil, err
		}
		switch key & 7 {
		case 0:
			if _, err := readVarint(); err != nil {
				return nil, err
			}
		case 1:
			i += 8
		case 5:
			i += 4
		case 2:
			size, err := readVarint()
			if err != nil {
				return nil, err
			}
			if size > uint64(len(message)-i) {
				return nil, errProtobuf
			}
			if int(key>>3) == number {
				return message[i : i+int(size)], nil
			}
			i += int(size)
		default:
			return nil, errors.New("unexpected protobuf wire type")
		}
	}
	return []byte{}, nil
}

// grpcWebFrame wraps one message in a gRPC-Web data frame: flag 0, 4-byte big-endian length.
func grpcWebFrame(message []byte) []byte {
	out := make([]byte, 5, 5+len(message))
	binary.BigEndian.PutUint32(out[1:], uint32(len(message)))
	return append(out, message...)
}

// parseGRPCWeb reads a gRPC-Web answer body: the last data frame, and the grpc-status and
// grpc-message from the trailers frame (or, when there is none, from the response headers).
func parseGRPCWeb(method string, header http.Header, raw []byte) ([]byte, error) {
	code, haveCode := "", false
	if v := header.Values("grpc-status"); len(v) > 0 {
		code, haveCode = v[0], true
	}
	text := header.Get("grpc-message")
	answer := []byte{}
	i := 0
	for i+5 <= len(raw) {
		flag := raw[i]
		size := int(binary.BigEndian.Uint32(raw[i+1 : i+5]))
		end := i + 5 + size
		if end > len(raw) || end < i {
			end = len(raw)
		}
		frame := raw[i+5 : end]
		i = i + 5 + size
		if flag&0x80 != 0 { // trailers
			for _, line := range strings.Split(strings.ToValidUTF8(string(frame), "�"), "\r\n") {
				name, value, _ := strings.Cut(line, ":")
				switch strings.ToLower(strings.TrimSpace(name)) {
				case "grpc-status":
					code, haveCode = strings.TrimSpace(value), true
				case "grpc-message":
					text = strings.TrimSpace(value)
				}
			}
		} else {
			answer = frame
		}
	}
	if haveCode && code != "0" {
		unquoted, err := url.PathUnescape(text)
		if err != nil {
			unquoted = text
		}
		return nil, transientIf(transientGRPC[code], fmt.Errorf("kagent %s: gRPC status %s: %s", method, code, truncate(unquoted, 300)))
	}
	return answer, nil
}

// createSessionRequest is CreateSessionRequest {agent_ref = 5 {namespace = 1, name = 2}; request_id = 3}.
func createSessionRequest(namespace, agent, requestID string) []byte {
	ref := append(fieldString(1, namespace), fieldString(2, agent)...)
	return append(field(5, ref), fieldString(3, requestID)...)
}

// deleteSessionRequest is DeleteSessionRequest {string session_id = 1; bool force = 2}. Deletion is forced.
func deleteSessionRequest(sessionID string) []byte {
	return append(fieldString(1, sessionID), boolField(2, true)...)
}

// Kagent is the client of kagent's session service and A2A endpoint.
type Kagent struct {
	ctx       context.Context
	URL       string
	Namespace string
	TokenFile string
	Client    *http.Client
	// NewID makes the JSON-RPC and message ids (uuid4 strings).
	NewID func() string
}

// token is the projected ServiceAccount token: read every time, the kubelet rotates it.
func (k *Kagent) token() (string, error) {
	raw, err := os.ReadFile(k.TokenFile)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

func (k *Kagent) newID() string {
	if k.NewID != nil {
		return k.NewID()
	}
	return uuid4()
}

// uuid4 is a random version 4 UUID in its canonical text form.
func uuid4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0F | 0x40
	b[8] = b[8]&0x3F | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// grpcWeb is a unary call to kagent.api.v1.SessionService over gRPC-Web. Returns the response message.
func (k *Kagent) grpcWeb(method string, message []byte) ([]byte, error) {
	token, err := k.token()
	if err != nil {
		return nil, err
	}
	resp, err := doHTTP(k.ctx, k.Client, "POST", k.URL+"/kagent.api.v1.SessionService/"+method, grpcWebFrame(message),
		map[string]string{"Content-Type": "application/grpc-web+proto", "X-Grpc-Web": "1",
			"Authorization": "Bearer " + token}, 30*time.Second)
	if err != nil {
		return nil, err
	}
	if resp.Status != 200 {
		return nil, transientIf(transientStatus(resp.Status), fmt.Errorf("kagent %s: HTTP %d", method, resp.Status))
	}
	return parseGRPCWeb(method, resp.Header, resp.Body)
}

// CreateSession is idempotent on requestID: the same id returns the same session.
func (k *Kagent) CreateSession(agent, requestID string) (string, error) {
	answer, err := k.grpcWeb("CreateSession", createSessionRequest(k.Namespace, agent, requestID))
	if err != nil {
		return "", err
	}
	session, err := readField(answer, 1)
	if err != nil {
		return "", fmt.Errorf("kagent CreateSession: %v", err)
	}
	id, err := readField(session, 1)
	if err != nil {
		return "", fmt.Errorf("kagent CreateSession: %v", err)
	}
	if len(id) == 0 {
		return "", errors.New("kagent CreateSession: no session id in the answer")
	}
	return strings.ToValidUTF8(string(id), "�"), nil
}

// DeleteSession deletes a session, forced.
func (k *Kagent) DeleteSession(sessionID string) error {
	_, err := k.grpcWeb("DeleteSession", deleteSessionRequest(sessionID))
	return err
}

// a2a is one JSON-RPC call to the Agent's A2A endpoint. Returns the result object.
func (k *Kagent) a2a(agent, method string, params map[string]any) (map[string]any, error) {
	token, err := k.token()
	if err != nil {
		return nil, err
	}
	resp, err := doHTTP(k.ctx, k.Client, "POST", k.URL+"/agents/"+k.Namespace+"/"+agent,
		map[string]any{"jsonrpc": "2.0", "id": k.newID(), "method": method, "params": params},
		map[string]string{"A2A-Version": "1.0", "Authorization": "Bearer " + token}, 60*time.Second)
	if err != nil {
		return nil, err
	}
	var answer map[string]any
	notJSON := json.Unmarshal(resp.Body, &answer) != nil || answer == nil
	rawErr, refused := answer["error"]
	if notJSON || (resp.Status >= 300 && !refused) { // a proxy's error page may be JSON too
		return nil, transientIf(transientStatus(resp.Status), fmt.Errorf("kagent %s: HTTP %d", method, resp.Status))
	}
	if refused {
		e, _ := rawErr.(map[string]any)
		reason := ""
		if data, ok := e["data"].([]any); ok {
			for _, d := range data {
				dm, ok := d.(map[string]any)
				if !ok {
					continue
				}
				// the first object element decides
				if md, ok := dm["metadata"].(map[string]any); ok {
					reason = str(md["reason"])
				}
				if reason == "" {
					reason = str(dm["reason"])
				}
				break
			}
		}
		text := strings.TrimSpace(fmt.Sprintf("kagent %s: %s %s", method, truncate(str(e["message"]), 300), reason))
		if reason == "KAGENT_TURN_ACTIVE" {
			return nil, &ErrTurnActive{Text: text}
		}
		code := str(e["code"])
		transient := transientStatus(resp.Status) || code == rpcInternal
		if method == "SendMessage" && code != "" && resp.Status != http.StatusTooManyRequests && resp.Status != http.StatusServiceUnavailable {
			// kagent itself answered, so it may have started the turn before it failed. Sending
			// again on every pass could start a paid turn each time: this uses up an attempt.
			transient = false
		}
		return nil, transientIf(transient, errors.New(text))
	}
	result, _ := answer["result"].(map[string]any)
	if result == nil {
		result = map[string]any{}
	}
	return result, nil
}

// Send starts a turn and returns its task id without waiting for the turn to end.
func (k *Kagent) Send(agent, sessionID, text string) (string, error) {
	result, err := k.a2a(agent, "SendMessage", map[string]any{
		"message": map[string]any{"messageId": k.newID(), "contextId": sessionID, "role": "ROLE_USER",
			"parts": []any{map[string]any{"text": text}}},
		"configuration": map[string]any{"returnImmediately": true}})
	if err != nil {
		return "", err
	}
	task, _ := result["task"].(map[string]any)
	if len(task) == 0 {
		task = result
	}
	id := str(task["id"])
	if id == "" {
		return "", errors.New("kagent SendMessage: no task in the answer")
	}
	return id, nil
}

// Task gives the state and the last text of the reply of a task.
func (k *Kagent) Task(agent, taskID string) (string, string, error) {
	result, err := k.a2a(agent, "GetTask", map[string]any{"id": taskID})
	if err != nil {
		return "", "", err
	}
	task, _ := result["task"].(map[string]any)
	if len(task) == 0 {
		task = result
	}
	status, _ := task["status"].(map[string]any)
	var texts []string
	collect := func(parts any) {
		list, _ := parts.([]any)
		for _, p := range list {
			pm, _ := p.(map[string]any)
			if t := str(pm["text"]); t != "" {
				texts = append(texts, t)
			}
		}
	}
	if msg, ok := status["message"].(map[string]any); ok {
		collect(msg["parts"])
	}
	if arts, ok := task["artifacts"].([]any); ok {
		for _, a := range arts {
			am, _ := a.(map[string]any)
			collect(am["parts"])
		}
	}
	last := ""
	if len(texts) > 0 {
		last = strings.TrimSpace(texts[len(texts)-1])
	}
	return str(status["state"]), last, nil
}

// str prints a decoded JSON value as text: "" for a missing value or null, integers without a fraction.
func str(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case json.Number:
		return t.String()
	case float64:
		if t == float64(int64(t)) {
			return fmt.Sprintf("%d", int64(t))
		}
		return fmt.Sprint(t)
	default:
		return fmt.Sprint(t)
	}
}
