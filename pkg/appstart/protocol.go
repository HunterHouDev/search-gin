// Package appstart 定义 appstart.exe 启动器与 appQuasar.exe 业务进程之间的 IPC 协议。
// 通信走本机回环 HTTP + 启动令牌，令牌由 appstart 启动时随机生成并通过环境变量传给业务进程，
// 避免本机其它进程伪造控制请求。
package appstart

const (
	// EnvControlAddr 回环控制服务地址（127.0.0.1:port）
	EnvControlAddr = "SEARCHGIN_START_ADDR"
	// EnvToken 启动令牌
	EnvToken = "SEARCHGIN_START_TOKEN"
	// EnvExePath appstart.exe 自身路径，供业务进程写开机启动项
	EnvExePath = "SEARCHGIN_START_EXE"

	// HeaderToken 控制请求携带的令牌头
	HeaderToken = "X-AppStart-Token"

	// PathNotifyClose 业务进程主动关闭通知：appstart 也退出，不拉起
	PathNotifyClose = "/control/close"
	// PathNotifyRestart 业务进程重启通知：appstart 退出并重新启动业务进程
	PathNotifyRestart = "/control/restart"
	// PathUpgrade 升级上传：multipart，字段 target(appQuasar|appstart) + file
	PathUpgrade = "/control/upgrade"
	// PathRestore 恢复上一整套版本：用 last 备份还原 current 并重启业务进程
	PathRestore = "/control/restore"
	// PathStatus 启动器状态查询
	PathStatus = "/control/status"

	// TargetFrontend 升级前端静态资源（zip 包，热解压到当前版本 current/dist，无需重启）
	TargetFrontend = "frontend"
	// TargetAppQuasar 升级业务进程
	TargetAppQuasar = "appQuasar"
	// TargetAppStart 升级启动器自身
	TargetAppStart = "appstart"

	// AppQuasarExe 业务进程可执行文件名
	AppQuasarExe = "appQuasar.exe"
	// AppStartExe 启动器可执行文件名
	AppStartExe = "appstart.exe"

	// UpgradeFlag 自升级辅助进程标记：appstart.exe --apply-self-upgrade=<旧PID>
	UpgradeFlag = "--apply-self-upgrade="
)
