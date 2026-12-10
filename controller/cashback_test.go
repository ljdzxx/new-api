package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestCashbackRejectsIncompleteConditions(t *testing.T) {
	r := gin.New()
	r.POST("/preview", PreviewCashback)
	for _, body := range []string{
		`{"end":200,"minimum_quota":0,"rate_bps":5000,"groups":[]}`,
		`{"start":100,"end":200,"rate_bps":5000,"groups":[]}`,
		`{"start":100,"end":200,"minimum_quota":0,"rate_bps":5000}`,
		`{"start":100,"end":200,"minimum_quota":0,"rate_bps":10001,"groups":[]}`,
		`{"start":200,"end":200,"minimum_quota":0,"rate_bps":5000,"groups":[]}`,
	} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/preview", strings.NewReader(body)))
		require.Equal(t, http.StatusBadRequest, rec.Code)
	}
}

func TestCashbackProgressReconnect(t *testing.T) {
	oldDB := model.DB
	t.Cleanup(func() { model.DB = oldDB })
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db
	conn, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	require.NoError(t, db.AutoMigrate(&model.CashbackBatch{}))
	require.NoError(t, db.Create(&model.CashbackBatch{Id: 1, Status: model.CashbackFinished, TotalCount: 1, SuccessCount: 1, PaidQuota: 50}).Error)
	r := gin.New()
	r.GET("/:id", CashbackProgress)
	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/1?stream=true", nil))
		require.Equal(t, "text/event-stream", rec.Header().Get("Content-Type"))
		require.True(t, strings.HasPrefix(rec.Body.String(), "data: "))
		require.Contains(t, rec.Body.String(), `"paid_quota":50`)
		require.Contains(t, rec.Body.String(), `"status":"finished"`)
	}
}
