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
		action = "应用并重启"
	}
	switch strings.ToLower(op.Status) {
	case "pending", "running":
		return action + "正在执行", "操作已由系统服务接收。关闭窗口不会取消已提交的操作。"
	case "succeeded":
		return action + "已完成", "结果已由系统服务确认，当前状态见连接概览。"
	case "failed":
		return action + "失败", "系统服务报告失败，请查看脱敏日志；确认原因后再重试。"
	case "interrupted":
		return action + "中断", "服务在操作完成前重启，未将操作标记为成功。请重新检查实际网络状态。"
	default:
		return "正在核对操作结果", "尚未取得可确认的操作结果，请保持连接或稍后重新打开窗口。"
	}
}

const operationSubmittedNotice = "操作已提交，运行状态以系统服务回读为准。"

// acceptOperation updates a result only from server evidence, including after reconnect.
func (a *App) acceptOperation(op Operation) {
	if op.ID == "" {
		return
	}
	if a.operation.ID == op.ID && a.notice == operationSubmittedNotice {
		switch strings.ToLower(op.Status) {
		case "succeeded", "failed", "interrupted":
			a.notice = ""
		}
	}
	a.operation = op
}

// connectionKind preserves why a safe read-only repair state was entered.
func connectionKind(err error) string {
	if err != nil && strings.Contains(err.Error(), "PORTABLE_HELPER_EXITED") {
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

// repairGuidance gives concrete platform steps without launching a privileged command.
func repairGuidance(kind, platform string) []string {
	var first string
	switch kind {
	case "unauthorized":
		first = "当前账户未获授权。请由管理员用完整安装包重新指定管理账户。"
	case "incompatible":
		first = "界面与服务协议不兼容。请用同一产品版本的完整安装包整组更新。"
	case "timeout":
		first = "服务响应超时。先重新检查；仍无响应时导出已有信息并由管理员检查服务。"
	case "ready":
		first = "服务身份与协议已验证。修复前先保存配置，安装程序可能需要管理员批准。"
	default:
		first = "没有检测到可访问的 Helper。请使用随发行包提供的完整安装程序。"
	}
	platformStep := "管理员应检查系统服务注册与授权，然后重新打开普通用户界面。"
	switch platform {
	case "linux":
		platformStep = "Linux：安装程序应注册 systemd 系统服务，并授权当前操作账户；不要直接以 root 运行 GUI。"
	case "darwin":
		platformStep = "macOS：在系统设置中完成后台服务批准；如批准被撤回，重新运行受信安装包修复注册。"
	case "windows":
		platformStep = "Windows：安装时接受系统管理员批准；管理员应检查 Helper 服务及当前账户的访问授权。"
	}
	return []string{first, platformStep, "修复完成后点击「重新检查服务」。安装包仍处于验证构建或安全阻断状态时，不应绕过门槛。"}
}
