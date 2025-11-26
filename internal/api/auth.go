package api

import (
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// AuthLevel represents the authorization level of an API key
type AuthLevel int

const (
	AuthLevelNone   AuthLevel = iota
	AuthLevelClient           // Can submit jobs, view own results
	AuthLevelAdmin            // Full access including data import, stats, etc.
)

// AuthConfig holds authentication configuration
type AuthConfig struct {
	// AdminKeys are API keys with full admin access
	AdminKeys []string
	// ClientKeys are API keys with client-level access
	ClientKeys []string
	// AllowUnauthenticated allows requests without API key (for health checks)
	AllowUnauthenticated bool
}

// authContextKey is the context key for storing auth level
const authContextKey = "auth_level"

// GetAuthLevel retrieves the auth level from the gin context
func GetAuthLevel(c *gin.Context) AuthLevel {
	if level, exists := c.Get(authContextKey); exists {
		return level.(AuthLevel)
	}
	return AuthLevelNone
}

// AuthMiddleware creates a middleware that validates API keys
func AuthMiddleware(cfg *AuthConfig) gin.HandlerFunc {
	return func(c *gin.Context) {
		// Extract API key from header or query param
		apiKey := extractAPIKey(c)

		// Check admin keys first
		for _, key := range cfg.AdminKeys {
			if key != "" && secureCompare(apiKey, key) {
				c.Set(authContextKey, AuthLevelAdmin)
				c.Next()
				return
			}
		}

		// Check client keys
		for _, key := range cfg.ClientKeys {
			if key != "" && secureCompare(apiKey, key) {
				c.Set(authContextKey, AuthLevelClient)
				c.Next()
				return
			}
		}

		// No valid key found
		if apiKey == "" && cfg.AllowUnauthenticated {
			c.Set(authContextKey, AuthLevelNone)
			c.Next()
			return
		}

		c.Set(authContextKey, AuthLevelNone)
		c.Next()
	}
}

// RequireAuth middleware requires at least client-level authentication
func RequireAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		level := GetAuthLevel(c)
		if level < AuthLevelClient {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error":   "unauthorized",
				"details": "Valid API key required. Use X-API-Key header or api_key query parameter.",
			})
			return
		}
		c.Next()
	}
}

// RequireAdmin middleware requires admin-level authentication
func RequireAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		level := GetAuthLevel(c)
		if level < AuthLevelAdmin {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"error":   "forbidden",
				"details": "Admin access required for this endpoint.",
			})
			return
		}
		c.Next()
	}
}

// extractAPIKey extracts the API key from request
func extractAPIKey(c *gin.Context) string {
	// Try X-API-Key header first
	if key := c.GetHeader("X-API-Key"); key != "" {
		return key
	}

	// Try Authorization header with Bearer scheme
	if auth := c.GetHeader("Authorization"); auth != "" {
		if strings.HasPrefix(auth, "Bearer ") {
			return strings.TrimPrefix(auth, "Bearer ")
		}
	}

	// Try query parameter as fallback
	if key := c.Query("api_key"); key != "" {
		return key
	}

	return ""
}

// secureCompare performs constant-time comparison to prevent timing attacks
func secureCompare(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
