package server

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// DependencyPing checks whether an infrastructure dependency (PostgreSQL or Redis) is reachable.
type DependencyPing func(ctx context.Context) error

// HealthzHandler responds 200 OK while the gateway process is alive.
func HealthzHandler(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// ReadyzHandler verifies non-draining status plus PostgreSQL and Redis reachability.
func ReadyzHandler(drain *DrainCoordinator, pgPing, redisPing DependencyPing) gin.HandlerFunc {
	return func(c *gin.Context) {
		if drain != nil && drain.IsDraining() {
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"status": "not_ready",
				"reason": "draining",
			})
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()

		if pgPing != nil {
			if err := pgPing(ctx); err != nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{
					"status": "not_ready",
					"reason": "postgres_unavailable",
				})
				return
			}
		}
		if redisPing != nil {
			if err := redisPing(ctx); err != nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{
					"status": "not_ready",
					"reason": "redis_unavailable",
				})
				return
			}
		}

		c.JSON(http.StatusOK, gin.H{"status": "ready"})
	}
}
