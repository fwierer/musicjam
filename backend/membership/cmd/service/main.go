package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/FullStackKlerant/musicjam/backend/membership/events"
	"github.com/FullStackKlerant/musicjam/backend/membership/server"
)

func main() {
	dataDir := os.Getenv("DATA_DIR")
	if dataDir == "" {
		dataDir = "./data"
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8083"
	}
	membership, err := server.New(dataDir)
	if err != nil {
		log.Fatal("could not load membership data: ", err)
	}
	if endpoint := os.Getenv("RABBITMQ_URL"); endpoint != "" {
		go membership.RunPublisher(context.Background(), events.NewPublisher(endpoint))
	}
	api := &http.Server{Addr: ":" + port, Handler: membership.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second}
	log.Printf("Membership API listening on :%s", port)
	log.Fatal(api.ListenAndServe())
}
