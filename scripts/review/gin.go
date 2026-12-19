package main

import (
	"github.com/gin-gonic/gin"
	"net/http"
)

func ginRoutes() http.Handler {
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	router.GET("/products", func(c *gin.Context) {
		c.JSON(200, products)
	})
	router.GET("/products/:id", func(c *gin.Context) {
		p, ok := lookup(c.Param("id"))
		if !ok {
			c.JSON(404, missing)
			return
		}
		c.JSON(200, p)
	})
	return router
}
