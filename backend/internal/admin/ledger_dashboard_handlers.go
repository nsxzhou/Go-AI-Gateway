package admin

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/store"
)

// ListLedger handles GET /admin/v1/ledger with multi-dimensional filters and pagination.
func (h *Handler) ListLedger(c *gin.Context) {
	filter := store.LedgerFilter{
		ModelQuery:  strings.TrimSpace(c.Query("model")),
		StatusQuery: strings.TrimSpace(c.Query("status")),
		Page:        1,
		PageSize:    20,
	}

	if rawTID := strings.TrimSpace(c.Query("tenant_id")); rawTID != "" {
		id, err := uuid.Parse(rawTID)
		if err != nil || id == uuid.Nil {
			writeError(c, http.StatusBadRequest, "bad_request", "invalid tenant_id filter")
			return
		}
		filter.TenantID = &id
	}
	if rawVK := strings.TrimSpace(c.Query("virtual_key_id")); rawVK != "" {
		id, err := uuid.Parse(rawVK)
		if err != nil || id == uuid.Nil {
			writeError(c, http.StatusBadRequest, "bad_request", "invalid virtual_key_id filter")
			return
		}
		filter.VirtualKeyID = &id
	}
	if rawFrom := strings.TrimSpace(c.Query("from")); rawFrom != "" {
		t, err := time.Parse(time.RFC3339, rawFrom)
		if err != nil {
			writeError(c, http.StatusBadRequest, "bad_request", "invalid 'from' RFC3339 timestamp")
			return
		}
		filter.From = &t
	}
	if rawTo := strings.TrimSpace(c.Query("to")); rawTo != "" {
		t, err := time.Parse(time.RFC3339, rawTo)
		if err != nil {
			writeError(c, http.StatusBadRequest, "bad_request", "invalid 'to' RFC3339 timestamp")
			return
		}
		filter.To = &t
	}
	if rawPage := strings.TrimSpace(c.Query("page")); rawPage != "" {
		p, err := strconv.Atoi(rawPage)
		if err != nil || p < 1 {
			writeError(c, http.StatusBadRequest, "bad_request", "page must be a positive integer")
			return
		}
		filter.Page = p
	}
	if rawPS := strings.TrimSpace(c.Query("page_size")); rawPS != "" {
		ps, err := strconv.Atoi(rawPS)
		if err != nil || ps < 1 || ps > 100 {
			writeError(c, http.StatusBadRequest, "bad_request", "page_size must be between 1 and 100")
			return
		}
		filter.PageSize = ps
	}

	rows, total, err := h.repo.ListLedgerEntries(c.Request.Context(), filter)
	if err != nil {
		writeStoreError(c, err)
		return
	}

	out := make([]LedgerRowDTO, 0, len(rows))
	for _, r := range rows {
		out = append(out, LedgerRowDTO{
			ID:             r.ID,
			RequestID:      r.RequestID,
			TenantID:       r.TenantID,
			TenantName:     r.TenantName,
			VirtualKeyID:   r.VirtualKeyID,
			VirtualKeyName: r.VirtualKeyName,
			KeyPrefix:      r.KeyPrefix,
			ModelID:        r.ModelID,
			ModelName:      r.ModelName,
			ChannelID:      r.ChannelID,
			ChannelName:    r.ChannelName,
			Endpoint:       r.Endpoint,
			UpstreamModel:  r.UpstreamModel,
			Stream:         r.Stream,
			InputTokens:    r.InputTokens,
			OutputTokens:   r.OutputTokens,
			TotalTokens:    r.TotalTokens,
			UsageEstimated: r.UsageEstimated,
			HTTPStatus:     r.HTTPStatus,
			TTFTMs:         r.TTFTMs,
			DurationMs:     r.DurationMs,
			ErrorCode:      r.ErrorCode,
			CreatedAt:      r.CreatedAt,
		})
	}

	c.JSON(http.StatusOK, PaginatedEnvelope[LedgerRowDTO]{
		Data: out,
		Meta: PaginationMeta{
			Total:    total,
			Page:     filter.Page,
			PageSize: filter.PageSize,
		},
	})
}

// DashboardSummary handles GET /admin/v1/dashboard/summary?window=1h|24h|7d.
func (h *Handler) DashboardSummary(c *gin.Context) {
	window := strings.TrimSpace(c.Query("window"))
	if window == "" {
		window = "1h"
	}
	agg, err := h.repo.GetDashboardSummary(c.Request.Context(), window)
	if err != nil {
		writeStoreError(c, err)
		return
	}
	channels, err := h.repo.ListChannels(c.Request.Context())
	if err != nil {
		writeStoreError(c, err)
		return
	}
	writeData(c, http.StatusOK, DashboardSummaryDTO{
		Window:   agg.Window,
		Summary:  agg.Summary,
		Series:   agg.Series,
		Channels: h.attachCircuitStates(channels),
	})
}
