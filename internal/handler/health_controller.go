package handler

import (
	"fmt"
	"net/http"

	"search-gin/internal/service"
	"search-gin/pkg/utils"

	"github.com/gin-gonic/gin"
)

type IndexHealth struct {
	BucketCount        int32                `json:"bucketCount"`
	IndexNumber        int32                `json:"indexNumber"`
	FullScanInProgress bool                 `json:"fullScanInProgress"`
	ExpectedDirs       int                  `json:"expectedDirs"`
	TotalCount         int                  `json:"totalCount"`
	TotalSize          int64                `json:"totalSize"`
	TotalSizeStr       string               `json:"totalSizeStr"`
	LastScanTime       string               `json:"lastScanTime"`
	AuthorCount        int                  `json:"actorCount"`
	TagCount           int                  `json:"tagCount"`
	TypeCount          int                  `json:"typeCount"`
	SeriesCount        int                  `json:"seriesCount"`
	Status             string               `json:"status"`
	Recommendations    []string             `json:"recommendations"`
	ScanProgress       service.ScanProgress `json:"scanProgress"`
}

func GetIndexHealthCheck(c *gin.Context) {
	health := IndexHealth{}

	health.BucketCount = UseApp().search.BucketCount()
	health.IndexNumber = service.IndexNumber.Load()
	health.FullScanInProgress = service.FullScanInProgress.Load()
	health.ExpectedDirs = len(UseApp().config.Get().Dirs)
	health.TotalCount = UseApp().search.GetTotalCount()
	health.TotalSize = UseApp().search.GetTotalSize()
	health.TotalSizeStr = utils.GetSizeStr(health.TotalSize)
	health.LastScanTime = service.GetLastScanTime().Format("2006-01-02 15:04:05")
	health.AuthorCount = UseApp().search.GetAuthorCount()
	health.TagCount = len(UseApp().search.GetTagMenu())
	health.TypeCount = len(UseApp().search.GetTypeMenu()) - 1 // 排除"全部"
	if health.TypeCount < 0 {
		health.TypeCount = 0
	}
	health.SeriesCount = len(UseApp().search.GetSeriesCount())

	// 读取扫描进度
	health.ScanProgress = service.Sp.Get()

	recommendations := []string{}

	// 根据 FullScanInProgress 原子锁状态补充判断（比 ScanProgress.Phase 更实时）
	if health.FullScanInProgress {
		health.Status = "scanning"
		if health.ScanProgress.Phase == "scanning" {
			recommendations = append(recommendations,
				fmt.Sprintf("正在扫描目录 %d/%d...", health.ScanProgress.CompletedDirs, health.ScanProgress.TotalDirs))
		} else {
			recommendations = append(recommendations, "全量扫描正在进行中...")
		}
	} else if health.ScanProgress.Phase == "scanning" {
		health.Status = "scanning"
		recommendations = append(recommendations,
			fmt.Sprintf("正在扫描目录 %d/%d...", health.ScanProgress.CompletedDirs, health.ScanProgress.TotalDirs))
	} else if health.ScanProgress.Phase == "building" {
		health.Status = "building"
		recommendations = append(recommendations,
			fmt.Sprintf("正在构建索引 %d/%d...", health.ScanProgress.ProcessedBuckets, health.ScanProgress.TotalBuckets))
	} else if health.BucketCount == 0 && health.IndexNumber > 0 {
		health.Status = "warning"
		recommendations = append(recommendations, "BucketCount 为 0，但扫描尚未完成，可能存在竞态条件")
	} else if health.BucketCount > int32(health.ExpectedDirs) {
		// 少于配置目录数通常是空目录、无匹配文件或重复路径，属于正常情况；
		// 多于配置目录数才可能是旧 bucket 未清理。
		if health.IndexNumber > 0 {
			health.Status = "warning"
			recommendations = append(recommendations,
				fmt.Sprintf("扫描正在进行中，BucketCount(%d) > ExpectedDirs(%d)", health.BucketCount, health.ExpectedDirs))
		} else {
			health.Status = "error"
			recommendations = append(recommendations,
				fmt.Sprintf("BucketCount(%d) 超过配置的目录数(%d)，可能存在过期 bucket", health.BucketCount, health.ExpectedDirs))
		}
	} else if health.TotalCount == 0 && health.IndexNumber == 0 {
		health.Status = "empty"
		recommendations = append(recommendations, "索引为空，请执行扫描")
	} else {
		health.Status = "healthy"
	}

	health.Recommendations = recommendations
	c.JSON(http.StatusOK, health)
}
