package viewer

import (
	"errors"
	"fmt"
	"net/http"

	"xdesk/server/internal/stream"
)

// A sessionRejection needs user action. Keep its display text on the error:
// desktop also renders Start's return value, while mobile only sees OnError.
type sessionRejection struct {
	message string
	cause   error
}

func (e *sessionRejection) Error() string { return e.message }
func (e *sessionRejection) Unwrap() error { return e.cause }

func protocolRejection() *sessionRejection {
	return &sessionRejection{
		message: Localized("信令握手异常，请检查服务地址并同步更新各端。", "Invalid signaling handshake. Check the server address and update all devices."),
		cause:   stream.ErrProtocolMismatch,
	}
}

func dialRejection(err error) *sessionRejection {
	if errors.Is(err, stream.ErrProtocolMismatch) {
		return protocolRejection()
	}
	var response *stream.SignalingHTTPError
	if !errors.As(err, &response) {
		return nil
	}
	var rejection *sessionRejection
	switch response.StatusCode {
	case http.StatusUnauthorized:
		rejection = signalRejection("unauthorized")
	case http.StatusForbidden:
		rejection = signalRejection("forbidden")
	case http.StatusUpgradeRequired:
		rejection = protocolRejection()
	default:
		return nil
	}
	rejection.message = fmt.Sprintf("%s (HTTP %d)", rejection.message, response.StatusCode)
	rejection.cause = errors.Join(rejection.cause, err)
	return rejection
}

// Match web/src/lib/connectionIssue.ts. Only an offline response is temporary.
// Socket errors bypass this function and retain normal transport recovery.
func signalRejection(code string) *sessionRejection {
	var message string
	switch code {
	case "target_offline", "device_offline":
		return nil
	case "host_remote_control_disabled":
		message = Localized("远端未开启被控权限。请在远端「本机被控」允许当前账号控制，再重试。", "Remote access is off. Open Local Host on the remote device, allow this account, then retry.")
	case "host.disconnect":
		message = Localized("远端已结束会话。请先与远端用户确认，再从「我的设备」重新连接。", "The remote user ended the session. Check with them before reconnecting from My devices.")
	case "device_not_found":
		message = Localized("未找到设备。请核对服务端地址和账号，刷新「我的设备」后重试。", "Device not found. Check the server and account, then refresh My devices and retry.")
	case "forbidden":
		message = Localized("当前账号无权连接。请核对服务端地址和登录账号，再从「我的设备」重试。", "Access denied. Check the server and account, then retry from My devices.")
	case "unauthorized":
		message = Localized("请核对服务端地址，重新登录后从「我的设备」连接。", "Check the server address, sign in again and reconnect from My devices.")
	default:
		message = Localized("连接失败。请检查两端能否访问同一服务端，再从「我的设备」重试。", "Connection failed. Check that both devices can reach the same server, then retry from My devices.")
	}
	return &sessionRejection{message: message}
}
