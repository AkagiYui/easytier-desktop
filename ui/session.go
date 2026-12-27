package desktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"
)

// newSessionID creates an ephemeral presence identifier, not an authentication credential.
func newSessionID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(b[:])
}

// presence renews a bounded foreground lease; closing GUI never sends a network stop.
func (a *App) presence() {
	if a.sessionID == "" {
		return
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		ctx, cancel := context.WithTimeout(a.ctx, 2*time.Second)
		_ = a.client.Call(ctx, "SetPresence", map[string]any{"session_id": a.sessionID, "foreground": a.foreground.Load()}, nil)
		cancel()
		select {
		case <-a.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// operationPresentation maps the canonical service states, including interrupted recovery.
func operationPresentation(op Operation) (string, string) {
	action := "网络操作"
	switch op.Method {
	case "StartNetwork":
		action = "启动网络"
	case "StopNetwork":
		action = "停止网络"
	case "RestartNetwork":
		action = "重新连接"
	}
	switch strings.ToLower(op.Status) {
	case "pending", "running":
		return action + "正在执行", "操作已由网络进程接收。请等待操作完成后再退出应用。"
	case "succeeded":
		return action + "已完成", "结果已由网络进程确认，当前状态见连接概览。"
	case "failed":
		return action + "失败", "网络进程报告失败，请查看脱敏日志；确认原因后再重试。"
	case "interrupted":
		return action + "中断", "网络进程在操作完成前重启，未将操作标记为成功。请重新检查实际网络状态。"
	default:
		return "正在核对操作结果", "尚未取得可确认的操作结果，请保持连接或稍后重新打开窗口。"
	}
}

// connectionKind preserves why a safe read-only repair state was entered.
func connectionKind(err error) string {
	if err != nil && strings.Contains(err.Error(), "HELPER_EXITED") {
		return "exited"
	}
	if err == nil {
		return "ready"
	}
	s := err.Error()
	switch {
	case strings.Contains(s, "UNAUTHORIZED") || strings.Contains(s, "permission denied"):
		return "unauthorized"
	case strings.Contains(s, "VERSION_MISMATCH") || strings.Contains(s, "版本不兼容"):
		return "incompatible"
	case strings.Contains(s, "deadline") || strings.Contains(s, "timeout"):
		return "timeout"
	default:
		return "unavailable"
	}
}
