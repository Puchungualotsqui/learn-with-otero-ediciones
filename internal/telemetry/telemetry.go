package telemetry

import (
	"context"
	"log/slog"
	"os"
	"strings"
)

type contextKey string

const requestInfoKey contextKey = "telemetry.request_info"

// RequestInfo is stored in the request context and mutated during
// authentication so the final request log includes the authenticated actor.
type RequestInfo struct {
	RequestID string
	IP        string
	Actor     string
	Role      string
}

func Init(service string) {
	level := slog.LevelInfo
	switch strings.ToLower(os.Getenv("LOG_LEVEL")) {
	case "debug":
		level = slog.LevelDebug
	case "warn", "warning":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}

	handler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})
	slog.SetDefault(slog.New(handler).With("service", service))
}

func WithRequest(ctx context.Context, requestID, ip string) context.Context {
	info := &RequestInfo{RequestID: requestID, IP: ip}
	return context.WithValue(ctx, requestInfoKey, info)
}

func Info(ctx context.Context) *RequestInfo {
	info, _ := ctx.Value(requestInfoKey).(*RequestInfo)
	return info
}

func SetActor(ctx context.Context, username, role string) {
	if info := Info(ctx); info != nil {
		info.Actor = username
		info.Role = role
	}
}

func RequestID(ctx context.Context) string {
	if info := Info(ctx); info != nil {
		return info.RequestID
	}
	return ""
}

func Event(ctx context.Context, event string, attrs ...any) {
	slog.InfoContext(ctx, event, withRequestAttrs(ctx, attrs)...)
}

func Error(ctx context.Context, event string, err error, attrs ...any) {
	if err != nil {
		attrs = append(attrs, "error", err.Error())
	}
	slog.ErrorContext(ctx, event, withRequestAttrs(ctx, attrs)...)
}

func withRequestAttrs(ctx context.Context, attrs []any) []any {
	info := Info(ctx)
	if info == nil {
		return attrs
	}
	base := make([]any, 0, len(attrs)+7)
	base = append(base,
		"request_id", info.RequestID,
		"ip", info.IP,
	)
	if info.Actor != "" {
		base = append(base, "actor", info.Actor, "role", info.Role)
	}
	return append(base, attrs...)
}
