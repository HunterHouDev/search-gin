package router

import (
	"os"
	"os/exec"
	"search-gin/internal/env"
	"search-gin/internal/handler"
	"search-gin/internal/service"
	"search-gin/middleware"
	"strings"
	"syscall"
	"time"

	"search-gin/pkg/utils"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
)

// buildCORSConfig 构建 CORS 配置
//
// AllowCredentials 已注释（仅开发模式注释，生产模式未启用），因此不存在
// AllowCredentials + AllowOrigins[*] 冲突。局域网场景 AllowOrigins[*] 合理。
// 生产环境可通过 ALLOWED_ORIGINS 环境变量限制来源。
func buildCORSConfig() cors.Config {
	config := cors.DefaultConfig()
	if env.IsProd {
		allowedOrigins := os.Getenv("ALLOWED_ORIGINS")
		if allowedOrigins != "" {
			config.AllowOrigins = strings.Split(allowedOrigins, ",")
		} else {
			config.AllowOrigins = []string{"*"}
		}
		// config.AllowCredentials = true
	} else {
		config.AllowOrigins = []string{"*"}
	}
	config.AllowHeaders = []string{"Origin", "Content-Length", "Content-Type", "Range", "Accept-Ranges", "Content-Range"}
	config.ExposeHeaders = []string{"Content-Length", "Content-Range", "Accept-Ranges", "Content-Type"}
	return config
}

// buildCommonMiddleware 构建通用中间件（CORS + 日志 + Recovery）
func buildCommonMiddleware(router *gin.Engine) {
	router.Use(cors.New(buildCORSConfig()))
	router.Use(middleware.CustomRecovery())
	router.Use(middleware.StaticCacheControl())
}

func buildStreamMiddleware(router *gin.Engine) {
	router.GET("/api/stream/file/:id", handler.GetFile)
	router.GET("/api/stream/png/:path", handler.GetPng)
	router.GET("/api/stream/jpg/:path", handler.GetJpg)
	// GetFileByPathUseEncode 由各路由入口单独注册（先于 StreamTokenAuth），不走 token 校验
}

func buildShutdownRoutes(router *gin.Engine, sigChan chan os.Signal) {
	router.GET("api/close", func(c *gin.Context) {
		role, _ := c.Get("role")
		if r, ok := role.(string); !ok || r != service.AdminRole {
			c.JSON(403, utils.NewFailByMsg("无权限执行此操作"))
			return
		}
		c.String(200, "即将关闭服务器")
		c.Writer.Flush()
		// 主动关闭时通知 appstart 一起退出，避免看门狗又把业务进程拉起。
		// 与 SIGTERM 并行：业务进程优雅落盘后退出，appstart 等待其自然结束而非强杀。
		go service.NotifyAppStartClose()
		sigChan <- syscall.SIGTERM
	})
	router.GET("api/restart", func(c *gin.Context) {
		role, _ := c.Get("role")
		if r, ok := role.(string); !ok || r != service.AdminRole {
			c.JSON(403, utils.NewFailByMsg("无权限执行此操作"))
			return
		}
		c.String(200, "正在重启服务器")
		go func() {
			defer utils.RecoverPanic()
			time.Sleep(200 * time.Millisecond)
			// 由 appstart 托管时通知其重新拉起；否则保持原有的自重启逻辑（开发模式）
			if service.IsManagedByAppStart() {
				service.NotifyAppStartRestart()
				sigChan <- syscall.SIGTERM
				return
			}
			sigChan <- syscall.SIGTERM
			time.Sleep(2 * time.Second)
			exe, err := os.Executable()
			if err != nil {
				utils.ErrorFormat("获取可执行文件路径失败: %v", err)
				return
			}
			cmd := exec.Command(exe, os.Args[1:]...)
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			if err := cmd.Start(); err != nil {
				utils.ErrorFormat("重启自身失败: %v", err)
			}
		}()
	})
}

