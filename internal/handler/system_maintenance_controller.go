package handler

import (
	"net/http"

	"search-gin/internal/service"
	"search-gin/pkg/appstart"
	"search-gin/pkg/utils"

	"github.com/gin-gonic/gin"
)

// GetAutoStart 查询开机启动状态
func GetAutoStart(c *gin.Context) {
	enabled, err := service.IsAutoStart()
	if err != nil {
		c.JSON(http.StatusOK, utils.NewFailByMsg(err.Error()))
		return
	}
	res := utils.NewSuccess()
	res.Data = gin.H{"enabled": enabled}
	c.JSON(http.StatusOK, res)
}

// PostAutoStart 设置开机启动（enable=true 添加，false 移除）
func PostAutoStart(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}
	body, err := BindJSON[struct {
		Enable bool `json:"enable"`
	}](c, "参数无效")
	if err != nil {
		return
	}
	if err := service.SetAutoStart(body.Enable); err != nil {
		c.JSON(http.StatusOK, utils.NewFailByMsg(err.Error()))
		return
	}
	c.JSON(http.StatusOK, utils.NewSuccess())
}

// GetUpgradeStatus 查询升级版本状态（是否有可恢复的上一整套版本）
func GetUpgradeStatus(c *gin.Context) {
	res := utils.NewSuccess()
	res.Data = gin.H{"canRestore": service.HasPreviousVersion()}
	c.JSON(http.StatusOK, res)
}

// PostUpgradeRestore 恢复上一整套版本：用 last 备份还原整个 current。
// 由 appstart 托管时转发给启动器停业务进程 → 恢复 current → 重启；独立运行时原地恢复。
func PostUpgradeRestore(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}
	if !service.HasPreviousVersion() {
		c.JSON(http.StatusOK, utils.NewFailByMsg("没有可恢复的上一版本"))
		return
	}
	if service.IsManagedByAppStart() {
		if err := service.ForwardRestore(); err != nil {
			c.JSON(http.StatusOK, utils.NewFailByMsg(err.Error()))
			return
		}
		res := utils.NewSuccess()
		res.Message = "正在恢复上一版本，系统即将重启生效"
		c.JSON(http.StatusOK, res)
		return
	}
	if err := service.RestoreLastVersion(); err != nil {
		c.JSON(http.StatusOK, utils.NewFailByMsg(err.Error()))
		return
	}
	res := utils.NewSuccess()
	res.Message = "已恢复上一版本，刷新页面即可生效"
	c.JSON(http.StatusOK, res)
}

// PostUpgrade 独立升级前端（zip 热更新 current/dist，整套 current 先备份到 last）或后端
// （appQuasar exe：由 appstart 备份 current 到 last 后替换 current/appQuasar.exe 并重启；appstart exe：自升级）
func PostUpgrade(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}
	target := c.PostForm("target")
	if target != appstart.TargetFrontend && target != appstart.TargetAppQuasar && target != appstart.TargetAppStart {
		c.JSON(http.StatusBadRequest, utils.NewFailByMsg("无效的升级目标（应为 frontend、appQuasar 或 appstart）"))
		return
	}
	fileHeader, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, utils.NewFailByMsg("缺少升级文件"))
		return
	}
	file, err := fileHeader.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, utils.NewFailByMsg("打开升级文件失败"))
		return
	}
	defer file.Close()

	// 前端独立升级：热解压 zip 到 current/dist，无需重启业务进程
	if target == appstart.TargetFrontend {
		if err := service.ApplyFrontendUpgrade(file, fileHeader.Size); err != nil {
			c.JSON(http.StatusOK, utils.NewFailByMsg(err.Error()))
			return
		}
		res := utils.NewSuccess()
		res.Message = "前端已升级并备份上一版本，刷新页面即可生效"
		c.JSON(http.StatusOK, res)
		return
	}

	if err := service.ForwardUpgrade(target, file, fileHeader.Filename); err != nil {
		c.JSON(http.StatusOK, utils.NewFailByMsg(err.Error()))
		return
	}
	res := utils.NewSuccess()
	if target == appstart.TargetAppQuasar {
		res.Message = "升级包已上传，将备份当前版本并重启生效"
	} else {
		res.Message = "升级包已上传，系统即将重启生效"
	}
	c.JSON(http.StatusOK, res)
}
