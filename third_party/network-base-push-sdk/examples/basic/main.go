package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	pushsdk "github.com/antu58/paico/third_party/network-base-push-sdk"
)

func main() {
	baseURL := os.Getenv("PUSH_BASE_URL")
	if baseURL == "" {
		baseURL = "http://127.0.0.1:18311"
	}

	var authOpt pushsdk.Option
	if tokenFile := os.Getenv("PUSH_K8S_TOKEN_FILE"); tokenFile != "" {
		authOpt = pushsdk.WithKubernetesTokenFile(tokenFile)
	} else {
		authOpt = pushsdk.WithAppKey(os.Getenv("PUSH_APP_KEY"))
	}

	client, err := pushsdk.NewClient(baseURL, authOpt, pushsdk.WithDefaultAppID("skiff"))
	if err != nil {
		log.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	badge := 1
	res, err := client.Send(ctx, pushsdk.SendRequest{
		IdempotencyKey:            fmt.Sprintf("dm-%d", time.Now().UnixNano()),
		UserIDs:                   []string{"user_100"},
		Title:                     "新私信",
		Body:                      "Alice：方案评审会议 10 分钟后开始",
		TemplateCode:              "im.direct",
		TemplateVars:              map[string]string{"sender": "Alice"},
		DeepLink:                  "skiff://chat/room-42",
		CollapseKey:               "chat:room-42",
		Badge:                     &badge,
		Priority:                  "high",
		TTLSeconds:                3600,
		SuppressIfActivePlatforms: []string{"desktop", "web"},
		SuppressWindowSeconds:     30,
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("enqueued message=%s total=%d queued=%d suppressed=%d\n",
		res.Message.MessageID, res.Summary.Total, res.Summary.Queued, res.Summary.Suppressed)
}
