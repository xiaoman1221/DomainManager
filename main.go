package main

import (
	"DomainManager/config"
	"DomainManager/database"
	"DomainManager/router"
	"DomainManager/services"
	"embed"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

//go:embed web/dist/*
var frontendFS embed.FS

func main() {
	config.Load()
	database.Init()
	// Load runtime settings (WHOIS/ICP/OauthGo etc.) from the database; env only
	// provides initial defaults on first startup.
	database.LoadSettingsIntoConfig()
	// Start the background job runner (定时推送系统信息等).
	services.StartScheduler()

	r := router.Setup()

	sub, err := fs.Sub(frontendFS, "web/dist")
	if err != nil {
		log.Fatalf("failed to load embedded frontend: %v", err)
	}

	serveFile := func(c *gin.Context, name string) {
		f, err := sub.Open(name)
		if err != nil {
			c.Status(http.StatusNotFound)
			return
		}
		defer func(f fs.File) {
			err := f.Close()
			if err != nil {
				log.Printf("failed to close file: %v", err)
			}
		}(f)
		data, err := io.ReadAll(f)
		if err != nil {
			c.Status(http.StatusInternalServerError)
			return
		}
		ext := filepath.Ext(name)
		contentType := mime.TypeByExtension(ext)
		if contentType == "" {
			contentType = map[string]string{
				".html":  "text/html; charset=utf-8",
				".js":    "text/javascript; charset=utf-8",
				".css":   "text/css; charset=utf-8",
				".svg":   "image/svg+xml",
				".json":  "application/json",
				".map":   "application/json",
				".png":   "image/png",
				".ico":   "image/x-icon",
				".woff":  "font/woff",
				".woff2": "font/woff2",
				".ttf":   "font/ttf",
			}[ext]
		}
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		c.Data(http.StatusOK, contentType, data)
	}

	r.NoRoute(func(c *gin.Context) {
		path := c.Request.URL.Path
		if strings.HasPrefix(path, "/api") {
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
			return
		}
		clean := strings.TrimPrefix(path, "/")
		if clean == "" {
			clean = "index.html"
		}
		if info, err := fs.Stat(sub, clean); err == nil && !info.IsDir() {
			serveFile(c, clean)
			return
		}
		serveFile(c, "index.html")
	})

	srv := &http.Server{
		Addr:              ":" + config.AppConfig.Port,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	log.Printf("Server starting on port %s", config.AppConfig.Port)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("failed to start server: %v", err)
	}
}
