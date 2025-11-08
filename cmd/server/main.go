package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"
)

// Resource describes an item the MCP server exposes.
type Resource struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Actions     []string `json:"actions,omitempty"`
}

// jsonRPCRequest / Response implement the tiny protocol we need.
type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	ID      int             `json:"id"`
}

type jsonRPCResponse struct {
	JSONRPC string        `json:"jsonrpc"`
	Result  interface{}   `json:"result,omitempty"`
	Error   *jsonRPCError `json:"error,omitempty"`
	ID      int           `json:"id"`
}

type jsonRPCError struct {
	Code    int         `json:"code"`
	Message string      `json:"message"`
	Data    interface{} `json:"data,omitempty"`
}

var resources = []Resource{
	{ID: "welcome", Title: "Welcome Message", Type: "message", Description: "Friendly hello from the MCP server", Actions: []string{"echo"}},
	{ID: "time", Title: "Server Time", Type: "clock", Description: "Current server time in RFC3339 format", Actions: []string{"getTime"}},
}

func main() {
	http.HandleFunc("/rpc", rpcHandler)
	addr := ":8080"
	log.Printf("MCP server listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, nil))
}

func rpcHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeRPCError(w, jsonRPCResponse{ID: 0}, http.StatusMethodNotAllowed, -32600, "only POST supported", nil)
		return
	}

	var req jsonRPCRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeRPCError(w, jsonRPCResponse{ID: 0}, http.StatusBadRequest, -32700, "invalid JSON", err.Error())
		return
	}

	if req.JSONRPC == "" {
		req.JSONRPC = "2.0"
	}

	log.Printf("<- method=%s id=%d", req.Method, req.ID)
	resp := jsonRPCResponse{JSONRPC: "2.0", ID: req.ID}

	switch req.Method {
	case "listResources":
		resp.Result = map[string]interface{}{"resources": resources}
		writeRPCResponse(w, resp)
	case "describeResource":
		var params struct {
			ResourceID string `json:"resourceId"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || params.ResourceID == "" {
			writeRPCError(w, resp, http.StatusBadRequest, -32602, "missing resourceId", nil)
			return
		}
		resp.Result = map[string]interface{}{"resource": resourceDetails(params.ResourceID)}
		writeRPCResponse(w, resp)
	case "performAction":
		var params struct {
			Action  string                 `json:"action"`
			Payload map[string]interface{} `json:"payload"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || params.Action == "" {
			writeRPCError(w, resp, http.StatusBadRequest, -32602, "missing action", nil)
			return
		}
		result, rpcErr := performAction(params.Action, params.Payload)
		if rpcErr != nil {
			writeRPCError(w, resp, http.StatusBadRequest, rpcErr.Code, rpcErr.Message, rpcErr.Data)
			return
		}
		resp.Result = result
		writeRPCResponse(w, resp)
	case "ping":
		resp.Result = map[string]string{"pong": time.Now().Format(time.RFC3339Nano)}
		writeRPCResponse(w, resp)
	default:
		writeRPCError(w, resp, http.StatusNotFound, -32601, "unknown method", req.Method)
	}
}

func writeRPCResponse(w http.ResponseWriter, resp jsonRPCResponse) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

func writeRPCError(w http.ResponseWriter, resp jsonRPCResponse, status, code int, message string, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	resp.Error = &jsonRPCError{Code: code, Message: message, Data: data}
	json.NewEncoder(w).Encode(resp)
}

func resourceDetails(id string) map[string]interface{} {
	switch id {
	case "welcome":
		return map[string]interface{}{
			"content":  "Hello from the MCP server!",
			"metadata": map[string]string{"lang": "en"},
		}
	case "time":
		return map[string]interface{}{
			"content": time.Now().Format(time.RFC3339),
		}
	default:
		return map[string]interface{}{
			"content": fmt.Sprintf("resource %s not found", id),
		}
	}
}

func performAction(action string, payload map[string]interface{}) (map[string]interface{}, *jsonRPCError) {
	switch action {
	case "getTime":
		return map[string]interface{}{"message": "current server time", "time": time.Now().Format(time.RFC3339Nano)}, nil
	case "echo":
		return map[string]interface{}{"message": payload["message"]}, nil
	default:
		return nil, &jsonRPCError{Code: 4000, Message: "unknown action", Data: action}
	}
}
