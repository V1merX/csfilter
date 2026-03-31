package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/V1merX/csfilter/master"

	"go.uber.org/zap"
)

func main() {
	apiKey := os.Getenv("STEAM_WEB_API_KEY")
	if apiKey == "" {
		log.Fatal("STEAM_WEB_API_KEY environment variable is required")
	}

	logger, _ := zap.NewProduction()
	defer logger.Sync()

	client := master.NewMasterServerClient(logger, apiKey).
		WithAppID(730).
		WithServerLimit(200).
		WithWorkerLimit(20).
		WithA2SQueryLimit(5 * time.Second).
		WithHTTPClient(&http.Client{
			Timeout: 30 * time.Second,
		})

	addrs, err := client.GetAddressList(client.QueryByWebAPI)
	if err != nil {
		log.Fatalf("failed to get server list: %v", err)
	}

	total := 0
	mirrors := 0

	for s := range client.ScanServers(addrs) {
		client.CheckMirror(s)

		if s.IsMirror {
			mirrors++
			continue
		}

		fmt.Printf("[%s] %s\n  map=%-20s players=%d/%d bots=%d\n",
			s.Addr, s.Name, s.Map, s.Players, s.MaxPlayers, s.Bots)

		total++
	}

	fmt.Printf("\nTotal: %d servers (%d mirrors filtered)\n", total, mirrors)
}
