package service

import (
	"path/filepath"

	"github.com/gin-gonic/gin"
)

func registerPWAAssets(router *gin.Engine, webPath string) {
	for _, asset := range []struct {
		name        string
		contentType string
	}{
		{"sw.js", "text/javascript; charset=utf-8"},
		{"manifest.json", "application/manifest+json"},
		{"logo.ico", "image/x-icon"},
		{"logo-192.png", "image/png"},
		{"logo-512.png", "image/png"},
		{"logo-512-maskable.png", "image/png"},
		{"apple-touch-icon.png", "image/png"},
		{"shortcut-96.png", "image/png"},
		{"pwa/v2/notification.png", "image/png"},
		{"pwa/v2/badge.png", "image/png"},
		{"pwa/v2/shortcut-add.png", "image/png"},
		{"pwa/v2/shortcut-torrents.png", "image/png"},
		{"pwa/v2/shortcut-history.png", "image/png"},
	} {
		handler := func(c *gin.Context) {
			c.Header("Content-Type", asset.contentType)
			c.Header("Cache-Control", "no-cache")
			c.File(filepath.Join(webPath, asset.name))
		}
		router.GET("/"+asset.name, handler)
		router.HEAD("/"+asset.name, handler)
	}
}
