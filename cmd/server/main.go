package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"product-intelligence/internal/api"
	"product-intelligence/internal/store"
)

func main() {
	dbPath := os.Getenv("PRODUCT_INTELLIGENCE_DB")
	if dbPath == "" {
		dbPath = "data/catalog.db"
	}

	port := os.Getenv("PRODUCT_INTELLIGENCE_PORT")
	if port == "" {
		port = "8787"
	}

	db, err := store.Open(dbPath)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	listener, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		log.Fatal(err)
	}

	server := &http.Server{
		Handler:           (&api.Server{Store: db, Token: os.Getenv("PRODUCT_INTELLIGENCE_TOKEN")}).Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       20 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		log.Printf("Listening at http://127.0.0.1:%s", port)
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("server error: %v", err)
		}
	}()

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	<-signals

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		log.Printf("shutdown error: %v", err)
	}
}
