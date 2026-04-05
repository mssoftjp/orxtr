package appserver

import (
	"bytes"
	"encoding/json"
)

type JSONRPCRequest struct {
	ID     any    `json:"id,omitempty"`
	Method string `json:"method"`
	Params any    `json:"params,omitempty"`
}

type JSONRPCResponse struct {
	ID     any             `json:"id,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *JSONRPCError   `json:"error,omitempty"`
	Method string          `json:"method,omitempty"`
}

type JSONRPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

type InitializeResponse struct {
	UserAgent string `json:"userAgent"`
}

type ThreadReadResponse struct {
	Thread ThreadPayload `json:"thread"`
}

type ThreadListResponse struct {
	Data       []ThreadPayload `json:"data"`
	NextCursor string          `json:"nextCursor"`
}

type ThreadPayload struct {
	ID            string       `json:"id"`
	CWD           string       `json:"cwd"`
	Name          string       `json:"name"`
	Preview       string       `json:"preview"`
	Path          string       `json:"path"`
	ModelProvider string       `json:"modelProvider"`
	CreatedAt     int64        `json:"createdAt"`
	UpdatedAt     int64        `json:"updatedAt"`
	Status        ThreadStatus `json:"status"`
}

type ThreadStatus struct {
	Type string `json:"type"`
}

func ContainsFold(haystack, needle string) bool {
	return bytes.Contains(bytes.ToLower([]byte(haystack)), bytes.ToLower([]byte(needle)))
}
