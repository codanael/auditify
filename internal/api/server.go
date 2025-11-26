package api

import (
	"github.com/gin-gonic/gin"
)

// Config holds the API server configuration
type Config struct {
	Port        string
	DatabaseURL string
	ValkeyURL   string
	UploadDir   string
}

// Server represents the API server
type Server struct {
	config *Config
	router *gin.Engine
}

// NewServer creates a new API server instance
func NewServer(cfg *Config) (*Server, error) {
	s := &Server{
		config: cfg,
		router: gin.Default(),
	}

	s.setupRoutes()

	return s, nil
}

// Router returns the gin router
func (s *Server) Router() *gin.Engine {
	return s.router
}

// Close releases server resources
func (s *Server) Close() error {
	// TODO: Close database and valkey connections
	return nil
}

func (s *Server) setupRoutes() {
	// Health check
	s.router.GET("/health", func(c *gin.Context) {
		c.JSON(200, gin.H{"status": "ok"})
	})

	// API v1 routes
	v1 := s.router.Group("/api/v1")
	{
		// Jobs endpoints
		v1.POST("/jobs", s.handleCreateJob)
		v1.GET("/jobs/:id", s.handleGetJob)
		v1.GET("/jobs/:id/enf", s.handleGetJobENF)
		v1.DELETE("/jobs/:id", s.handleDeleteJob)
	}
}

// Placeholder handlers - will be implemented in handlers package
func (s *Server) handleCreateJob(c *gin.Context) {
	c.JSON(501, gin.H{"error": "not implemented"})
}

func (s *Server) handleGetJob(c *gin.Context) {
	c.JSON(501, gin.H{"error": "not implemented"})
}

func (s *Server) handleGetJobENF(c *gin.Context) {
	c.JSON(501, gin.H{"error": "not implemented"})
}

func (s *Server) handleDeleteJob(c *gin.Context) {
	c.JSON(501, gin.H{"error": "not implemented"})
}