// BuildAPIRouter 构建 API 业务路由（端口 10081）：需要认证
func BuildAPIRouter(sigChan chan os.Signal) *gin.Engine {
	if env.IsProd {
		gin.SetMode(gin.ReleaseMode)
	} else {
		gin.SetMode(gin.DebugMode)
	}

	router := gin.New()
	buildCommonMiddleware(router)

	// 初始化检查中间件（未初始化返回 412，已初始化后 /api/init/setup 返回 403）
	router.Use(middleware.InitCheckMiddleware())
	router.Use(middleware.AuthMiddleware())

	// 失败请求始终记录（前端系统日志可查），慢请求仅非生产环境记录
	router.Use(middleware.RequestLogger(!env.IsProd))

	router.NoRoute(handler.Index)
	router.GET("/", handler.Index)

	router.POST("/api/login", handler.Login)
	router.POST("/api/logout", handler.Logout)
	router.POST("/api/init/setup", handler.PostInitSetup)
	router.POST("/api/movieList", handler.PostMovies)

	// 多节点：在线节点列表（无认证，仅用于前端识别局域网内其他节点）
	router.GET("/api/lanPeers", handler.GetLanPeers)
	router.GET("/api/lanPeersWithStats", handler.GetLanPeersWithStats)
	router.GET("/api/peerStats", handler.GetPeerStats)
	router.POST("/api/discoverPeers", handler.DiscoverLanPeers)
	router.POST("/api/addPeer", handler.AddLanPeer)
	router.POST("/api/removePeer", handler.RemoveLanPeer)
	router.POST("/api/togglePeer", handler.TogglePeer)
	router.POST("/api/cleanLanPeers", handler.CleanLanPeers)

	router.GET("/api/transferTasks", handler.GetTransferTask)
	router.GET("/api/taskLog/:taskID", handler.GetTaskLog)
	router.GET("/api/delTransferTasks/:taskID", handler.GetDelTransferTask)
	router.POST("/api/clearCompletedTasks", handler.PostClearCompletedTasks)
	router.POST("/api/clearFailedTasks", handler.PostClearFailedTasks)
	router.POST("/api/clearAllTasks", handler.PostClearAllTasks)

	// HLS 分片下载：任务在服务端执行，前端只提交与查询进度
	router.POST("/api/hlsDownload", handler.PostHlsDownload)
	router.POST("/api/hlsCancel/:taskID", handler.PostHlsCancel)
	// 重启失败/已取消的分片下载任务（复用落盘的播放列表）
	router.POST("/api/hlsRestart/:taskID", handler.PostHlsRestart)
	// 前端备用下载：返回落盘的播放列表，浏览器直接从源站拉分片下载（不经过服务端）
	router.GET("/api/hlsPlaylist/:taskID", handler.GetHlsPlaylist)
	router.POST("/api/authorList", handler.PostAuthor)
	router.GET("/api/authorImage/:name", handler.GetAuthorImage)

	router.GET("/api/play/:id", handler.GetPlay)
	router.POST("/api/tranferToMp4", handler.PostTransferToMp4)
	router.POST("/api/mergeFiles", handler.PostMerge)
	router.POST("/api/cutMovie", handler.PostCutMovie)
	router.POST("/api/setMovieType/:id/:movieType", handler.SetMovieType)
	router.POST("/api/info", handler.PostInfo)
	router.POST("/api/renameFile", handler.PostRename)
	router.POST("/api/addFileTag", handler.PostAddTag)
	router.POST("/api/clearFileTag", handler.PostClearTag)
	router.GET("/api/dir/:id/:sort", handler.GetDirInfo)
	router.POST("/api/delete", handler.PostDelete)

	router.POST("/api/openFolder", handler.PostOpenFolder)
	router.POST("/api/OpenFolderByPath", handler.PostOpenFolderByPath)
	router.POST("/api/DeleteFolderByPath", handler.PostDeleteFolderByPath)
	router.POST("/api/moveFile", handler.PostMove)

	router.GET("/api/DeleteFileByPathUseEncode/:path", handler.GetDeleteFileByPathUseEncode)
	// 文件存在性校验：下载列表回放前先确认文件还在（路径校验与文件流一致）
	router.GET("/api/fileExists", handler.GetFileExists)

	router.GET("/api/refreshTargetIndex/:dir", handler.GetRefreshTargetIndex)
	router.GET("/api/refreshIndex", handler.GetRefreshIndex)
	router.GET("/api/settingInfo", handler.GetSettingInfo)
	router.POST("/api/setting", handler.PostSetting)
	router.GET("/api/serverPort", handler.GetServerPort)
	router.GET("/api/GetIpAddr", handler.GetIpAddr2)
	router.GET("/api/shutDown", handler.GetShutdown)
	router.POST("/api/shutdownSchedule", handler.PostShutdownSchedule)
	router.POST("/api/shutdownCancel", handler.PostShutdownCancel)
	router.GET("/api/shutdownStatus", handler.GetShutdownStatus)

	// 开机启动与升级服务
	router.GET("/api/autoStart", handler.GetAutoStart)
	router.POST("/api/autoStart", handler.PostAutoStart)
	router.POST("/api/upgrade", handler.PostUpgrade)
	router.GET("/api/upgradeStatus", handler.GetUpgradeStatus)
	router.POST("/api/upgradeRestore", handler.PostUpgradeRestore)

	router.GET("/api/users", handler.GetUsers)
	router.POST("/api/user/add", handler.AddUser)
	router.POST("/api/user/delete", handler.DeleteUser)

	// 权限管理
	router.GET("/api/permissions", handler.GetAllPermissions)
	router.GET("/api/user/:username/permissions", handler.GetUserPermissions)
	router.POST("/api/user/permissions", handler.UpdateUserPermissions)
	// 角色管理
	router.GET("/api/roles", handler.GetRoles)
	router.POST("/api/roles", handler.CreateRole)
	router.POST("/api/roles/:name", handler.UpdateRole)
	router.DELETE("/api/roles/:name", handler.DeleteRole)
	router.POST("/api/user/role", handler.UpdateUserRole)

	router.GET("/api/typeSizeMap", handler.GetTypeSize)
	router.GET("/api/tagSizeMap", handler.GetTagSize)
	router.GET("/api/seriesCount", handler.GetSeriesSize)
	router.GET("/api/scanTime", handler.GetScanTime)
	router.GET("/api/diskUsage", handler.GetDiskUsage)
	router.GET("/api/heartBeat", handler.GetHeartBeat)
	router.GET("/api/pingHost", handler.PingHost)
	router.GET("/api/logMemory", handler.GetLogMemory)
	router.GET("/api/localLog", handler.GetLocalLog)
	router.POST("/api/clearMemoryLog", handler.ClearMemoryLog)
	router.POST("/api/clearLocalLog", handler.ClearLocalLog)
	router.GET("/api/indexHealth", handler.GetIndexHealthCheck)
	router.GET("/api/ws", handler.HandleWebSocket)
	router.GET("/api/events", func(c *gin.Context) {
		handler.HandleSSE(c.Writer, c.Request)
	})

	router.POST("/api/cutImage", handler.PostCutImage)

	router.POST("/api/torrent/add", handler.PostAddMagnet)
	router.POST("/api/torrent/startDownload", handler.PostStartDownload)
	router.GET("/api/torrent/files/:infoHash", handler.GetTorrentFiles)
	router.GET("/api/torrent/stream/:infoHash", handler.GetTorrentStream)
	router.GET("/api/torrent/status/:infoHash", handler.GetTorrentStatus)
	router.DELETE("/api/torrent/:infoHash", handler.DeleteTorrent)
	router.POST("/api/torrent/openFolder", handler.PostOpenTorrentFolder)

	// 文件流路由：在 :10081 上使用 StreamTokenAuth 中间件（与 :10082 一致的 token 校验）
	// AuthMiddleware 已跳过 /api/stream/ 路径，不会要求 Bearer Token
	streamGroup := router.Group("/api/stream")
	streamGroup.Use(middleware.StreamTokenAuth())
	{
		streamGroup.GET("/file/:id", handler.GetFile)
		streamGroup.GET("/png/:path", handler.GetPng)
		streamGroup.GET("/jpg/:path", handler.GetJpg)
		// GetFileByPathUseEncode 不走 StreamTokenAuth —— 前端直接拼路径生成 URL，无法带 streamToken
		// 该接口核心安全在路径校验（validatePathOrRespond），放到主路由由 AuthMiddleware 跳过即可
	}
	router.GET("/api/stream/GetFileByPathUseEncode/:path", handler.GetFileByPathUseEncode)
	buildShutdownRoutes(router, sigChan)

	return router
}

// BuildFileRouter 构建文件/图片流路由（端口 10082）
// 使用 StreamTokenAuth 校验 URL 中的 streamToken 参数（AES-256-GCM）
func BuildFileRouter() *gin.Engine {
	if env.IsProd {
		gin.SetMode(gin.ReleaseMode)
	} else {
		gin.SetMode(gin.DebugMode)
	}

	router := gin.New()
	buildCommonMiddleware(router)
	// GetFileByPathUseEncode 由前端直接拼路径生成 URL（不带 streamToken），
	// 必须在 StreamTokenAuth 之前注册以绕过 token 校验，核心安全依靠路径验证。
	router.GET("/api/stream/GetFileByPathUseEncode/:path", handler.GetFileByPathUseEncode)
	router.Use(middleware.StreamTokenAuth())
	buildStreamMiddleware(router)

	return router
}
