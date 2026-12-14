package server

import (
	"log"
	"log/slog"
	"net/http"

	"github.com/err0rgod/pastebin/storage"
	"github.com/gin-gonic/gin"
	gonanoid "github.com/matoous/go-nanoid/v2"
)

type Server struct {
	db *sqlite.Sqlite
}

type storeRequest struct {
	Id string `json:"id"`
	Text string `json:"text"`
}

func homePage(c *gin.Context) {
	 
	c.JSON(200, gin.H{"message":"OK"})
}

func (s *Server) serveText(c *gin.Context) {
	text, err := s.db.Get(c.Param("uid"))
	if err != nil {
		c.JSON(http.StatusNotFound,gin.H{"error":"not found"})
		return 
	}
	c.JSON(http.StatusOK, gin.H{"text":text})
}

func (s *Server) storeText(c *gin.Context) {
	var req storeRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.Text == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error":"empty paste"})
		return
	}

	var uid string
	if req.Id != "" {
		uid = req.Id
	} else {
		var err error
		uid, err = gonanoid.New(7)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "could not make id"})
			return
		}
	}
	if _, err := s.db.Save(uid, req.Text); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error":"could not save"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"id":uid})
}

func Setup() {	
	db,err := sqlite.New()	
	if err != nil {
		log.Fatal(err)
	}

	s:= &Server{db: db}



	gin.SetMode(gin.ReleaseMode)
	router := gin.Default()
	
	// serve home page
	router.GET("/", homePage)
	
	// get uid and return text
	router.GET("/:uid",s.serveText)

	// get text and return uid
	router.POST("/store", s.storeText)
	
	router.Run(":8001")
	slog.Info("Server started")
}
