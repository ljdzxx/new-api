package controller

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func PreviewCashback(c *gin.Context) {
	var req struct {
		Start        *int64   `json:"start" binding:"required,gte=0"`
		End          int64    `json:"end" binding:"required"`
		MinimumQuota *int64   `json:"minimum_quota" binding:"required,gte=0"`
		RateBPS      int      `json:"rate_bps" binding:"gte=1,lte=10000"`
		Groups       []string `json:"groups" binding:"required,dive,required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.End <= *req.Start {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "返现查询参数无效"})
		return
	}
	conditions := model.CashbackConditions{Start: *req.Start, End: req.End, MinimumQuota: *req.MinimumQuota, RateBPS: req.RateBPS, Groups: req.Groups}
	batch, err := model.PreviewCashback(c.Request.Context(), conditions, c.GetInt("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	overlaps, err := model.CashbackOverlaps(batch)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"batch": batch, "overlaps": overlaps})
}

func cashbackID(c *gin.Context) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorMsg(c, "无效的返现批次")
		return 0, false
	}
	return id, true
}

func StartCashback(c *gin.Context) {
	id, ok := cashbackID(c)
	if !ok {
		return
	}
	var req struct {
		Acknowledged []int `json:"acknowledged"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorMsg(c, "参数错误")
		return
	}
	batch, err := model.StartCashback(id, c.GetInt("id"), req.Acknowledged)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	service.WakeCashbackWorker()
	common.ApiSuccess(c, batch)
}

func RetryCashback(c *gin.Context) {
	id, ok := cashbackID(c)
	if !ok {
		return
	}
	if err := model.RetryCashback(id); err != nil {
		common.ApiError(c, err)
		return
	}
	service.WakeCashbackWorker()
	common.ApiSuccess(c, nil)
}

func RecentCashbacks(c *gin.Context) {
	batches, err := model.RecentCashbacks()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, batches)
}

func CashbackFailures(c *gin.Context) {
	id, ok := cashbackID(c)
	if !ok {
		return
	}
	items, err := model.CashbackFailures(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, items)
}

func CashbackProgress(c *gin.Context) {
	id, ok := cashbackID(c)
	if !ok {
		return
	}
	batch, err := model.GetCashback(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if c.Query("stream") != "true" {
		common.ApiSuccess(c, batch)
		return
	}
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("X-Accel-Buffering", "no")
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		data, err := common.Marshal(batch)
		if err != nil {
			return
		}
		if _, err = fmt.Fprintf(c.Writer, "data: %s\n\n", data); err != nil {
			return
		}
		c.Writer.Flush()
		if batch.Status != model.CashbackRunning {
			return
		}
		select {
		case <-c.Request.Context().Done():
			return
		case <-ticker.C:
		}
		batch, err = model.GetCashback(id)
		if err != nil {
			return
		}
	}
}
