// Package apperr defines HTTP-aware application errors shared across layers.
package apperr

import "fmt"

// Error is an application error rendered as {"detail": Detail} with Status.
type Error struct {
	Status int
	Detail any
}

func (e *Error) Error() string {
	if s, ok := e.Detail.(string); ok {
		return s
	}
	return fmt.Sprintf("http %d: %v", e.Status, e.Detail)
}

func New(status int, detail any) *Error { return &Error{Status: status, Detail: detail} }

func BadRequest(msg string) *Error   { return New(400, msg) }
func Unauthorized(msg string) *Error { return New(401, msg) }
func Forbidden(msg string) *Error    { return New(403, msg) }
func NotFound(msg string) *Error     { return New(404, msg) }
func Conflict(msg string) *Error     { return New(409, msg) }
func TooMany(msg string) *Error      { return New(429, msg) }
func Internal(msg string) *Error     { return New(500, msg) }
func Unavailable(msg string) *Error  { return New(503, msg) }

// DetailMap builds a structured error detail object.
func DetailMap(code, message string, extra map[string]any) map[string]any {
	m := map[string]any{"code": code, "message": message}
	for k, v := range extra {
		m[k] = v
	}
	return m
}
